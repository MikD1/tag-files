package migrate

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Not-migrated groups. Objects in these groups are never copied; they stay in
// the old installation and are listed in not-migrated.jsonl.
const (
	GroupProcessingOriginal = "processing_original"
	GroupNoncurrentVersion  = "noncurrent_version"
	GroupDeleteMarker       = "delete_marker"
	GroupUnusedThumbnail    = "unused_thumbnail"
	GroupNotMigratedRow     = "not_migrated_row"
	GroupOrphan             = "orphan"
)

type planRef struct {
	Item int64
	Role string
}

// objectUse says whether one source object is migrated (Plans is non-empty)
// or which not-migrated group it belongs to, and its related legacy row.
type objectUse struct {
	Object SourceObject
	Plans  []planRef
	Group  string
	Row    string
}

func (u objectUse) Migrated() bool { return len(u.Plans) > 0 }

func latestObjects(objects []SourceObject) map[string]SourceObject {
	latest := map[string]SourceObject{}
	for _, o := range objects {
		if o.Latest && !o.DeleteMarker {
			latest[o.Bucket+"\x00"+o.Key] = o
		}
	}
	return latest
}

// objectUses is the one decision about every source object. Classification,
// plans, budget, the plan summary and not-migrated.jsonl all use it. A
// migrated object is the latest primary or generated poster of a valid item;
// several valid items may share one object and each gets its own copy.
func objectUses(m *Manifest) []objectUse {
	latest := latestObjects(m.Objects)
	plans := map[string][]planRef{}
	for _, i := range m.Model.Items {
		if !i.Valid {
			continue
		}
		if o, ok := latest["library\x00"+i.FileName]; ok {
			plans[o.Identity()] = append(plans[o.Identity()], planRef{i.ID, "primary"})
		}
		if i.ThumbnailStatus == "Generated" {
			if o, ok := latest["thumbnail\x00"+posterKey(i.FileName)]; ok {
				plans[o.Identity()] = append(plans[o.Identity()], planRef{i.ID, "poster"})
			}
		}
	}
	invalidRows, validRows, processingRows := map[string]string{}, map[string]string{}, map[string]string{}
	remember := func(rows map[string]string, key, row string) {
		if _, ok := rows[key]; !ok {
			rows[key] = row
		}
	}
	for _, i := range m.Model.Items {
		row := fmt.Sprintf("item:%d", i.ID)
		rows := validRows
		if !i.Valid {
			rows = invalidRows
		}
		remember(rows, "library\x00"+i.FileName, row)
		remember(rows, "thumbnail\x00"+posterKey(i.FileName), row)
	}
	for _, p := range m.Model.Processing {
		row := fmt.Sprintf("processing:%d", p.ID)
		remember(processingRows, "temporary\x00"+p.OriginalFileName, row)
		remember(processingRows, "library\x00"+p.LibraryFileName, row)
	}
	related := func(name string) string {
		for _, rows := range []map[string]string{validRows, invalidRows, processingRows} {
			if row, ok := rows[name]; ok {
				return row
			}
		}
		return ""
	}
	out := make([]objectUse, 0, len(m.Objects))
	for _, o := range m.Objects {
		name := o.Bucket + "\x00" + o.Key
		u := objectUse{Object: o, Plans: plans[o.Identity()]}
		switch {
		case u.Migrated():
		case o.DeleteMarker:
			u.Group, u.Row = GroupDeleteMarker, related(name)
		case !o.Latest:
			u.Group, u.Row = GroupNoncurrentVersion, related(name)
		case o.Bucket == "temporary":
			u.Group, u.Row = GroupProcessingOriginal, processingRows[name]
		case invalidRows[name] != "":
			u.Group, u.Row = GroupNotMigratedRow, invalidRows[name]
		case o.Bucket == "thumbnail":
			u.Group, u.Row = GroupUnusedThumbnail, validRows[name]
		default:
			u.Group, u.Row = GroupOrphan, related(name)
		}
		out = append(out, u)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Object.Identity() < out[j].Object.Identity() })
	return out
}

// migratedObjects returns the unique source objects that are copied.
func migratedObjects(m *Manifest) []SourceObject {
	out := []SourceObject{}
	for _, u := range objectUses(m) {
		if u.Migrated() {
			out = append(out, u.Object)
		}
	}
	return out
}

