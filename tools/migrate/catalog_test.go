package migrate

import (
	"bufio"
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikd1/tag-files/app/internal/objectstore"
	"github.com/mikd1/tag-files/app/internal/store"
)

func captureStderr(t *testing.T) *bytes.Buffer {
	t.Helper()
	var b bytes.Buffer
	old := stderr
	stderr = &b
	t.Cleanup(func() { stderr = old })
	return &b
}

func readNotMigrated(t *testing.T, path string) map[string]NotMigratedLine {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := map[string]NotMigratedLine{}
	scanner := bufio.NewScanner(f)
	for scanner.Scan() {
		var line NotMigratedLine
		d := json.NewDecoder(strings.NewReader(scanner.Text()))
		d.DisallowUnknownFields()
		if err := d.Decode(&line); err != nil {
			t.Fatal(err)
		}
		out[line.Bucket+"/"+line.Key+"@"+line.VersionID] = line
	}
	return out
}

// Every not-migrated group is decided by objectUses, written to
// not-migrated.jsonl and kept out of the target; nothing goes to quarantine.
func TestNotMigratedGroupsAndNoQuarantine(t *testing.T) {
	p := legacyFixture(t)
	db, _ := sql.Open("sqlite3", p)
	_, err := db.Exec(`UPDATE LibraryItems SET VideoDuration='not ticks' WHERE Id=12`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s := fixtureSource()
	for _, o := range []SourceObject{
		{Bucket: "thumbnail", Key: "audio.jpg", Latest: true},
		{Bucket: "thumbnail", Key: "stray.jpg", Latest: true},
		{Bucket: "library", Key: "video.mp4", VersionID: "older", Latest: false},
		{Bucket: "extra-backup", Key: "copy.bin", Latest: true},
	} {
		o.Size, o.ETag = 5, "etag-"+o.Key
		s.objects = append(s.objects, o)
		s.data[o.Identity()] = []byte("bytes")
	}
	s.objects = append(s.objects, SourceObject{Bucket: "library", Key: "deleted.bin", VersionID: "marker", Latest: true, DeleteMarker: true})
	f := catalogFixture(t, p, s, "groups")
	list := filepath.Join(t.TempDir(), "not-migrated.jsonl")
	if err = WriteNotMigrated(list, f.catalogManifest); err != nil {
		t.Fatal(err)
	}
	row := func(v string) *string { return &v }
	want := map[string]struct {
		group string
		row   *string
	}{
		"temporary/still waiting.mov@": {GroupProcessingOriginal, row("processing:22")},
		"library/orphan.bin@old":       {GroupNoncurrentVersion, nil},
		"library/video.mp4@older":      {GroupNoncurrentVersion, row("item:14")},
		"thumbnail/audio.jpg@":         {GroupUnusedThumbnail, row("item:15")},
		"thumbnail/stray.jpg@":         {GroupUnusedThumbnail, nil},
		"library/text.txt@":            {GroupNotMigratedRow, row("item:12")},
		"library/orphan.bin@new":       {GroupOrphan, nil},
		"extra-backup/copy.bin@":       {GroupOrphan, nil},
	}
	got := readNotMigrated(t, list)
	if len(got) != len(want) {
		t.Fatalf("not-migrated list differs: %+v", got)
	}
	for name, w := range want {
		line, ok := got[name]
		if !ok || line.Group != w.group || (line.Row == nil) != (w.row == nil) || (line.Row != nil && *line.Row != *w.row) {
			t.Errorf("%s: got %+v, want group %s row %v", name, line, w.group, w.row)
		}
	}
	plan := Plan(f.catalogManifest)
	if plan.NotMigrated.DeleteMarkers != 1 || plan.NotMigrated.Objects != len(want) || plan.Migrated.TargetObjects != 6 {
		t.Fatalf("plan summary differs: %+v", plan)
	}
	if _, listed := got["library/deleted.bin@marker"]; listed {
		t.Fatal("delete marker listed")
	}
	f.freeze(t, 0)
	target, _ := store.Open(ctx, filepath.Join(t.TempDir(), "target"))
	defer target.Close()
	d := newDestination()
	exceptions := []Exception{}
	for _, i := range f.m.Issues {
		if i.Blocking {
			exceptions = append(exceptions, Exception{i.ID, "archive_only", "row stays in the old installation", "fixture owner"})
		}
	}
	c := ApplyConfig{Journal: f.journal, TargetID: "groups", Exceptions: exceptions, Budget: Budget{ReserveBytes: 1}, Capacity: ample}
	if err = Apply(ctx, c, f.m, s, target, d); err != nil {
		t.Fatal(err)
	}
	if len(d.data) != 6 {
		t.Fatalf("target has %d objects, want only the 6 migrated item files", len(d.data))
	}
	for key := range d.data {
		if strings.HasPrefix(key, "quarantine/") {
			t.Fatalf("quarantine key written: %s", key)
		}
	}
	for id := range s.readBytes {
		for _, u := range objectUses(f.m) {
			if u.Object.Identity() == id && !u.Migrated() {
				t.Fatalf("not-migrated object %s was read", u.Object.Name())
			}
		}
	}
}

// An unknown thumbnail status is accepted only as archive_only, so the row and
// its files are not migrated, as for every other invalid row.
func TestUnknownThumbnailStatusRowIsNotMigrated(t *testing.T) {
	p := legacyFixture(t)
	db, _ := sql.Open("sqlite3", p)
	_, err := db.Exec(`UPDATE LibraryItems SET ThumbnailStatus='Pending' WHERE Id=15`)
	db.Close()
	if err != nil {
		t.Fatal(err)
	}
	s := fixtureSource()
	f := catalogFixture(t, p, s, "unknown-thumbnail")
	blocking := false
	for _, i := range f.catalogManifest.Issues {
		blocking = blocking || i.Code == "unknown_thumbnail_status" && i.Entity == "item:15" && i.Blocking
	}
	if !blocking {
		t.Fatal("unknown thumbnail status must remain a blocking issue")
	}
	for _, u := range objectUses(f.catalogManifest) {
		if u.Object.Bucket == "library" && u.Object.Key == "audio.aac" && (u.Migrated() || u.Group != GroupNotMigratedRow || u.Row != "item:15") {
			t.Fatalf("file of the unknown-status row: migrated=%v group=%s row=%s", u.Migrated(), u.Group, u.Row)
		}
		for _, plan := range u.Plans {
			if plan.Item == 15 {
				t.Fatal("row with an unknown thumbnail status was planned")
			}
		}
	}
}

// Source reads stay within 2 × the migrated plan bytes: one hash read per
// unique object plus one read per copy, with two items sharing one file and
// one multipart object.
func TestSourceReadsAtMostTwiceMigratedPlanBytes(t *testing.T) {
	p := legacyFixture(t)
	db, _ := sql.Open("sqlite3", p)
	db.Exec(`UPDATE LibraryItems SET FileName='image.jpg' WHERE Id=15`)
	db.Close()
	s := fixtureSource()
	s.setData("image.jpg", bytes.Repeat([]byte("shared"), 200000))
	s.setData("video.mp4", bytes.Repeat([]byte("abcdef"), 2<<20))
	f := catalogFixture(t, p, s, "counting")
	if s.bytesRead != 0 {
		t.Fatal("catalog read object bytes")
	}
	f.freeze(t, 5<<20)
	hashBytes := s.bytesRead
	target, _ := store.Open(ctx, filepath.Join(t.TempDir(), "target"))
	defer target.Close()
	var library string
	target.Reader().QueryRow(`SELECT library_id FROM library_meta WHERE singleton=1`).Scan(&library)
	var planned, unique int64
	for _, plan := range makePlans(f.m, library) {
		planned += plan.Size
	}
	for _, o := range migratedObjects(f.m) {
		unique += o.Size
	}
	if hashBytes != unique {
		t.Fatalf("hash pass read %d bytes, want each unique migrated object once (%d)", hashBytes, unique)
	}
	d := &fakeMultipartDestination{fakeDestination: newDestination(), parts: map[int]objectstore.Part{}, bodies: map[int][]byte{}}
	c := ApplyConfig{Journal: f.journal, TargetID: "counting", PartSize: 5 << 20, SinglePutLimit: 5 << 20, Budget: Budget{ReserveBytes: 1}, Capacity: ample}
	if err := Apply(ctx, c, f.m, s, target, d); err != nil {
		t.Fatal(err)
	}
	// Each target object is read back exactly once, right after its write;
	// the final verification only uses HEAD.
	if plans := len(makePlans(f.m, library)); d.verifies != plans {
		t.Fatalf("target read-backs %d, want one per plan (%d)", d.verifies, plans)
	}
	if _, err := Verify(ctx, c, f.m, s, target, d); err != nil {
		t.Fatal(err)
	}
	if plans := len(makePlans(f.m, library)); d.verifies != plans {
		t.Fatal("final verification read target objects")
	}
	if s.bytesRead > 2*planned || s.bytesRead != unique+planned {
		t.Fatalf("source read %d bytes; plans %d, unique %d", s.bytesRead, planned, unique)
	}
	t.Logf("source bytes read %d for %d planned bytes (%d unique)", s.bytesRead, planned, unique)
}

func lines(t *testing.T, path string) int {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Count(b, []byte{'\n'})
}

// An interrupted hash pass resumes from hashes.jsonl without reading
// checkpointed objects again, and tolerates a torn last line.
func TestHashPassResumesFromCheckpointWithoutRereading(t *testing.T) {
	f := catalogFixture(t, legacyFixture(t), fixtureSource(), "hash-resume")
	objects := migratedObjects(f.catalogManifest)
	f.s.failOpen = objects[3].Identity()
	if _, _, err := Freeze(ctx, FreezeConfig{Dir: f.dir, FFprobe: fakeFFprobe(t)}, f.catalogManifest, f.s); err == nil {
		t.Fatal("expected interrupted hash pass")
	}
	checkpoint := filepath.Join(f.dir, "hashes.jsonl")
	if n := lines(t, checkpoint); n != 3 {
		t.Fatalf("checkpoint has %d lines, want 3", n)
	}
	if _, err := os.Stat(filepath.Join(f.dir, "manifest.json")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("manifest frozen before the hash pass finished")
	}
	file, _ := os.OpenFile(checkpoint, os.O_APPEND|os.O_WRONLY, 0600)
	file.WriteString(`{"bucket":"library","key":"torn`)
	file.Close()
	f.s.failOpen, f.s.opens = "", nil
	f.freeze(t, 0)
	for _, o := range f.s.opens {
		for _, done := range objects[:3] {
			if o.ID == done.Identity() {
				t.Fatalf("checkpointed object %s was read again", done.Name())
			}
		}
	}
	if len(f.s.opens) != len(objects)-3 {
		t.Fatalf("resumed hash pass opened %d objects, want %d", len(f.s.opens), len(objects)-3)
	}
	if n := lines(t, checkpoint); n != len(objects) {
		t.Fatalf("checkpoint has %d lines after resume, want %d", n, len(objects))
	}
	if b, _ := os.ReadFile(checkpoint); bytes.Contains(b, []byte("torn")) {
		t.Fatal("torn checkpoint line was kept")
	}
	reads := f.s.reads
	f.freeze(t, 0)
	if f.s.reads != reads {
		t.Fatal("complete checkpoint was read again")
	}
	// A different part size cannot reuse the checkpoint.
	f.freeze(t, 5<<20)
	if f.s.reads == reads {
		t.Fatal("part hashes reused for a different part size")
	}
	b, _ := os.ReadFile(checkpoint)
	os.WriteFile(checkpoint, append([]byte("{damaged}\n"), b...), 0600)
	if _, _, err := Freeze(ctx, FreezeConfig{Dir: f.dir, FFprobe: fakeFFprobe(t)}, f.catalogManifest, f.s); err == nil || !strings.Contains(err.Error(), "damaged") {
		t.Fatalf("damaged checkpoint line accepted: %v", err)
	}
}

// A migrated object changed after the hash pass refuses, naming it; a
// changed not-migrated object only warns; a changed DB file refuses.
func TestSourceChangesAfterHashPassRefuseOrWarn(t *testing.T) {
	output := captureStderr(t)
	f := frozenFixture(t, legacyFixture(t), fixtureSource(), "changes", 0)
	target, _ := store.Open(ctx, filepath.Join(t.TempDir(), "target"))
	defer target.Close()
	d := newDestination()
	c := ApplyConfig{Journal: f.journal, TargetID: "changes", Budget: Budget{ReserveBytes: 1}, Capacity: ample}
	var migrated, other *SourceObject
	for i := range f.s.objects {
		o := &f.s.objects[i]
		switch o.Bucket + "/" + o.Key + "@" + o.VersionID {
		case "library/text.txt@":
			migrated = o
		case "library/orphan.bin@new":
			other = o
		}
	}
	migrated.LastModified = "2026-01-01T00:00:00Z"
	err := Apply(ctx, c, f.m, f.s, target, d)
	if !errors.Is(err, ErrSourceChanged) || !strings.Contains(err.Error(), "library/text.txt") || d.puts != 0 {
		t.Fatalf("changed migrated object accepted or unnamed: %v puts=%d", err, d.puts)
	}
	migrated.LastModified = f.m.Objects[0].LastModified
	other.ETag = "rewritten"
	if err = Apply(ctx, c, f.m, f.s, target, d); err != nil {
		t.Fatalf("changed not-migrated object refused: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(f.dir, "source-warnings.json"))
	if err != nil || !strings.Contains(string(b), "library/orphan.bin (version new) changed") {
		t.Fatalf("warning not recorded: %s %v", b, err)
	}
	if !strings.Contains(output.String(), "warning: source changed: not-migrated object library/orphan.bin (version new) changed") {
		t.Fatalf("warning not printed: %s", output)
	}
	if _, err = Verify(ctx, c, f.m, f.s, target, d); err != nil {
		t.Fatal(err)
	}
	legacy, _ := sql.Open("sqlite3", f.db)
	_, err = legacy.Exec(`UPDATE Tags SET Name='changed' WHERE Id=5`)
	legacy.Close()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = Verify(ctx, c, f.m, f.s, target, d); !errors.Is(err, ErrSourceChanged) || !strings.Contains(err.Error(), f.db) {
		t.Fatalf("changed legacy DB accepted or unnamed: %v", err)
	}
}

// Insufficient free space is reported at catalog time with required and
// available bytes; the scratch metadata store is removed again.
func TestInsufficientSpaceIsReportedAtCatalog(t *testing.T) {
	p := legacyFixture(t)
	db, _ := sql.Open("sqlite3", p)
	db.Exec(`INSERT INTO LibraryItems VALUES(16,'huge.mov','2025-06-26 20:09:14','Video',NULL,NULL,NULL,'NotGenerated',0,NULL,0)`)
	db.Close()
	s := fixtureSource()
	s.objects = append(s.objects, SourceObject{Bucket: "library", Key: "huge.mov", ETag: "huge", Size: 1 << 50, Latest: true})
	f := catalogFixture(t, p, s, "space")
	space, err := SpaceRequirement(ctx, f.catalogManifest, f.catalog, f.dir, 0)
	if err != nil {
		t.Fatal(err)
	}
	if space.Sufficient || space.BytesToCopy < 1<<50 || space.ProbeTempBytes != 1<<50 || space.ReserveBytes != (space.BytesToCopy/10) || space.WritePeakBytes != 2<<50+16<<20+256<<20 {
		t.Fatalf("space requirement differs from the formula: %+v", space)
	}
	if space.RequiredBytes != space.BytesToCopy+space.MetadataBytes+space.WritePeakBytes+space.ReserveBytes+space.ProbeTempBytes {
		t.Fatalf("required bytes are not the sum of the parts: %+v", space)
	}
	err = space.Err()
	if !errors.Is(err, ErrBudget) || !strings.Contains(err.Error(), "required") || !strings.Contains(err.Error(), "available") {
		t.Fatalf("insufficient space message: %v", err)
	}
	if s.reads != 0 {
		t.Fatal("space check read object bytes")
	}
	entries, _ := os.ReadDir(f.dir)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".space-metadata-") {
			t.Fatal("scratch metadata store was not removed")
		}
	}
	small, err := SpaceRequirement(ctx, catalogFixture(t, legacyFixture(t), fixtureSource(), "small").catalogManifest, f.catalog, f.dir, 0)
	if err != nil || small.ReserveBytes != 10000000000 || small.MetadataBytes <= 64<<20 {
		t.Fatalf("minimum reserve or metadata allowance missing: %+v %v", small, err)
	}
}

// Before copying starts an incomplete or changed catalog is rebuilt with a
// new run ID; after copying starts any change refuses.
func TestCatalogRebuildRules(t *testing.T) {
	captureStderr(t)
	f := catalogFixture(t, legacyFixture(t), fixtureSource(), "rebuild")
	first := f.catalogManifest.RunID
	cfg := f.catalogConfig("rebuild")
	if err := os.Mkdir(f.catalog+".stage", 0700); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(f.catalog+".stage", "rows.jsonl"), []byte("partial"), 0600)
	m, err := EnsureCatalog(ctx, cfg, f.s)
	if err != nil || m.RunID != first {
		t.Fatalf("unchanged complete catalog was not reused: %v", err)
	}
	os.Remove(filepath.Join(f.catalog, "complete"))
	m, err = EnsureCatalog(ctx, cfg, f.s)
	if err != nil || m.RunID == first {
		t.Fatalf("incomplete catalog was not rebuilt: %v", err)
	}
	if _, err = os.Stat(f.catalog + ".stage"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("catalog stage left behind")
	}
	second := m.RunID
	legacy, _ := sql.Open("sqlite3", f.db)
	legacy.Exec(`UPDATE Tags SET Name='renamed' WHERE Id=5`)
	legacy.Close()
	m, err = EnsureCatalog(ctx, cfg, f.s)
	if err != nil || m.RunID == second || m.Model.Tags[4].Name != "renamed" {
		t.Fatalf("changed DB before copying did not rebuild: %v", err)
	}
	f.catalogManifest = m
	f.freeze(t, 0)
	cfg.Frozen = f.m
	if _, err = EnsureCatalog(ctx, cfg, f.s); err != nil {
		t.Fatal(err)
	}
	legacy, _ = sql.Open("sqlite3", f.db)
	legacy.Exec(`UPDATE Tags SET Name='again' WHERE Id=5`)
	legacy.Close()
	if _, err = EnsureCatalog(ctx, cfg, f.s); !errors.Is(err, ErrSourceChanged) {
		t.Fatalf("change after copying started was not refused: %v", err)
	}
	if again, _ := LoadCatalog(ctx, f.catalog); again == nil || again.RunID != f.m.RunID {
		t.Fatal("catalog rebuilt after copying started")
	}
	os.WriteFile(filepath.Join(f.catalog, "complete"), []byte("damaged\n"), 0600)
	cfg.Frozen = nil
	if _, err = EnsureCatalog(ctx, cfg, f.s); err == nil || !strings.Contains(err.Error(), "retained") {
		t.Fatalf("damaged complete catalog silently replaced: %v", err)
	}
	cfg.Frozen = f.m
	os.RemoveAll(f.catalog)
	if _, err = EnsureCatalog(ctx, cfg, f.s); err == nil || !strings.Contains(err.Error(), "disappeared") {
		t.Fatalf("missing catalog rebuilt after copying started: %v", err)
	}
	cfg.Frozen = nil
	os.Mkdir(f.catalog, 0700)
	os.WriteFile(filepath.Join(f.catalog, "unrelated.txt"), []byte("keep"), 0600)
	if _, err = EnsureCatalog(ctx, cfg, f.s); err == nil || !strings.Contains(err.Error(), "unexpected entry") {
		t.Fatalf("catalog directory with foreign files was removed: %v", err)
	}
	if b, _ := os.ReadFile(filepath.Join(f.catalog, "unrelated.txt")); string(b) != "keep" {
		t.Fatal("foreign file lost")
	}
}

