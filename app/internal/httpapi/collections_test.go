package httpapi

import (
	"database/sql"
	"fmt"
	"strings"
	"testing"

	"github.com/mikd1/tag-files/app/internal/httpapi/api"
	"github.com/mikd1/tag-files/app/internal/store/dbgen"
)

func TestHTTPCollectionMovesAndReplay(t *testing.T) {
	h := setup(t)
	const path = "/api/v1/collections"
	const childBody = `{"name":"猫/猫","parentId":1}`
	root := decode[api.CollectionCommand](t, h.request("POST", path, `{"name":"猫/猫"}`, "Idempotency-Key", firstKey), 201)
	if !root.Resource.ParentId.IsNull() {
		t.Fatal(root)
	}
	created := h.request("POST", path, childBody, "Idempotency-Key", secondKey)
	child := decode[api.CollectionCommand](t, created, 201)
	if child.Resource.Name != root.Resource.Name || child.Resource.ParentId.MustGet() != 1 {
		t.Fatal(child)
	}
	decode[api.CollectionCommand](t, h.request("POST", path, `{"name":"Leaf","parentId":2}`, "Idempotency-Key", thirdKey), 201)
	decode[api.Problem](t, h.request("POST", path, `{"name":"Missing","parentId":99}`, "Idempotency-Key", "e932bb66-cf6f-4e30-b1a1-f7c596928be1"), 404)
	decode[api.Problem](t, h.request("PATCH", path+"/1", `{"parentId":1}`, "If-Match", `"1"`), 422)
	decode[api.Problem](t, h.request("PATCH", path+"/1", `{"name":"Rejected","parentId":3}`, "If-Match", `"1"`), 422)
	decode[api.Problem](t, h.request("PATCH", path+"/2", `{"parentId":99}`, "If-Match", `"1"`), 404)
	decode[api.Problem](t, h.request("PATCH", path+"/2", `{}`, "If-Match", `"1"`), 400)
	renamed := decode[api.Collection](t, h.request("PATCH", path+"/2", `{"name":"Renamed"}`, "If-Match", `"1"`), 200)
	if renamed.ParentId.MustGet() != 1 || renamed.Version != 2 {
		t.Fatal(renamed)
	}
	decode[api.Problem](t, h.request("PATCH", path+"/2", `{"parentId":null}`, "If-Match", `"1"`), 412)
	moved := decode[api.Collection](t, h.request("PATCH", path+"/2", `{"parentId":null}`, "If-Match", `"2"`), 200)
	if !moved.ParentId.IsNull() || moved.Version != 3 || moved.Name != "Renamed" {
		t.Fatal(moved)
	}
	replay := h.request("POST", path, childBody, "Idempotency-Key", secondKey)
	if replay.Code != 201 || replay.Header().Get("ETag") != `"1"` || replay.Body.String() != created.Body.String() {
		t.Fatalf("changed replay: %s", replay.Body.String())
	}
	decode[api.Problem](t, h.request("POST", path, `{"name":"猫/猫","parentId":null}`, "Idempotency-Key", secondKey), 409)
	all := decode[[]api.Collection](t, h.request("GET", path, ""), 200)
	if len(all) != 3 || all[0].Id != 3 || all[0].ParentId.MustGet() != 2 || all[0].Version != 1 ||
		all[1].Id != 2 || !all[1].ParentId.IsNull() || all[2].Name != "猫/猫" || !all[2].ParentId.IsNull() {
		t.Fatalf("unexpected directory after move: %+v", all)
	}
	attached := decode[api.Collection](t, h.request("PATCH", path+"/2", `{"parentId":1}`, "If-Match", `"3"`), 200)
	if attached.ParentId.MustGet() != 1 || attached.Version != 4 {
		t.Fatal(attached)
	}
	meta, err := dbgen.New(h.s.Reader()).GetLibraryMeta(ctx)
	if err != nil || meta.SearchGeneration != 6 {
		t.Fatalf("unexpected generation %d: %v", meta.SearchGeneration, err)
	}
}

