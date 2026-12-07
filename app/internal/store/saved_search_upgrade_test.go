package store

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"

	"github.com/mikd1/tag-files/app/internal/store/dbgen"
	"github.com/pressly/goose/v3"
)

func TestSchemaSevenUpgradePreservesCategoryMetadataAndAllocatedIDs(t *testing.T) {
	dir := t.TempDir()
	db, err := sql.Open("sqlite3", dsn(filepath.Join(dir, "library.sqlite"), false))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	files, err := fs.Sub(migrationFiles, "migrations")
	if err != nil {
		t.Fatal(err)
	}
	p, err := goose.NewProvider(goose.DialectSQLite3, db, files)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.UpTo(ctx, 7); err != nil {
		t.Fatal(err)
	}

	const ast = `{"op":"tag","term":{"sourceName":"travel","tagIds":[14]}}`
	_, err = db.Exec(`ALTER TABLE saved_searches ADD COLUMN annotation TEXT;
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
	got, err := dbgen.New(upgraded.Reader()).GetSavedSearch(ctx, 21)
	want := dbgen.SavedSearch{ID: 21, Name: "Travel", QueryText: "travel", QueryAstJson: ast, ParserVersion: 1, MediaKind: sql.NullString{String: "Audio", Valid: true}, ValidationState: "valid", Version: 5}
	if err != nil || got != want {
		t.Fatalf("saved search after upgrade = %+v, %v", got, err)
	}
	var extraColumns int
	if err := upgraded.Reader().QueryRow("SELECT count(*) FROM pragma_table_info('saved_searches') WHERE name='annotation'").Scan(&extraColumns); err != nil || extraColumns != 0 {
		t.Fatalf("unexpected category columns: %d, %v", extraColumns, err)
	}
	if err := upgraded.Write(ctx, func(tx *sql.Tx) error {
		next, err := dbgen.New(tx).CreateSavedSearch(ctx, dbgen.CreateSavedSearchParams{Name: "All", QueryAstJson: `{"op":"all"}`, ParserVersion: 1, ValidationState: "valid"})
		if err == nil && next.ID != 91 {
			t.Fatalf("next category ID = %d, want 91", next.ID)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
}
