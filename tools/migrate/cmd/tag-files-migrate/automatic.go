package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"syscall"

	"github.com/mikd1/tag-files/app/internal/objectstore"
	migrate "github.com/mikd1/tag-files/app/tools/migrate"
	"github.com/mikd1/tag-files/app/tools/migrate/progress"
)

// automaticVersion 2 records read the legacy storage in place. Version 1
// records (with source archive attempts) belong to an older release.
const automaticVersion = 2

// Stages recorded in journal/automatic.json, in order. A rebuilt catalog
// before copying returns the stage to "cataloged".
const (
	stagePrepared   = "prepared"
	stageCataloging = "cataloging"
	stageCataloged  = "cataloged"
	stageHashing    = "hashing"
	stageFrozen     = "frozen"
	stageCopying    = "copying"
	stageVerifying  = "verifying"
	stageVerified   = "verified"
)

type automaticRecord struct {
	Version        int                     `json:"version"`
	Identity       string                  `json:"settingsIdentity"`
	TargetIdentity string                  `json:"targetIdentity,omitempty"`
	Buckets        []string                `json:"buckets"`
	Stage          string                  `json:"stage"`
	RunID          string                  `json:"runId,omitempty"`
	CopyStarted    bool                    `json:"copyStarted"`
	Exceptions     []migrate.Exception     `json:"exceptions"`
	Budget         *migrate.BudgetEvidence `json:"budgetEvidence,omitempty"`
}

type automaticState struct {
	automaticRecord
	path string
	lock *os.File
}

func privateJSON(path string, value any) error {
	f, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NOFOLLOW|syscall.O_NONBLOCK, 0)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > 4<<20 {
		return fmt.Errorf("automatic migration state must be a private regular file")
	}
	b, err := io.ReadAll(io.LimitReader(f, 4<<20))
	if err != nil {
		return err
	}
	var version struct{ Version int }
	if err = json.Unmarshal(b, &version); err != nil {
		return err
	}
	if version.Version != automaticVersion {
		return fmt.Errorf("%s was written by an older migration release; finish that migration with the release that created it, or start again", path)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err = d.Decode(value); err != nil {
		return err
	}
	var extra any
	if d.Decode(&extra) != io.EOF {
		return fmt.Errorf("one automatic migration state object required")
	}
	return nil
}

func writePrivateJSON(path string, value any) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return fmt.Errorf("automatic migration output must be a private regular file")
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	b, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".migration-json-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = inheritOwner(f, filepath.Dir(path)); err == nil {
		_, err = f.Write(append(b, '\n'))
	}
	if err == nil {
		err = f.Sync()
	}
	err = errors.Join(err, f.Close())
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	dir, err := os.Open(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return dir.Sync()
}

func inheritOwner(file *os.File, parent string) error {
	info, err := os.Stat(parent)
	if err != nil {
		return err
	}
	owner := info.Sys().(*syscall.Stat_t)
	return file.Chown(int(owner.Uid), int(owner.Gid))
}

func privateDirectories(path string) error {
	if info, err := os.Lstat(path); err == nil {
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("automatic migration directories must be real directories")
		}
		return nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(path)
	if err := privateDirectories(parent); err != nil {
		return err
	}
	if err := os.Mkdir(path, 0700); err != nil {
		return err
	}
	dir, err := os.Open(path)
	if err != nil {
		return err
	}
	defer dir.Close()
	if err = inheritOwner(dir, parent); err != nil {
		return err
	}
	return dir.Sync()
}

// inheritTree gives root and everything below it the owner of its parent.
// The container runs as root; every file it writes in the migration state
// must belong to the owner of that state directory.
func inheritTree(root string) error {
	info, err := os.Stat(filepath.Dir(root))
	if err != nil {
		return err
	}
	owner := info.Sys().(*syscall.Stat_t)
	return filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if errors.Is(err, os.ErrNotExist) && path == root {
			return nil
		}
		if err != nil {
			return err
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("automatic migration state symlink refused: %s", path)
		}
		return os.Chown(path, int(owner.Uid), int(owner.Gid))
	})
}

// ownOutputs applies inheritTree to every state path the tool writes.
func ownOutputs(s settings) error {
	var errs []error
	for _, path := range []string{filepath.Dir(s.Journal), s.Catalog, s.Catalog + ".stage", s.NotMigrated} {
		errs = append(errs, inheritTree(path))
	}
	return errors.Join(errs...)
}

func credentialHashes(paths ...string) ([]string, error) {
	out := make([]string, 0, len(paths))
	for _, p := range paths {
		value, err := readSecret(p)
		if err != nil {
			return nil, err
		}
		hash := sha256.Sum256([]byte(value))
		out = append(out, hex.EncodeToString(hash[:]))
	}
	return out, nil
}

