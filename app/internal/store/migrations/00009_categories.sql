-- +goose Up
ALTER TABLE saved_searches RENAME TO categories;

UPDATE navigation_contexts
SET origin_json=json_remove(
    json_insert(origin_json,'$.categoryId',json_extract(origin_json,'$.savedSearchId')),
    '$.savedSearchId')
WHERE json_type(origin_json,'$.savedSearchId') IS NOT NULL;

UPDATE navigation_contexts
SET origin_json=json_remove(
    json_insert(origin_json,'$.categoryVersion',json_extract(origin_json,'$.savedSearchVersion')),
    '$.savedSearchVersion')
WHERE json_type(origin_json,'$.savedSearchVersion') IS NOT NULL;

-- Split library queries at literal '&', keeping the spelling and order of each
-- parameter. A key can mix literal characters and percent escapes.
WITH RECURSIVE routes AS (
    SELECT id, json_extract(origin_json,'$.route') AS route FROM navigation_contexts
), library_queries AS (
    SELECT id, substr(route,1,instr(route,'?')) AS path,
           substr(route,instr(route,'?')+1) AS tail
    FROM routes WHERE substr(route,1,instr(route,'?')) IN ('/library?','/library/?')
), parts AS (
    SELECT id, path, substr(tail,1,instr(tail || '#','#')-1) AS query_string,
           substr(tail,instr(tail || '#','#')) AS fragment
    FROM library_queries
), parameters AS (
    SELECT parts.id, p.key AS position, p.value AS parameter, instr(p.value || '=','=') AS separator
    FROM parts, json_each('[' || replace(json_quote(query_string),'&','","') || ']') AS p
    WHERE instr(query_string,'savedSearchId')>0 OR instr(query_string,'%')>0
), match_key(id,position,raw,expected) AS (
    SELECT id, position, substr(parameter,1,separator-1), 'savedSearchId'
    FROM parameters WHERE separator-1 BETWEEN length('savedSearchId') AND 3*length('savedSearchId')
    UNION ALL
    SELECT id, position, substr(raw,CASE substr(raw,1,1) WHEN '%' THEN 4 ELSE 2 END), substr(expected,2)
    FROM match_key WHERE expected <> '' AND
        (substr(raw,1,1)=substr(expected,1,1) OR substr(raw,1,3)='%' || hex(substr(expected,1,1)))
), matches AS (
    SELECT id, position FROM match_key WHERE raw='' AND expected=''
), ordered_parameters AS (
    SELECT p.id, m.position AS matched,
           CASE WHEN m.id IS NULL THEN p.parameter ELSE 'categoryId' || substr(p.parameter,p.separator) END AS parameter
    FROM parameters p LEFT JOIN matches m ON m.id=p.id AND m.position=p.position
    ORDER BY p.id, p.position
), renamed_queries AS (
    SELECT id, group_concat(parameter,'&') AS query_string
    FROM ordered_parameters GROUP BY id HAVING count(matched)>0
), category_routes AS (
    SELECT parts.id, path || renamed_queries.query_string || fragment AS route
    FROM parts JOIN renamed_queries USING(id)
)
UPDATE navigation_contexts
SET origin_json=json_set(origin_json,'$.route',
    (SELECT route FROM category_routes WHERE id=navigation_contexts.id))
WHERE id IN (SELECT id FROM category_routes);

UPDATE library_meta SET schema_version=9 WHERE singleton=1;
PRAGMA user_version=9;
