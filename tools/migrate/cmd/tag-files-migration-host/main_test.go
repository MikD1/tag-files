package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testImage = "sha256:aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func fixture(t *testing.T) (options, []container) {
	t.Helper()
	root := t.TempDir()
	deployment := filepath.Join(root, "old")
	os.Mkdir(deployment, 0700)
	os.WriteFile(filepath.Join(deployment, "compose.yml"), []byte("services: {}\n"), 0600)
	state := filepath.Join(root, "new.migration")
	os.Mkdir(state, 0700)
	o := options{State: state, Deployment: deployment, SourceDirectory: "/srv/old", TargetDirectory: "/srv/new", Version: "v1.2.3", AppImage: testImage, StorageImage: testImage, MigrationImage: testImage, Project: "migrate-fixture", Port: 8080}
	labels := map[string]string{"com.docker.compose.project": "old", "com.docker.compose.project.working_dir": "/srv/old"}
	app := container{ID: "app-id", Image: testImage, Name: "/tag-files-service"}
	app.Config.Env = []string{"ConnectionStrings__SQLite=Data Source=/app/data/tag-files.db", "S3__Url=minio:9000", "S3__Username=admin", "S3__Password=private-password"}
	app.Config.Labels = labels
	app.Mounts = []mount{{Type: "bind", Source: "/srv/old/data", Destination: "/app/data", RW: true}}
	storage := container{ID: "minio-id", Image: testImage, Name: "/minio"}
	storage.Config.Env = []string{"MINIO_ROOT_USER=admin", "MINIO_ROOT_PASSWORD=private-password"}
	storage.Config.Cmd = []string{"server", "--console-address", ":9001", "/data"}
	storage.Config.Labels = labels
	storage.Mounts = []mount{{Type: "bind", Source: "/srv/old/data/minio_data", Destination: "/data", RW: true}}
	rows := []container{app, storage}
	o.AvailableBytes = func(string) (int64, error) { return 1 << 50, nil }
	return o, rows
}
func inspectFixture(t *testing.T, o *options, rows []container) {
	t.Helper()
	o.Inspect = filepath.Join(o.State, "docker-inspect.json")
	b, _ := json.Marshal(rows)
	if e := os.WriteFile(o.Inspect, b, 0600); e != nil {
		t.Fatal(e)
	}
}
func TestDiscoveryPreservesNestedSourceAndSecretsWithoutExecutableProtocol(t *testing.T) {
	o, rows := fixture(t)
	inspectFixture(t, &o, rows)
	if e := discover(o); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(o.State, "host.env"))
	if e != nil {
		t.Fatal(e)
	}
	if !strings.Contains(string(b), "DB_MOUNT_SOURCE=/srv/old/data\n") || !strings.Contains(string(b), "SOURCE_DB_RELATIVE=tag-files.db\n") {
		t.Fatalf("bad host protocol %s", b)
	}
	if strings.Contains(string(b), "private-password") {
		t.Fatal("secret in host protocol")
	}
	for _, name := range []string{"source-secrets/source_access", "source-secrets/source_secret", "source-minio.env", "source-minio.args"} {
		i, e := os.Stat(filepath.Join(o.State, name))
		if e != nil || i.Mode().Perm() != 0600 {
			t.Fatalf("nonprivate secret %s %v", name, e)
		}
	}
	if e := discover(o); e != nil {
		t.Fatalf("unchanged retry: %v", e)
	}
	rows[0].Config.Env[3] = "S3__Password=changed"
	inspectFixture(t, &o, rows)
	if e := discover(o); e == nil {
		t.Fatal("changed source was accepted on retry")
	}
}
func TestDiscoveryRejectsWritersAmbiguityAndOverlap(t *testing.T) {
	for _, name := range []string{"writer", "paused", "duplicate", "target-overlap", "storage-db-overlap", "unsafe-mount", "unknown-mount"} {
		t.Run(name, func(t *testing.T) {
			o, rows := fixture(t)
			switch name {
			case "writer", "paused":
				r := container{ID: "other"}
				r.State.Running = name == "writer"
				r.State.Paused = name == "paused"
				r.Mounts = []mount{{Type: "bind", Source: "/srv/old/data", Destination: "/different"}}
				rows = append(rows, r)
			case "duplicate":
				rows = append(rows, rows[0])
			case "target-overlap":
				o.TargetDirectory = "/srv/old/data/new"
			case "storage-db-overlap":
				rows[1].Mounts[0].Source = "/srv/old/data"
			case "unsafe-mount":
				rows[0].Mounts[0].Source = "/srv/old/data,invalid"
			case "unknown-mount":
				rows[0].Mounts = append(rows[0].Mounts, mount{Type: "bind", Source: "/other", Destination: "/other", RW: true})
			}
			inspectFixture(t, &o, rows)
			if e := discover(o); e == nil {
				t.Fatal("unsafe source accepted")
			}
		})
	}
}
func TestSmallRollbackCopyKeepsMediaInPlaceAndRetries(t *testing.T) {
	o, rows := fixture(t)
	inspectFixture(t, &o, rows)
	if e := discover(o); e != nil {
		t.Fatal(e)
	}
	o.Source = filepath.Join(t.TempDir(), "db")
	o.SourceStorage = filepath.Join(t.TempDir(), "storage")
	os.Mkdir(o.Source, 0700)
	os.Mkdir(o.SourceStorage, 0700)
	for name, data := range map[string]string{"tag-files.db": "sqlite bytes", "tag-files.db-wal": "wal bytes", "extra": "retained extra file"} {
		os.WriteFile(filepath.Join(o.Source, name), []byte(data), 0600)
	}
	os.Mkdir(filepath.Join(o.SourceStorage, "bucket"), 0700)
	os.WriteFile(filepath.Join(o.SourceStorage, "bucket", "object"), []byte("object bytes"), 0600)
	if e := prepare(o); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(o.State, "legacy-files", "complete")); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"tag-files.db", "tag-files.db-wal", "extra"} {
		if _, e := os.Stat(filepath.Join(o.State, "legacy-files", "source", name)); e != nil {
			t.Fatalf("legacy database file %s not copied: %v", name, e)
		}
	}
	for _, name := range []string{"rollback", "source-minio", "archive", "legacy-files/storage"} {
		if _, e := os.Lstat(filepath.Join(o.State, name)); !os.IsNotExist(e) {
			t.Fatalf("media copy %s created: %v", name, e)
		}
	}
	if e := prepare(o); e != nil {
		t.Fatalf("verified retry: %v", e)
	}
	original, _ := os.ReadFile(filepath.Join(o.SourceStorage, "bucket", "object"))
	if string(original) != "object bytes" {
		t.Fatal("source changed")
	}
	os.WriteFile(filepath.Join(o.State, "legacy-files", "source", "tag-files.db"), []byte("tampered"), 0600)
	if e := prepare(o); e == nil {
		t.Fatal("tampered small rollback copy accepted")
	}
}
func TestSmallRollbackCopyRejectsChangedSourceSymlinksAndSpace(t *testing.T) {
	for _, name := range []string{"changed", "symlink", "space", "service-symlink"} {
		t.Run(name, func(t *testing.T) {
			o, rows := fixture(t)
			inspectFixture(t, &o, rows)
			if e := discover(o); e != nil {
				t.Fatal(e)
			}
			o.Source = t.TempDir()
			o.SourceStorage = t.TempDir()
			os.WriteFile(filepath.Join(o.Source, "tag-files.db"), []byte("sqlite"), 0600)
			os.WriteFile(filepath.Join(o.SourceStorage, "object"), []byte("object"), 0600)
			switch name {
			case "space":
				o.AvailableBytes = func(string) (int64, error) { return 1, nil }
			case "symlink":
				os.Symlink("/outside", filepath.Join(o.SourceStorage, "bad"))
			case "service-symlink":
				os.Symlink(t.TempDir(), filepath.Join(o.SourceStorage, ".minio.sys"))
			default:
				if e := prepare(o); e != nil {
					t.Fatal(e)
				}
				os.WriteFile(filepath.Join(o.Source, "tag-files.db"), []byte("changed"), 0600)
			}
			e := prepare(o)
			if e == nil {
				t.Fatal("unsafe small rollback copy accepted")
			}
			if name == "changed" && !strings.Contains(e.Error(), "tag-files.db") {
				t.Fatalf("changed legacy file not named: %v", e)
			}
			if name != "changed" {
				for _, file := range []string{"legacy-files", "storage-stat.json", "config.json"} {
					if _, err := os.Lstat(filepath.Join(o.State, file)); !os.IsNotExist(err) {
						t.Fatalf("%s written by a refused prepare", file)
					}
				}
			}
		})
	}
}

