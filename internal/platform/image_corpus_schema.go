package platform

const imageCorpusSchemaDDL = `
CREATE TABLE IF NOT EXISTS image_corpus_items (
    image_id TEXT PRIMARY KEY,
    sha256 TEXT NOT NULL UNIQUE,
    rights TEXT NOT NULL CHECK (rights IN ('cc0','cc-by','generated','owner-uploaded','source-licensed')),
    attribution_text TEXT NOT NULL CHECK (length(btrim(attribution_text)) > 0),
    license_name TEXT NOT NULL DEFAULT '',
    license_url TEXT NOT NULL DEFAULT '',
    creator TEXT NOT NULL DEFAULT '',
    source_url TEXT NOT NULL DEFAULT '',
    source_kind TEXT NOT NULL,
    ai_generated BOOLEAN NOT NULL DEFAULT FALSE,
    disclosure TEXT NOT NULL DEFAULT '',
    provider TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    prompt_sha256 TEXT NOT NULL DEFAULT '',
    width INT NOT NULL,
    height INT NOT NULL,
    mime TEXT NOT NULL,
    bytes BIGINT NOT NULL,
    variants_json TEXT NOT NULL,
    alt_text TEXT NOT NULL DEFAULT '',
    caption TEXT NOT NULL DEFAULT '',
    index_text TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    tombstone BOOLEAN NOT NULL DEFAULT FALSE
);

CREATE INDEX IF NOT EXISTS idx_image_corpus_rights ON image_corpus_items(rights) WHERE NOT tombstone;

CREATE TABLE IF NOT EXISTS image_attachments (
    subject_kind TEXT NOT NULL,
    subject_id TEXT NOT NULL,
    image_id TEXT REFERENCES image_corpus_items(image_id),
    variant TEXT NOT NULL DEFAULT 'web',
    alt_text TEXT NOT NULL DEFAULT '',
    provenance_json TEXT NOT NULL DEFAULT '{}',
    match_score DOUBLE PRECISION,
    status TEXT NOT NULL CHECK (status IN ('ready','pending','failed')),
    error TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (subject_kind, subject_id),
    CHECK (status <> 'ready' OR image_id IS NOT NULL)
);

-- A story version's collection of real pictures (story_media.go). Rights,
-- credit and withdrawal are read from image_corpus_items, never copied.
CREATE TABLE IF NOT EXISTS story_media_candidates (
    publication_version_id TEXT NOT NULL,
    image_id TEXT NOT NULL REFERENCES image_corpus_items(image_id),
    rank INT NOT NULL,
    source_kind TEXT NOT NULL,
    wikidata_id TEXT NOT NULL DEFAULT '',
    caption TEXT NOT NULL DEFAULT '',
    label TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    PRIMARY KEY (publication_version_id, image_id)
);
`

// Corpusd creates the table before serving images. The vector worker builds
// and repairs the HNSW index separately, while corpusd serves requests.
const imageCorpusVectorTableDDL = `
CREATE TABLE IF NOT EXISTS vec_image_corpus (
    image_id TEXT PRIMARY KEY REFERENCES image_corpus_items(image_id),
    text_sha TEXT NOT NULL,
    model TEXT NOT NULL,
    embedding halfvec(256),
    refused TEXT NOT NULL DEFAULT '',
    embedded_on DATE NOT NULL DEFAULT CURRENT_DATE
);
`
