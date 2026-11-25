package migrate

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"

	"github.com/mikd1/tag-files/app/internal/diskspace"
	"github.com/mikd1/tag-files/app/internal/store"
)

type PlanStatistics struct {
	Objects            int   `json:"objects"`
	SourceBytes        int64 `json:"sourceBytes"`
	TargetBytes        int64 `json:"targetBytes"`
	LargestObjectBytes int64 `json:"largestObjectBytes"`
	SharedCopyBytes    int64 `json:"sharedCopyBytes"`
	MultipartParts     int64 `json:"multipartParts"`
}

type MetadataMeasurement struct {
	Files          int64 `json:"files"`
	LogicalBytes   int64 `json:"logicalBytes"`
	AllocatedBytes int64 `json:"allocatedBytes"`
}

type BudgetEvidence struct {
	Version       int                 `json:"version"`
	Method        string              `json:"method"`
	Plan          PlanStatistics      `json:"plan"`
	Metadata      MetadataMeasurement `json:"measuredTargetMetadata"`
	SnapshotBytes int64               `json:"snapshotBytes"`
	ManifestBytes int64               `json:"manifestBytes"`
	Budget        Budget              `json:"budget"`
}

func budgetAdd(values ...int64) (int64, error) {
	var sum int64
	for _, n := range values {
		if n < 0 || n > maxInt-sum {
			return 0, ErrBudget
		}
		sum += n
	}
	return sum, nil
}

// MeasureMetadata records allocated blocks as well as logical SQLite bytes.
// Symlinks and special files cannot be mistaken for owned migration metadata.
func MeasureMetadata(root string) (MetadataMeasurement, error) {
	var result MetadataMeasurement
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if err != nil {
			return err
		}
		if !info.IsDir() && !info.Mode().IsRegular() {
			return fmt.Errorf("target metadata contains a nonregular entry")
		}
		stat, ok := info.Sys().(*syscall.Stat_t)
		if !ok || stat.Blocks < 0 || stat.Blocks > maxInt/512 {
			return ErrBudget
		}
		result.AllocatedBytes, err = budgetAdd(result.AllocatedBytes, stat.Blocks*512)
		if err != nil {
			return err
		}
		if info.Mode().IsRegular() {
			result.Files++
			result.LogicalBytes, err = budgetAdd(result.LogicalBytes, info.Size())
		}
		return err
	})
	return result, err
}

// AutomaticBudget records measurements and conservative derived allowances; it
// does not present these estimates as a measured storage pilot. The write
// allowance covers two additional largest-object copies, a part, and 256 MiB
// of storage working data. Metadata allows four copies of the observed target,
// source snapshot and manifest, plus per-row and per-part journal overhead.
// Existing per-write capacity gates remain authoritative throughout transfer.
func AutomaticBudget(m *Manifest, measured MetadataMeasurement, snapshotBytes, manifestBytes, partSize int64) (BudgetEvidence, error) {
	e := BudgetEvidence{Version: 1, Method: "conservative-derived-v1; measured target allocation; capacity checked before every write", Metadata: measured, SnapshotBytes: snapshotBytes, ManifestBytes: manifestBytes}
	partSize = partSizeOrDefault(partSize)
	if partSize < 5<<20 || partSize > 5<<30 || measured.Files < 0 {
		return e, ErrBudget
	}
	for _, o := range migratedObjects(m) {
		var err error
		e.Plan.SourceBytes, err = budgetAdd(e.Plan.SourceBytes, o.Size)
		if err != nil {
			return e, err
		}
	}
	seen := map[string]bool{}
	plans := makePlans(m, "budget-estimate")
	e.Plan.Objects = len(plans)
	for _, p := range plans {
		var err error
		e.Plan.TargetBytes, err = budgetAdd(e.Plan.TargetBytes, p.Size)
		if err != nil {
			return e, err
		}
		e.Plan.LargestObjectBytes = max(e.Plan.LargestObjectBytes, p.Size)
		if seen[p.SourceID] {
			e.Plan.SharedCopyBytes, err = budgetAdd(e.Plan.SharedCopyBytes, p.Size)
			if err != nil {
				return e, err
			}
		}
		seen[p.SourceID] = true
		if p.Size > 0 {
			e.Plan.MultipartParts, err = budgetAdd(e.Plan.MultipartParts, (p.Size-1)/partSize+1)
			if err != nil {
				return e, err
			}
		}
	}
	peak, err := budgetAdd(e.Plan.LargestObjectBytes, e.Plan.LargestObjectBytes, partSize, 256<<20)
	if err != nil {
		return e, err
	}
	base, err := budgetAdd(measured.LogicalBytes, measured.AllocatedBytes, snapshotBytes, manifestBytes)
	if err != nil || base > maxInt/4 {
		return e, ErrBudget
	}
	rows := int64(len(m.Model.Items)) + int64(len(m.Model.Tags)) + int64(len(m.Model.Collections)) + int64(len(m.Model.Categories)) + int64(len(m.Model.Joins)) + int64(len(m.Model.Processing)) + int64(len(plans))
	if rows > maxInt/(16<<10) || e.Plan.MultipartParts > maxInt/4096 {
		return e, ErrBudget
	}
	metadata, err := budgetAdd(64<<20, 4*base, rows*(16<<10), e.Plan.MultipartParts*4096)
	if err != nil {
		return e, err
	}
	e.Budget = Budget{WritePeakBytes: peak, MetadataBytes: metadata, ReserveBytes: max(10000000000, e.Plan.TargetBytes/10)}
	if _, err = budgetAdd(e.Plan.TargetBytes, peak, metadata, e.Budget.ReserveBytes); err != nil {
		return e, err
	}
	return e, nil
}

