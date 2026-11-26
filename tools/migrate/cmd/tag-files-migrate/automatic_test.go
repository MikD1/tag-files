package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	_ "github.com/mattn/go-sqlite3"
	migrate "github.com/mikd1/tag-files/app/tools/migrate"
)

func autoSettings(t *testing.T) (settings, string) {
	t.Helper()
	root := t.TempDir()
	s := settings{Database: filepath.Join(root, "source", "legacy.sqlite"), Catalog: filepath.Join(root, "work", "catalog"), NotMigrated: filepath.Join(root, "work", "not-migrated.jsonl"), TargetMetadata: filepath.Join(root, "target"), Journal: filepath.Join(root, "work", "journal", "migration.sqlite"), SnapshotID: "frozen", RollbackReference: "stopped old installation"}
	for _, role := range []string{"source", "target"} {
		p := filepath.Join(root, role+"-secret")
		if err := os.WriteFile(p, []byte(role+"-credential\n"), 0600); err != nil {
			t.Fatal(err)
		}
		e := endpoint{Endpoint: "http://" + role + ":9000", Region: "us-east-1", AccessKeyFile: p, SecretKeyFile: p}
		if role == "source" {
			s.Source = e
		} else {
			s.Target = e
		}
	}
	if err := os.MkdirAll(filepath.Join(root, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	return s, filepath.Join(root, "work", "config.json")
}

func TestAutomaticCLIRequiresRollbackReferenceBeforeNetwork(t *testing.T) {
	s, path := autoSettings(t)
	s.RollbackReference = ""
	b, _ := json.Marshal(s)
	if err := os.WriteFile(path, b, 0600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"catalog", "auto"} {
		err := run(context.Background(), []string{command, "-config", path})
		if err == nil || !strings.Contains(err.Error(), "rollback reference") {
			t.Fatalf("%s did not require a rollback reference: %v", command, err)
		}
	}
	if _, err := os.Stat(filepath.Dir(s.Journal)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("state written before configuration was accepted")
	}
}

func TestConfigRefusesRemovedArchiveFields(t *testing.T) {
	_, path := autoSettings(t)
	for _, field := range []string{"Archive", "RollbackVerified", "ArchiveReserveBytes"} {
		if err := os.WriteFile(path, []byte(`{"`+field+`":"x"}`), 0600); err != nil {
			t.Fatal(err)
		}
		if _, err := readSettings(path); err == nil {
			t.Fatalf("removed config field %s accepted", field)
		}
	}
}

func TestAutomaticReceiptFreezesSettingsAndOnlyAllowsLossDecisionsBeforeCopy(t *testing.T) {
	s, _ := autoSettings(t)
	state, err := openAutomatic(s)
	if err != nil {
		t.Fatal(err)
	}
	if err = state.save(); err != nil {
		t.Fatal(err)
	}
	state.close()
	s.Exceptions = []migrate.Exception{{IssueID: "missing", Decision: "missing_media", Owner: "owner", Reason: "retained loss"}}
	state, err = openAutomatic(s)
	if err != nil {
		t.Fatal("pre-copy exception edit refused", err)
	}
	state.CopyStarted = true
	if err = state.save(); err != nil {
		t.Fatal(err)
	}
	state.close()
	s.Exceptions = nil
	if state, err = openAutomatic(s); err == nil {
		state.close()
		t.Fatal("copy exception identity changed")
	}
	s.Exceptions = []migrate.Exception{{IssueID: "missing", Decision: "missing_media", Owner: "owner", Reason: "retained loss"}}
	s.SnapshotID = "different-source"
	if state, err = openAutomatic(s); err == nil {
		state.close()
		t.Fatal("source identity changed")
	}
}

// The catalog runs before the target exists, so its settings identity must
// not need target credentials; auto binds them on first use.
func TestCatalogNeedsNoTargetCredentialsAndAutoBindsThem(t *testing.T) {
	s, _ := autoSettings(t)
	secret := s.Target.AccessKeyFile
	s.Target.AccessKeyFile = filepath.Join(filepath.Dir(secret), "not-created-yet")
	s.Target.SecretKeyFile = s.Target.AccessKeyFile
	state, err := openAutomatic(s)
	if err != nil {
		t.Fatal("catalog settings identity needed target credentials:", err)
	}
	if err = state.bindTarget(s); err == nil {
		t.Fatal("missing target credentials were bound")
	}
	if err = os.WriteFile(s.Target.AccessKeyFile, []byte("target-credential\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = state.bindTarget(s); err != nil || state.TargetIdentity == "" {
		t.Fatal("target credentials not bound", err)
	}
	state.close()
	if err = os.WriteFile(s.Target.AccessKeyFile, []byte("replaced\n"), 0600); err != nil {
		t.Fatal(err)
	}
	state, err = openAutomatic(s)
	if err != nil {
		t.Fatal(err)
	}
	defer state.close()
	if err = state.bindTarget(s); err == nil {
		t.Fatal("changed target credentials were accepted")
	}
}

func TestAutomaticReceiptRefusesChangedCredentialAndConcurrentDriver(t *testing.T) {
	s, _ := autoSettings(t)
	state, err := openAutomatic(s)
	if err != nil {
		t.Fatal(err)
	}
	if competing, err := openAutomatic(s); err == nil {
		competing.close()
		t.Fatal("two automatic drivers acquired one journal")
	}
	state.close()
	if err := os.WriteFile(s.Source.AccessKeyFile, []byte("changed credential\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if changed, err := openAutomatic(s); err == nil {
		changed.close()
		t.Fatal("credential change was accepted on retry")
	}
}

func TestAutomaticRecordFromOlderReleaseIsRefused(t *testing.T) {
	s, _ := autoSettings(t)
	if err := os.MkdirAll(filepath.Dir(s.Journal), 0700); err != nil {
		t.Fatal(err)
	}
	old := `{"version":1,"settingsIdentity":"x","baseArchive":"/work/archive/run-001","archive":"/work/archive/run-001","archiveAttempts":["/work/archive/run-001"],"buckets":[],"stage":"archived","copyStarted":false,"exceptions":null}`
	if err := os.WriteFile(filepath.Join(filepath.Dir(s.Journal), "automatic.json"), []byte(old), 0600); err != nil {
		t.Fatal(err)
	}
	if state, err := openAutomatic(s); err == nil || !strings.Contains(err.Error(), "older migration release") {
		if state != nil {
			state.close()
		}
		t.Fatalf("older automatic record accepted: %v", err)
	}
}

func TestUnclaimedStateIsRequiredForANewMigration(t *testing.T) {
	s, _ := autoSettings(t)
	if err := os.MkdirAll(s.Catalog, 0700); err != nil {
		t.Fatal(err)
	}
	if state, err := openAutomatic(s); err == nil {
		state.close()
		t.Fatal("existing catalog claimed by a new migration")
	}
}

// After copying began the frozen manifest is authoritative: without it the
// catalog is never rebuilt and the source is not contacted.
func TestCatalogCannotRestartAfterCopyWithoutFrozenManifest(t *testing.T) {
	s, _ := autoSettings(t)
	state, err := openAutomatic(s)
	if err != nil {
		t.Fatal(err)
	}
	defer state.close()
	state.CopyStarted = true
	if _, err = ensureCatalog(context.Background(), s, state, nil); err == nil || !strings.Contains(err.Error(), "resume refused") {
		t.Fatalf("catalog restarted after copying began: %v", err)
	}
}

func TestAutomaticRetryAcceptsLastPersistedConfig(t *testing.T) {
	s, path := autoSettings(t)
	state, err := openAutomatic(s)
	if err != nil {
		t.Fatal(err)
	}
	state.Buckets = []string{"library", "temporary", "thumbnail"}
	if err = state.save(); err != nil {
		t.Fatal(err)
	}
	state.close()
	// auto rewrites config.json with the discovered buckets and the budget.
	s.Source.Buckets = []string{"thumbnail", "library", "temporary"}
	s.Budget = migrate.Budget{WritePeakBytes: 1, MetadataBytes: 2, ReserveBytes: 3}
	if err = writePrivateJSON(path, s); err != nil {
		t.Fatal(err)
	}
	persisted, err := readSettings(path)
	if err != nil {
		t.Fatal(err)
	}
	resumed, err := openAutomatic(persisted)
	if err != nil {
		t.Fatal("persisted configuration made the receipt unusable", err)
	}
	resumed.close()
}

func TestAutomaticOutputsKeepHostDirectoryOwner(t *testing.T) {
	if os.Geteuid() != 0 {
		t.Skip("requires container-root ownership privileges")
	}
	s, path := autoSettings(t)
	root := filepath.Dir(path)
	if err := os.Chown(root, 12345, 23456); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(path, s); err != nil {
		t.Fatal(err)
	}
	state, err := openAutomatic(s)
	if err != nil {
		t.Fatal(err)
	}
	state.close()
	journalFile := filepath.Join(filepath.Dir(s.Journal), "hashes.jsonl")
	if err = os.WriteFile(journalFile, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.MkdirAll(filepath.Join(s.Catalog, "work"), 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(s.NotMigrated, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if err = ownOutputs(s); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{path, filepath.Dir(s.Journal), filepath.Join(filepath.Dir(s.Journal), "automatic.json"), journalFile, s.Catalog, filepath.Join(s.Catalog, "work"), s.NotMigrated} {
		info, err := os.Stat(p)
		if err != nil {
			t.Fatal(err)
		}
		owner := info.Sys().(*syscall.Stat_t)
		if owner.Uid != 12345 || owner.Gid != 23456 {
			t.Errorf("automatic output %s owned by %d:%d", p, owner.Uid, owner.Gid)
		}
	}
}

// fakeSource lists objects without serving bytes; the catalog reads none.
type fakeSource struct {
	objects []migrate.SourceObject
	opens   int
}

func (f *fakeSource) Inventory(context.Context) (migrate.Inventory, error) {
	return migrate.Inventory{Objects: append([]migrate.SourceObject(nil), f.objects...)}, nil
}
func (f *fakeSource) Listing(ctx context.Context) (migrate.Inventory, error) { return f.Inventory(ctx) }
func (f *fakeSource) Open(context.Context, migrate.SourceObject, int64) (io.ReadCloser, error) {
	f.opens++
	return nil, errors.New("catalog must not read object bytes")
}

func legacyDatabase(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`
 CREATE TABLE __EFMigrationsHistory(MigrationId TEXT PRIMARY KEY, ProductVersion TEXT NOT NULL);
 INSERT INTO __EFMigrationsHistory VALUES
 ('20250622200914_Initial','9.0.5'),('20250716221835_AddCollections','9.0.5'),
 ('20250815135444_AddViewCount','9.0.5'),('20250929211941_ChangeVideoDurationType','9.0.5'),
 ('20250929214538_FixVideoDurationDataConversion','9.0.5'),('20260322165707_AddCollectionIdToProcessingFile','9.0.5');
 CREATE TABLE LibraryItems(Id INTEGER PRIMARY KEY AUTOINCREMENT, FileName TEXT NOT NULL, UploadedOn TEXT NOT NULL, FileType TEXT NOT NULL, Description TEXT, CollectionId INTEGER, VideoDuration INTEGER, ThumbnailStatus TEXT NOT NULL, IsFavorite INTEGER NOT NULL, LastView TEXT, ViewCount INTEGER NOT NULL DEFAULT 0);
 CREATE TABLE Tags(Id INTEGER PRIMARY KEY AUTOINCREMENT,Name TEXT NOT NULL);
 CREATE TABLE Collections(Id INTEGER PRIMARY KEY AUTOINCREMENT,Name TEXT NOT NULL);
 CREATE TABLE Categories(Id INTEGER PRIMARY KEY AUTOINCREMENT,Name TEXT NOT NULL,TagQuery TEXT,ItemsType TEXT);
 CREATE TABLE LibraryItemTag(LibraryItemId INTEGER NOT NULL,TagsId INTEGER NOT NULL,PRIMARY KEY(LibraryItemId,TagsId));
 CREATE TABLE ProcessingFiles(Id INTEGER PRIMARY KEY AUTOINCREMENT,OriginalFileName TEXT NOT NULL,LibraryFileName TEXT NOT NULL,FileType INTEGER NOT NULL,Status INTEGER NOT NULL,CollectionId INTEGER);
 INSERT INTO LibraryItems VALUES(1,'huge.mov','2025-06-22 20:09:14','Video',NULL,NULL,NULL,'NotGenerated',0,NULL,0);`)
	if err != nil {
		t.Fatal(err)
	}
}

// With insufficient free space the catalog command stops with required and
// available bytes, after writing its reports and before any target exists.
func TestCatalogCommandStopsOnInsufficientSpaceBeforeTarget(t *testing.T) {
	s, config := autoSettings(t)
	legacyDatabase(t, s.Database)
	s.Target.AccessKeyFile = filepath.Join(t.TempDir(), "absent")
	s.Target.SecretKeyFile = s.Target.AccessKeyFile
	s.Source.Buckets = []string{"library", "unused"}
	source := &fakeSource{objects: []migrate.SourceObject{
		{Bucket: "library", Key: "huge.mov", ETag: "huge", Size: 1 << 50, Latest: true},
		{Bucket: "unused", Key: "orphan", ETag: "orphan", Size: 7, Latest: true},
	}}
	work := filepath.Dir(config)
	root := os.Geteuid() == 0
	if root {
		if err := os.Chown(work, 12345, 23456); err != nil {
			t.Fatal(err)
		}
	}
	var output bytes.Buffer
	err := runCatalog(context.Background(), config, s, source, &output)
	if root {
		// The container runs as root; every output inherits the work owner.
		walkErr := filepath.WalkDir(work, func(path string, _ fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := os.Lstat(path)
			if err != nil {
				return err
			}
			if owner := info.Sys().(*syscall.Stat_t); owner.Uid != 12345 || owner.Gid != 23456 {
				t.Errorf("catalog output %s owned by %d:%d", path, owner.Uid, owner.Gid)
			}
			return nil
		})
		if walkErr != nil {
			t.Fatal(walkErr)
		}
	}
	if err == nil || !strings.Contains(err.Error(), "insufficient free space") || !strings.Contains(err.Error(), "required") || !strings.Contains(err.Error(), "available") {
		t.Fatalf("insufficient space did not stop the catalog: %v", err)
	}
	for _, want := range []string{"Migration plan", "Items: 1 old, 1 to migrate (including 0 without media, missing_media), 0 not migrated (archive_only)", "Old catalog: tags 0, item-tag links 0, collections 0, categories 0", "Media to copy: files 1, bytes 1125899906842624", "Not migrated: objects 1, bytes 7", "orphan: objects 1, bytes 7", "free space on", "Source issues: 0"} {
		if !strings.Contains(output.String(), want) {
			t.Errorf("missing %q in %s", want, &output)
		}
	}
	var space migrate.Space
	var plan migrate.PlanSummary
	for file, result := range map[string]any{"plan.json": &plan, "space.json": &space} {
		data, e := os.ReadFile(filepath.Join(filepath.Dir(s.Journal), file))
		if e != nil || json.Unmarshal(data, result) != nil {
			t.Fatalf("unable to read %s: %v", file, e)
		}
	}
	if space.Sufficient || space.RequiredBytes <= space.AvailableBytes || plan.Migrated.SourceBytes != 1<<50 || plan.NotMigrated.Objects != 1 {
		t.Fatalf("plan or space differs: %+v %+v", plan, space)
	}
	if source.opens != 0 {
		t.Fatal("catalog read object bytes")
	}
	if _, err = os.Stat(s.TargetMetadata); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("catalog created target metadata")
	}
	dir := filepath.Dir(s.Journal)
	for _, name := range []string{"plan.json", "space.json", "source-issues.json", "automatic.json"} {
		if _, err = os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatalf("catalog report %s missing: %v", name, err)
		}
	}
	b, err := os.ReadFile(s.NotMigrated)
	if err != nil || !bytes.Contains(b, []byte(`"group":"orphan"`)) {
		t.Fatalf("not-migrated list missing: %s %v", b, err)
	}
	var record automaticRecord
	if err = privateJSON(filepath.Join(dir, "automatic.json"), &record); err != nil || record.Stage != stageCataloged || record.CopyStarted || record.RunID != plan.RunID {
		t.Fatalf("catalog stage not recorded: %+v %v", record, err)
	}
	if _, err = os.Stat(s.Journal); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("catalog created the copy journal")
	}
	persisted, err := readSettings(config)
	if err != nil || len(persisted.Source.Buckets) != 2 {
		t.Fatalf("catalog did not persist its configuration: %+v %v", persisted, err)
	}
	// A rerun reuses the unchanged catalog.
	err = runCatalog(context.Background(), config, persisted, source, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "insufficient free space") {
		t.Fatalf("catalog retry skipped the space check: %v", err)
	}
	if err := privateJSON(filepath.Join(dir, "automatic.json"), &record); err != nil || record.RunID != plan.RunID {
		t.Fatalf("unchanged catalog rebuilt: %+v %v", record, err)
	}
}

func TestPlanExplainsProposedLossesAndHostPaths(t *testing.T) {
	t.Setenv("TAG_FILES_MIGRATION_STATE_PATH", "/library/state")
	m := &migrate.Manifest{
		Model:               migrate.Model{Items: []migrate.Item{{Valid: true}, {Valid: true, OriginalAvailability: "missing_primary"}, {Valid: false}}},
		BucketConfiguration: map[string]string{"library/lifecycle": "configured"},
		Issues:              []migrate.Issue{{Code: "missing_primary", Blocking: true}},
	}
	out := formatPlan("/work/config.json", settings{Journal: "/work/journal/migration.sqlite"}, &catalogResult{manifest: m, plan: migrate.Plan(m)}, &migrate.Space{Filesystem: "/work/journal"}, migrate.ErrUnresolved)
	for _, want := range []string{"3 old, 2 to migrate (including 1 without media, missing_media), 1 not migrated (archive_only)", "Source issues: 1 (requiring explicit decisions: 1)", "Review /library/state/journal/source-issues.json", "/library/state/config.json, then rerun", "free space on /library/state/journal", "Warning: bucket library has lifecycle rules"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %s", want, out)
		}
	}
}

func TestVerificationErrorReportsOnlyThisAttemptsCounts(t *testing.T) {
	dir := t.TempDir()
	mismatch := errors.New("Tags MISMATCH")
	counts := &migrate.CountReport{Rows: []migrate.CountRow{{Name: "Tags", Old: 2, New: 1, Status: "MISMATCH"}}}
	err := saveVerification(dir, migrate.Report{Counts: counts, RunID: "run"}, mismatch)
	var saved verificationWithReport
	if !errors.As(err, &saved) || !errors.Is(err, mismatch) {
		t.Fatalf("mismatch discarded: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(dir, "automatic-result.json"))
	var result migrate.Report
	if err != nil || json.Unmarshal(b, &result) != nil || result.Complete || result.Counts == nil || result.Counts.Rows[0].Status != "MISMATCH" {
		t.Fatalf("incomplete report: %s %v", b, err)
	}
	// A later failure before counting must not advertise that stale table.
	err = saveVerification(dir, migrate.Report{}, context.Canceled)
	if !errors.Is(err, context.Canceled) || errors.As(err, &saved) {
		t.Fatalf("stale report was advertised: %v", err)
	}
}

func TestPlanRefusesUnknownSchemaWithoutAskingForAnException(t *testing.T) {
	m := &migrate.Manifest{Issues: []migrate.Issue{{Code: "unknown_schema", Blocking: true}, {Code: "missing_primary", Blocking: true}, {Code: "missing_poster"}}}
	err := migrate.ValidateExceptions(m, nil)
	if err == nil || !strings.Contains(err.Error(), "matching reviewed migration release") {
		t.Fatalf("schema refusal: %v", err)
	}
	plan := formatPlan("/work/config.json", settings{Journal: "/work/journal/migration.sqlite"}, &catalogResult{manifest: m, plan: migrate.Plan(m)}, nil, err)
	if !strings.Contains(plan, "Source issues: 3 (requiring explicit decisions: 1)") || !strings.Contains(plan, "Review /work/journal/source-issues.json and use a migration release that supports this schema") || strings.Contains(plan, "record supported decisions") {
		t.Fatal(plan)
	}
}

func TestTerminalOutputUsesNativeDescriptorAndDockerOverride(t *testing.T) {
	t.Setenv("TAG_FILES_MIGRATION_TTY", "")
	pipe, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer pipe.Close()
	defer writer.Close()
	if terminalOutput(writer) {
		t.Fatal("pipe detected as terminal")
	}
	t.Setenv("TAG_FILES_MIGRATION_TTY", "1")
	if !terminalOutput(writer) {
		t.Fatal("Docker lost the host terminal mode")
	}

	tty, err := os.OpenFile("/dev/ptmx", os.O_RDWR, 0)
	if err != nil {
		t.Skipf("pseudo-terminal unavailable: %v", err)
	}
	defer tty.Close()
	t.Setenv("TAG_FILES_MIGRATION_TTY", "")
	if !terminalOutput(tty) {
		t.Fatal("native terminal detected as redirected output")
	}
	t.Setenv("TAG_FILES_MIGRATION_TTY", "0")
	if terminalOutput(tty) {
		t.Fatal("explicit line mode was ignored")
	}
}