// Buckets with lifecycle rules are named in the plan; configuration and
// multipart-upload changes only warn.
func TestLifecycleBucketsAreNamedAndConfigurationChangesWarn(t *testing.T) {
	s := fixtureSource()
	s.configuration = map[string]string{"library/versioning": "Enabled", "temporary/lifecycle": `[{"ID":"expire"}]`}
	f := catalogFixture(t, legacyFixture(t), s, "lifecycle")
	if got := Plan(f.catalogManifest).LifecycleBuckets; len(got) != 1 || got[0] != "temporary" {
		t.Fatalf("lifecycle buckets not named: %v", got)
	}
	s.configuration["library/lifecycle"] = `[{"ID":"new"}]`
	s.multipart = []Multipart{{Bucket: "temporary", Key: "upload", UploadID: "u1"}}
	warnings, err := CheckSource(ctx, f.catalogManifest, s)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(warnings, "\n")
	if !strings.Contains(joined, "bucket configuration library/lifecycle changed") || !strings.Contains(joined, "source multipart uploads changed") {
		t.Fatalf("configuration changes not reported: %v", warnings)
	}
}

// A failed probe is not reused from the checkpoint: a rerun reads and probes
// that object again, while every other checkpointed object stays unread.
func TestFailedProbeIsRetriedOnRerun(t *testing.T) {
	f := catalogFixture(t, legacyFixture(t), fixtureSource(), "probe-retry")
	failing := filepath.Join(t.TempDir(), "ffprobe")
	script := "#!/bin/sh\nif [ \"$1\" = -version ]; then echo 'ffprobe version fixture'; exit 0; fi\n" +
		"echo '{\"streams\":[{\"index\":0,\"codec_type\":\"audio\"}]}'\n"
	if err := os.WriteFile(failing, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	_, report, err := Freeze(ctx, FreezeConfig{Dir: f.dir, FFprobe: failing}, f.catalogManifest, f.s)
	if err != nil {
		t.Fatal(err)
	}
	failed := map[string]bool{}
	for _, r := range report.Results {
		if !r.Openable {
			failed[r.SourceID] = true
		}
	}
	if len(failed) == 0 {
		t.Fatal("fixture probe did not fail")
	}
	f.s.opens = nil
	f.freeze(t, 0)
	if len(f.s.opens) != len(failed) {
		t.Fatalf("rerun opened %d objects, want only the %d with a failed probe", len(f.s.opens), len(failed))
	}
	for _, o := range f.s.opens {
		if !failed[o.ID] {
			t.Fatalf("object %s with a successful probe was read again", o.ID)
		}
	}
	for _, r := range f.probe.Results {
		if !r.Openable {
			t.Fatalf("probe still failed after the rerun: %+v", r)
		}
	}
}