// settingsIdentity binds a resume to the same settings and source
// credentials. Target credentials are bound separately: they do not exist
// yet when the catalog is read.
func settingsIdentity(s settings) (string, error) {
	s.Source.Buckets = nil // Recorded separately after automatic discovery.
	s.Budget = migrate.Budget{}
	s.Exceptions = nil // Explicit loss decisions may change until copying starts.
	credentials, err := credentialHashes(s.Source.AccessKeyFile, s.Source.SecretKeyFile)
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(struct {
		Settings    settings
		Credentials []string
	}{s, credentials})
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256(b)
	return hex.EncodeToString(hash[:]), nil
}

func openAutomatic(s settings) (*automaticState, error) {
	dir := filepath.Dir(s.Journal)
	if err := privateDirectories(dir); err != nil {
		return nil, err
	}
	lock, err := os.OpenFile(filepath.Join(dir, "automatic.lock"), os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return nil, err
	}
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		lock.Close()
		return nil, fmt.Errorf("automatic migration already running")
	}
	if err = inheritOwner(lock, dir); err != nil {
		lock.Close()
		return nil, err
	}
	state := &automaticState{path: filepath.Join(dir, "automatic.json"), lock: lock}
	fail := func(err error) (*automaticState, error) { state.close(); return nil, err }
	err = privateJSON(state.path, &state.automaticRecord)
	if errors.Is(err, os.ErrNotExist) {
		for _, path := range []string{s.Catalog, s.Journal, filepath.Join(dir, "manifest.json")} {
			if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
				return fail(fmt.Errorf("automatic migration requires an unclaimed catalog and journal; existing data retained"))
			}
		}
		identity, err := settingsIdentity(s)
		if err != nil {
			return fail(err)
		}
		state.automaticRecord = automaticRecord{Version: automaticVersion, Identity: identity, Stage: stagePrepared, Buckets: append([]string(nil), s.Source.Buckets...), Exceptions: s.Exceptions}
		sort.Strings(state.Buckets)
		if err = state.save(); err != nil {
			return fail(err)
		}
		return state, nil
	}
	if err != nil {
		return fail(err)
	}
	identity, err := settingsIdentity(s)
	if err != nil {
		return fail(err)
	}
	buckets := append([]string(nil), s.Source.Buckets...)
	sort.Strings(buckets)
	if identity != state.Identity || (len(buckets) > 0 && !reflect.DeepEqual(buckets, state.Buckets)) {
		return fail(fmt.Errorf("automatic migration settings or credentials differ; resume refused"))
	}
	if state.CopyStarted && !reflect.DeepEqual(s.Exceptions, state.Exceptions) {
		return fail(fmt.Errorf("automatic migration exceptions differ after copying began; resume refused"))
	}
	state.Exceptions = s.Exceptions
	return state, nil
}

// bindTarget records the target credentials on first use and refuses a
// different set later.
func (s *automaticState) bindTarget(settings settings) error {
	credentials, err := credentialHashes(settings.Target.AccessKeyFile, settings.Target.SecretKeyFile)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(credentials)
	hash := sha256.Sum256(b)
	identity := hex.EncodeToString(hash[:])
	if s.TargetIdentity == "" {
		s.TargetIdentity = identity
		return s.save()
	}
	if s.TargetIdentity != identity {
		return fmt.Errorf("automatic migration target credentials differ; resume refused")
	}
	return nil
}

func (s *automaticState) close()      { s.lock.Close() }
func (s *automaticState) save() error { return writePrivateJSON(s.path, s.automaticRecord) }
func (s *automaticState) stage(stage string) error {
	s.Stage = stage
	return s.save()
}

func journalDir(s settings) string { return filepath.Dir(s.Journal) }

// prepareSource discovers buckets on first use and persists them.
func prepareSource(ctx context.Context, config string, s *settings, state *automaticState, source migrate.Source) (migrate.Source, error) {
	if source == nil {
		sourceConfig, err := endpointConfig(s.Source)
		if err != nil {
			return nil, err
		}
		if len(state.Buckets) == 0 {
			state.Buckets, err = migrate.DiscoverSourceBuckets(ctx, sourceConfig)
			if err != nil {
				return nil, err
			}
			if err = state.save(); err != nil {
				return nil, err
			}
		}
		s.Source.Buckets = append([]string(nil), state.Buckets...)
		if source, err = migrate.NewS3Source(sourceConfig, s.Source.Buckets); err != nil {
			return nil, err
		}
	}
	if err := rootsDisjoint(*s); err != nil {
		return nil, err
	}
	return source, writePrivateJSON(config, *s)
}

type catalogResult struct {
	manifest *migrate.Manifest
	frozen   *migrate.Manifest
	plan     migrate.PlanSummary
}

