package migrate

import (
	"context"
	"io"
	"path/filepath"
	"testing"

	"github.com/mikd1/tag-files/app/internal/store"
	"github.com/mikd1/tag-files/app/tools/migrate/progress"
)

// Interrupt at the same object twice. On the second run all displayed work
// predates this session, so the byte counter is positive but the rate is zero.
func interruptedProgress(t *testing.T, step int, work func(context.Context) error) (first, resumed progress.Snapshot) {
	t.Helper()
	for _, dest := range []*progress.Snapshot{&first, &resumed} {
		session, finish, err := progress.Start(ctx, step, io.Discard, false, func(s progress.Snapshot) error {
			*dest = s
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		workErr := work(session)
		if err = finish(); err != nil || workErr == nil {
			t.Fatalf("interrupted work=%v, progress=%v", workErr, err)
		}
	}
	return first, resumed
}

func TestProgressRestoresHashCheckpoints(t *testing.T) {
	f := catalogFixture(t, legacyFixture(t), fixtureSource(), "hash-progress")
	objects := migratedObjects(f.catalogManifest)
	f.s.failOpen = objects[2].Identity()
	tool := fakeFFprobe(t)
	first, resumed := interruptedProgress(t, progress.Hash, func(session context.Context) error {
		_, _, err := Freeze(session, FreezeConfig{Dir: f.dir, FFprobe: tool}, f.catalogManifest, f.s)
		return err
	})
	wantBytes := objects[0].Size + objects[1].Size
	for _, snap := range []progress.Snapshot{first, resumed} {
		if snap.FilesDone != 2 || snap.BytesDone != wantBytes || snap.FilesTotal == nil || *snap.FilesTotal != int64(len(objects)) {
			t.Fatalf("unexpected hash progress %+v", snap)
		}
	}
	if resumed.RateBytesPerSecond != 0 {
		t.Fatalf("checkpoint bytes inflated resume rate %v", resumed.RateBytesPerSecond)
	}
}

func TestProgressRestoresCopyJournal(t *testing.T) {
	m, source, journal := scanned(t)
	db, err := store.Open(ctx, filepath.Join(t.TempDir(), "target"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	d := newDestination()
	d.failAfter = 2
	c := ApplyConfig{Journal: journal, TargetID: "copy-progress", Budget: Budget{WritePeakBytes: 1, MetadataBytes: 1, ReserveBytes: 1}, Capacity: ample}
	first, resumed := interruptedProgress(t, progress.Copy, func(session context.Context) error {
		return Apply(session, c, m, source, db, d)
	})
	var wantBytes int64
	for _, b := range d.data {
		wantBytes += int64(len(b))
	}
	plan := Plan(m)
	for _, snap := range []progress.Snapshot{first, resumed} {
		if snap.FilesDone != 2 || snap.BytesDone != wantBytes || snap.BytesTotal == nil || *snap.BytesTotal != plan.Migrated.TargetBytes {
			t.Fatalf("unexpected copy progress %+v", snap)
		}
	}
	if resumed.RateBytesPerSecond != 0 {
		t.Fatalf("verified objects inflated resume rate %v", resumed.RateBytesPerSecond)
	}
}

func TestProgressRestoresMultipartCredit(t *testing.T) {
	m, source, target, d, c := partialBudgetFixture(t, false, true)
	first, resumed := interruptedProgress(t, progress.Copy, func(session context.Context) error {
		return Apply(session, c, m, source, target, d)
	})
	var want int64
	for _, b := range d.data {
		want += int64(len(b))
	}
	for _, b := range d.bodies {
		want += int64(len(b))
	}
	if len(d.bodies) != 2 || first.BytesDone != want || resumed.BytesDone != want || resumed.RateBytesPerSecond != 0 {
		t.Fatalf("multipart bytes after interruption %+v, resume %+v, want %d", first, resumed, want)
	}
}
