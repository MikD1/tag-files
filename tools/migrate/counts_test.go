package migrate

import (
	"bytes"
	"database/sql"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/mikd1/tag-files/app/internal/objectstore"
	"github.com/mikd1/tag-files/app/internal/store"
)

func TestCountReportReconcilesExceptionsSharedFilesAndLoss(t *testing.T) {
	path := legacyFixture(t)
	legacy, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	_, err = legacy.Exec(`
		UPDATE LibraryItems SET VideoDuration='invalid', CollectionId=7 WHERE Id=12;
		UPDATE LibraryItems SET CollectionId=999 WHERE Id=14;
		UPDATE LibraryItems SET FileName='image.jpg' WHERE Id=15;
		INSERT INTO Tags VALUES(-2,'invalid');
		INSERT INTO Collections VALUES(-2,'invalid');
		INSERT INTO Categories VALUES(88,'invalid','猫 @',NULL);`)
	legacy.Close()
	if err != nil {
		t.Fatal(err)
	}

	source := fixtureSource()
	source.objects = slices.DeleteFunc(source.objects, func(o SourceObject) bool {
		return o.Bucket == "library" && o.Key == "unknown.bin" || o.Bucket == "thumbnail" && o.Key == "video.jpg"
	})
	f := frozenFixture(t, path, source, "count-report", 0)
	config := ApplyConfig{Journal: f.journal, TargetID: "counts", Budget: Budget{ReserveBytes: 1}, Capacity: ample}
	for _, issue := range f.m.Issues {
		if !issue.Blocking {
			continue
		}
		decision := "archive_only"
		switch issue.Code {
		case "missing_primary":
			decision = "missing_media"
		case "dangling_collection":
			decision = "clear_reference"
		}
		config.Exceptions = append(config.Exceptions, Exception{issue.ID, decision, "fixture loss reviewed", "test"})
	}
	target, err := store.Open(ctx, filepath.Join(t.TempDir(), "target"))
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	destination := newDestination()
	if err = Apply(ctx, config, f.m, source, target, destination); err != nil {
		t.Fatal(err)
	}
	source.configuration = map[string]string{"library/config": "changed"}
	report, err := Verify(ctx, config, f.m, source, target, destination)
	if err != nil || !report.Complete || report.Counts == nil {
		t.Fatalf("report complete=%v, counts present=%v, error=%v", report.Complete, report.Counts != nil, err)
	}
	none := map[string]int64{}
	oneArchived := map[string]int64{"archive_only": 1}
	want := []CountRow{
		{"Items", 5, oneArchived, 4, "OK"},
		{"Items without media", 1, none, 1, "OK"},
		{"Tags", 6, oneArchived, 5, "OK"},
		{"Item-tag links", 6, oneArchived, 5, "OK"},
		{"Collections", 3, oneArchived, 2, "OK"},
		{"Items in collections", 4, map[string]int64{"archive_only": 1, "clear_reference": 1}, 2, "OK"},
		{"Categories", 5, oneArchived, 4, "OK"},
		{"Primary media files", 5, map[string]int64{"archive_only": 1, "missing_in_old_storage": 1}, 3, "OK"},
		{"Posters", 2, map[string]int64{"missing_in_old_storage": 1}, 1, "OK"},
		{"Media bytes", 38, map[string]int64{"archive_only": 8}, 30, "OK"},
	}
	if !reflect.DeepEqual(report.Counts.Rows, want) {
		t.Fatalf("counts\n got %v\nwant %v", report.Counts.Rows, want)
	}
	var text strings.Builder
	if err = report.Counts.WriteText(&text, "/state/not-migrated.jsonl"); err != nil {
		t.Fatal(err)
	}
	for _, match := range []string{"Not migrated (reason)", "ProcessingFiles records: 3", "1 (archive_only), 1 (clear_reference)", "not_migrated_row: 1 files, 8 bytes", "/state/not-migrated.jsonl", "Warning: bucket configuration library/config changed"} {
		if !strings.Contains(text.String(), match) {
			t.Errorf("report lacks %q:\n%s", match, &text)
		}
	}

	const sourceWarning = "bucket configuration library/config changed"
	for key, original := range destination.data {
		destination.data[key] = bytes.Repeat([]byte{0xff}, len(original))
		report, err = Verify(ctx, config, f.m, source, target, destination)
		if !errors.Is(err, objectstore.ErrIntegrity) || report.Complete || report.Counts == nil || !slices.Contains(report.Counts.Warnings, sourceWarning) {
			t.Fatalf("target integrity failure lost source warning: %+v, %v", report.Counts, err)
		}
		destination.data[key] = original
		break
	}
	if err = target.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM tags WHERE id=5")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// A missing target file and a missing catalog row must appear together.
	data, info := maps.Clone(destination.data), maps.Clone(destination.info)
	for key := range destination.data {
		if strings.HasPrefix(key, "previews/") {
			delete(destination.data, key)
			delete(destination.info, key)
		}
	}
	checkMismatch := func() {
		t.Helper()
		report, err := Verify(ctx, config, f.m, source, target, destination)
		if err == nil || !strings.Contains(err.Error(), "MISMATCH") || report.Complete || report.Counts == nil {
			t.Fatalf("expected failed verification and count report, got %+v, %v", report, err)
		}
		if !slices.Contains(report.Counts.Warnings, sourceWarning) {
			t.Errorf("failed count report lost source warning: %+v", report.Counts.Warnings)
		}
		for name, newCount := range map[string]int64{"Tags": 4, "Posters": 0, "Media bytes": 27} {
			idx := slices.IndexFunc(report.Counts.Rows, func(r CountRow) bool { return r.Name == name })
			if idx < 0 || report.Counts.Rows[idx].New != newCount || report.Counts.Rows[idx].Status != "MISMATCH" {
				t.Errorf("missing mismatch for %s, got %+v", name, report.Counts.Rows)
			}
		}
	}
	checkMismatch()
	destination.data, destination.info = data, info
	if err = target.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec("DELETE FROM assets WHERE role='poster'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	checkMismatch()
	source.setData("video.mp4", []byte("changed legacy video"))
	report, err = Verify(ctx, config, f.m, source, target, destination)
	if !errors.Is(err, ErrSourceChanged) || !strings.Contains(err.Error(), "MISMATCH") || report.Complete || report.Counts == nil {
		t.Fatalf("expected both count mismatch and source change: %+v, %v", report.Counts, err)
	}
}
