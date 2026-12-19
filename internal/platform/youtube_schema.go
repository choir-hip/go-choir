package platform

// youtubeSchemaDDL is the additive Store B schema of the Shows "Connect
// YouTube" grant (internal/youtubeoauth). Every table is keyed by owner_id so
// an account deletion and the unproved-account purge can find all of it.
//
//   - youtube_oauth_states: one connect transaction (state hash, sealed PKCE
//     verifier, hash of the session binding, return target, expiry);
//   - youtube_completions: the single-use staged handle (sealed refresh token,
//     channel identity) awaiting redemption by the same owner and session;
//   - youtube_grants: one row per owner. It holds the monotonic grant_epoch and,
//     while active, the sealed refresh token and the day-30 expiry. A
//     disconnect keeps only the epoch counter (state 'revoked', no credential);
//   - youtube_cache: provider rows scoped to (owner, grant_epoch) with a hard
//     expires_at = fetched_at + 30 days;
//   - youtube_cleanup_receipts: a non-content record that a purge ran and was
//     verified (or must be retried).
const youtubeSchemaDDL = `
CREATE TABLE IF NOT EXISTS youtube_oauth_states (
	state_hash TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	session_binding_hash TEXT NOT NULL,
	return_target TEXT NOT NULL,
	client_state TEXT NOT NULL DEFAULT '',
	verifier_nonce BYTEA NOT NULL,
	verifier_ciphertext BYTEA NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	consumed_at TIMESTAMPTZ NULL
);
ALTER TABLE youtube_oauth_states ADD COLUMN IF NOT EXISTS client_state TEXT NOT NULL DEFAULT '';
CREATE INDEX IF NOT EXISTS idx_youtube_oauth_states_owner ON youtube_oauth_states (owner_id);
CREATE INDEX IF NOT EXISTS idx_youtube_oauth_states_expires ON youtube_oauth_states (expires_at);

CREATE TABLE IF NOT EXISTS youtube_completions (
	handle_hash TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	session_binding_hash TEXT NOT NULL,
	refresh_nonce BYTEA NOT NULL,
	refresh_ciphertext BYTEA NOT NULL,
	channel_id TEXT NOT NULL,
	channel_title TEXT NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_youtube_completions_owner ON youtube_completions (owner_id);

CREATE TABLE IF NOT EXISTS youtube_grants (
	owner_id TEXT PRIMARY KEY,
	grant_epoch BIGINT NOT NULL,
	state TEXT NOT NULL CHECK (state IN ('active','revoked')),
	refresh_nonce BYTEA NULL,
	refresh_ciphertext BYTEA NULL,
	channel_id TEXT NOT NULL DEFAULT '',
	channel_title TEXT NOT NULL DEFAULT '',
	connected_at TIMESTAMPTZ NULL,
	last_provider_read_at TIMESTAMPTZ NULL,
	expires_at TIMESTAMPTZ NULL,
	updated_at TIMESTAMPTZ NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_youtube_grants_expires ON youtube_grants (expires_at) WHERE state = 'active';

CREATE TABLE IF NOT EXISTS youtube_cache (
	owner_id TEXT NOT NULL,
	grant_epoch BIGINT NOT NULL,
	cache_key TEXT NOT NULL,
	body TEXT NOT NULL,
	fetched_at TIMESTAMPTZ NOT NULL,
	expires_at TIMESTAMPTZ NOT NULL,
	PRIMARY KEY (owner_id, grant_epoch, cache_key)
);
CREATE INDEX IF NOT EXISTS idx_youtube_cache_expires ON youtube_cache (expires_at);

CREATE TABLE IF NOT EXISTS youtube_cleanup_receipts (
	receipt_id TEXT PRIMARY KEY,
	owner_id TEXT NOT NULL,
	grant_epoch BIGINT NOT NULL,
	reason TEXT NOT NULL,
	upstream_revoked BOOLEAN NOT NULL,
	created_at TIMESTAMPTZ NOT NULL,
	verified_at TIMESTAMPTZ NULL
);
CREATE INDEX IF NOT EXISTS idx_youtube_cleanup_receipts_owner ON youtube_cleanup_receipts (owner_id);
`

// youtubeTables are the tables that name an owner, in deletion order.
var youtubeTables = []string{"youtube_cache", "youtube_oauth_states", "youtube_completions", "youtube_cleanup_receipts", "youtube_grants"}
