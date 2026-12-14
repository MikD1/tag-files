package catalog

import (
	"database/sql"
	"fmt"
	"slices"
	"testing"

	"github.com/mikd1/tag-files/app/internal/domain"
	"github.com/mikd1/tag-files/app/internal/organization"
)

func libraryIDs(t *testing.T, p LibraryPage) []int64 {
	t.Helper()
	ids := make([]int64, len(p.Entries))
	for i, entry := range p.Entries {
		switch {
		case entry.Collection != nil && entry.Item == nil:
			ids[i] = -entry.Collection.ID
		case entry.Item != nil && entry.Collection == nil && !entry.Item.CollectionID.Valid:
			ids[i] = entry.Item.ID
		default:
			t.Fatalf("invalid library entry %+v", entry)
		}
	}
	return ids
}

func TestLibraryDirectMembershipOrderAndCovers(t *testing.T) {
	s := library(t)
	write(t, s, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO collections(id,name,parent_id) VALUES
			(1,'abc',NULL),(2,'xyz',1),(3,'empty',1),(4,'other',3)`); err != nil {
			return err
		}
		for i, item := range []struct {
			collection any
			kind       string
			ticks      any
			views, day int
		}{
			{1, "Video", 40, 0, 3}, {1, "Image", nil, 4, 1},
			{2, "Video", 20, 1, 2}, {4, "Image", nil, 3, 3},
			{nil, "Video", 30, 1, 2},
			{3, "Video", 60, 5, 5}, {1, "Image", nil, 6, 1},
		} {
			date := fmt.Sprintf("2026-01-%02dT00:00:00.0000000Z", item.day)
			if err := seedItem(tx, int64(i+1), item.kind, item.ticks, item.views, date, item.collection); err != nil {
				return err
			}
		}
		_, err := tx.Exec(`UPDATE items SET state='missing' WHERE id=6;
			UPDATE items SET state='deleting' WHERE id=7;
			INSERT INTO assets(id,item_id,role,bucket,object_key,size_bytes,sha256,content_type,provenance,state)
			SELECT 'poster-'||id,id,'poster','fixture','cover-'||id,1,hex(zeroblob(32)),'image/jpeg','fixture','verified'
			FROM items WHERE id IN (1,2,4,7)`)
		return err
	})
	for _, tc := range []struct {
		sort  Sort
		kind  *domain.MediaKind
		want  []int64
		count int64
		cover string
	}{
		{UploadedDesc, nil, []int64{-1, -4, -2, 5}, 2, "poster-2"},
		{UploadedAsc, nil, []int64{-1, -2, 5, -4}, 2, "poster-2"},
		{VideoDurationDesc, nil, []int64{-1, 5, -2, -4}, 2, "poster-2"},
		{VideoDurationAsc, nil, []int64{-1, -4, -2, 5}, 2, "poster-2"},
		{ViewCountDesc, nil, []int64{-1, -4, -2, 5}, 2, "poster-2"},
		{ViewCountAsc, nil, []int64{-1, -2, 5, -4}, 2, "poster-2"},
		{UploadedDesc, ptr(domain.Image), []int64{-4, -1}, 1, "poster-2"},
		{UploadedAsc, ptr(domain.Video), []int64{-2, 5, -1}, 1, "poster-1"},
		{UploadedAsc, ptr(domain.Audio), []int64{}, 0, ""},
	} {
		p, err := Library(ctx, s.Reader(), ListOptions{Sort: tc.sort, Filter: Filter{Kind: tc.kind}})
		if err != nil {
			t.Fatal(err)
		}
		if ids := libraryIDs(t, p); !slices.Equal(ids, tc.want) || p.TotalResults != len(tc.want) || p.TotalPages != min(1, len(tc.want)) {
			t.Fatalf("%s: got %v, %d results, %d pages, want %v", tc.sort, ids, p.TotalResults, p.TotalPages, tc.want)
		}
		for _, entry := range p.Entries {
			c := entry.Collection
			if c == nil {
				continue
			}
			if c.ID == 1 {
				if c.Name != "abc" || c.ItemCount != tc.count || c.CoverAssetID.String != tc.cover {
					t.Fatalf("%s: wrong direct count or cover %+v", tc.sort, c)
				}
			} else if c.ItemCount != 1 || (c.ID == 2 && c.CoverAssetID.Valid) {
				t.Fatalf("unexpected collection %+v", c)
			}
		}
	}
	write(t, s, func(tx *sql.Tx) error {
		return ReplaceCollection(ctx, tx, []int64{4}, ptr(int64(2)))
	})
	p, err := Library(ctx, s.Reader(), ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ids := libraryIDs(t, p); !slices.Equal(ids, []int64{-1, -2, 5}) {
		t.Fatalf("empty branch remained after the move: %v", ids)
	}
	if c := p.Entries[1].Collection; c.ItemCount != 2 || c.CoverAssetID.Valid {
		t.Fatalf("oldest member has no poster: %+v", c)
	}
}

func TestLibraryPagesAndRandomUseOneIdentityPerCard(t *testing.T) {
	s := library(t)
	write(t, s, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO collections(id,name) VALUES (1,'Photos')`); err != nil {
			return err
		}
		for id := int64(1); id <= 900; id++ {
			var collection any
			if id > 300 {
				collection = 1
			}
			if err := seedItem(tx, id, "Image", nil, 0, "2026-01-01T00:00:00.0000000Z", collection); err != nil {
				return err
			}
		}
		return nil
	})
	read := func(sort Sort, seed string, count int64) []int64 {
		t.Helper()
		var ids []int64
		for i, size := range []int{300, 1, 0} {
			p, err := Library(ctx, s.Reader(), ListOptions{Page: i + 1, PageSize: 300, Sort: sort, Seed: seed})
			if err != nil {
				t.Fatal(err)
			}
			if p.TotalResults != 301 || p.TotalPages != 2 || p.Page != i+1 || p.PageSize != 300 || len(p.Entries) != size || p.Seed != seed {
				t.Fatalf("page %d: total=%d pages=%d size=%d seed=%q", i+1, p.TotalResults, p.TotalPages, len(p.Entries), p.Seed)
			}
			for _, entry := range p.Entries {
				if c := entry.Collection; c != nil && c.ItemCount != count {
					t.Fatalf("collection count = %d, want %d", c.ItemCount, count)
				}
			}
			ids = append(ids, libraryIDs(t, p)...)
		}
		return ids
	}
	want := make([]int64, 300)
	for i := range want {
		want[i] = int64(i + 1)
	}
	want = append(want, -1)
	if ids := read(UploadedDesc, "", 600); !slices.Equal(ids, want) {
		t.Fatalf("unstable ties across pages: %v", ids)
	}
	const seed = "stable"
	orderRandom(want, seed)
	if ids := read(Random, seed, 600); !slices.Equal(ids, want) {
		t.Fatalf("random order differs from one shuffle per card: %v", ids)
	}
	write(t, s, func(tx *sql.Tx) error {
		_, err := tx.Exec(`UPDATE items SET state='missing' WHERE id>301`)
		return err
	})
	if ids := read(Random, seed, 1); !slices.Equal(ids, want) {
		t.Fatalf("changing a collection size changed its random position: %v", ids)
	}
}