func TestPrepareCopiesNoStorageBytesAndCountsOnlySmallFiles(t *testing.T) {
	o, rows := fixture(t)
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	o.Source = t.TempDir()
	o.SourceStorage = t.TempDir()
	os.WriteFile(filepath.Join(o.Source, "tag-files.db"), []byte("sqlite"), 0600)
	os.Mkdir(filepath.Join(o.SourceStorage, "bucket"), 0700)
	large := filepath.Join(o.SourceStorage, "bucket", "large")
	f, e := os.Create(large)
	if e != nil {
		t.Fatal(e)
	}
	// A sparse 64 GiB object that cannot be opened: only its metadata may be read.
	if e = f.Truncate(64 << 30); e != nil {
		t.Fatal(e)
	}
	f.Close()
	if e = os.Chmod(large, 0); e != nil {
		t.Fatal(e)
	}
	o.AvailableBytes = func(string) (int64, error) { return legacyReserve + 1<<20, nil }
	if e = prepare(o); e != nil {
		t.Fatalf("disk check counted media or prepare read it: %v", e)
	}
	b, e := os.ReadFile(filepath.Join(o.State, "storage-stat.json"))
	if e != nil {
		t.Fatal(e)
	}
	var snapshot storageStat
	if e = json.Unmarshal(b, &snapshot); e != nil {
		t.Fatal(e)
	}
	found := false
	for _, r := range snapshot.Entries {
		if r.Path == "bucket/large" && r.Size == 64<<30 && r.Mode == 0 && !r.Directory && r.MtimeNs != 0 {
			found = true
		}
	}
	if !found {
		t.Fatalf("large object metadata missing: %s", b)
	}
	checked := 0
	o.AvailableBytes = func(string) (int64, error) { checked++; return 0, nil }
	if e = prepare(o); e != nil || checked != 0 {
		t.Fatalf("a complete retry writes nothing and needs no space: %v %d", e, checked)
	}
	o2, rows2 := fixture(t)
	if e = discoverFixture(t, &o2, rows2); e != nil {
		t.Fatal(e)
	}
	o2.Source, o2.SourceStorage = o.Source, o.SourceStorage
	o2.AvailableBytes = func(string) (int64, error) { return legacyReserve - 1, nil }
	if e = prepare(o2); e == nil || !strings.Contains(e.Error(), "insufficient disk space") {
		t.Fatalf("the 64 MiB reserve was not required: %v", e)
	}
}

