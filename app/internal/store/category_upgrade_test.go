package store

import (
	"database/sql"
	"encoding/json"
	"io/fs"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mikd1/tag-files/app/internal/store/dbgen"
	"github.com/pressly/goose/v3"
)

func openCategoryUpgradeFixture(t *testing.T, version int64) (string, *sql.DB) {
	t.Helper()
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", dsn(filepath.Join(dir, "library.sqlite"), false))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, version); err != nil {
		t.Fatal(err)
	}
	return dir, db
}

func TestSchemaSevenUpgradePreservesCategoryMetadataAndAllocatedIDs(t *testing.T) {
	dir, db := openCategoryUpgradeFixture(t, 7)
	const ast = `{"op":"tag","term":{"sourceName":"travel","tagIds":[14]}}`
	_, err := db.Exec(`ALTER TABLE saved_searches ADD COLUMN annotation TEXT;
INSERT INTO tags(id,name) VALUES(14,'travel');
INSERT INTO saved_searches(id,name,query_text,query_ast_json,parser_version,media_kind,validation_state,version,annotation)
VALUES(21,'Travel','travel',?,1,'Audio','valid',5,'unused'),(90,'Removed','','{"op":"all"}',1,NULL,'valid',1,NULL);
DELETE FROM saved_searches WHERE id=90;`, ast)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	got, err := dbgen.New(upgraded.Reader()).GetCategory(ctx, 21)
	want := dbgen.Category{ID: 21, Name: "Travel", QueryText: "travel", QueryAstJson: ast, ParserVersion: 1, MediaKind: sql.NullString{String: "Audio", Valid: true}, ValidationState: "valid", Version: 5}
	if err != nil || got != want {
		t.Fatalf("category after upgrade = %+v, %v", got, err)
	}
	var extraColumns int
	if err := upgraded.Reader().QueryRow("SELECT count(*) FROM pragma_table_info('categories') WHERE name='annotation'").Scan(&extraColumns); err != nil || extraColumns != 0 {
		t.Fatalf("unexpected category columns: %d, %v", extraColumns, err)
	}
	if err := upgraded.Write(ctx, func(tx *sql.Tx) error {
		next, err := dbgen.New(tx).CreateCategory(ctx, dbgen.CreateCategoryParams{Name: "All", QueryAstJson: `{"op":"all"}`, ParserVersion: 1, ValidationState: "valid"})
		if err == nil && next.ID != 91 {
			t.Fatalf("next category ID = %d, want 91", next.ID)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}

func TestSchemaEightUpgradePreservesCategoryNavigation(t *testing.T) {
	dir, db := openCategoryUpgradeFixture(t, 8)
	const fields = `"q":"savedSearchId=42","queryAst":{"op":"tag","term":{"sourceName":"savedSearchVersion","tagIds":[1]}},"sort":"UploadedAsc"`
	cases := []struct{ id, before, after string }{
		{"category",
			`{"route":"/library?savedSearchId=42&q=tag%26savedSearchId%3D7#savedSearchId=3","savedSearchId":42,"savedSearchVersion":5,` + fields + `}`,
			`{"route":"/library?categoryId=42&q=tag%26savedSearchId%3D7#savedSearchId=3","categoryId":42,"categoryVersion":5,` + fields + `}`},
		{"route-only",
			`{"route":"/library/?q=?savedSearchId=7&savedSearchId=42&page=2","sort":"UploadedDesc"}`,
			`{"route":"/library/?q=?savedSearchId=7&categoryId=42&page=2","sort":"UploadedDesc"}`},
		{"encoded-keys",
			`{"route":"/library?%73avedSearchId=42&&q=%73avedSearchId=9&%2573avedSearchId=2&sa%76edSearch%49d=%34%33&%73%61%76%65%64%53%65%61%72%63%68%49%64=44&#part&%73avedSearchId=6","sort":"UploadedDesc"}`,
			`{"route":"/library?categoryId=42&&q=%73avedSearchId=9&%2573avedSearchId=2&categoryId=%34%33&categoryId=44&#part&%73avedSearchId=6","sort":"UploadedDesc"}`},
		{"fragment",
			`{"route":"/library?q=travel#x&savedSearchId=42","sort":"UploadedDesc"}`,
			`{"route":"/library?q=travel#x&savedSearchId=42","sort":"UploadedDesc"}`},
		{"unrelated-route",
			`{"route":"/collections?savedSearchId=42","sort":"UploadedDesc"}`,
			`{"route":"/collections?savedSearchId=42","sort":"UploadedDesc"}`},
	}
	for _, row := range cases {
		if _, err := db.Exec(`INSERT INTO navigation_contexts VALUES(?,?,'[3,1]','created','expires')`, row.id, row.before); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.Exec(`INSERT INTO saved_searches(id,name,query_text,query_ast_json,parser_version,validation_state)
		VALUES(42,'Travel','travel','{"op":"all"}',1,'valid');
		DELETE FROM saved_searches;
		INSERT INTO operation_results VALUES('op','digest','completed',201,'{"id":42}','created','expires');`); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	upgraded, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer upgraded.Close()
	q := dbgen.New(upgraded.Reader())
	for _, row := range cases {
		got, err := q.GetNavigationContext(ctx, row.id)
		if err != nil {
			t.Fatal(err)
		}
		var actual, want map[string]any
		if err := json.Unmarshal([]byte(got.OriginJson), &actual); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(row.after), &want); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(actual, want) || got.OrderedIdsJson != "[3,1]" || got.CreatedAt != "created" || got.ExpiresAt != "expires" {
			t.Errorf("%s context after upgrade = %+v, want origin %s with original order and timestamps", row.id, got, row.after)
		}
	}
	receipt, err := q.GetOperation(ctx, "op")
	wantReceipt := dbgen.OperationResult{OperationID: "op", RequestHash: "digest", State: "completed", HttpStatus: 201, ResultJson: `{"id":42}`, CreatedAt: "created", ExpiresAt: "expires"}
	if err != nil || receipt != wantReceipt {
		t.Fatalf("operation receipt after upgrade = %+v, %v", receipt, err)
	}
	if err := upgraded.Write(ctx, func(tx *sql.Tx) error {
		next, err := dbgen.New(tx).CreateCategory(ctx, dbgen.CreateCategoryParams{Name: "All", QueryAstJson: `{"op":"all"}`, ParserVersion: 1, ValidationState: "valid"})
		if err == nil && next.ID != 43 {
			t.Errorf("next category ID = %d, want 43", next.ID)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
