-- +goose Up
ALTER TABLE collections ADD COLUMN parent_id INTEGER REFERENCES collections(id);
CREATE INDEX collections_parent ON collections(parent_id);

-- Only collection create receipts contain a resource with an item count.
-- Their original destinations were all at the top level.
UPDATE operation_results
SET result_json=json_insert(result_json,'$.body.resource.parentId',NULL)
WHERE http_status=201 AND json_type(result_json,'$.body.resource.itemCount')='integer';

UPDATE library_meta SET schema_version=10 WHERE singleton=1;
PRAGMA user_version=10;
