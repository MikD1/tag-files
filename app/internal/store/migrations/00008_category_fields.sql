-- +goose Up
CREATE TABLE saved_searches_v8 (
    id INTEGER PRIMARY KEY AUTOINCREMENT CHECK (id BETWEEN 1 AND 9007199254740991),
    name TEXT NOT NULL,
    query_text TEXT NOT NULL,
    query_ast_json TEXT NOT NULL CHECK (json_valid(query_ast_json)),
    parser_version INTEGER NOT NULL,
    media_kind TEXT CHECK (media_kind IN ('Unknown','Text','Image','Video','Audio')),
    validation_state TEXT NOT NULL CHECK (validation_state IN ('valid','unresolved','needs_review')),
    version INTEGER NOT NULL DEFAULT 1 CHECK (version > 0)
);

INSERT INTO saved_searches_v8 (id,name,query_text,query_ast_json,parser_version,media_kind,validation_state,version)
SELECT id,name,query_text,query_ast_json,parser_version,media_kind,validation_state,version FROM saved_searches;

-- Deleted IDs can still appear in saved URLs. Carry forward the highest
-- allocated ID even when the category table is empty.
DELETE FROM sqlite_sequence WHERE name='saved_searches_v8';
INSERT INTO sqlite_sequence (name,seq)
SELECT 'saved_searches_v8',seq FROM sqlite_sequence WHERE name='saved_searches';

DROP TABLE saved_searches;
ALTER TABLE saved_searches_v8 RENAME TO saved_searches;
UPDATE library_meta SET schema_version=8 WHERE singleton=1;
PRAGMA user_version=8;
