package platform

// distributionSchemaDDL is the additive Store B schema of the Automated Media
// Team distribution desk (K16 Track 4b, Seam 3). JSON columns are TEXT for
// byte-exact records; no existing table is altered.
const distributionSchemaDDL = `
CREATE TABLE IF NOT EXISTS distribution_takes (
	take_record_id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	take_source_key TEXT NOT NULL,
	source_take_id TEXT NOT NULL DEFAULT '',
	publisher_handle TEXT NOT NULL DEFAULT '',
	recorded_at TIMESTAMPTZ NOT NULL,
	duration_seconds DOUBLE PRECISION NOT NULL,
	audio_url TEXT NOT NULL,
	mime_type TEXT NOT NULL,
	sha256 CHAR(64) NOT NULL,
	transcript TEXT NOT NULL,
	title TEXT NOT NULL,
	responds_to_json TEXT NOT NULL DEFAULT '',
	rights_json TEXT NOT NULL,
	state TEXT NOT NULL CHECK (state IN ('live','deleted','yanked')),
	image_json TEXT NOT NULL DEFAULT '',
	audio_ref TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	CONSTRAINT distribution_takes_owner_source_uq UNIQUE (owner_id, take_source_key)
);

CREATE TABLE IF NOT EXISTS distribution_drafts (
	draft_id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	source_key TEXT,
	source_json TEXT NOT NULL,
	cuts_json TEXT NOT NULL,
	state TEXT NOT NULL CHECK (state IN ('draft','pending_approval','approved','publishing','published','rejected','failed')),
	version INT NOT NULL,
	version_hash CHAR(64) NOT NULL,
	forecast_claims_json TEXT NOT NULL DEFAULT '[]',
	approval_json TEXT NOT NULL DEFAULT '',
	scheduled_at TIMESTAMPTZ NULL,
	rejection_reason TEXT NOT NULL DEFAULT '',
	error TEXT NOT NULL DEFAULT '',
	created_at TIMESTAMPTZ NOT NULL,
	updated_at TIMESTAMPTZ NOT NULL,
	CONSTRAINT distribution_drafts_owner_source_uq UNIQUE (owner_id, source_key)
);
CREATE INDEX IF NOT EXISTS idx_distribution_drafts_owner_updated ON distribution_drafts (owner_id, updated_at DESC);
CREATE INDEX IF NOT EXISTS idx_distribution_drafts_due ON distribution_drafts (scheduled_at) WHERE state = 'approved';

CREATE TABLE IF NOT EXISTS distribution_approvals (
	approval_id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	draft_id TEXT NOT NULL,
	version_hash CHAR(64) NOT NULL,
	platforms_json TEXT NOT NULL,
	approved_by TEXT NOT NULL,
	auth_method TEXT NOT NULL,
	approved_at TIMESTAMPTZ NOT NULL,
	owner_act_receipt_digest CHAR(64) NOT NULL,
	owner_act_receipt_id TEXT NOT NULL,
	owner_act_nonce TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	CONSTRAINT distribution_approvals_receipt_uq UNIQUE (owner_act_receipt_digest),
	CONSTRAINT distribution_approvals_draft_version_uq UNIQUE (draft_id, version_hash)
);

CREATE TABLE IF NOT EXISTS distribution_claims (
	claim_id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	draft_id TEXT NOT NULL,
	cut_id TEXT NOT NULL DEFAULT '',
	platform TEXT NOT NULL DEFAULT '',
	metric TEXT NOT NULL DEFAULT '',
	record_json TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_distribution_claims_owner_draft ON distribution_claims (owner_id, draft_id);

CREATE TABLE IF NOT EXISTS distribution_claim_settlements (
	claim_id TEXT PRIMARY KEY,
	settlement_id TEXT NOT NULL,
	owner_id TEXT NOT NULL,
	record_json TEXT NOT NULL,
	outcome TEXT NOT NULL,
	brier DOUBLE PRECISION NULL,
	created_at TIMESTAMPTZ NOT NULL,
	CONSTRAINT distribution_claim_settlements_id_uq UNIQUE (settlement_id)
);
CREATE INDEX IF NOT EXISTS idx_distribution_settlements_owner ON distribution_claim_settlements (owner_id, created_at DESC);

CREATE TABLE IF NOT EXISTS distribution_metrics (
	metric_id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	draft_id TEXT NOT NULL,
	cut_id TEXT NOT NULL,
	platform TEXT NOT NULL,
	metric TEXT NOT NULL,
	value DOUBLE PRECISION NOT NULL,
	threshold DOUBLE PRECISION NOT NULL DEFAULT 0,
	window_start TIMESTAMPTZ NULL,
	window_end TIMESTAMPTZ NOT NULL,
	window_complete BOOLEAN NOT NULL DEFAULT FALSE,
	provenance_source TEXT NOT NULL,
	provenance_ref TEXT NOT NULL,
	fetched_at TIMESTAMPTZ NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	CONSTRAINT distribution_metrics_reading_uq UNIQUE (owner_id, draft_id, cut_id, metric, window_end, provenance_source, provenance_ref)
);
CREATE INDEX IF NOT EXISTS idx_distribution_metrics_owner_draft ON distribution_metrics (owner_id, draft_id, fetched_at);

CREATE TABLE IF NOT EXISTS distribution_lessons (
	lesson_id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	draft_id TEXT NOT NULL,
	cut_id TEXT NOT NULL,
	platform TEXT NOT NULL,
	claim_id TEXT NOT NULL,
	metric TEXT NOT NULL,
	outcome TEXT NOT NULL,
	value DOUBLE PRECISION NOT NULL DEFAULT 0,
	threshold DOUBLE PRECISION NOT NULL DEFAULT 0,
	brier DOUBLE PRECISION NULL,
	text TEXT NOT NULL,
	evidence_json TEXT NOT NULL DEFAULT '[]',
	created_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_distribution_lessons_owner_draft ON distribution_lessons (owner_id, draft_id, created_at DESC);

CREATE TABLE IF NOT EXISTS distribution_cards (
	digest CHAR(64) PRIMARY KEY,
	draft_id TEXT NOT NULL,
	cut_id TEXT NOT NULL,
	bytes BIGINT NOT NULL,
	width INT NOT NULL,
	height INT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL
);
`