func TestStorageStatIgnoresMinioServiceDirectoryAndReportsChanges(t *testing.T) {
	o, rows := fixture(t)
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	o.Source = t.TempDir()
	o.SourceStorage = t.TempDir()
	os.WriteFile(filepath.Join(o.Source, "tag-files.db"), []byte("sqlite"), 0600)
	for _, dir := range []string{".minio.sys/config", "bucket/kept", "bucket/changed", "bucket/removed", "nested/.minio.sys"} {
		os.MkdirAll(filepath.Join(o.SourceStorage, dir), 0750)
	}
	for _, name := range []string{".minio.sys/config/config.json", "bucket/kept/xl.meta", "bucket/changed/xl.meta", "bucket/removed/xl.meta", "nested/.minio.sys/file"} {
		os.WriteFile(filepath.Join(o.SourceStorage, name), []byte("before"), 0640)
	}
	if e := prepare(o); e != nil {
		t.Fatal(e)
	}
	first, _ := os.ReadFile(filepath.Join(o.State, "storage-stat.json"))
	if strings.Contains(string(first), "config.json") || !strings.Contains(string(first), "nested/.minio.sys/file") {
		t.Fatalf("snapshot must skip only the top-level MinIO service directory: %s", first)
	}
	// MinIO service files may change freely.
	os.WriteFile(filepath.Join(o.SourceStorage, ".minio.sys/config/config.json"), []byte("rewritten by minio"), 0600)
	os.WriteFile(filepath.Join(o.SourceStorage, ".minio.sys/new"), []byte("new"), 0600)
	os.WriteFile(filepath.Join(o.SourceStorage, "bucket/changed/xl.meta"), []byte("after, longer"), 0640)
	os.RemoveAll(filepath.Join(o.SourceStorage, "bucket/removed"))
	os.WriteFile(filepath.Join(o.SourceStorage, "bucket/added"), []byte("added"), 0640)
	os.Chmod(filepath.Join(o.SourceStorage, "bucket/kept"), 0700)
	if e := prepare(o); e != nil {
		t.Fatal(e)
	}
	second, _ := os.ReadFile(filepath.Join(o.State, "storage-stat.json"))
	if string(first) != string(second) {
		t.Fatal("storage stat snapshot must be taken on the first run only")
	}
	var output strings.Builder
	warnings = &output
	defer func() { warnings = os.Stderr }()
	if e := compareStorage(o); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(o.State, "storage-changes.json"))
	if e != nil {
		t.Fatal(e)
	}
	var changes storageChanges
	if e = json.Unmarshal(b, &changes); e != nil {
		t.Fatal(e)
	}
	paths := func(records []statRecord) string {
		var result []string
		for _, r := range records {
			result = append(result, r.Path)
		}
		return strings.Join(result, ",")
	}
	var changed []statRecord
	for _, c := range changes.Changed {
		changed = append(changed, c.After)
	}
	if paths(changes.Added) != "bucket/added" || paths(changes.Removed) != "bucket/removed,bucket/removed/xl.meta" || paths(changed) != "bucket/changed/xl.meta,bucket/kept" {
		t.Fatalf("unexpected storage changes %s", b)
	}
	for _, line := range []string{"added outside .minio.sys: bucket/added", "removed outside .minio.sys: bucket/removed/xl.meta", "changed outside .minio.sys: bucket/changed/xl.meta", "5 old storage changes"} {
		if !strings.Contains(output.String(), line) {
			t.Fatalf("warning %q missing from %s", line, output.String())
		}
	}
	if strings.Contains(output.String(), "config.json") || strings.Contains(string(b), "\".minio.sys/") {
		t.Fatal("MinIO service file changes reported")
	}
	os.Symlink("/outside", filepath.Join(o.SourceStorage, "bucket", "link"))
	if e := compareStorage(o); e == nil {
		t.Fatal("unreadable storage tree accepted")
	}
}