// Space is space.json: the free space the migration needs on the filesystem
// that holds the migration state and the target, measured at catalog time.
type Space struct {
	Version        int            `json:"version"`
	Filesystem     string         `json:"filesystem"`
	BytesToCopy    int64          `json:"bytesToCopy"`
	MetadataBytes  int64          `json:"metadataBytes"`
	WritePeakBytes int64          `json:"writePeakBytes"`
	ReserveBytes   int64          `json:"reserveBytes"`
	ProbeTempBytes int64          `json:"probeTempBytes"`
	RequiredBytes  int64          `json:"requiredBytes"`
	AvailableBytes int64          `json:"availableBytes"`
	Sufficient     bool           `json:"sufficient"`
	Evidence       BudgetEvidence `json:"budgetEvidence"`
}

// Err reports insufficient space with the required and available bytes.
func (s Space) Err() error {
	if s.Sufficient {
		return nil
	}
	return fmt.Errorf("%w: insufficient free space on %s: required %d bytes (%s), available %d bytes (%s)", ErrBudget, s.Filesystem, s.RequiredBytes, decimalGB(s.RequiredBytes), s.AvailableBytes, decimalGB(s.AvailableBytes))
}

func decimalGB(n int64) string { return fmt.Sprintf("%.1f GB", float64(n)/1e9) }

// SpaceRequirement measures the free space the migration needs: the bytes
// to copy, the metadata allowance, the write peak (2 × largest object + one
// part + 256 MiB), the reserve max(10 GB, 10 % of the bytes to copy) and the
// largest Image/Video primary for the probe temporary file. Target metadata
// is measured on a scratch store in a temporary directory under dir, which
// is removed again; available space is measured on dir.
func SpaceRequirement(ctx context.Context, m *Manifest, catalog, dir string, partSize int64) (Space, error) {
	space := Space{Version: 1, Filesystem: dir}
	scratch, e := os.MkdirTemp(dir, ".space-metadata-")
	if e != nil {
		return space, e
	}
	defer os.RemoveAll(scratch)
	db, e := store.Open(ctx, scratch)
	if e != nil {
		return space, e
	}
	if e = db.Close(); e != nil {
		return space, e
	}
	measured, e := MeasureMetadata(scratch)
	if e != nil {
		return space, e
	}
	snapshot, e := os.Stat(filepath.Join(catalog, "snapshot.sqlite"))
	if e != nil {
		return space, e
	}
	manifest, e := os.Stat(filepath.Join(catalog, "manifest.json"))
	if e != nil {
		return space, e
	}
	partSize = partSizeOrDefault(partSize)
	// The frozen manifest adds about one hash per part to the catalog
	// manifest; the existing formula then allows four copies of it.
	var hashes int64
	for _, o := range migratedObjects(m) {
		if o.Size > 0 {
			hashes += (o.Size-1)/partSize + 2
		}
	}
	if hashes > maxInt/128 {
		return space, ErrBudget
	}
	manifestBytes, e := budgetAdd(manifest.Size(), 128*hashes)
	if e != nil {
		return space, e
	}
	evidence, e := AutomaticBudget(m, measured, snapshot.Size(), manifestBytes, partSize)
	if e != nil {
		return space, e
	}
	metadata := evidence.Budget.MetadataBytes
	probe := probeObjects(m)
	for _, o := range m.Objects {
		if probe[o.Identity()] {
			space.ProbeTempBytes = max(space.ProbeTempBytes, o.Size)
		}
	}
	space.Evidence = evidence
	space.BytesToCopy, space.MetadataBytes, space.WritePeakBytes, space.ReserveBytes = evidence.Plan.TargetBytes, metadata, evidence.Budget.WritePeakBytes, evidence.Budget.ReserveBytes
	if space.RequiredBytes, e = budgetAdd(space.BytesToCopy, space.MetadataBytes, space.WritePeakBytes, space.ReserveBytes, space.ProbeTempBytes); e != nil {
		return space, e
	}
	observed, e := diskspace.Measure(dir)
	if e != nil {
		return space, e
	}
	space.AvailableBytes = observed.AvailableBytes
	space.Sufficient = space.AvailableBytes >= space.RequiredBytes
	return space, nil
}