// ensureCatalog reads (or rebuilds before copying) the catalog and writes
// source-issues.json, plan.json and not-migrated.jsonl. Once copying started
// it returns the frozen manifest too, and refuses any change instead of a
// rebuild.
func ensureCatalog(ctx context.Context, s settings, state *automaticState, source migrate.Source) (*catalogResult, error) {
	var frozen *migrate.Manifest
	if state.CopyStarted {
		var err error
		if frozen, err = migrate.LoadFrozen(journalDir(s)); err != nil {
			return nil, fmt.Errorf("frozen manifest unusable after copying began; resume refused: %w", err)
		}
	}
	if state.Stage == stagePrepared {
		if err := state.stage(stageCataloging); err != nil {
			return nil, err
		}
	}
	m, err := migrate.EnsureCatalog(ctx, migrate.CatalogConfig{Database: s.Database, Catalog: s.Catalog, SnapshotID: s.SnapshotID, RollbackReference: s.RollbackReference, Warnings: filepath.Join(journalDir(s), "source-warnings.json"), Frozen: frozen}, source)
	if err != nil {
		return nil, err
	}
	if err = writePrivateJSON(filepath.Join(journalDir(s), "source-issues.json"), m.Issues); err != nil {
		return nil, err
	}
	plan := migrate.Plan(m)
	plan.NotMigrated.List = s.NotMigrated
	if err = writePrivateJSON(filepath.Join(journalDir(s), "plan.json"), plan); err != nil {
		return nil, err
	}
	if err = migrate.WriteNotMigrated(s.NotMigrated, m); err != nil {
		return nil, err
	}
	if !state.CopyStarted && (state.RunID != m.RunID || state.Stage == stageCataloging) {
		state.RunID, state.Budget = m.RunID, nil
		if err = state.stage(stageCataloged); err != nil {
			return nil, err
		}
	}
	return &catalogResult{m, frozen, plan}, nil
}

// checkSpace measures the free space requirement before copying starts and
// writes space.json. Once copying began the per-object budget gate decides.
func checkSpace(ctx context.Context, s settings, m *migrate.Manifest) (*migrate.Space, error) {
	space, err := migrate.SpaceRequirement(ctx, m, s.Catalog, journalDir(s), s.PartSize)
	if err != nil {
		return nil, err
	}
	if err = writePrivateJSON(filepath.Join(journalDir(s), "space.json"), space); err != nil {
		return nil, err
	}
	return &space, space.Err()
}

// runCatalog reads the catalog without target credentials. The plan is shown
// even when blocking source issues or insufficient free space stop the run.
func runCatalog(ctx context.Context, config string, s settings, source migrate.Source, out io.Writer) (err error) {
	state, err := openAutomatic(s)
	if err != nil {
		return err
	}
	defer state.close()
	defer func() { err = errors.Join(err, ownOutputs(s)) }()
	if err = ownOutputs(s); err != nil {
		return err
	}
	var plan string
	stepErr := migrationStep(ctx, config, progress.Catalog, out, func(ctx context.Context) error {
		source, err := prepareSource(ctx, config, &s, state, source)
		if err != nil {
			return err
		}
		catalog, err := ensureCatalog(ctx, s, state, source)
		if err != nil {
			return err
		}
		var space *migrate.Space
		var spaceErr error
		if !state.CopyStarted {
			space, spaceErr = checkSpace(ctx, s, catalog.manifest)
		}
		decisionsErr := migrate.ValidateExceptions(catalog.manifest, s.Exceptions)
		plan = formatPlan(config, s, catalog, space, decisionsErr)
		return errors.Join(decisionsErr, spaceErr)
	})
	// Flush the completed progress line before printing the multi-line plan.
	_, outputErr := io.WriteString(out, plan)
	return errors.Join(stepErr, outputErr)
}

func runAutomatic(ctx context.Context, config string, s settings) (err error) {
	state, err := openAutomatic(s)
	if err != nil {
		return err
	}
	defer state.close()
	defer func() { err = errors.Join(err, ownOutputs(s)) }()
	if err = ownOutputs(s); err != nil {
		return err
	}
	if err = state.bindTarget(s); err != nil {
		return err
	}
	targetConfig, err := endpointConfig(s.Target)
	if err != nil {
		return err
	}
	source, err := prepareSource(ctx, config, &s, state, nil)
	if err != nil {
		return err
	}
	return automatic(ctx, config, s, state, source, targetConfig)
}