func TestTagAndCategoryKeepIndividualFilesAcrossCollections(t *testing.T) {
	s := library(t)
	var categoryID int64
	write(t, s, func(tx *sql.Tx) error {
		if _, err := tx.Exec(`INSERT INTO collections(id,name) VALUES (1,'Travel'),(2,'Travel');
			INSERT INTO tags(id,name) VALUES (1,'trip')`); err != nil {
			return err
		}
		for id := int64(1); id <= 41; id++ {
			if err := seedItem(tx, id, "Image", nil, 0, "2026-01-01T00:00:00.0000000Z", 1+id%2, 1); err != nil {
				return err
			}
		}
		category, err := organization.CreateCategory(ctx, tx, organization.NewCategory{Name: "All", QueryText: ""})
		categoryID = category.ID
		return err
	})
	grouped, err := Library(ctx, s.Reader(), ListOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if ids := libraryIDs(t, grouped); !slices.Equal(ids, []int64{-2, -1}) {
		t.Fatalf("collections with the same name: %v", ids)
	}
	for _, filter := range []Filter{{Query: ptr("trip")}, {CategoryID: &categoryID}} {
		p, err := List(ctx, s.Reader(), ListOptions{Filter: filter, PageSize: 300})
		if err != nil {
			t.Fatal(err)
		}
		if p.TotalItems != 41 || len(p.Items) != 41 {
			t.Fatalf("expected 41 individual matches, got %d of %d", len(p.Items), p.TotalItems)
		}
		for i, item := range p.Items {
			if item.ID != int64(i+1) || item.CollectionID.Int64 != 1+item.ID%2 {
				t.Fatalf("unexpected item %d at position %d", item.ID, i)
			}
		}
	}
}