// NotMigratedLine is one line of not-migrated.jsonl. Row is null when no
// legacy row refers to the object.
type NotMigratedLine struct {
	Bucket       string  `json:"bucket"`
	Key          string  `json:"key"`
	VersionID    string  `json:"versionId"`
	Size         int64   `json:"size"`
	LastModified string  `json:"lastModified"`
	Group        string  `json:"group"`
	Row          *string `json:"row"`
}

type GroupSummary struct {
	Objects int   `json:"objects"`
	Bytes   int64 `json:"bytes"`
}

// PlanSummary is plan.json: what is migrated and what stays behind.
type PlanSummary struct {
	Version  int    `json:"version"`
	RunID    string `json:"runId"`
	Migrated struct {
		SourceObjects   int   `json:"sourceObjects"`
		SourceBytes     int64 `json:"sourceBytes"`
		TargetObjects   int   `json:"targetObjects"`
		TargetBytes     int64 `json:"targetBytes"`
		SharedCopyBytes int64 `json:"sharedCopyBytes"`
	} `json:"migrated"`
	NotMigrated struct {
		Objects       int                     `json:"objects"`
		Bytes         int64                   `json:"bytes"`
		DeleteMarkers int                     `json:"deleteMarkers"`
		Groups        map[string]GroupSummary `json:"groups"`
		List          string                  `json:"list,omitempty"`
	} `json:"notMigrated"`
	// LifecycleBuckets have lifecycle rules. Expiry of a migrated object
	// refuses the migration; other expiry only gives a warning.
	LifecycleBuckets []string `json:"lifecycleBuckets"`
	Issues           int      `json:"issues"`
	BlockingIssues   int      `json:"blockingIssues"`
}

func Plan(m *Manifest) PlanSummary {
	var p PlanSummary
	p.Version, p.RunID = 1, m.RunID
	p.NotMigrated.Groups = map[string]GroupSummary{}
	for _, u := range objectUses(m) {
		o := u.Object
		if u.Migrated() {
			p.Migrated.SourceObjects++
			p.Migrated.SourceBytes += o.Size
			p.Migrated.TargetObjects += len(u.Plans)
			p.Migrated.TargetBytes += o.Size * int64(len(u.Plans))
			p.Migrated.SharedCopyBytes += o.Size * int64(len(u.Plans)-1)
			continue
		}
		if u.Group == GroupDeleteMarker {
			p.NotMigrated.DeleteMarkers++
			continue
		}
		g := p.NotMigrated.Groups[u.Group]
		g.Objects++
		g.Bytes += o.Size
		p.NotMigrated.Groups[u.Group] = g
		p.NotMigrated.Objects++
		p.NotMigrated.Bytes += o.Size
	}
	p.LifecycleBuckets = lifecycleBuckets(m)
	for _, i := range m.Issues {
		p.Issues++
		if i.Blocking {
			p.BlockingIssues++
		}
	}
	return p
}

func lifecycleBuckets(m *Manifest) []string {
	out := []string{}
	for k := range m.BucketConfiguration {
		if bucket, ok := strings.CutSuffix(k, "/lifecycle"); ok && bucket != "" {
			out = append(out, bucket)
		}
	}
	sort.Strings(out)
	return out
}

// WriteNotMigrated atomically replaces path with one JSON line per
// not-migrated object. Delete markers have no bytes and are only counted.
func WriteNotMigrated(path string, m *Manifest) error {
	if path == "" {
		return fmt.Errorf("explicit not-migrated list path required")
	}
	f, e := os.CreateTemp(filepath.Dir(path), ".not-migrated-")
	if e != nil {
		return e
	}
	defer os.Remove(f.Name())
	w := bufio.NewWriterSize(f, 256<<10)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, u := range objectUses(m) {
		if u.Migrated() || u.Group == GroupDeleteMarker {
			continue
		}
		line := NotMigratedLine{Bucket: u.Object.Bucket, Key: u.Object.Key, VersionID: u.Object.VersionID, Size: u.Object.Size, LastModified: u.Object.LastModified, Group: u.Group}
		if u.Row != "" {
			row := u.Row
			line.Row = &row
		}
		if e = enc.Encode(line); e != nil {
			break
		}
	}
	if e == nil {
		e = w.Flush()
	}
	if e == nil {
		e = f.Sync()
	}
	if e = errors.Join(e, f.Close()); e != nil {
		return e
	}
	if e = os.Rename(f.Name(), path); e != nil {
		return e
	}
	return syncDirectory(filepath.Dir(path))
}