func automatic(ctx context.Context, config string, s settings, state *automaticState, source migrate.Source, targetConfig objectstore.Config) error {
	var frozen *migrate.Manifest
	prepare := func(ctx context.Context) error {
		var err error
		frozen, err = automaticManifest(ctx, config, s, state, source)
		return err
	}
	if !state.CopyStarted {
		if err := migrationStep(ctx, config, progress.Hash, os.Stderr, prepare); err != nil {
			return err
		}
	}
	var t *target
	defer func() {
		if t != nil {
			t.Close()
		}
	}()
	openLibrary := func(ctx context.Context) error {
		if frozen == nil {
			// On resume, revalidate the frozen source before opening the target.
			if err := prepare(ctx); err != nil {
				return err
			}
		}
		var err error
		t, err = openTarget(ctx, s, targetConfig)
		return err
	}
	// An imported library goes straight back to verification. Reapplying an
	// already imported catalog could mask the difference we need to report.
	if state.Stage != stageVerifying && state.Stage != stageVerified {
		err := migrationStep(ctx, config, progress.Copy, os.Stderr, func(ctx context.Context) error {
			if err := openLibrary(ctx); err != nil {
				return err
			}
			if err := prepareCopy(config, &s, state, frozen); err != nil {
				return err
			}
			return migrate.Apply(ctx, t.applyConfig(s), frozen, source, t.db, t.client)
		})
		if err != nil {
			return err
		}
	}
	if err := state.stage(stageVerifying); err != nil {
		return err
	}
	if err := migrationStep(ctx, config, progress.Verify, os.Stderr, func(ctx context.Context) error {
		if t == nil {
			if err := openLibrary(ctx); err != nil {
				return err
			}
		}
		result, verifyErr := migrate.Verify(ctx, t.applyConfig(s), frozen, source, t.db, t.client)
		return saveVerification(journalDir(s), result, verifyErr)
	}); err != nil {
		return err
	}
	return state.stage(stageVerified)
}

func automaticManifest(ctx context.Context, config string, s settings, state *automaticState, source migrate.Source) (*migrate.Manifest, error) {
	previousRun := state.RunID
	catalog, err := ensureCatalog(ctx, s, state, source)
	if err != nil {
		return nil, err
	}
	m := catalog.manifest
	decisionsErr := migrate.ValidateExceptions(m, s.Exceptions)
	if state.CopyStarted {
		return catalog.frozen, decisionsErr
	}
	space, spaceErr := checkSpace(ctx, s, m)
	var planErr error
	// A standalone auto command or a rebuilt catalog needs to show the
	// actual plan before copying. Normally catalog already printed it.
	if previousRun != m.RunID {
		_, planErr = io.WriteString(os.Stderr, formatPlan(config, s, catalog, space, decisionsErr))
	}
	if err := errors.Join(decisionsErr, spaceErr, planErr); err != nil {
		return nil, err
	}
	if err := state.stage(stageHashing); err != nil {
		return nil, err
	}
	frozen, probe, err := migrate.Freeze(ctx, migrate.FreezeConfig{Dir: journalDir(s), PartSize: s.PartSize, FFprobe: s.FFprobe}, m, source)
	if err != nil {
		return nil, err
	}
	if err := writePrivateJSON(filepath.Join(journalDir(s), "probe.json"), probe); err != nil {
		return nil, err
	}
	if err := migrate.ValidateProbe(frozen, probe, s.Exceptions); err != nil {
		return nil, err
	}
	return frozen, state.stage(stageFrozen)
}

func prepareCopy(config string, s *settings, state *automaticState, frozen *migrate.Manifest) error {
	if !state.CopyStarted || state.Budget == nil {
		measured, err := migrate.MeasureMetadata(s.TargetMetadata)
		if err != nil {
			return err
		}
		snapshot, err := os.Stat(filepath.Join(s.Catalog, "snapshot.sqlite"))
		if err != nil {
			return err
		}
		manifest, err := os.Stat(filepath.Join(journalDir(*s), "manifest.json"))
		if err != nil {
			return err
		}
		evidence, err := migrate.AutomaticBudget(frozen, measured, snapshot.Size(), manifest.Size(), s.PartSize)
		if err != nil {
			return err
		}
		state.Budget = &evidence
	}
	s.Budget = state.Budget.Budget
	if err := writePrivateJSON(config, s); err != nil {
		return err
	}
	if err := writePrivateJSON(filepath.Join(journalDir(*s), "budget.json"), state.Budget); err != nil {
		return err
	}
	state.CopyStarted, state.RunID = true, frozen.RunID
	return state.stage(stageCopying)
}

// A separate exit status tells the host it can render this attempt's report
// even though verification stopped startup.
type verificationWithReport struct{ error }

func (e verificationWithReport) Unwrap() error { return e.error }

func saveVerification(dir string, result migrate.Report, verifyErr error) error {
	if verifyErr != nil && result.Counts == nil {
		return verifyErr
	}
	if verifyErr != nil {
		result.Complete = false
	}
	if err := writePrivateJSON(filepath.Join(dir, "automatic-result.json"), result); err != nil {
		return errors.Join(verifyErr, err)
	}
	if verifyErr != nil {
		return verificationWithReport{verifyErr}
	}
	return nil
}
