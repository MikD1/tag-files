package catalog

import (
	"database/sql"
	"errors"
	"reflect"
	"testing"

	"github.com/mikd1/tag-files/app/internal/domain"
)

func TestHistoryPagesAndSnapshotUseTheSameReadyMediaAndOrder(t *testing.T) {
	s := library(t)
	const older = "2026-01-01T10:00:00.0000000Z"
	const newer = "2026-01-02T10:00:00.0000000Z"
	write(t, s, func(tx *sql.Tx) error {
		for i, entry := range []struct {
			kind, state string
			lastView    any
		}{
			{"Video", "ready", newer},
			{"Image", "ready", older},
			{"Image", "ready", newer},
			{"Video", "ready", nil},
			{"Audio", "ready", newer},
			{"Image", "missing", newer},
			{"Video", "deleting", newer},
		} {
			id := int64(i + 1)
			if err := seedItem(tx, id, entry.kind, nil, 2, older, nil); err != nil {
				return err
			}
			if _, err := tx.Exec("UPDATE items SET state=?,last_view_at_utc=? WHERE id=?", entry.state, entry.lastView, id); err != nil {
				return err
			}
		}
		return nil
	})
	for i, want := range [][]int64{{1, 3}, {2}, {}} {
		page, err := History(ctx, s.Reader(), i+1, 2)
		if err != nil {
			t.Fatal(err)
		}
		if got := itemIDs(page.Items); !reflect.DeepEqual(got, want) || page.TotalItems != 3 || page.TotalPages != 2 {
			t.Fatalf("page %d: IDs %v, total %d, pages %d", i+1, got, page.TotalItems, page.TotalPages)
		}
	}
	write(t, s, func(tx *sql.Tx) error {
		ids, err := SnapshotHistory(ctx, tx, 3, nil)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(ids, []int64{1, 3, 2}) {
			t.Fatalf("snapshot %v", ids)
		}
		if ids, err := SnapshotHistory(ctx, tx, 2, nil); err == nil || ids != nil {
			t.Fatalf("oversized snapshot %v, %v", ids, err)
		}
		for _, limit := range []int{2, 3} {
			if ids, err := SnapshotHistory(ctx, tx, limit, ptr(int64(4))); !errors.Is(err, domain.ErrNotFound) || ids != nil {
				t.Fatalf("missing anchor: IDs %v, error %v", ids, err)
			}
		}
		return nil
	})
}

func TestOversizedHistorySnapshotsTheCurrentPageContainingTheAnchor(t *testing.T) {
	s := library(t)
	const viewed = "2026-01-02T10:00:00.0000000Z"
	write(t, s, func(tx *sql.Tx) error {
		// Inserting the fixture in sets keeps a real 20,001-item boundary cheap.
		if _, err := tx.Exec(`WITH RECURSIVE seq(id) AS (
			SELECT 1 UNION ALL SELECT id+1 FROM seq WHERE id < 20001
		) INSERT INTO items(id,media_kind,uploaded_at_utc,last_view_at_utc,state)
		SELECT id,'Image',?,?,'importing' FROM seq`, viewed, viewed); err != nil {
			return err
		}
		if _, err := tx.Exec(`INSERT INTO assets(id,item_id,role,bucket,object_key,size_bytes,sha256,content_type,provenance,state)
			SELECT 'asset-'||id,id,'primary','fixture','key-'||id,1,hex(zeroblob(32)),'image/jpeg','fixture','verified' FROM items`); err != nil {
			return err
		}
		if _, err := tx.Exec(`UPDATE items SET state='ready',primary_asset_id='asset-'||id`); err != nil {
			return err
		}
		// A new view moves the last row to the front, shifting the boundary for ID 300.
		if _, err := tx.Exec(`UPDATE items SET last_view_at_utc='2026-01-03T10:00:00.0000000Z' WHERE id=20001`); err != nil {
			return err
		}
		for _, tc := range []struct {
			anchor, first, last int64
			count               int
		}{
			{299, 20001, 299, 300},
			{300, 300, 599, 300},
			{20000, 19800, 20000, 201},
		} {
			ids, err := SnapshotHistory(ctx, tx, 20000, &tc.anchor)
			if err != nil {
				return err
			}
			if len(ids) != tc.count || ids[0] != tc.first || ids[len(ids)-1] != tc.last {
				t.Fatalf("anchor %d: unexpected page %v", tc.anchor, ids)
			}
		}
		return nil
	})
}
