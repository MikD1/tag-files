package httpapi

import (
	"database/sql"
	"testing"

	"github.com/mikd1/tag-files/app/internal/httpapi/api"
)

func TestHTTPLibraryAndStandaloneNavigation(t *testing.T) {
	h := setup(t)
	seedReady(t, h.s)
	if err := h.s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO collections(id,name) VALUES(2,'Clips');
			UPDATE items SET collection_id=2 WHERE id=1;
			INSERT INTO assets(id,item_id,role,bucket,object_key,size_bytes,sha256,content_type,provenance,state)
			VALUES('cover',1,'poster','fixture','cover',1,hex(zeroblob(32)),'image/jpeg','fixture','verified')`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	page := decode[api.LibraryPage](t, h.request("GET", "/api/v1/library?kind=Video&pageSize=300", ""), 200)
	if page.TotalResults != 2 || page.TotalPages != 1 || page.PageSize != 300 || len(page.Entries) != 2 {
		t.Fatal(page)
	}
	card, err := page.Entries[0].AsLibraryCollectionEntry()
	if err != nil || card.Type != "collection" || card.Collection.Id != 2 || card.Collection.Name != "Clips" ||
		card.Collection.ItemCount != 1 || value(card.Collection.CoverUrl) != "/media/cover" {
		t.Fatal(card, err)
	}
	file, err := page.Entries[1].AsLibraryItemEntry()
	if err != nil || file.Type != "item" || file.Item.Id != 2 || !file.Item.CollectionId.IsNull() || file.Item.ContentUrl == nil {
		t.Fatal(file, err)
	}
	empty := decode[api.LibraryPage](t, h.request("GET", "/api/v1/library?kind=Image&sort=Random", ""), 200)
	if empty.TotalResults != 0 || empty.TotalPages != 0 || empty.Entries == nil || len(empty.Entries) != 0 || value(empty.Seed) == "" {
		t.Fatal(empty)
	}
	decode[api.Problem](t, h.request("GET", "/api/v1/library?pageSize=301", ""), 400)
	created := decode[api.NavigationCreated](t, h.request("POST", "/api/v1/navigation-contexts",
		`{"origin":"/library?page=2","source":"library","kind":"Video","sort":"Random","seed":"test"}`, "Idempotency-Key", firstKey), 201)
	path := "/api/v1/navigation-contexts/" + created.ContextId.String() + "/neighbors?itemId="
	neighbors := decode[api.Neighbors](t, h.request("GET", path+"2", ""), 200)
	if value(created.Seed) != "test" || value(neighbors.Origin.Seed) != "test" || neighbors.Total != 1 || neighbors.Position.MustGet() != 1 ||
		!neighbors.NextId.IsNull() || !neighbors.PreviousId.IsNull() || value(neighbors.Origin.Kind) != "Video" {
		t.Fatal(neighbors)
	}
	decode[api.Problem](t, h.request("GET", path+"1", ""), 404)
	items := decode[api.ItemPage](t, h.request("GET", "/api/v1/items", ""), 200)
	if items.TotalItems != 2 || len(items.Items) != 2 || items.Items[0].Id != 1 || items.Items[0].ViewCount != 0 {
		t.Fatalf("browsing a card changed its member: %+v", items)
	}
}
