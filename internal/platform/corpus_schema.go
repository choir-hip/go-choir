package platform

// corpusSchemaDDL holds Store B (the Autopaper object graph and its
// publication tables) as one clean PostgreSQL schema for the `graph`
// database. Types follow the data-system build sheet (decision 5): TEXT,
// BIGINT, BYTEA, TIMESTAMPTZ. JSON is stored as TEXT, byte-exact: objects
// carry hashes and signatures computed over those bytes, so JSONB (which
// rewrites key order and whitespace) is not used. A query that filters by a
// JSON path casts in the query (metadata::jsonb).
//
// og_objects.canonical_id is COLLATE "C": the capture backfill and the
// keyset pages compare it as a byte-ordered prefix range
// (canonical_id >= 'obj:choir.web_capture:' AND canonical_id < '...;'), which
// a locale collation does not honour.
//
// The retrieval tables (og_lookup_keys, proj_capture_index,
// proj_capture_terms) and the two retrieval indexes are created by
// MigrateRetrieval (retrieval_schema.go), not here: they are rebuilt from
// og_objects and are switched on once live.
const corpusSchemaDDL = `
CREATE TABLE IF NOT EXISTS publication_transclusions (
	transclusion_id TEXT PRIMARY KEY,
	publication_version_id TEXT NOT NULL,
	source_entity_id TEXT NOT NULL,
	host_selector_json TEXT NOT NULL DEFAULT '{}',
	source_selector_json TEXT NOT NULL DEFAULT '{}',
	relation_type TEXT NOT NULL DEFAULT '',
	default_display_mode TEXT NOT NULL DEFAULT '',
	snapshot_text TEXT NOT NULL DEFAULT '',
	content_hash TEXT NOT NULL DEFAULT '',
	access_policy_json TEXT NOT NULL DEFAULT '{}',
	export_policy_json TEXT NOT NULL DEFAULT '{}',
	entity_json TEXT NOT NULL DEFAULT '{}',
	created_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS publication_version_proposals (
	proposal_id TEXT PRIMARY KEY,
	publication_id TEXT NOT NULL,
	publication_version_id TEXT NOT NULL,
	source_owner_id TEXT NOT NULL,
	submitter_id TEXT NOT NULL,
	submitter_doc_id TEXT NOT NULL,
	submitter_revision_id TEXT NOT NULL,
	submitter_revision_hash TEXT NOT NULL,
	content_hash TEXT NOT NULL,
	projection_hash TEXT NOT NULL,
	artifact_manifest_id TEXT NOT NULL,
	title TEXT NOT NULL,
	transclusions_json TEXT NOT NULL DEFAULT '[]',
	citations_json TEXT NOT NULL DEFAULT '[]',
	state TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS proposal_delivery_records (
	delivery_id TEXT PRIMARY KEY,
	proposal_id TEXT NOT NULL,
	target_owner_id TEXT NOT NULL,
	target_kind TEXT NOT NULL,
	target_id TEXT NOT NULL,
	delivery_state TEXT NOT NULL,
	delivery_ref TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL
);

CREATE TABLE IF NOT EXISTS platform_texture_documents (
	doc_id TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	title TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (doc_id)
);

CREATE TABLE IF NOT EXISTS platform_texture_revisions (
	revision_id TEXT NOT NULL,
	doc_id TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	parent_revision_id TEXT NOT NULL DEFAULT '',
	author_kind TEXT NOT NULL DEFAULT '',
	author_label TEXT NOT NULL DEFAULT '',
	content TEXT NOT NULL,
	body_doc TEXT NOT NULL DEFAULT '',
	source_entities TEXT NOT NULL DEFAULT '',
	citations TEXT NOT NULL DEFAULT '[]',
	metadata TEXT NOT NULL DEFAULT '{}',
	created_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (revision_id)
);
CREATE INDEX IF NOT EXISTS idx_platform_texture_revisions_doc ON platform_texture_revisions(doc_id, created_at);

CREATE TABLE IF NOT EXISTS og_objects (
	canonical_id  TEXT COLLATE "C" NOT NULL PRIMARY KEY,
	object_kind   TEXT NOT NULL,
	owner_id      TEXT NOT NULL,
	computer_id   TEXT NOT NULL DEFAULT '',
	version_id    TEXT NOT NULL DEFAULT '',
	content_hash  TEXT NOT NULL,
	body          BYTEA,
	body_ref      TEXT NOT NULL DEFAULT '',
	body_size     BIGINT NOT NULL DEFAULT 0,
	metadata      TEXT NOT NULL,
	created_at    TIMESTAMPTZ NOT NULL,
	updated_at    TIMESTAMPTZ NOT NULL,
	tombstone     BOOLEAN NOT NULL DEFAULT FALSE,
	superseded_by TEXT NOT NULL DEFAULT ''
);
-- Immutable version of the publication clock projection. New parsing
-- semantics require a new function and index name. Explicit ISO date and
-- offset only. Preserve nanoseconds outside the microsecond PostgreSQL cast.
-- Unreadable metadata is located by creation time for Go to reject.
CREATE OR REPLACE FUNCTION paper_publication_epoch_v3(meta text, created timestamptz)
RETURNS numeric LANGUAGE plpgsql IMMUTABLE STRICT SET search_path = pg_catalog AS $clock$
DECLARE
    stamp text;
    parts text[];
    day date;
    zone_seconds integer := 0;
BEGIN
    -- encoding/json matches folded field names and keeps the last
    -- non-null string. Use ordinality even for duplicate keys.
    -- PostgreSQL cannot materialize NUL or lone surrogates as text.
    -- Neither they nor valid surrogate pairs can occur in a clock key,
    -- timestamp or trim space. Substitute only in this lookup copy, keeping
    -- escape lengths and backslashes intact even inside escaped literals.
    IF strpos(meta, '\u') > 0 THEN
        meta := regexp_replace(meta, '\\u(0000|[dD][89a-fA-F][0-9a-fA-F]{2})', '\\ufffd', 'g');
    END IF;
    SELECT v #>> '{}' INTO stamp FROM json_each(meta::json) WITH ORDINALITY AS kv(k,v,n)
      WHERE translate(k,'ABCDEFGHIJKLMNOPQRSTUVWXYZſ','abcdefghijklmnopqrstuvwxyzs') = 'published_at'
        AND json_typeof(v) = 'string' ORDER BY n DESC LIMIT 1;
    -- The Unicode White_Space set used by strings.TrimSpace.
    stamp := btrim(stamp, U&'\0009\000A\000B\000C\000D\0020\0085\00A0\1680\2000\2001\2002\2003\2004\2005\2006\2007\2008\2009\200A\2028\2029\202F\205F\3000');
    parts := regexp_match(stamp,
      '^([0-9]{4})-([0-9]{2})-([0-9]{2})T([0-9]{1,2}):([0-9]{2}):([0-9]{2})([.,][0-9]+){0,1}(Z|[+-][0-9]{2}:[0-9]{2})$');
    IF parts IS NULL OR parts[4]::int>23 OR parts[5]::int>59 OR parts[6]::int>59 THEN
        RETURN extract(epoch FROM created);
    END IF;
    IF parts[8] <> 'Z' THEN
        -- Match time.Parse, including its accepted offset endpoints.
        IF substr(parts[8],2,2)::int>24 OR right(parts[8],2)::int>60 THEN
            RETURN extract(epoch FROM created);
        END IF;
        zone_seconds := (substr(parts[8],2,2)::int*3600 + right(parts[8],2)::int*60)
                        * CASE left(parts[8],1) WHEN '-' THEN -1 ELSE 1 END;
    END IF;
    day := make_date(CASE parts[1] WHEN '0000' THEN -1 ELSE parts[1]::int END,
                     parts[2]::int,parts[3]::int);
    RETURN (day - DATE '1970-01-01')::bigint*86400 + parts[4]::int*3600
        + parts[5]::int*60 + parts[6]::int - zone_seconds
        + ('0.' || left(coalesce(substr(parts[7],2),''),9))::numeric;
EXCEPTION WHEN data_exception THEN
    RETURN extract(epoch FROM created);
END;
$clock$;

CREATE INDEX IF NOT EXISTS idx_og_objects_kind_owner ON og_objects(object_kind, owner_id);
CREATE INDEX IF NOT EXISTS idx_og_objects_updated ON og_objects(updated_at);
CREATE INDEX IF NOT EXISTS idx_og_objects_capture_content_blob
	ON og_objects ((substring(metadata FROM '"content_blob_id"[[:space:]]*:[[:space:]]*"(sha256:[0-9a-f]{64})"')))
	WHERE object_kind = 'choir.web_capture' AND tombstone = FALSE;
CREATE INDEX IF NOT EXISTS idx_og_objects_capture_extracted_text_blob
	ON og_objects ((substring(metadata FROM '"extracted_text_blob_id"[[:space:]]*:[[:space:]]*"(sha256:[0-9a-f]{64})"')))
	WHERE object_kind = 'choir.web_capture' AND tombstone = FALSE;
CREATE INDEX IF NOT EXISTS idx_og_objects_capture_blocks_blob
	ON og_objects ((substring(metadata FROM '"blocks_blob_id"[[:space:]]*:[[:space:]]*"(sha256:[0-9a-f]{64})"')))
	WHERE object_kind = 'choir.web_capture' AND tombstone = FALSE;

CREATE TABLE IF NOT EXISTS og_edges (
	edge_id    TEXT NOT NULL PRIMARY KEY,
	from_id    TEXT NOT NULL,
	to_id      TEXT NOT NULL,
	kind       TEXT NOT NULL,
	metadata   TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	tombstone  BOOLEAN NOT NULL DEFAULT FALSE
);
CREATE INDEX IF NOT EXISTS idx_og_edges_from ON og_edges(from_id);
CREATE INDEX IF NOT EXISTS idx_og_edges_to ON og_edges(to_id);
`