func TestHTTPCollectionPromotionKeepsDirectCountsCoversAndTargets(t *testing.T) {
	h := setup(t)
	seedReady(t, h.s)
	if err := h.s.Write(ctx, func(tx *sql.Tx) error {
		_, err := tx.Exec(`INSERT INTO collections(id,name,parent_id) VALUES(1,'Top',NULL),(2,'Branch',1),(3,'Leaf',2),(4,'Empty',2),(5,'Below',3);
UPDATE items SET collection_id=id+1;
INSERT INTO assets(id,item_id,role,bucket,object_key,size_bytes,sha256,content_type,provenance,state)
VALUES('poster',2,'poster','fixture','poster',1,?,'image/jpeg','fixture','verified');
INSERT INTO upload_sessions(id,batch_id,client_file_id,client_filename,expected_size,part_size,part_count,incoming_key,state,created_at_utc,collection_id)
VALUES('a','batch','a','cat.jpg',7,5242880,1,'incoming/a','receiving','2026-01-01T00:00:00.0000000Z',2),
      ('b','batch','b','dog.jpg',7,5242880,1,'incoming/b','receiving','2026-01-01T00:00:00.0000000Z',3);`, strings.Repeat("a", 64))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	const path = "/api/v1/collections/"
	detail := func(id int) api.CollectionDetail {
		t.Helper()
		return decode[api.CollectionDetail](t, h.request("GET", fmt.Sprintf("%s%d", path, id), ""), 200)
	}
	if top := detail(1); top.Collection.ItemCount != 0 || top.Members.TotalItems != 0 || top.Collection.CoverUrl != nil {
		t.Fatal(top)
	}
	if branch := detail(2); branch.Collection.ItemCount != 1 || branch.Members.Items[0].Id != 1 || branch.Collection.CoverUrl != nil {
		t.Fatal(branch)
	}
	decode[api.Problem](t, h.request("DELETE", path+"2", "", "If-Match", `"2"`), 412)
	if child := detail(3).Collection; child.Version != 1 || child.ParentId.MustGet() != 2 {
		t.Fatal(child)
	}
	for step, id := range []int{2, 1} {
		if w := h.request("DELETE", fmt.Sprintf("%s%d", path, id), "", "If-Match", `"1"`); w.Code != 204 {
			t.Fatalf("delete: %d %s", w.Code, w.Body.String())
		}
		for _, childID := range []int{3, 4} {
			child := detail(childID).Collection
			if child.Version != int64(2+step) || (step == 0 && child.ParentId.MustGet() != 1) || (step == 1 && !child.ParentId.IsNull()) {
				t.Fatalf("unexpected promotion: %+v", child)
			}
		}
		if below := detail(5).Collection; below.Version != 1 || below.ParentId.MustGet() != 3 {
			t.Fatalf("changed grandchild: %+v", below)
		}
	}
	leaf := detail(3)
	if leaf.Collection.ItemCount != 1 || value(leaf.Collection.CoverUrl) != "/media/poster" || leaf.Members.Items[0].Id != 2 {
		t.Fatal(leaf)
	}
	for _, check := range []struct {
		query   string
		parent  sql.NullInt64
		version int
	}{
		{"SELECT collection_id,version FROM items WHERE id=1", sql.NullInt64{}, 2},
		{"SELECT collection_id,version FROM items WHERE id=2", sql.NullInt64{Int64: 3, Valid: true}, 1},
		{"SELECT collection_id,version FROM upload_sessions WHERE id='a'", sql.NullInt64{}, 2},
		{"SELECT collection_id,version FROM upload_sessions WHERE id='b'", sql.NullInt64{Int64: 3, Valid: true}, 1},
	} {
		var id sql.NullInt64
		var version int
		if err := h.s.Reader().QueryRow(check.query).Scan(&id, &version); err != nil || id != check.parent || version != check.version {
			t.Fatalf("%s: got %+v v%d, %v", check.query, id, version, err)
		}
	}
}