func TestDiscoveryRejectsUnrelatedProjectAndRunningUnverifiedTarget(t *testing.T) {
	for _, name := range []string{"unrelated", "running-app"} {
		t.Run(name, func(t *testing.T) {
			o, rows := fixture(t)
			target := container{ID: "target"}
			target.Config.Labels = map[string]string{"com.docker.compose.project": o.Project, "com.docker.compose.service": "app"}
			target.Mounts = []mount{{Type: "bind", Source: "/unrelated/data", Destination: "/data"}}
			if name == "running-app" {
				if e := discoverFixture(t, &o, rows); e != nil {
					t.Fatal(e)
				}
				target.Mounts[0].Source = o.TargetDirectory + "/data/metadata"
				target.State.Running = true
			}
			rows = append(rows, target)
			inspectFixture(t, &o, rows)
			if e := discover(o); e == nil {
				t.Fatal("unrelated or running target accepted")
			}
		})
	}
}
func discoverFixture(t *testing.T, o *options, rows []container) error {
	t.Helper()
	inspectFixture(t, o, rows)
	return discover(*o)
}
func preparedFixture(t *testing.T) options {
	t.Helper()
	o, rows := fixture(t)
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	o.Source = t.TempDir()
	o.SourceStorage = t.TempDir()
	os.WriteFile(filepath.Join(o.Source, "tag-files.db"), []byte("sqlite"), 0600)
	if e := prepare(o); e != nil {
		t.Fatal(e)
	}
	return o
}
func TestPrepareCreatesMigrationConfiguration(t *testing.T) {
	o := preparedFixture(t)
	s, e := loadOperation(o.State)
	if e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(filepath.Join(o.State, "config.json"))
	if e != nil {
		t.Fatal(e)
	}
	var actual, expected any
	if e = json.Unmarshal(b, &actual); e != nil {
		t.Fatal(e)
	}
	want := `{"FFprobe":"ffprobe",
 "Source":{"Endpoint":"http://frozen-minio:9000","Region":"us-east-1","Buckets":[],
           "AccessKeyFile":"/source-secrets/source_access","SecretKeyFile":"/source-secrets/source_secret"},
 "Database":"/source/tag-files.db",
 "Catalog":"/work/catalog",
 "NotMigrated":"/work/not-migrated.jsonl",
 "SnapshotID":"` + s.ID + `",
 "RollbackReference":"stopped old installation at /srv/old",
 "Target":{"Endpoint":"http://storage:8333","Region":"us-east-1",
           "AccessKeyFile":"/target-secrets/s3_access_key","SecretKeyFile":"/target-secrets/s3_secret_key"},
 "TargetMetadata":"/target",
 "Journal":"/work/journal/migration.sqlite",
 "Budget":{},"Exceptions":[]}`
	if e = json.Unmarshal([]byte(want), &expected); e != nil {
		t.Fatal(e)
	}
	x, _ := json.Marshal(actual)
	y, _ := json.Marshal(expected)
	if string(x) != string(y) {
		t.Fatalf("config.json differs from the contract:\n%s\n%s", x, y)
	}
	order := []string{`"FFprobe"`, `"Source"`, `"Database"`, `"Catalog"`, `"NotMigrated"`, `"SnapshotID"`, `"RollbackReference"`, `"Target"`, `"TargetMetadata"`, `"Journal"`, `"Budget"`, `"Exceptions"`}
	for i := 1; i < len(order); i++ {
		if strings.Index(string(b), order[i-1]) > strings.Index(string(b), order[i]) {
			t.Fatalf("config.json field order differs from the contract at %s", order[i])
		}
	}
	reviewed := []byte("{\"reviewed\":true}\n")
	os.WriteFile(filepath.Join(o.State, "config.json"), reviewed, 0600)
	if e = prepare(o); e != nil {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(filepath.Join(o.State, "config.json"))
	if string(after) != string(reviewed) {
		t.Fatal("retry overwrote the retained configuration")
	}
}
func TestTargetConfigurationRequiresPreparedInstallationAndRetainsGeneratedConfig(t *testing.T) {
	o := preparedFixture(t)
	o.Target = t.TempDir()
	if e := configureTarget(o); e == nil {
		t.Fatal("unprepared target accepted")
	}
	prepareTargetFixture(t, o)
	config := filepath.Join(o.State, "config.json")
	generated, _ := os.ReadFile(config)
	os.Rename(config, config+".moved")
	if e := configureTarget(o); e == nil {
		t.Fatal("target configured without the configuration from prepare")
	}
	if _, e := os.Stat(filepath.Join(o.State, "target-secrets")); !os.IsNotExist(e) {
		t.Fatal("missing configuration still wrote target secrets")
	}
	os.Rename(config+".moved", config)
	if e := configureTarget(o); e != nil {
		t.Fatal(e)
	}
	after, _ := os.ReadFile(config)
	if string(after) != string(generated) {
		t.Fatal("target configuration rewrote config.json")
	}
	for _, name := range []string{"s3_access_key", "s3_secret_key"} {
		if _, e := os.Stat(filepath.Join(o.State, "target-secrets", name)); e != nil {
			t.Fatal(e)
		}
	}
	changed := []byte("{\"generated\":true}\n")
	os.WriteFile(config, changed, 0600)
	if e := configureTarget(o); e != nil {
		t.Fatal(e)
	}
	after, _ = os.ReadFile(config)
	if string(after) != string(changed) {
		t.Fatal("retry overwrote generated configuration")
	}
	if e := finalize(o); e == nil {
		t.Fatal("finalized without complete verification")
	}
	os.Mkdir(filepath.Join(o.State, "journal"), 0700)
	resultPath := filepath.Join(o.State, "journal", "automatic-result.json")
	reportPath := filepath.Join(o.State, "report.txt")
	write := func(b string) {
		t.Helper()
		if err := os.WriteFile(resultPath, []byte(b), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"complete":false,"counts":{"rows":[{"name":"Tags","old":1,"new":0,"status":"MISMATCH"}]}}`)
	if e := failedReport(o); e != nil {
		t.Fatal(e)
	}
	if b, err := os.ReadFile(reportPath); err != nil || !strings.Contains(string(b), "MISMATCH") {
		t.Fatalf("missing mismatch report: %s, %v", b, err)
	}
	if e := finalize(o); e == nil {
		t.Fatal("finalized a failed verification")
	}
	if _, err := os.Stat(filepath.Join(o.State, "verified.json")); !os.IsNotExist(err) {
		t.Fatal("issued receipt after mismatch", err)
	}
	write(`{"complete":true,"counts":{"rows":[{"name":"Tags","old":1,"new":1,"status":"OK"}]}}`)
	o.StorageChanges = 3
	if e := finalize(o); e != nil {
		t.Fatal(e)
	}
	report, err := os.ReadFile(reportPath)
	if err != nil || !strings.Contains(string(report), "3 old storage entries") {
		t.Fatalf("missing native storage warning: %s, %v", report, err)
	}
	if err := os.Remove(reportPath); err != nil {
		t.Fatal(err)
	}
	if e := completed(o); e != nil {
		t.Fatal(e)
	}
	if replay, err := os.ReadFile(reportPath); err != nil || string(replay) != string(report) {
		t.Fatalf("completed replay report changed: %s, %v", replay, err)
	}
	os.WriteFile(filepath.Join(o.Target, ".env"), []byte("changed"), 0600)
	if e := configureTarget(o); e == nil {
		t.Fatal("changed target accepted")
	}
	if e := completed(o); e == nil {
		t.Fatal("changed completed target accepted")
	}
}
func prepareTargetFixture(t *testing.T, o options) {
	t.Helper()
	for _, name := range []string{"secrets", "data/metadata", "data/media", "scratch"} {
		if e := os.MkdirAll(filepath.Join(o.Target, name), 0700); e != nil {
			t.Fatal(e)
		}
	}
	receipt := map[string]any{"format": 1, "state": "prepared", "version": o.Version, "project": o.Project, "port": o.Port, "images": map[string]any{"app": map[string]string{"Id": o.AppImage}, "storage": map[string]string{"Id": o.StorageImage}}}
	b, _ := json.Marshal(receipt)
	for name, data := range map[string][]byte{"installation.json": b, "compose.yml": []byte("services: {}"), ".env": []byte("COMPOSE_PROJECT_NAME=" + o.Project + "\n"), "secrets/s3_access_key": []byte("target-access\n"), "secrets/s3_secret_key": []byte("target-secret\n")} {
		if e := os.WriteFile(filepath.Join(o.Target, name), data, 0600); e != nil {
			t.Fatal(e)
		}
	}
}

func TestSetupStagesRetainIncompleteAttemptsAndPublishOnlyIntoEmptyTarget(t *testing.T) {
	o, rows := fixture(t)
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	o.Parent = filepath.Dir(o.State)
	if e := setupStage(o); e != nil {
		t.Fatal(e)
	}
	first, _ := os.ReadFile(filepath.Join(o.State, "setup-stage.env"))
	o.Stage = strings.TrimSpace(strings.TrimPrefix(string(first), "SETUP_STAGE="))
	firstPath := filepath.Join(o.State, o.Stage)
	os.WriteFile(filepath.Join(firstPath, ".setup-incomplete"), []byte("incomplete"), 0600)
	if e := setupStage(o); e != nil {
		t.Fatal(e)
	}
	second, _ := os.ReadFile(filepath.Join(o.State, "setup-stage.env"))
	if string(first) == string(second) {
		t.Fatal("incomplete attempt reused")
	}
	if _, e := os.Stat(firstPath); e != nil {
		t.Fatal("incomplete stage removed")
	}
	o.Stage = strings.TrimSpace(strings.TrimPrefix(string(second), "SETUP_STAGE="))
	stageOptions := o
	stageOptions.Target = filepath.Join(o.State, o.Stage)
	prepareTargetFixture(t, stageOptions)
	target := filepath.Join(o.Parent, "new")
	os.Mkdir(target, 0700)
	os.WriteFile(filepath.Join(target, "sentinel"), []byte("keep"), 0600)
	if e := publishTarget(o); e == nil {
		t.Fatal("unrelated target replaced")
	}
	b, _ := os.ReadFile(filepath.Join(target, "sentinel"))
	if string(b) != "keep" {
		t.Fatal("unrelated target changed")
	}
	os.Remove(filepath.Join(target, "sentinel"))
	if e := publishTarget(o); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(filepath.Join(target, "installation.json")); e != nil {
		t.Fatal(e)
	}
}
func TestNamedVolumeDiscoveryRejectsActiveBindAlias(t *testing.T) {
	o, rows := fixture(t)
	rows[0].Mounts[0] = mount{Type: "volume", Name: "old_database", Source: "/var/lib/docker/volumes/old_database/_data", Destination: "/app/data", RW: true}
	rows[1].Mounts[0] = mount{Type: "volume", Name: "old_minio", Source: "/var/lib/docker/volumes/old_minio/_data", Destination: "/data", RW: true}
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(o.State, "host.env"))
	if !strings.Contains(string(b), "DB_MOUNT_SOURCE=old_database\n") {
		t.Fatal("native volume name not selected")
	}
	writer := container{ID: "writer"}
	writer.State.Running = true
	writer.Mounts = []mount{{Type: "bind", Source: "/var/lib/docker/volumes/old_minio/_data/bucket", Destination: "/alias"}}
	rows = append(rows, writer)
	inspectFixture(t, &o, rows)
	if e := discover(o); e == nil {
		t.Fatal("active bind alias accepted")
	}
}
func TestSmallRollbackEffectiveMetadataAndSourceConfigAreVerified(t *testing.T) {
	for _, name := range []string{"containers.json", "operation.json", "changed-config"} {
		t.Run(name, func(t *testing.T) {
			o, rows := fixture(t)
			if e := discoverFixture(t, &o, rows); e != nil {
				t.Fatal(e)
			}
			o.Source = t.TempDir()
			o.SourceStorage = t.TempDir()
			os.WriteFile(filepath.Join(o.Source, "tag-files.db"), []byte("sqlite"), 0600)
			os.WriteFile(filepath.Join(o.SourceStorage, "object"), []byte("object"), 0600)
			if name == "changed-config" {
				os.WriteFile(filepath.Join(o.Deployment, "compose.yml"), []byte("changed"), 0600)
				if e := prepare(o); e == nil {
					t.Fatal("changed source configuration accepted")
				}
				return
			}
			if e := prepare(o); e != nil {
				t.Fatal(e)
			}
			os.WriteFile(filepath.Join(o.State, "legacy-files", name), []byte("changed credentials or settings"), 0600)
			if e := prepare(o); e == nil {
				t.Fatal("tampered effective metadata accepted")
			}
			if e := verifySource(o); e == nil {
				t.Fatal("verify-source accepted tampered effective metadata")
			}
		})
	}
}

func TestDiscoveryRejectsActiveTargetAndStateAliasesOutsideComposeProject(t *testing.T) {
	for _, suffix := range []string{"/data/metadata", ".migration", "/data/media"} {
		t.Run(suffix, func(t *testing.T) {
			o, rows := fixture(t)
			r := container{ID: "unrelated"}
			r.State.Running = true
			r.Mounts = []mount{{Type: "bind", Source: o.TargetDirectory + suffix, Destination: "/alias", RW: true}}
			rows = append(rows, r)
			inspectFixture(t, &o, rows)
			if e := discover(o); e == nil {
				t.Fatal("active unrelated target or state writer accepted")
			}
		})
	}
}

func TestSmallRollbackPreservesEmptyDirectoriesAndRecordsEmptyBuckets(t *testing.T) {
	o, rows := fixture(t)
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	o.Source = t.TempDir()
	o.SourceStorage = t.TempDir()
	os.WriteFile(filepath.Join(o.Source, "tag-files.db"), []byte("sqlite"), 0600)
	os.Mkdir(filepath.Join(o.Source, "empty"), 0750)
	os.Mkdir(filepath.Join(o.SourceStorage, "empty-bucket"), 0750)
	if e := prepare(o); e != nil {
		t.Fatal(e)
	}
	i, e := os.Stat(filepath.Join(o.State, "legacy-files", "source", "empty"))
	if e != nil || !i.IsDir() || i.Mode().Perm() != 0750 {
		t.Fatalf("empty legacy directory missing or changed: %v", e)
	}
	b, _ := os.ReadFile(filepath.Join(o.State, "storage-stat.json"))
	var snapshot storageStat
	json.Unmarshal(b, &snapshot)
	if len(snapshot.Entries) != 1 || snapshot.Entries[0] != (statRecord{Path: "empty-bucket", Mode: 0750, Directory: true}) {
		t.Fatalf("empty native bucket not recorded: %s", b)
	}
}

func TestOldFormatStateIsRefusedBeforeDiscoveryWrites(t *testing.T) {
	for _, name := range []string{"rollback", "source-minio", "archive", "format-1", "no-format", "format-3"} {
		t.Run(name, func(t *testing.T) {
			o, rows := fixture(t)
			inspectFixture(t, &o, rows)
			state := ""
			switch name {
			case "format-1":
				state = `{"Format":1,"ID":"0123456789abcdef0123456789abcdef"}`
			case "no-format":
				state = `{"ID":"0123456789abcdef0123456789abcdef"}`
			case "format-3":
				state = `{"Format":3,"ID":"0123456789abcdef0123456789abcdef"}`
			default:
				os.Mkdir(filepath.Join(o.State, name), 0700)
				state = `{"Format":2,"ID":"0123456789abcdef0123456789abcdef"}`
			}
			os.WriteFile(filepath.Join(o.State, "state.json"), []byte(state), 0600)
			os.Chmod(o.State, 0750)
			e := discover(o)
			if e == nil || e.Error() != oldFormatMessage {
				t.Fatalf("old-format state not refused with the documented message: %v", e)
			}
			b, _ := os.ReadFile(filepath.Join(o.State, "state.json"))
			if string(b) != state {
				t.Fatal("refused discovery rewrote state")
			}
			for _, file := range []string{"host.env", "source-secrets", "source-minio.env", "source-minio.args"} {
				if _, err := os.Lstat(filepath.Join(o.State, file)); !os.IsNotExist(err) {
					t.Fatalf("refused discovery wrote %s", file)
				}
			}
			if i, _ := os.Stat(o.State); i.Mode().Perm() != 0750 {
				t.Fatal("refused discovery changed the state directory")
			}
		})
	}
}
func TestStateFormatTwoIsRequired(t *testing.T) {
	o, rows := fixture(t)
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	s, e := loadOperation(o.State)
	if e != nil || s.Format != 2 {
		t.Fatalf("discovery must write state format 2: %v %d", e, s.Format)
	}
	s.Format = 1
	saveJSON(filepath.Join(o.State, "state.json"), s)
	for name, command := range map[string]func(options) error{"prepare": prepare, "verify-source": verifySource, "compare-storage": compareStorage, "configure-target": configureTarget, "finalize": finalize, "setup-stage": setupStage} {
		if e = command(o); e == nil || e.Error() != oldFormatMessage {
			t.Fatalf("%s accepted format 1 state: %v", name, e)
		}
	}
}
func TestSourceMinioFilesFollowTheLegacyContainer(t *testing.T) {
	base := func() container {
		_, rows := fixture(t)
		return rows[1]
	}
	for _, tc := range []struct {
		name     string
		change   func(*container)
		env, arg string
	}{
		{"root-default", func(c *container) {}, "MINIO_ROOT_USER=admin\nMINIO_ROOT_PASSWORD=private-password\n", "USER=\nENTRYPOINT=\nARG=server\nARG=--console-address\nARG=:9001\nARG=/data\n"},
		{"non-root-entrypoint-home", func(c *container) {
			c.Config.User = "1000:1000"
			c.Config.Entrypoint = []string{"/usr/bin/docker-entrypoint.sh", "minio"}
			c.Config.Cmd = []string{"server", "/data"}
			c.Config.Env = append(c.Config.Env, "PATH=/usr/bin", "HOME=/home/minio/", "MINIO_REGION=eu-west-1", "MINIO_KMS_SECRET_KEY=key:c2VjcmV0", "MINIO_COMPRESSION_ENABLE=on", "OTHER=ignored")
		}, "MINIO_ROOT_USER=admin\nMINIO_ROOT_PASSWORD=private-password\nHOME=/home/minio/\nMINIO_REGION=eu-west-1\nMINIO_KMS_SECRET_KEY=key:c2VjcmV0\nMINIO_COMPRESSION_ENABLE=on\n", "USER=1000:1000\nTMPFS=/home/minio/.minio\nENTRYPOINT=/usr/bin/docker-entrypoint.sh\nARG=minio\nARG=server\nARG=/data\n"},
		{"root-home", func(c *container) {
			c.Config.User = "minio"
			c.Config.Entrypoint = []string{"minio"}
			c.Config.Env = append(c.Config.Env, "HOME=/root")
		}, "MINIO_ROOT_USER=admin\nMINIO_ROOT_PASSWORD=private-password\nHOME=/root\n", "USER=minio\nENTRYPOINT=minio\nARG=server\nARG=--console-address\nARG=:9001\nARG=/data\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := base()
			tc.change(&c)
			env, args, e := sourceMinioFiles(c)
			if e != nil {
				t.Fatal(e)
			}
			if env != tc.env || args != tc.arg {
				t.Fatalf("unexpected protocol:\n%s\n%s", env, args)
			}
		})
	}
	for name, change := range map[string]func(*container){
		"newline-env":        func(c *container) { c.Config.Env = append(c.Config.Env, "MINIO_REGION=a\nb") },
		"carriage-return":    func(c *container) { c.Config.Cmd = append(c.Config.Cmd, "a\rb") },
		"nul-entrypoint":     func(c *container) { c.Config.Entrypoint = []string{"minio\x00"} },
		"unsafe-env-name":    func(c *container) { c.Config.Env = append(c.Config.Env, "MINIO_A.B=x") },
		"unsafe-user":        func(c *container) { c.Config.User = "1000:1000\n" },
		"user-option":        func(c *container) { c.Config.User = "-u" },
		"relative-home":      func(c *container) { c.Config.Env = append(c.Config.Env, "HOME=home") },
		"home-colon":         func(c *container) { c.Config.Env = append(c.Config.Env, "HOME=/home/a:b") },
		"home-comma":         func(c *container) { c.Config.Env = append(c.Config.Env, "HOME=/home/a,b") },
		"home-in-data":       func(c *container) { c.Config.Env = append(c.Config.Env, "HOME=/data") },
		"duplicate-variable": func(c *container) { c.Config.Env = append(c.Config.Env, "MINIO_ROOT_USER=other") },
	} {
		t.Run(name, func(t *testing.T) {
			c := base()
			change(&c)
			if _, _, e := sourceMinioFiles(c); e == nil {
				t.Fatal("unsafe temporary MinIO setting accepted")
			}
		})
	}
	o, rows := fixture(t)
	rows[1].Config.Env = append(rows[1].Config.Env, "MINIO_REGION=a\nb")
	if e := discoverFixture(t, &o, rows); e == nil {
		t.Fatal("discovery accepted an unsafe temporary MinIO setting")
	}
	o, rows = fixture(t)
	rows[1].Config.User = "1000:1000"
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	b, _ := os.ReadFile(filepath.Join(o.State, "source-minio.args"))
	if !strings.HasPrefix(string(b), "USER=1000:1000\n") {
		t.Fatalf("legacy user not kept: %s", b)
	}
}

func writerRow(name, image, label string, mounts ...mount) container {
	r := container{ID: name + "-id", Name: "/" + name, Image: image}
	r.State.Running = true
	r.Config.Labels = map[string]string{"tag-files.migration.operation": label}
	r.Mounts = mounts
	return r
}
func TestCheckWritersExemptsOnlyTheTemporaryMinioOnSourceStorage(t *testing.T) {
	const minioImage = "sha256:bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	s := operation{ID: "operation", Project: "fixture", MigrationImage: testImage, SourceStorageImage: minioImage}
	db := mount{Type: "bind", Source: "/srv/old/data", Destination: "/app/data", RW: true}
	bindStorage := mount{Type: "bind", Source: "/srv/old/data/minio_data", Destination: "/data", RW: true}
	volumeStorage := mount{Type: "volume", Name: "old_minio", Source: "/var/lib/docker/volumes/old_minio/_data", Destination: "/data", RW: true}
	tmpfs := mount{Type: "tmpfs", Destination: "/tmp", RW: true}
	work := mount{Type: "bind", Source: "/srv/new.migration", Destination: "/work", RW: true}
	for _, tc := range []struct {
		name    string
		storage mount
		row     container
		allowed bool
	}{
		{"temporary-minio-bind", bindStorage, writerRow("fixture-source-minio", minioImage, "operation", bindStorage, tmpfs), true},
		{"temporary-minio-volume", volumeStorage, writerRow("fixture-source-minio", minioImage, "operation", volumeStorage), true},
		{"migrate-run-read-only-source", bindStorage, writerRow("fixture-migrate-run", testImage, "operation", mount{Type: "bind", Source: "/srv/old/data", Destination: "/source"}, work), true},
		{"temporary-minio-database", bindStorage, writerRow("fixture-source-minio", minioImage, "operation", bindStorage, mount{Type: "bind", Source: "/srv/old/data", Destination: "/db", RW: true}), false},
		{"temporary-minio-storage-subdirectory", bindStorage, writerRow("fixture-source-minio", minioImage, "operation", mount{Type: "bind", Source: "/srv/old/data/minio_data/bucket", Destination: "/data", RW: true}), false},
		{"temporary-minio-other-destination", bindStorage, writerRow("fixture-source-minio", minioImage, "operation", mount{Type: "bind", Source: "/srv/old/data/minio_data", Destination: "/export", RW: true}), false},
		{"temporary-minio-bind-alias-of-volume", volumeStorage, writerRow("fixture-source-minio", minioImage, "operation", mount{Type: "bind", Source: "/var/lib/docker/volumes/old_minio/_data", Destination: "/data", RW: true}), false},
		{"temporary-minio-wrong-image", bindStorage, writerRow("fixture-source-minio", testImage, "operation", bindStorage), false},
		{"temporary-minio-other-operation", bindStorage, writerRow("fixture-source-minio", minioImage, "another", bindStorage), false},
		{"unlabelled-minio", bindStorage, writerRow("fixture-source-minio", minioImage, "", bindStorage), false},
		{"migrate-run-writable-storage", bindStorage, writerRow("fixture-migrate-run", testImage, "operation", mount{Type: "bind", Source: "/srv/old/data/minio_data", Destination: "/data", RW: true}), false},
		{"unrelated-read-only", bindStorage, writerRow("other", minioImage, "", mount{Type: "bind", Source: "/srv/old/data/minio_data", Destination: "/data"}), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := checkWriters([]container{tc.row}, db, tc.storage, s)
			if tc.allowed && e != nil || !tc.allowed && e == nil {
				t.Fatalf("allowed=%v, got %v", tc.allowed, e)
			}
		})
	}
	if e := checkWriters([]container{writerRow("fixture-source-minio", minioImage, "operation", bindStorage)}, db, bindStorage); e == nil {
		t.Fatal("temporary writer exempt without a known operation")
	}
}
func TestVerifySourceReadsNoStorageAndAcceptsOnlyTheTemporaryWriter(t *testing.T) {
	o, rows := fixture(t)
	if e := discoverFixture(t, &o, rows); e != nil {
		t.Fatal(e)
	}
	o.Source = t.TempDir()
	o.SourceStorage = t.TempDir()
	os.WriteFile(filepath.Join(o.Source, "tag-files.db"), []byte("sqlite"), 0600)
	os.WriteFile(filepath.Join(o.SourceStorage, "object"), []byte("object"), 0600)
	if e := prepare(o); e != nil {
		t.Fatal(e)
	}
	s, _ := loadOperation(o.State)
	// The temporary MinIO may change files in the storage; verify-source never
	// opens the storage mount.
	o.SourceStorage = filepath.Join(t.TempDir(), "missing")
	running := writerRow(s.Project+"-source-minio", rows[1].Image, s.ID, rows[1].Mounts[0])
	inspectFixture(t, &o, append(rows, running))
	if e := verifySource(o); e != nil {
		t.Fatal(e)
	}
	other := writerRow("other", rows[1].Image, "", rows[1].Mounts[0])
	inspectFixture(t, &o, append(rows, other))
	if e := verifySource(o); e == nil {
		t.Fatal("an unrelated storage writer was accepted")
	}
	inspectFixture(t, &o, rows)
	os.WriteFile(filepath.Join(o.Source, "tag-files.db-wal"), []byte("new wal"), 0600)
	if e := verifySource(o); e == nil || !strings.Contains(e.Error(), "tag-files.db-wal") {
		t.Fatalf("a new legacy database file was not named: %v", e)
	}
	os.Remove(filepath.Join(o.Source, "tag-files.db-wal"))
	os.WriteFile(filepath.Join(o.Deployment, "compose.yml"), []byte("changed"), 0600)
	if e := verifySource(o); e == nil {
		t.Fatal("changed deployment accepted")
	}
}
