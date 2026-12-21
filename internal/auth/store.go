package auth

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"
)

// Store wraps a SQLite database connection and provides auth persistence for
// users, WebAuthn credentials, challenge/session state, and refresh/session
// records needed by later auth features.
type Store struct {
	db *sql.DB
}

// Schema DDL — all tables needed for Mission 2 Milestone 1 auth.
const schemaDDL = `
CREATE TABLE IF NOT EXISTS users (
	id         TEXT PRIMARY KEY,
	email      TEXT UNIQUE NOT NULL,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS credentials (
	id              TEXT PRIMARY KEY,
	user_id         TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	public_key      BLOB    NOT NULL,
	attestation_type TEXT   NOT NULL,
	transport       TEXT    NOT NULL,
	sign_count      INTEGER NOT NULL DEFAULT 0,
	aaguid          BLOB    NOT NULL,
	flags           TEXT    NOT NULL DEFAULT '{}',
	name            TEXT    NOT NULL DEFAULT '',
	prf_capable     INTEGER NOT NULL DEFAULT 0,
	prf_salt        BLOB,
	created_at      DATETIME NOT NULL,
	last_used_at    DATETIME
);


CREATE TABLE IF NOT EXISTS challenge_state (
	id                 TEXT PRIMARY KEY,
	user_id            TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	challenge          TEXT    NOT NULL,
	type               TEXT    NOT NULL CHECK(type IN ('registration', 'login')),
	allowed_credentials TEXT,
	webauthn_session_data TEXT,
	source             TEXT    NOT NULL DEFAULT 'register',
	created_at         DATETIME NOT NULL,
	expires_at         DATETIME NOT NULL
);

-- A registration whose address was proved and whose passkey is not yet made
-- (register_proof.go). The account does not exist: the users row, the
-- credential and email_verified_at are written together at register/finish.
CREATE TABLE IF NOT EXISTS pending_registrations (
	challenge    TEXT PRIMARY KEY,
	email        TEXT NOT NULL,
	user_id      TEXT NOT NULL,
	session_data TEXT NOT NULL,
	created_at   DATETIME NOT NULL,
	expires_at   DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS refresh_sessions (
	id           TEXT PRIMARY KEY,
	user_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	token_hash   TEXT    NOT NULL,
	created_at   DATETIME NOT NULL,
	expires_at   DATETIME NOT NULL,
	rotated_from TEXT,
	device_info  TEXT,
	last_used_at DATETIME,
	auth_method  TEXT NOT NULL DEFAULT 'passkey'
);

CREATE INDEX IF NOT EXISTS idx_credentials_user_id ON credentials(user_id);
CREATE INDEX IF NOT EXISTS idx_challenge_state_user_id ON challenge_state(user_id);
CREATE INDEX IF NOT EXISTS idx_challenge_state_expires_at ON challenge_state(expires_at);
CREATE INDEX IF NOT EXISTS idx_refresh_sessions_user_id ON refresh_sessions(user_id);
CREATE INDEX IF NOT EXISTS idx_refresh_sessions_expires_at ON refresh_sessions(expires_at);
CREATE INDEX IF NOT EXISTS idx_refresh_sessions_token_hash ON refresh_sessions(token_hash);

CREATE TABLE IF NOT EXISTS desktop_exchange_codes (
	code        TEXT PRIMARY KEY,
	user_id     TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	access_token  TEXT  NOT NULL,
	refresh_token TEXT  NOT NULL,
	created_at  DATETIME NOT NULL,
	expires_at  DATETIME NOT NULL,
	auth_method TEXT NOT NULL DEFAULT 'passkey',
	not_after DATETIME
);
CREATE INDEX IF NOT EXISTS idx_desktop_exchange_expires_at ON desktop_exchange_codes(expires_at);

CREATE TABLE IF NOT EXISTS client_exchange_codes (
	code           TEXT PRIMARY KEY,
	user_id        TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	client_id      TEXT    NOT NULL,
	redirect_uri   TEXT    NOT NULL,
	code_challenge TEXT    NOT NULL,
	created_at     DATETIME NOT NULL,
	expires_at     DATETIME NOT NULL,
	auth_method    TEXT NOT NULL DEFAULT 'passkey',
	not_after      DATETIME
);
CREATE INDEX IF NOT EXISTS idx_client_exchange_expires_at ON client_exchange_codes(expires_at);

CREATE TABLE IF NOT EXISTS api_keys (
	id           TEXT PRIMARY KEY,
	user_id      TEXT    NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	key_hash     TEXT    NOT NULL,
	label        TEXT    NOT NULL,
	scopes       TEXT    NOT NULL DEFAULT '[]',
	computer_id  TEXT,
	created_at   DATETIME NOT NULL,
	expires_at   DATETIME,
	last_used_at DATETIME,
	revoked_at   DATETIME
);
CREATE INDEX IF NOT EXISTS idx_api_keys_user_id ON api_keys(user_id);
CREATE INDEX IF NOT EXISTS idx_api_keys_key_hash ON api_keys(key_hash);
CREATE INDEX IF NOT EXISTS idx_api_keys_expires_at ON api_keys(expires_at);

CREATE TABLE IF NOT EXISTS recovery_tokens (
	id          TEXT PRIMARY KEY,
	user_id     TEXT,
	email       TEXT    NOT NULL,
	email_hash  TEXT    NOT NULL,
	ip_hash     TEXT    NOT NULL,
	token_hash  TEXT    NOT NULL,
	created_at  DATETIME NOT NULL,
	expires_at  DATETIME NOT NULL,
	used_at     DATETIME
);
CREATE INDEX IF NOT EXISTS idx_recovery_tokens_email_hash ON recovery_tokens(email_hash);
CREATE INDEX IF NOT EXISTS idx_recovery_tokens_ip_hash ON recovery_tokens(ip_hash);
CREATE INDEX IF NOT EXISTS idx_recovery_tokens_token_hash ON recovery_tokens(token_hash);
CREATE INDEX IF NOT EXISTS idx_recovery_tokens_expires_at ON recovery_tokens(expires_at);
CREATE INDEX IF NOT EXISTS idx_recovery_tokens_user_id ON recovery_tokens(user_id);

-- The sign-up waitlist (L4-03, registration_cap.go): emails refused while
-- the host had no room for another computer. Additive; nothing else reads it.
CREATE TABLE IF NOT EXISTS registration_waitlist (
	email         TEXT PRIMARY KEY,
	created_at    DATETIME NOT NULL,
	last_seen_at  DATETIME NOT NULL,
	attempts      INTEGER NOT NULL DEFAULT 1
);

-- Email sign-in (docs/design/email-sign-in-2026-10-31.md, email_signin.go).
-- One row per begin, known address or not. Codes and link tokens are stored
-- only as hashes; expired rows are the rate-limit history and are swept
-- after 24 hours.
CREATE TABLE IF NOT EXISTS email_signin_attempts (
	id                 TEXT PRIMARY KEY,
	user_id            TEXT REFERENCES users(id) ON DELETE CASCADE,
	purpose            TEXT NOT NULL DEFAULT 'sign_in',
	email_hash         TEXT NOT NULL,
	code_hash          TEXT NOT NULL,
	link_token_hash    TEXT NOT NULL,
	cookie_hash        TEXT NOT NULL,
	ip_hash            TEXT NOT NULL,
	user_agent_summary TEXT NOT NULL DEFAULT '',
	created_at         DATETIME NOT NULL,
	expires_at         DATETIME NOT NULL,
	attempts           INTEGER NOT NULL DEFAULT 0,
	sent               INTEGER NOT NULL DEFAULT 0,
	consumed_at        DATETIME
);
CREATE INDEX IF NOT EXISTS idx_email_signin_email_hash ON email_signin_attempts(email_hash, created_at);
CREATE INDEX IF NOT EXISTS idx_email_signin_ip_hash ON email_signin_attempts(ip_hash, created_at);
CREATE INDEX IF NOT EXISTS idx_email_signin_link_token ON email_signin_attempts(link_token_hash);
CREATE INDEX IF NOT EXISTS idx_email_signin_user ON email_signin_attempts(user_id);

-- Device authorization for choir login (docs/design/cli-agent-onboarding-
-- 2026-11-03.md). Codes are stored only as hashes; a row yields at most one
-- key; rows are swept after 24 hours.
CREATE TABLE IF NOT EXISTS device_authorizations (
	id                 TEXT PRIMARY KEY,
	device_code_hash   TEXT NOT NULL UNIQUE,
	user_code_hash     TEXT NOT NULL,
	label              TEXT NOT NULL DEFAULT '',
	user_agent_summary TEXT NOT NULL DEFAULT '',
	place_summary      TEXT NOT NULL DEFAULT '',
	ip_hash            TEXT NOT NULL,
	created_at         DATETIME NOT NULL,
	expires_at         DATETIME NOT NULL,
	status             TEXT NOT NULL DEFAULT 'pending',
	user_id            TEXT REFERENCES users(id) ON DELETE CASCADE,
	decided_at         DATETIME,
	consumed_at        DATETIME,
	api_key_id         TEXT,
	last_poll_at       DATETIME
);
CREATE INDEX IF NOT EXISTS idx_device_auth_user_code ON device_authorizations(user_code_hash, created_at);
CREATE UNIQUE INDEX IF NOT EXISTS idx_device_auth_user_code_pending ON device_authorizations(user_code_hash) WHERE status = 'pending';
CREATE INDEX IF NOT EXISTS idx_device_auth_ip ON device_authorizations(ip_hash, created_at);

CREATE TABLE IF NOT EXISTS owner_root_keys (
	owner_id   TEXT PRIMARY KEY,
	created_at DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS owner_root_key_wraps (
	id            INTEGER PRIMARY KEY AUTOINCREMENT,
	owner_id      TEXT NOT NULL,
	credential_id BLOB NOT NULL,
	protector     TEXT NOT NULL DEFAULT 'passkey_prf',
	prf_salt      BLOB NOT NULL,
	wrapped_root  BLOB NOT NULL,
	created_at    DATETIME NOT NULL,
	UNIQUE(owner_id, credential_id)
);
CREATE INDEX IF NOT EXISTS idx_owner_root_key_wraps_owner_id ON owner_root_key_wraps(owner_id);

-- Account switcher (docs/design/account-switcher-2026-11-09.md): one browser's
-- signed-in accounts. handle_hash is the SHA-256 of the opaque choir_accounts
-- cookie value; the cookie itself is never stored.
CREATE TABLE IF NOT EXISTS account_set (
	id             TEXT PRIMARY KEY,
	handle_hash    TEXT NOT NULL UNIQUE,
	active_user_id TEXT NOT NULL DEFAULT '',
	created_at     DATETIME NOT NULL,
	last_used_at   DATETIME NOT NULL
);

CREATE TABLE IF NOT EXISTS account_set_member (
	set_id             TEXT NOT NULL REFERENCES account_set(id) ON DELETE CASCADE,
	user_id            TEXT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
	refresh_session_id TEXT NOT NULL,
	added_at           DATETIME NOT NULL,
	UNIQUE(set_id, user_id)
);
CREATE INDEX IF NOT EXISTS idx_account_set_member_session ON account_set_member(refresh_session_id);
CREATE INDEX IF NOT EXISTS idx_account_set_member_user ON account_set_member(user_id);
`

// schemaMigrations contains DDL statements that add columns to existing tables
// when the schema has evolved since the initial creation. These are run after
// the main DDL and are safe to repeat (they silently no-op if the column
// already exists due to the OR IGNORE / error-handling approach).
var schemaMigrations = []string{
	// Which route made a recovery link: '' is /auth/recovery/request, 'register' is /auth/register/mail. Each route
	// supersedes and looks for only its own links, so one cannot invalidate or suppress the other's.
	`ALTER TABLE recovery_tokens ADD COLUMN source TEXT NOT NULL DEFAULT ''`,
	// Added webauthn_session_data column for storing serialized SessionData
	// needed by the finish handlers.
	`ALTER TABLE challenge_state ADD COLUMN webauthn_session_data TEXT`,
	// Where a registration challenge came from (ChallengeSourceRegister or
	// ChallengeSourceRecovery); rows begun before this column read as register.
	`ALTER TABLE challenge_state ADD COLUMN source TEXT NOT NULL DEFAULT 'register'`,
	// Added flags column for storing WebAuthn CredentialFlags (backup_eligible,
	// backup_state, user_present, user_verified) needed for re-login verification.
	`ALTER TABLE credentials ADD COLUMN flags TEXT NOT NULL DEFAULT '{}'`,
	// M7: Added name column for user-facing credential labels (multi-device).
	`ALTER TABLE credentials ADD COLUMN name TEXT NOT NULL DEFAULT ''`,
	// M7: Added last_used_at for credential usage tracking.
	`ALTER TABLE credentials ADD COLUMN last_used_at DATETIME`,
	// M7: Added device_info for session management (User-Agent at creation).
	`ALTER TABLE refresh_sessions ADD COLUMN device_info TEXT`,
	// M7: Added last_used_at for session usage tracking.
	`ALTER TABLE refresh_sessions ADD COLUMN last_used_at DATETIME`,
	// Self-development keys are explicitly bound to one stable ComputerID.
	`ALTER TABLE api_keys ADD COLUMN computer_id TEXT`,
	// Track K 1b: passkey PRF capability and per-credential evaluation salt.
	`ALTER TABLE credentials ADD COLUMN prf_capable INTEGER NOT NULL DEFAULT 0`,
	`ALTER TABLE credentials ADD COLUMN prf_salt BLOB`,
	// Email sign-in: the method a session was made with rides the refresh row
	// and the desktop exchange code; existing rows read as passkey.
	`ALTER TABLE refresh_sessions ADD COLUMN auth_method TEXT NOT NULL DEFAULT 'passkey'`,
	`ALTER TABLE desktop_exchange_codes ADD COLUMN auth_method TEXT NOT NULL DEFAULT 'passkey'`,
	`ALTER TABLE desktop_exchange_codes ADD COLUMN not_after DATETIME`,
}

// User represents a row in the users table.
type User struct {
	ID        string
	Email     string
	CreatedAt time.Time
	// EmailVerifiedAt is when the address was proven (nil: not yet). Email
	// sign-in mails only verified addresses.
	EmailVerifiedAt *time.Time
	// ComputerEntitled is whether the account may be given a cloud computer
	// (a Firecracker VM on the host). A public free sign-up is false: it keeps
	// everything that runs on the phone and never starts a VM. Every account
	// that existed before the column did, every account the server makes
	// itself, and every account an operator entitles is true
	// (computer_entitlement.go).
	ComputerEntitled bool
	// ComputerEntitlementSource says why: grandfathered, free, operator or
	// invited.
	ComputerEntitlementSource string
}

// Credential represents a WebAuthn passkey row in the credentials table.
type Credential struct {
	ID              string
	UserID          string
	PublicKey       []byte
	AttestationType string
	Transport       string
	SignCount       int64
	AAGUID          []byte
	Flags           string // JSON-encoded CredentialFlags: user_present, user_verified, backup_eligible, backup_state
	Name            string
	CreatedAt       time.Time
	LastUsedAt      *time.Time
}

// Who began a registration challenge (ChallengeState.Source).
const (
	ChallengeSourceRegister = "register"
	ChallengeSourceRecovery = "recovery"
)

// ChallengeState represents a WebAuthn ceremony challenge row in the
// challenge_state table.
type ChallengeState struct {
	ID                  string
	UserID              string
	Challenge           string
	Type                string // "registration" or "login"
	AllowedCredentials  string // JSON-encoded array (may be empty for registration)
	WebAuthnSessionData string // JSON-serialized webauthn.SessionData for finish handlers
	// Source is who began a registration: ChallengeSourceRegister (the person,
	// creating an account; the account must have no passkey yet at finish) or
	// ChallengeSourceRecovery (the address was proved by mail; it adds a passkey
	// to an account that has one). Empty reads as register.
	Source    string
	CreatedAt time.Time
	ExpiresAt time.Time
}

// RefreshSession represents a refresh/session record in the
// refresh_sessions table.
type RefreshSession struct {
	ID          string
	UserID      string
	TokenHash   string
	CreatedAt   time.Time
	ExpiresAt   time.Time
	RotatedFrom string
	DeviceInfo  string
	LastUsedAt  *time.Time
	// AuthMethod is how the session was made: passkey (also the reading of an
	// empty value), email_code or email_link.
	AuthMethod string
}

// OpenStore opens (or creates) the SQLite database at dbPath and applies the
// schema. It returns a Store ready for use.
func OpenStore(dbPath string) (*Store, error) {
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("auth store: open %s: %w", dbPath, err)
	}

	// The auth service performs short challenge/session writes from request
	// handlers. SQLite permits many readers but only one writer; without an
	// explicit busy timeout concurrent login/register ceremonies can fail fast
	// with SQLITE_BUSY. Keep one writer connection and wait briefly instead of
	// surfacing a transient auth failure to the browser.
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	// Enable WAL mode for better concurrent read performance and enable
	// foreign keys so that CASCADE works.
	if _, err := db.Exec("PRAGMA busy_timeout=10000"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("auth store: set busy timeout: %w", err)
	}
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("auth store: set WAL mode: %w", err)
	}
	if _, err := db.Exec("PRAGMA foreign_keys=ON"); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("auth store: enable foreign keys: %w", err)
	}

	s := &Store{db: db}
	if err := s.bootstrap(); err != nil {
		_ = db.Close()
		return nil, fmt.Errorf("auth store: bootstrap: %w", err)
	}

	return s, nil
}

// bootstrap applies the schema DDL to the database.
func (s *Store) bootstrap() error {
	_, err := s.db.Exec(schemaDDL)
	if err != nil {
		return fmt.Errorf("apply schema: %w", err)
	}

	// Apply migrations — each ALTER TABLE may fail harmlessly if the column
	// already exists (SQLite returns "duplicate column name"). We ignore those
	// specific errors so that re-running bootstrap is idempotent.
	for _, m := range schemaMigrations {
		_, err := s.db.Exec(m)
		if err != nil {
			// SQLite returns "duplicate column name" when a column already exists.
			// This is safe to ignore.
			if !isDuplicateColumnErr(err) {
				return fmt.Errorf("apply migration %q: %w", m, err)
			}
		}
	}

	if err := s.migrateDeletion(); err != nil {
		return err
	}

	// Hard cutover: remove username column by recreating the users table.
	// This is idempotent and safe to run multiple times.
	if err := s.migrateDropUsernameColumn(); err != nil {
		return fmt.Errorf("migrate drop username column: %w", err)
	}

	// users.email_verified_at comes after the table recreation above so the
	// column survives it. The first time the column is added every existing
	// account is backfilled as verified: registration has been invite-capped,
	// so the existing set is known people. Later accounts start unverified.
	if err := s.migrateEmailVerifiedAt(); err != nil {
		return fmt.Errorf("migrate email_verified_at: %w", err)
	}

	// users.computer_entitled: every row that exists when the column is added
	// reads as entitled (grandfathered), so no existing account loses its
	// computer. Only a public sign-up writes 0 (computer_entitlement.go).
	if err := s.migrateComputerEntitlement(); err != nil {
		return fmt.Errorf("migrate computer_entitled: %w", err)
	}

	// The waitlist keeps a keyed hash of the source that asked, to bound what
	// one source can add (registration_cap.go).
	if _, err := s.db.Exec(`ALTER TABLE registration_waitlist ADD COLUMN source_hash TEXT NOT NULL DEFAULT ''`); err != nil && !isDuplicateColumnErr(err) {
		return fmt.Errorf("migrate registration_waitlist source_hash: %w", err)
	}

	// The legacy desktop handoff schema carried raw access and refresh bearer
	// values. The redirect-only handoff now stores only a user reference, but
	// the NOT NULL columns remain until a later table migration. Scrub any
	// in-flight legacy values on startup and keep writing empty compatibility
	// values below so bearer credentials never persist in this table.
	if _, err := s.db.Exec(`UPDATE desktop_exchange_codes SET access_token = '', refresh_token = '' WHERE access_token <> '' OR refresh_token <> ''`); err != nil {
		return fmt.Errorf("scrub legacy desktop exchange tokens: %w", err)
	}

	return nil
}

// migrateEmailVerifiedAt adds users.email_verified_at and, only on the run
// that adds it, marks every existing user with a credential verified.
func (s *Store) migrateEmailVerifiedAt() error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	_, err = tx.Exec(`ALTER TABLE users ADD COLUMN email_verified_at DATETIME`)
	if err != nil {
		if isDuplicateColumnErr(err) {
			return nil
		}
		return err
	}
	if _, err := tx.Exec(`UPDATE users SET email_verified_at = created_at WHERE email_verified_at IS NULL AND EXISTS (SELECT 1 FROM credentials WHERE credentials.user_id = users.id)`); err != nil {
		return err
	}
	return tx.Commit()
}

// isDuplicateColumnErr returns true if the error is a SQLite "duplicate column
// name" error, which occurs when trying to add a column that already exists.
func isDuplicateColumnErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return containsString(msg, "duplicate column name")
}

// containsString reports whether substr is contained in s.
func containsString(s, substr string) bool {
	return len(s) >= len(substr) && searchSubstring(s, substr)
}

// searchSubstring is a simple substring search.
func searchSubstring(s, substr string) bool {
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}

// migrateDropUsernameColumn performs a hard cutover from the old schema
// (with username column) to the new schema (just email). SQLite doesn't
// support DROP COLUMN, so we recreate the table.
// This is idempotent: safe to run multiple times.
func (s *Store) migrateDropUsernameColumn() error {
	// Check if users table has a username column (old schema).
	var hasUsernameCol bool
	err := s.db.QueryRow(
		"SELECT 1 FROM pragma_table_info('users') WHERE name = 'username'",
	).Scan(&hasUsernameCol)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("check for username column: %w", err)
	}

	// If no username column exists, we're already on the new schema — nothing to do.
	if !hasUsernameCol {
		return nil
	}

	// Also check if email column exists (for databases that have both columns).
	var hasEmailCol bool
	err = s.db.QueryRow(
		"SELECT 1 FROM pragma_table_info('users') WHERE name = 'email'",
	).Scan(&hasEmailCol)
	if err != nil && err != sql.ErrNoRows {
		return fmt.Errorf("check for email column: %w", err)
	}

	// SQLite doesn't support DROP COLUMN, so we recreate the table:
	// 1. Create new table with correct schema (no username)
	// 2. Copy data from old table (username → email, or email if it exists)
	// 3. Drop old table
	// 4. Rename new table
	//
	// Note: Foreign keys are temporarily disabled during this migration
	// because we're recreating the users table that other tables reference.

	// Disable foreign keys during table recreation.
	if _, err := s.db.Exec("PRAGMA foreign_keys=OFF"); err != nil {
		return fmt.Errorf("disable foreign keys: %w", err)
	}
	// Re-enable foreign keys at the end (even on error paths).
	defer func() {
		_, _ = s.db.Exec("PRAGMA foreign_keys=ON")
	}()

	// Start transaction for atomicity.
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// Create new users table with correct schema.
	_, err = tx.Exec(`
		CREATE TABLE users_new (
			id         TEXT PRIMARY KEY,
			email      TEXT UNIQUE NOT NULL,
			created_at DATETIME NOT NULL
		)
	`)
	if err != nil {
		return fmt.Errorf("create users_new table: %w", err)
	}

	// Copy data from old table.
	// Use COALESCE(email, username) if email column exists, otherwise just username.
	var copySQL string
	if hasEmailCol {
		// Has both columns: prefer email, fall back to username if email is NULL.
		copySQL = `
			INSERT INTO users_new (id, email, created_at)
			SELECT id, COALESCE(email, username), created_at FROM users
		`
	} else {
		// Only has username column: use it directly for email.
		copySQL = `
			INSERT INTO users_new (id, email, created_at)
			SELECT id, username, created_at FROM users
		`
	}
	_, err = tx.Exec(copySQL)
	if err != nil {
		return fmt.Errorf("copy data to users_new: %w", err)
	}

	// Drop old table.
	_, err = tx.Exec("DROP TABLE users")
	if err != nil {
		return fmt.Errorf("drop old users table: %w", err)
	}

	// Rename new table to users.
	_, err = tx.Exec("ALTER TABLE users_new RENAME TO users")
	if err != nil {
		return fmt.Errorf("rename users_new to users: %w", err)
	}

	// Commit transaction.
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration transaction: %w", err)
	}

	return nil
}

// Close closes the underlying database connection.
func (s *Store) Close() error {
	if s.db != nil {
		return s.db.Close()
	}
	return nil
}

// DB returns the underlying *sql.DB for use by later auth features that need
// direct query access.
func (s *Store) DB() *sql.DB {
	return s.db
}

// CreateUser inserts an account the server itself makes (the operator's
// bootstrap key's user) or a test makes, with its address marked proved: the
// caller vouches for it. A person's account is made only by
// CreateAccountWithCredential, together with the proof of the address and the
// first passkey.
func (s *Store) CreateUser(id, email string) (*User, error) {
	now := time.Now().UTC()
	_, err := s.db.Exec(
		"INSERT INTO users (id, email, created_at, email_verified_at) VALUES (?, ?, ?, ?)",
		id, email, now, now,
	)
	if err != nil {
		return nil, fmt.Errorf("create user %q: %w", email, err)
	}
	return &User{ID: id, Email: email, CreatedAt: now, EmailVerifiedAt: &now}, nil
}

// GetUserByID returns the user with the given ID, or sql.ErrNoRows.
func (s *Store) GetUserByID(id string) (*User, error) {
	return scanUser(s.db.QueryRow(
		"SELECT "+userColumns+" FROM users WHERE id = ?", id,
	))
}

// GetUserByEmail returns the user with the given email, or sql.ErrNoRows.
func (s *Store) GetUserByEmail(email string) (*User, error) {
	return scanUser(s.db.QueryRow(
		"SELECT "+userColumns+" FROM users WHERE lower(email) = lower(?) ORDER BY created_at LIMIT 1", email,
	))
}

func scanUser(row *sql.Row) (*User, error) {
	u := &User{}
	var verified sql.NullTime
	var entitled int
	if err := row.Scan(&u.ID, &u.Email, &u.CreatedAt, &verified, &entitled, &u.ComputerEntitlementSource); err != nil {
		return nil, err
	}
	u.ComputerEntitled = entitled != 0
	if verified.Valid {
		t := verified.Time
		u.EmailVerifiedAt = &t
	}
	return u, nil
}

// SetEmailVerified marks the user's address proven (idempotent). Recovery,
// which consumes a link mailed to the address, and the verify-address flow
// call it.
func (s *Store) SetEmailVerified(userID string) error {
	_, err := s.db.Exec(
		"UPDATE users SET email_verified_at = ? WHERE id = ? AND email_verified_at IS NULL",
		time.Now().UTC(), userID,
	)
	if err != nil {
		return fmt.Errorf("set email verified: %w", err)
	}
	return nil
}

// CreateCredential inserts a WebAuthn credential (passkey) record.
func (s *Store) CreateCredential(c *Credential) error {
	// Never a passkey for an account that asked to be deleted: a passkey added
	// during the 72 hours could cancel the deletion (the cancel offer is made
	// to a passkey sign-in). Checked in the insert itself.
	res, err := s.db.Exec(
		"INSERT INTO credentials (id, user_id, public_key, attestation_type, transport, sign_count, aaguid, flags, name, created_at) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM account_deletions WHERE user_id = ? AND "+liveDeletion+")",
		c.ID, c.UserID, c.PublicKey, c.AttestationType, c.Transport, c.SignCount, c.AAGUID, c.Flags, c.Name, c.CreatedAt, c.UserID,
	)
	if err != nil {
		return fmt.Errorf("create credential %q: %w", c.ID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDeletionPending
	}
	return nil
}

// ErrAddressUnproved: the account's address was never proved, so no credential of it is
// accepted and none is made. The rule is kept where credentials are validated and redeemed
// (the access-token validator, GetAPIKeyByHash, GetRefreshSessionByTokenHash, the device and
// desktop grant redemptions, CreateComputerScopedAPIKey, issueAccessJWT), not in handlers.
var ErrAddressUnproved = errors.New("the account's address is not proved")

// provedUserSQL(col) is true for a user whose address was proved, and for the operator's
// synthetic bootstrap account. col is the column holding the user id.
func provedUserSQL(col string) string {
	return "EXISTS (SELECT 1 FROM users pu WHERE pu.id = " + col + " AND (pu.email_verified_at IS NOT NULL OR pu.id = '" + BootstrapAdminAPIKeyUserID + "'))"
}

// ErrAddressTaken: an account already exists for the address.
var ErrAddressTaken = errors.New("an account already exists for this address")

// PendingRegistration is a proved address waiting for its passkey.
type PendingRegistration struct {
	Challenge   string
	Email       string
	UserID      string
	SessionData string
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// SavePendingRegistration keeps a pending registration. No user exists yet.
func (s *Store) SavePendingRegistration(p *PendingRegistration) error {
	// Expired rows go as new ones come, so the table holds only what five minutes of begins can make.
	_, _ = s.db.Exec("DELETE FROM pending_registrations WHERE expires_at < ?", time.Now().UTC())
	_, err := s.db.Exec(
		"INSERT INTO pending_registrations (challenge, email, user_id, session_data, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?)",
		p.Challenge, p.Email, p.UserID, p.SessionData, p.CreatedAt, p.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("save pending registration: %w", err)
	}
	return nil
}

// ConsumePendingRegistration takes the registration with one DELETE ...
// RETURNING: of any number of concurrent callers exactly one gets it, the rest
// sql.ErrNoRows. An expired row is deleted and also reads as sql.ErrNoRows.
func (s *Store) ConsumePendingRegistration(challenge string, now time.Time) (*PendingRegistration, error) {
	p := &PendingRegistration{}
	err := s.db.QueryRow(
		"DELETE FROM pending_registrations WHERE challenge = ? RETURNING challenge, email, user_id, session_data, created_at, expires_at",
		challenge,
	).Scan(&p.Challenge, &p.Email, &p.UserID, &p.SessionData, &p.CreatedAt, &p.ExpiresAt)
	if err != nil {
		return nil, err
	}
	if now.After(p.ExpiresAt) {
		return nil, sql.ErrNoRows
	}
	return p, nil
}

// HasLiveRecoveryDummy: an unknown address already has a link-shaped row made by /auth/recovery/request that is
// still within its life. Known and unknown addresses are treated alike, so a request while one is live adds no row
// to either and the 429 comes at the same request for both.
func (s *Store) HasLiveRecoveryDummy(emailHash string, now time.Time) (bool, error) {
	var n int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM recovery_tokens WHERE (user_id IS NULL OR user_id = '') AND email_hash = ? AND used_at IS NULL AND source = '' AND expires_at > ?", emailHash, now).Scan(&n); err != nil {
		return false, fmt.Errorf("live recovery dummy: %w", err)
	}
	return n > 0, nil
}

// DiscardRecoveryToken kills a link that was made and could not be mailed, so a retry is not suppressed by a
// live link nobody received. The row stays (it is rate-limit history); only its use is spent.
func (s *Store) DiscardRecoveryToken(ctx context.Context, token string) error {
	h := sha256.Sum256([]byte(token))
	if _, err := s.db.ExecContext(ctx, "UPDATE recovery_tokens SET used_at = ? WHERE token_hash = ? AND used_at IS NULL", time.Now().UTC(), fmt.Sprintf("%x", h)); err != nil {
		return fmt.Errorf("discard recovery token: %w", err)
	}
	return nil
}

// HasLiveRecoveryToken: the account has a recovery link in an inbox that still works.
func (s *Store) HasLiveRecoveryToken(userID, source string, now time.Time) (bool, error) {
	var n int
	if err := s.db.QueryRow("SELECT COUNT(*) FROM recovery_tokens WHERE user_id = ? AND used_at IS NULL AND source = ? AND expires_at > ?", userID, source, now).Scan(&n); err != nil {
		return false, fmt.Errorf("live recovery token: %w", err)
	}
	return n > 0, nil
}

// CleanExpiredPendingRegistrations deletes the pending registrations nobody finished.
func (s *Store) CleanExpiredPendingRegistrations() (int64, error) {
	res, err := s.db.Exec("DELETE FROM pending_registrations WHERE expires_at < ?", time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("clean expired pending registrations: %w", err)
	}
	return res.RowsAffected()
}

// CreateAccountWithCredential makes the account and its first passkey, with
// the address marked proved, in one transaction: nothing exists for the address
// before it commits, and the address's unique index decides a race (the loser
// gets ErrAddressTaken and leaves nothing). The account is the free tier:
// computer_entitled = 0, so signing up never starts a computer and never waits
// on the host's room (computer_entitlement.go).
func (s *Store) CreateAccountWithCredential(p *PendingRegistration, c *Credential) error {
	now := time.Now().UTC()
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("create account: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// One mailbox, one account, whatever the case it was typed in: the unique
	// index is case-sensitive, so the fold is checked here, in the transaction
	// that writes (the store runs on one connection, so two creations serialize).
	var taken int
	if err := tx.QueryRow("SELECT COUNT(*) FROM users WHERE lower(email) = lower(?)", p.Email).Scan(&taken); err != nil {
		return fmt.Errorf("create account: %w", err)
	}
	if taken > 0 {
		return ErrAddressTaken
	}
	if _, err := tx.Exec(
		"INSERT INTO users (id, email, created_at, email_verified_at, computer_entitled, computer_entitlement_source) VALUES (?, ?, ?, ?, 0, ?)",
		p.UserID, p.Email, now, now, EntitlementSourceFree,
	); err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return ErrAddressTaken
		}
		return fmt.Errorf("create account: user: %w", err)
	}
	c.UserID = p.UserID
	if _, err := tx.Exec(
		"INSERT INTO credentials (id, user_id, public_key, attestation_type, transport, sign_count, aaguid, flags, name, created_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?)",
		c.ID, c.UserID, c.PublicKey, c.AttestationType, c.Transport, c.SignCount, c.AAGUID, c.Flags, c.Name, c.CreatedAt,
	); err != nil {
		return fmt.Errorf("create account: credential %q: %w", c.ID, err)
	}
	return tx.Commit()
}

// AddRecoveryCredential stores the passkey a mail-proved recovery made, and in
// the same transaction proves the address. If that changed a row, the address
// had never been proved, so whoever held the account until now had no proof of
// the inbox: their passkeys, keys, sessions and grants are deleted before the
// new passkey goes in. (Such an account can mint nothing, and the login and
// mint paths refuse it, so these statements are belt, not the mechanism.) A
// proved account only gains the passkey.
func (s *Store) AddRecoveryCredential(c *Credential) error {
	tx, err := s.db.Begin()
	if err != nil {
		return fmt.Errorf("recovery credential: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	// The first statement writes: the transaction holds the write lock.
	res, err := tx.Exec("UPDATE users SET email_verified_at = ? WHERE id = ? AND email_verified_at IS NULL", time.Now().UTC(), c.UserID)
	if err != nil {
		return fmt.Errorf("recovery credential: prove address: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return fmt.Errorf("recovery credential: prove address: %w", err)
	} else if n == 1 {
		for _, q := range []string{
			"UPDATE api_keys SET revoked_at = ? WHERE user_id = ? AND revoked_at IS NULL",
			"DELETE FROM refresh_sessions WHERE user_id = ?",
			"DELETE FROM desktop_exchange_codes WHERE user_id = ?",
			"DELETE FROM client_exchange_codes WHERE user_id = ?",
			"DELETE FROM device_authorizations WHERE user_id = ?",
			"DELETE FROM email_signin_attempts WHERE user_id = ?",
			"DELETE FROM account_set_member WHERE user_id = ?",
			"DELETE FROM owner_root_key_wraps WHERE owner_id = ?",
			"DELETE FROM owner_root_keys WHERE owner_id = ?",
			"DELETE FROM credentials WHERE user_id = ?",
		} {
			args := []any{c.UserID}
			if strings.HasPrefix(q, "UPDATE api_keys") {
				args = []any{time.Now().UTC(), c.UserID}
			}
			if _, err := tx.Exec(q, args...); err != nil {
				return fmt.Errorf("recovery credential: replace old holder: %w", err)
			}
		}
	}
	// Never a passkey for an account that asked to be deleted: one added during
	// the 72 hours could cancel the deletion. Checked in the insert itself; the
	// rollback undoes the proof and the revocations above.
	ins, err := tx.Exec(
		"INSERT INTO credentials (id, user_id, public_key, attestation_type, transport, sign_count, aaguid, flags, name, created_at) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM account_deletions WHERE user_id = ? AND "+liveDeletion+")",
		c.ID, c.UserID, c.PublicKey, c.AttestationType, c.Transport, c.SignCount, c.AAGUID, c.Flags, c.Name, c.CreatedAt, c.UserID,
	)
	if err != nil {
		return fmt.Errorf("create credential %q: %w", c.ID, err)
	}
	if n, _ := ins.RowsAffected(); n == 0 {
		return ErrDeletionPending
	}
	return tx.Commit()
}

// RevokeUnprovedAccess deletes, for every account whose address was never
// proved (except the operator's synthetic account), the keys, sessions and
// grants it holds. Such accounts are inert: nothing they can reach mints, so
// the set is closed and this need only run at start.
func (s *Store) RevokeUnprovedAccess(exemptUserID string) (int64, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	where := "user_id IN (SELECT id FROM users WHERE email_verified_at IS NULL AND id != ?)"
	var total int64
	for _, q := range []string{
		"UPDATE api_keys SET revoked_at = ? WHERE revoked_at IS NULL AND " + where,
		"DELETE FROM refresh_sessions WHERE " + where,
		"DELETE FROM desktop_exchange_codes WHERE " + where,
		"DELETE FROM client_exchange_codes WHERE " + where,
		"DELETE FROM device_authorizations WHERE " + where,
		"DELETE FROM email_signin_attempts WHERE " + where,
		"DELETE FROM account_set_member WHERE " + where,
	} {
		args := []any{exemptUserID}
		if strings.HasPrefix(q, "UPDATE api_keys") {
			args = []any{time.Now().UTC(), exemptUserID}
		}
		res, err := tx.Exec(q, args...)
		if err != nil {
			return 0, err
		}
		n, _ := res.RowsAffected()
		total += n
	}
	return total, tx.Commit()
}

// GetCredentialsByUserID returns all credentials for the given user.
func (s *Store) GetCredentialsByUserID(userID string) ([]Credential, error) {
	rows, err := s.db.Query(
		"SELECT id, user_id, public_key, attestation_type, transport, sign_count, aaguid, flags, name, created_at, last_used_at FROM credentials WHERE user_id = ?",
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var creds []Credential
	for rows.Next() {
		var c Credential
		var lastUsedAt sql.NullTime
		if err := rows.Scan(&c.ID, &c.UserID, &c.PublicKey, &c.AttestationType, &c.Transport, &c.SignCount, &c.AAGUID, &c.Flags, &c.Name, &c.CreatedAt, &lastUsedAt); err != nil {
			return nil, err
		}
		if lastUsedAt.Valid {
			c.LastUsedAt = &lastUsedAt.Time
		}
		creds = append(creds, c)
	}
	return creds, rows.Err()
}

// SetCredentialPRFCapable records that a credential enabled the passkey PRF
// extension during registration and stores its server-chosen evaluation salt.
func (s *Store) SetCredentialPRFCapable(credentialID string, salt []byte) error {
	if credentialID == "" || len(salt) != 32 {
		return errors.New("set credential PRF capable: credential id and 32-byte salt required")
	}
	res, err := s.db.Exec(
		"UPDATE credentials SET prf_capable = 1, prf_salt = ? WHERE id = ?",
		salt, credentialID,
	)
	if err != nil {
		return fmt.Errorf("set credential PRF capable %q: %w", credentialID, err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("set credential PRF capable rows affected: %w", err)
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// GetCredentialPRFInfo returns a credential's PRF capability and evaluation
// salt. A non-capable credential has a nil salt.
func (s *Store) GetCredentialPRFInfo(credentialID string) (capable bool, salt []byte, err error) {
	var capableInt int
	if err := s.db.QueryRow(
		"SELECT prf_capable, prf_salt FROM credentials WHERE id = ?",
		credentialID,
	).Scan(&capableInt, &salt); err != nil {
		return false, nil, err
	}
	if capableInt == 0 {
		return false, nil, nil
	}
	if len(salt) != 32 {
		return false, nil, fmt.Errorf("credential %q has invalid PRF salt", credentialID)
	}
	return true, salt, nil
}

// EnsureOwnerRoot records the one-time existence of an owner's ROOT key and
// returns its newly generated value. ROOT material is never persisted: callers
// must wrap it before returning. If a ROOT already exists, root is nil.
func (s *Store) EnsureOwnerRoot(ownerID string) (root []byte, created bool, err error) {
	if strings.TrimSpace(ownerID) == "" {
		return nil, false, errors.New("ensure owner root: owner id required")
	}
	root = make([]byte, 32)
	if _, err := rand.Read(root); err != nil {
		return nil, false, fmt.Errorf("ensure owner root: random: %w", err)
	}
	res, err := s.db.Exec(
		"INSERT OR IGNORE INTO owner_root_keys (owner_id, created_at) VALUES (?, ?)",
		ownerID, time.Now().UTC(),
	)
	if err != nil {
		return nil, false, fmt.Errorf("ensure owner root: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return nil, false, fmt.Errorf("ensure owner root rows affected: %w", err)
	}
	if n == 0 {
		return nil, false, nil
	}
	return root, true, nil
}

// PutOwnerRootWrap stores a PRF-protected owner ROOT wrap for a credential.
func (s *Store) PutOwnerRootWrap(ownerID, credentialID string, salt, wrappedRoot []byte) error {
	if strings.TrimSpace(ownerID) == "" || credentialID == "" || len(salt) != 32 || len(wrappedRoot) == 0 {
		return errors.New("put owner root wrap: owner, credential, 32-byte salt, and wrapped root required")
	}
	_, err := s.db.Exec(`
		INSERT INTO owner_root_key_wraps (owner_id, credential_id, protector, prf_salt, wrapped_root, created_at)
		VALUES (?, ?, 'passkey_prf', ?, ?, ?)
		ON CONFLICT(owner_id, credential_id) DO UPDATE SET
			protector = excluded.protector,
			prf_salt = excluded.prf_salt,
			wrapped_root = excluded.wrapped_root,
			created_at = excluded.created_at`,
		ownerID, []byte(credentialID), salt, wrappedRoot, time.Now().UTC(),
	)
	if err != nil {
		return fmt.Errorf("put owner root wrap: %w", err)
	}
	return nil
}

// GetOwnerRootWrap retrieves the passkey PRF salt and wrapped ROOT for one
// owner credential pair, or sql.ErrNoRows when no wrap exists.
func (s *Store) GetOwnerRootWrap(ownerID, credentialID string) (salt, wrappedRoot []byte, err error) {
	err = s.db.QueryRow(`
		SELECT prf_salt, wrapped_root
		FROM owner_root_key_wraps
		WHERE owner_id = ? AND credential_id = ? AND protector = 'passkey_prf'`,
		ownerID, []byte(credentialID),
	).Scan(&salt, &wrappedRoot)
	if err != nil {
		return nil, nil, err
	}
	if len(salt) != 32 || len(wrappedRoot) == 0 {
		return nil, nil, errors.New("owner root wrap has invalid data")
	}
	return salt, wrappedRoot, nil
}

// HasOwnerRoot reports whether an owner has ever initialized a ROOT key.
func (s *Store) HasOwnerRoot(ownerID string) (bool, error) {
	var present int
	err := s.db.QueryRow(
		"SELECT 1 FROM owner_root_keys WHERE owner_id = ?",
		ownerID,
	).Scan(&present)
	if err == sql.ErrNoRows {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// CountPRFCapableCredentials returns the number of PRF-capable credentials
// belonging to an owner.
func (s *Store) CountPRFCapableCredentials(ownerID string) (int, error) {
	var count int
	if err := s.db.QueryRow(
		"SELECT COUNT(*) FROM credentials WHERE user_id = ? AND prf_capable = 1",
		ownerID,
	).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

// UpdateCredentialSignCount updates the sign_count for the given credential ID.
func (s *Store) UpdateCredentialSignCount(credID string, signCount int64) error {
	_, err := s.db.Exec(
		"UPDATE credentials SET sign_count = ? WHERE id = ?",
		signCount, credID,
	)
	if err != nil {
		return fmt.Errorf("update credential sign count %q: %w", credID, err)
	}
	return nil
}

// SaveChallengeState inserts a challenge/session record for a WebAuthn ceremony.
func (s *Store) SaveChallengeState(cs *ChallengeState) error {
	source := cs.Source
	if source == "" {
		source = ChallengeSourceRegister
	}
	_, err := s.db.Exec(
		"INSERT INTO challenge_state (id, user_id, challenge, type, allowed_credentials, webauthn_session_data, source, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		cs.ID, cs.UserID, cs.Challenge, cs.Type, cs.AllowedCredentials, cs.WebAuthnSessionData, source, cs.CreatedAt, cs.ExpiresAt,
	)
	if err != nil {
		return fmt.Errorf("save challenge state %q: %w", cs.ID, err)
	}
	return nil
}

// GetChallengeStateByID returns the challenge state with the given ID.
func (s *Store) GetChallengeStateByID(id string) (*ChallengeState, error) {
	cs := &ChallengeState{}
	err := s.db.QueryRow(
		"SELECT id, user_id, challenge, type, allowed_credentials, webauthn_session_data, source, created_at, expires_at FROM challenge_state WHERE id = ?",
		id,
	).Scan(&cs.ID, &cs.UserID, &cs.Challenge, &cs.Type, &cs.AllowedCredentials, &cs.WebAuthnSessionData, &cs.Source, &cs.CreatedAt, &cs.ExpiresAt)
	if err != nil {
		return nil, err
	}
	return cs, nil
}

// ConsumeChallengeState reads and deletes the challenge in one statement: of any
// number of concurrent callers with one id, exactly one gets the row; the rest
// get sql.ErrNoRows.
func (s *Store) ConsumeChallengeState(id string) (*ChallengeState, error) {
	cs := &ChallengeState{}
	err := s.db.QueryRow(
		"DELETE FROM challenge_state WHERE id = ? RETURNING id, user_id, challenge, type, allowed_credentials, webauthn_session_data, source, created_at, expires_at",
		id,
	).Scan(&cs.ID, &cs.UserID, &cs.Challenge, &cs.Type, &cs.AllowedCredentials, &cs.WebAuthnSessionData, &cs.Source, &cs.CreatedAt, &cs.ExpiresAt)
	if err != nil {
		return nil, err
	}
	return cs, nil
}

// DeleteChallengeStateByID removes a challenge state record (after finish or expiry).
func (s *Store) DeleteChallengeStateByID(id string) error {
	_, err := s.db.Exec("DELETE FROM challenge_state WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete challenge state %q: %w", id, err)
	}
	return nil
}

// GetChallengeStatesByUserID returns all challenge states for the given user,
// ordered by created_at descending (most recent first).
func (s *Store) GetChallengeStatesByUserID(userID string) ([]ChallengeState, error) {
	rows, err := s.db.Query(
		"SELECT id, user_id, challenge, type, allowed_credentials, webauthn_session_data, source, created_at, expires_at FROM challenge_state WHERE user_id = ? ORDER BY created_at DESC",
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var results []ChallengeState
	for rows.Next() {
		var cs ChallengeState
		if err := rows.Scan(&cs.ID, &cs.UserID, &cs.Challenge, &cs.Type, &cs.AllowedCredentials, &cs.WebAuthnSessionData, &cs.Source, &cs.CreatedAt, &cs.ExpiresAt); err != nil {
			return nil, err
		}
		results = append(results, cs)
	}
	return results, rows.Err()
}

// CleanExpiredChallenges removes all challenge_state rows past their expires_at.
func (s *Store) CleanExpiredChallenges() (int64, error) {
	res, err := s.db.Exec("DELETE FROM challenge_state WHERE expires_at < ?", time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("clean expired challenges: %w", err)
	}
	return res.RowsAffected()
}

// CreateRefreshSession inserts a new refresh/session record.
func (s *Store) CreateRefreshSession(rs *RefreshSession) error {
	// The row is inserted only while the account has no live deletion record,
	// in the same statement: a check made a moment before cannot lose a race
	// with the deletion's revocation transaction.
	res, err := s.db.Exec(
		"INSERT INTO refresh_sessions (id, user_id, token_hash, created_at, expires_at, rotated_from, device_info, auth_method) SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM account_deletions WHERE user_id = ? AND "+liveDeletion+")",
		rs.ID, rs.UserID, rs.TokenHash, rs.CreatedAt, rs.ExpiresAt, rs.RotatedFrom, rs.DeviceInfo, normalizeAuthMethod(rs.AuthMethod), rs.UserID,
	)
	if err != nil {
		return fmt.Errorf("create refresh session %q: %w", rs.ID, err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDeletionPending
	}
	return nil
}

// GetRefreshSessionByTokenHash returns the refresh session matching the given
// token hash, or sql.ErrNoRows.
func (s *Store) GetRefreshSessionByTokenHash(tokenHash string) (*RefreshSession, error) {
	rs := &RefreshSession{}
	var (
		deviceInfo sql.NullString
		lastUsedAt sql.NullTime
	)
	err := s.db.QueryRow(
		"SELECT id, user_id, token_hash, created_at, expires_at, rotated_from, device_info, last_used_at, auth_method FROM refresh_sessions WHERE token_hash = ? AND "+provedUserSQL("refresh_sessions.user_id"),
		tokenHash,
	).Scan(&rs.ID, &rs.UserID, &rs.TokenHash, &rs.CreatedAt, &rs.ExpiresAt, &rs.RotatedFrom, &deviceInfo, &lastUsedAt, &rs.AuthMethod)
	if err != nil {
		return nil, err
	}
	if deviceInfo.Valid {
		rs.DeviceInfo = deviceInfo.String
	}
	if lastUsedAt.Valid {
		rs.LastUsedAt = &lastUsedAt.Time
	}
	return rs, nil
}

// DeleteRefreshSessionByID removes a refresh session by ID (used during
// rotation or logout).
func (s *Store) DeleteRefreshSessionByID(id string) error {
	_, err := s.db.Exec("DELETE FROM refresh_sessions WHERE id = ?", id)
	if err != nil {
		return fmt.Errorf("delete refresh session %q: %w", id, err)
	}
	return nil
}

// DeleteRefreshSessionsByUserID removes all refresh sessions for a user
// (used during logout to fully invalidate).
func (s *Store) DeleteRefreshSessionsByUserID(userID string) error {
	_, err := s.db.Exec("DELETE FROM refresh_sessions WHERE user_id = ?", userID)
	if err != nil {
		return fmt.Errorf("delete refresh sessions for user %q: %w", userID, err)
	}
	return nil
}

// CleanExpiredRefreshSessions removes all refresh_sessions rows past their
// expires_at.
func (s *Store) CleanExpiredRefreshSessions() (int64, error) {
	res, err := s.db.Exec("DELETE FROM refresh_sessions WHERE expires_at < ?", time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("clean expired refresh sessions: %w", err)
	}
	return res.RowsAffected()
}

// DesktopExchangeCode represents a one-time, user-bound native session
// handoff. It never contains access or refresh bearer credentials.
type DesktopExchangeCode struct {
	Code      string
	UserID    string
	CreatedAt time.Time
	ExpiresAt time.Time
	// AuthMethod is the method of the session that issued the handoff; the
	// redeemed native session keeps it. NotAfter carries an email
	// session's absolute expiry so a handoff cannot extend it.
	AuthMethod string
	NotAfter   *time.Time
}

func hashDesktopExchangeCode(code string) string {
	hash := sha256.Sum256([]byte(code))
	return fmt.Sprintf("%x", hash)
}

// CreateDesktopExchangeCode inserts a new one-time exchange code.
func (s *Store) CreateDesktopExchangeCode(c *DesktopExchangeCode) error {
	res, err := s.db.Exec(
		"INSERT INTO desktop_exchange_codes (code, user_id, access_token, refresh_token, created_at, expires_at, auth_method, not_after) SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM account_deletions WHERE user_id = ? AND "+liveDeletion+")",
		hashDesktopExchangeCode(c.Code), c.UserID, "", "", c.CreatedAt, c.ExpiresAt, normalizeAuthMethod(c.AuthMethod), c.NotAfter, c.UserID,
	)
	if err != nil {
		return fmt.Errorf("create desktop exchange code: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDeletionPending
	}
	return nil
}

// ConsumeDesktopExchangeCode atomically retrieves and deletes a code.
// Returns sql.ErrNoRows if the code does not exist or is expired.
func (s *Store) ConsumeDesktopExchangeCode(code string) (*DesktopExchangeCode, error) {
	codeHash := hashDesktopExchangeCode(code)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()

	row := tx.QueryRow(
		"SELECT user_id, created_at, expires_at, auth_method, not_after FROM desktop_exchange_codes WHERE code = ? AND "+provedUserSQL("desktop_exchange_codes.user_id"),
		codeHash,
	)
	c := &DesktopExchangeCode{Code: code}
	var sessionExpires sql.NullTime
	if err := row.Scan(&c.UserID, &c.CreatedAt, &c.ExpiresAt, &c.AuthMethod, &sessionExpires); err != nil {
		return nil, err
	}
	if sessionExpires.Valid {
		t := sessionExpires.Time
		c.NotAfter = &t
	}
	if time.Now().UTC().After(c.ExpiresAt) {
		_, _ = tx.Exec("DELETE FROM desktop_exchange_codes WHERE code = ?", codeHash)
		return nil, fmt.Errorf("exchange code expired")
	}
	if _, err := tx.Exec("DELETE FROM desktop_exchange_codes WHERE code = ?", codeHash); err != nil {
		return nil, fmt.Errorf("delete exchange code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return c, nil
}

// CleanExpiredDesktopExchangeCodes removes expired exchange codes.
func (s *Store) CleanExpiredDesktopExchangeCodes() (int64, error) {
	res, err := s.db.Exec("DELETE FROM desktop_exchange_codes WHERE expires_at < ?", time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("clean expired desktop exchange codes: %w", err)
	}
	return res.RowsAffected()
}

// ClientExchangeCode is a one-time registered-client sign-in handoff by PKCE.
// The browser has already authenticated with the Choir session; redeeming the
// code returns a minimal verified identity assertion, never a Choir session
// cookie or bearer token.
type ClientExchangeCode struct {
	Code          string
	UserID        string
	ClientID      string
	RedirectURI   string
	CodeChallenge string
	CreatedAt     time.Time
	ExpiresAt     time.Time
	AuthMethod    string
	NotAfter      *time.Time
}

func hashClientExchangeCode(code string) string {
	hash := sha256.Sum256([]byte("client:" + code))
	return fmt.Sprintf("%x", hash)
}

// CreateClientExchangeCode inserts a new one-time registered-client code.
func (s *Store) CreateClientExchangeCode(c *ClientExchangeCode) error {
	res, err := s.db.Exec(
		"INSERT INTO client_exchange_codes (code, user_id, client_id, redirect_uri, code_challenge, created_at, expires_at, auth_method, not_after) SELECT ?, ?, ?, ?, ?, ?, ?, ?, ? WHERE NOT EXISTS (SELECT 1 FROM account_deletions WHERE user_id = ? AND "+liveDeletion+")",
		hashClientExchangeCode(c.Code), c.UserID, c.ClientID, c.RedirectURI, c.CodeChallenge, c.CreatedAt, c.ExpiresAt, normalizeAuthMethod(c.AuthMethod), c.NotAfter, c.UserID,
	)
	if err != nil {
		return fmt.Errorf("create client exchange code: %w", err)
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return ErrDeletionPending
	}
	return nil
}

// ConsumeClientExchangeCode atomically retrieves and deletes a client code.
// Returns sql.ErrNoRows if it does not exist, is expired, or the account is
// no longer proved.
func (s *Store) ConsumeClientExchangeCode(code string) (*ClientExchangeCode, error) {
	codeHash := hashClientExchangeCode(code)
	tx, err := s.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer tx.Rollback()
	row := tx.QueryRow(
		"SELECT user_id, client_id, redirect_uri, code_challenge, created_at, expires_at, auth_method, not_after FROM client_exchange_codes WHERE code = ? AND "+provedUserSQL("client_exchange_codes.user_id"),
		codeHash,
	)
	c := &ClientExchangeCode{Code: code}
	var sessionExpires sql.NullTime
	if err := row.Scan(&c.UserID, &c.ClientID, &c.RedirectURI, &c.CodeChallenge, &c.CreatedAt, &c.ExpiresAt, &c.AuthMethod, &sessionExpires); err != nil {
		return nil, err
	}
	if sessionExpires.Valid {
		t := sessionExpires.Time
		c.NotAfter = &t
	}
	now := time.Now().UTC()
	if now.After(c.ExpiresAt) || (c.NotAfter != nil && now.After(*c.NotAfter)) {
		_, _ = tx.Exec("DELETE FROM client_exchange_codes WHERE code = ?", codeHash)
		return nil, fmt.Errorf("client exchange code expired")
	}
	if _, err := tx.Exec("DELETE FROM client_exchange_codes WHERE code = ?", codeHash); err != nil {
		return nil, fmt.Errorf("delete client exchange code: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}
	return c, nil
}

// CleanExpiredClientExchangeCodes removes expired client handoff codes.
func (s *Store) CleanExpiredClientExchangeCodes() (int64, error) {
	res, err := s.db.Exec("DELETE FROM client_exchange_codes WHERE expires_at < ?", time.Now().UTC())
	if err != nil {
		return 0, fmt.Errorf("clean expired client exchange codes: %w", err)
	}
	return res.RowsAffected()
}

// --- API Keys ---

// APIKey represents a row in the api_keys table. The secret (choir_sk_...) is
// only returned once at creation time and is never stored; only the SHA-256
// hash (key_hash) is persisted.
type APIKey struct {
	ID         string
	UserID     string
	Label      string
	Scopes     []string
	ComputerID string
	CreatedAt  time.Time
	ExpiresAt  *time.Time
	LastUsedAt *time.Time
	RevokedAt  *time.Time
}

// APIKeyPrefix is the prefix for all API key secrets.
const APIKeyPrefix = "choir_sk_"

// generateAPIKeySecret generates a new opaque API key secret of the form
// choir_sk_<32 bytes base64url>. It returns the raw secret (returned once to
// the caller) and its SHA-256 hex hash (stored in the database).
func generateAPIKeySecret() (secret, keyHash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate api key secret: %w", err)
	}
	secret = APIKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	h := sha256.Sum256([]byte(secret))
	keyHash = fmt.Sprintf("%x", h)
	return secret, keyHash, nil
}

// CreateAPIKey generates a new API key for the given user, stores only the
// SHA-256 hash of the secret, and returns the public key ID and the raw secret.
// The secret is only returned once at creation time and is never stored in
// plaintext.
func (s *Store) CreateAPIKey(ctx context.Context, userID, label string, scopes []string, expiresAt *time.Time) (id, secret string, err error) {
	return s.CreateComputerScopedAPIKey(ctx, userID, label, scopes, "", expiresAt)
}

// CreateComputerScopedAPIKey creates an API key whose authority is optionally
// bound to one stable ComputerID. An empty computerID produces an owner-wide
// key: it reaches every interactive computer the owner owns through the exact
// use-time vmctl ownership join in the proxy. A non-empty computerID is
// attenuation metadata, never ownership evidence.
func (s *Store) CreateComputerScopedAPIKey(ctx context.Context, userID, label string, scopes []string, computerID string, expiresAt *time.Time) (id, secret string, err error) {
	if userID == "" {
		return "", "", errors.New("create api key: user_id is required")
	}
	if label == "" {
		return "", "", errors.New("create api key: label is required")
	}
	computerID = strings.TrimSpace(computerID)

	secret, keyHash, err := generateAPIKeySecret()
	if err != nil {
		return "", "", err
	}
	if scopes == nil {
		scopes = []string{}
	}
	scopesJSON, err := json.Marshal(scopes)
	if err != nil {
		return "", "", fmt.Errorf("marshal scopes: %w", err)
	}
	id = "ak_" + uuid.NewString()
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		"INSERT INTO api_keys (id, user_id, key_hash, label, scopes, computer_id, created_at, expires_at) SELECT ?, ?, ?, ?, ?, ?, ?, ? WHERE "+provedUserSQL("?")+" AND NOT EXISTS (SELECT 1 FROM account_deletions WHERE user_id = ? AND "+liveDeletion+")",
		id, userID, keyHash, label, string(scopesJSON), nullableAPIKeyComputerID(computerID), now, expiresAt, userID, userID,
	)
	if err != nil {
		return "", "", fmt.Errorf("create api key: %w", err)
	}
	if n, nerr := res.RowsAffected(); nerr != nil {
		return "", "", fmt.Errorf("create api key: %w", nerr)
	} else if n != 1 {
		// A pending deletion refuses first (the person is told so); otherwise the address was never proved.
		if s.AccountAccessRevoked(userID) {
			return "", "", ErrDeletionPending
		}
		return "", "", ErrAddressUnproved
	}
	return id, secret, nil
}

func nullableAPIKeyComputerID(computerID string) any {
	if computerID == "" {
		return nil
	}
	return computerID
}

// GetAPIKeyByHash looks up an active API key by its SHA-256 hash.
func (s *Store) GetAPIKeyByHash(ctx context.Context, keyHash string) (*APIKey, error) {
	var (
		ak         APIKey
		scopesJSON string
		expiresAt  sql.NullTime
		lastUsedAt sql.NullTime
		revokedAt  sql.NullTime
	)
	err := s.db.QueryRowContext(ctx,
		"SELECT id, user_id, label, scopes, COALESCE(computer_id, ''), created_at, expires_at, last_used_at, revoked_at FROM api_keys WHERE key_hash = ? AND revoked_at IS NULL AND "+provedUserSQL("api_keys.user_id"),
		keyHash,
	).Scan(&ak.ID, &ak.UserID, &ak.Label, &scopesJSON, &ak.ComputerID, &ak.CreatedAt, &expiresAt, &lastUsedAt, &revokedAt)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(scopesJSON), &ak.Scopes); err != nil {
		return nil, fmt.Errorf("parse api key scopes: %w", err)
	}
	if expiresAt.Valid {
		ak.ExpiresAt = &expiresAt.Time
	}
	if lastUsedAt.Valid {
		ak.LastUsedAt = &lastUsedAt.Time
	}
	if revokedAt.Valid {
		ak.RevokedAt = &revokedAt.Time
	}
	return &ak, nil
}

// ListAPIKeys returns all API keys for the given user, newest first.
func (s *Store) ListAPIKeys(ctx context.Context, userID string) ([]APIKey, error) {
	return s.listAPIKeys(ctx, userID, 0)
}

// ListAPIKeysLimit returns at most limit API keys for the given user, newest
// first. A limit of zero or less means no limit.
func (s *Store) ListAPIKeysLimit(ctx context.Context, userID string, limit int) ([]APIKey, error) {
	return s.listAPIKeys(ctx, userID, limit)
}

func (s *Store) listAPIKeys(ctx context.Context, userID string, limit int) ([]APIKey, error) {
	query := "SELECT id, user_id, label, scopes, COALESCE(computer_id, ''), created_at, expires_at, last_used_at, revoked_at FROM api_keys WHERE user_id = ? ORDER BY created_at DESC"
	args := []any{userID}
	if limit > 0 {
		query += " LIMIT ?"
		args = append(args, limit)
	}
	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var keys []APIKey
	for rows.Next() {
		var (
			ak         APIKey
			scopesJSON string
			expiresAt  sql.NullTime
			lastUsedAt sql.NullTime
			revokedAt  sql.NullTime
		)
		if err := rows.Scan(&ak.ID, &ak.UserID, &ak.Label, &scopesJSON, &ak.ComputerID, &ak.CreatedAt, &expiresAt, &lastUsedAt, &revokedAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(scopesJSON), &ak.Scopes); err != nil {
			return nil, fmt.Errorf("parse api key scopes: %w", err)
		}
		if expiresAt.Valid {
			ak.ExpiresAt = &expiresAt.Time
		}
		if lastUsedAt.Valid {
			ak.LastUsedAt = &lastUsedAt.Time
		}
		if revokedAt.Valid {
			ak.RevokedAt = &revokedAt.Time
		}
		keys = append(keys, ak)
	}
	return keys, rows.Err()
}

// RevokeAPIKey soft-deletes an API key by setting revoked_at to now. It only
// revokes keys belonging to the given user (ownership check) and returns
// sql.ErrNoRows if no matching active key is found.
func (s *Store) RevokeAPIKey(ctx context.Context, userID, keyID string) error {
	now := time.Now().UTC()
	res, err := s.db.ExecContext(ctx,
		"UPDATE api_keys SET revoked_at = ? WHERE id = ? AND user_id = ? AND revoked_at IS NULL",
		now, keyID, userID,
	)
	if err != nil {
		return fmt.Errorf("revoke api key: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("revoke api key: rows affected: %w", err)
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// TouchAPIKeyLastUsed updates the last_used_at timestamp for the given key ID.
// This is called on each successful API key validation. Errors are non-fatal
// (the caller may choose to ignore them).
func (s *Store) TouchAPIKeyLastUsed(ctx context.Context, keyID string) error {
	_, err := s.db.ExecContext(ctx,
		"UPDATE api_keys SET last_used_at = ? WHERE id = ?",
		time.Now().UTC(), keyID,
	)
	if err != nil {
		return fmt.Errorf("touch api key last_used: %w", err)
	}
	return nil
}

// BootstrapAdminAPIKeyUserID is the user ID for the bootstrap admin API key.
// It is a synthetic platform-admin user, not a WebAuthn-registered human. The
// bootstrap ensures this user row exists (idempotent) before seeding the key.
const BootstrapAdminAPIKeyUserID = "choir-bootstrap-admin"
const bootstrapAdminAPIKeyUserEmail = "bootstrap-admin@choir.local"
const bootstrapAdminAPIKeyLabel = "bootstrap-admin"

// SeedBootstrapAdminAPIKey seeds a single admin-scoped API key from rawKey
// when the auth DB has zero non-revoked API keys. This is the first-run
// escape hatch for the chicken-and-egg problem: a machine needs an API key
// to call the API, but only a WebAuthn-authenticated human can create one
// through the normal flow. The bootstrap lets an operator seed the first key
// from config (env var) so headless agents (the choir CLI) can authenticate
// before any human has provisioned a key.
//
// Safety properties:
//   - First-run-only: if any non-revoked API key exists, this is a no-op and
//     logs that it skipped. Reboots after first provisioning do not create
//     duplicate or shadow keys.
//   - Only the SHA-256 hash is stored (same as WebAuthn-provisioned keys);
//     the raw key is never persisted and never logged.
//   - The key has admin scope (full access) so it can provision other keys
//     and verify any route. It is revocable via the existing RevokeAPIKey
//     flow, identical to a WebAuthn-provisioned key.
//   - The activation is logged loudly (key ID + label) so operators can see
//     when the bootstrap fired.
//
// rawKey must already include the choir_sk_ prefix. If it does not, the
// function returns an error without touching the DB.
func (s *Store) SeedBootstrapAdminAPIKey(ctx context.Context, rawKey string) (keyID string, seeded bool, err error) {
	rawKey = strings.TrimSpace(rawKey)
	if rawKey == "" {
		return "", false, errors.New("seed bootstrap api key: raw key is required")
	}
	if !strings.HasPrefix(rawKey, APIKeyPrefix) {
		return "", false, fmt.Errorf("seed bootstrap api key: raw key must start with %q", APIKeyPrefix)
	}

	// First-run-only guard: count non-revoked API keys. If any exist, skip.
	var count int
	if err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM api_keys WHERE revoked_at IS NULL",
	).Scan(&count); err != nil {
		return "", false, fmt.Errorf("seed bootstrap api key: count existing: %w", err)
	}
	if count > 0 {
		log.Printf("auth: bootstrap admin api key skipped (%d api key(s) already exist)", count)
		return "", false, nil
	}

	// Ensure the synthetic bootstrap-admin user exists (idempotent). The
	// api_keys.user_id column has a FK to users(id), so the row must exist.
	if _, err := s.GetUserByID(BootstrapAdminAPIKeyUserID); err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return "", false, fmt.Errorf("seed bootstrap api key: lookup bootstrap user: %w", err)
		}
		if _, err := s.CreateUser(BootstrapAdminAPIKeyUserID, bootstrapAdminAPIKeyUserEmail); err != nil {
			return "", false, fmt.Errorf("seed bootstrap api key: create bootstrap user: %w", err)
		}
		log.Printf("auth: created bootstrap admin user %q", BootstrapAdminAPIKeyUserID)
	}

	// Hash the raw key (SHA-256) and insert the key row. No expiry: the
	// key is revocable by the operator the moment a WebAuthn-provisioned
	// key exists.
	h := sha256.Sum256([]byte(rawKey))
	keyHash := fmt.Sprintf("%x", h)
	keyID = "ak_" + uuid.NewString()
	scopesJSON, err := json.Marshal([]string{"admin"})
	if err != nil {
		return "", false, fmt.Errorf("seed bootstrap api key: marshal scopes: %w", err)
	}
	now := time.Now().UTC()
	if _, err := s.db.ExecContext(ctx,
		"INSERT INTO api_keys (id, user_id, key_hash, label, scopes, created_at, expires_at) VALUES (?, ?, ?, ?, ?, ?, ?)",
		keyID, BootstrapAdminAPIKeyUserID, keyHash, bootstrapAdminAPIKeyLabel, string(scopesJSON), now, nil,
	); err != nil {
		return "", false, fmt.Errorf("seed bootstrap api key: insert: %w", err)
	}

	log.Printf("auth: bootstrap admin api key seeded (key_id=%s label=%s user=%s) — revoke it once a WebAuthn-provisioned key exists",
		keyID, bootstrapAdminAPIKeyLabel, BootstrapAdminAPIKeyUserID)
	return keyID, true, nil
}

// --- Recovery Tokens (M7) ---

// RecoveryTokenPrefix is the prefix for recovery token secrets.
const RecoveryTokenPrefix = "choir_rt_"

// RecoveryTokenTTL is how long a magic link recovery token remains valid.
const RecoveryTokenTTL = 15 * time.Minute

// RecoveryMaxPerEmail is the maximum recovery requests per email per hour.
const RecoveryMaxPerEmail = 3

// RecoveryMaxPerIP is the maximum recovery requests per IP per hour.
const RecoveryMaxPerIP = 5

// RecoveryToken represents a row in the recovery_tokens table. The raw token
// secret is never stored — only the SHA-256 hash (token_hash) is persisted.
type RecoveryToken struct {
	ID        string
	UserID    string // may be empty for anti-enumeration dummy records
	Email     string
	EmailHash string
	IPHash    string
	TokenHash string
	CreatedAt time.Time
	ExpiresAt time.Time
	UsedAt    *time.Time
}

// generateRecoveryTokenSecret generates a new opaque recovery token of the form
// choir_rt_<32 bytes base64url>. It returns the raw token (returned once to the
// caller) and its SHA-256 hex hash (stored in the database).
func generateRecoveryTokenSecret() (token, tokenHash string, err error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", "", fmt.Errorf("generate recovery token: %w", err)
	}
	token = RecoveryTokenPrefix + base64.RawURLEncoding.EncodeToString(raw)
	h := sha256.Sum256([]byte(token))
	tokenHash = fmt.Sprintf("%x", h)
	return token, tokenHash, nil
}

// CreateRecoveryToken generates a recovery token for the given email and IP,
// stores only the SHA-256 hash, and returns the raw token. The userID may be
// empty for anti-enumeration dummy records (when the email doesn't match a
// real user). The raw token is only returned once and never stored in plaintext.
func (s *Store) CreateRecoveryToken(ctx context.Context, userID, email, emailHash, ipHash string) (token string, err error) {
	return s.CreateRecoveryTokenFrom(ctx, "", userID, email, emailHash, ipHash)
}

// CreateRecoveryTokenFrom is CreateRecoveryToken for a named route: the link supersedes only the account's
// older unused links of the same source.
func (s *Store) CreateRecoveryTokenFrom(ctx context.Context, source, userID, email, emailHash, ipHash string) (token string, err error) {
	token, tokenHash, err := generateRecoveryTokenSecret()
	if err != nil {
		return "", err
	}

	now := time.Now().UTC()
	rt := &RecoveryToken{
		ID:        uuid.NewString(),
		UserID:    userID,
		Email:     email,
		EmailHash: emailHash,
		IPHash:    ipHash,
		TokenHash: tokenHash,
		CreatedAt: now,
		ExpiresAt: now.Add(RecoveryTokenTTL),
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("create recovery token: begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	// A new link supersedes the account's older unused links, so at most one
	// recovery token per account is live. Superseded rows are marked used
	// (not deleted) so the per-email and per-IP rate-limit counts, which read
	// created_at, keep seeing them.
	if userID != "" {
		if _, err := tx.ExecContext(ctx,
			"UPDATE recovery_tokens SET used_at = ? WHERE user_id = ? AND used_at IS NULL AND source = ?",
			now, userID, source,
		); err != nil {
			return "", fmt.Errorf("create recovery token: supersede older tokens: %w", err)
		}
	}

	if _, err := tx.ExecContext(ctx,
		"INSERT INTO recovery_tokens (id, user_id, email, email_hash, ip_hash, token_hash, created_at, expires_at, source) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)",
		rt.ID, rt.UserID, rt.Email, rt.EmailHash, rt.IPHash, rt.TokenHash, rt.CreatedAt, rt.ExpiresAt, source,
	); err != nil {
		return "", fmt.Errorf("create recovery token: %w", err)
	}

	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("create recovery token: commit: %w", err)
	}

	return token, nil
}

// ConsumeRecoveryToken atomically validates and marks a recovery token as used.
// It checks the token hash, expiry, and single-use constraint (used_at IS NULL).
// Returns the recovery token record (including user_id) if valid, or an error
// if the token is not found, already used, expired, or has no associated user
// (anti-enumeration dummy record).
func (s *Store) ConsumeRecoveryToken(ctx context.Context, token string) (*RecoveryToken, error) {
	h := sha256.Sum256([]byte(token))
	tokenHash := fmt.Sprintf("%x", h)

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("begin tx: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	rt := &RecoveryToken{}
	var (
		userID sql.NullString
		usedAt sql.NullTime
	)
	err = tx.QueryRowContext(ctx,
		"SELECT id, user_id, email, email_hash, ip_hash, token_hash, created_at, expires_at, used_at FROM recovery_tokens WHERE token_hash = ?",
		tokenHash,
	).Scan(&rt.ID, &userID, &rt.Email, &rt.EmailHash, &rt.IPHash, &rt.TokenHash, &rt.CreatedAt, &rt.ExpiresAt, &usedAt)
	if err != nil {
		return nil, err
	}

	if userID.Valid {
		rt.UserID = userID.String
	}

	// Check single-use.
	if usedAt.Valid {
		return nil, errors.New("recovery token already used")
	}

	// Check expiry.
	if time.Now().UTC().After(rt.ExpiresAt) {
		// Clean up expired token.
		_, _ = tx.ExecContext(ctx, "DELETE FROM recovery_tokens WHERE id = ?", rt.ID)
		_ = tx.Commit()
		return nil, errors.New("recovery token expired")
	}

	// Check that this is a real user token (not an anti-enumeration dummy).
	if !userID.Valid || rt.UserID == "" {
		return nil, errors.New("recovery token has no associated user")
	}

	// Mark as used (single-use enforcement). The update is conditional on
	// used_at still being NULL, so of two concurrent consumers only one can
	// change the row; the other sees zero rows affected and is refused.
	now := time.Now().UTC()
	res, err := tx.ExecContext(ctx, "UPDATE recovery_tokens SET used_at = ? WHERE id = ? AND used_at IS NULL", now, rt.ID)
	if err != nil {
		return nil, fmt.Errorf("mark recovery token used: %w", err)
	}
	if n, err := res.RowsAffected(); err != nil {
		return nil, fmt.Errorf("mark recovery token used: %w", err)
	} else if n != 1 {
		return nil, errors.New("recovery token already used")
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("commit: %w", err)
	}

	return rt, nil
}

// CountRecoveryTokensByEmailSince returns the number of recovery tokens created
// for the given email hash since the given time. Used for rate limiting.
func (s *Store) CountRecoveryTokensByEmailSince(ctx context.Context, emailHash string, since time.Time) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM recovery_tokens WHERE email_hash = ? AND created_at >= ?",
		emailHash, since,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count recovery tokens by email: %w", err)
	}
	return count, nil
}

// CountRecoveryTokensByIPSince returns the number of recovery tokens created
// from the given IP hash since the given time. Used for rate limiting.
func (s *Store) CountRecoveryTokensByIPSince(ctx context.Context, ipHash string, since time.Time) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx,
		"SELECT COUNT(*) FROM recovery_tokens WHERE ip_hash = ? AND created_at >= ?",
		ipHash, since,
	).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count recovery tokens by ip: %w", err)
	}
	return count, nil
}

// CleanExpiredRecoveryTokens removes all recovery_tokens rows past their
// expires_at, or that have been used more than 24 hours ago.
func (s *Store) CleanExpiredRecoveryTokens() (int64, error) {
	now := time.Now().UTC()
	res, err := s.db.Exec(
		"DELETE FROM recovery_tokens WHERE expires_at < ? OR (used_at IS NOT NULL AND used_at < ?)",
		now, now.Add(-24*time.Hour),
	)
	if err != nil {
		return 0, fmt.Errorf("clean expired recovery tokens: %w", err)
	}
	return res.RowsAffected()
}

// --- Credential Management (M7) ---

// DeleteCredential removes a WebAuthn credential. It only deletes credentials
// belonging to the given user (ownership check) and returns sql.ErrNoRows if
// no matching credential is found.
func (s *Store) DeleteCredential(ctx context.Context, userID, credID string) error {
	res, err := s.db.ExecContext(ctx,
		"DELETE FROM credentials WHERE id = ? AND user_id = ?",
		credID, userID,
	)
	if err != nil {
		return fmt.Errorf("delete credential: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("delete credential rows affected: %w", err)
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// RenameCredential updates the user-facing name of a credential. It only
// renames credentials belonging to the given user (ownership check) and
// returns sql.ErrNoRows if no matching credential is found.
func (s *Store) RenameCredential(ctx context.Context, userID, credID, name string) error {
	res, err := s.db.ExecContext(ctx,
		"UPDATE credentials SET name = ? WHERE id = ? AND user_id = ?",
		name, credID, userID,
	)
	if err != nil {
		return fmt.Errorf("rename credential: %w", err)
	}
	n, err := res.RowsAffected()
	if err != nil {
		return fmt.Errorf("rename credential rows affected: %w", err)
	}
	if n == 0 {
		return sql.ErrNoRows
	}
	return nil
}

// TouchCredentialLastUsed updates the last_used_at timestamp for the given
// credential ID. This is called on successful WebAuthn login. Errors are
// non-fatal (the caller may choose to ignore them).
func (s *Store) TouchCredentialLastUsed(credID string) error {
	_, err := s.db.Exec(
		"UPDATE credentials SET last_used_at = ? WHERE id = ?",
		time.Now().UTC(), credID,
	)
	if err != nil {
		return fmt.Errorf("touch credential last_used: %w", err)
	}
	return nil
}

// --- Session Management (M7) ---

// ListRefreshSessionsByUserID returns all refresh sessions for the given user,
// ordered by created_at descending (most recent first). Token hashes are
// included in the struct but should not be exposed in API responses.
func (s *Store) ListRefreshSessionsByUserID(userID string) ([]RefreshSession, error) {
	rows, err := s.db.Query(
		"SELECT id, user_id, token_hash, created_at, expires_at, rotated_from, device_info, last_used_at, auth_method FROM refresh_sessions WHERE user_id = ? ORDER BY created_at DESC",
		userID,
	)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()

	var sessions []RefreshSession
	for rows.Next() {
		var rs RefreshSession
		var (
			rotatedFrom sql.NullString
			deviceInfo  sql.NullString
			lastUsedAt  sql.NullTime
		)
		if err := rows.Scan(&rs.ID, &rs.UserID, &rs.TokenHash, &rs.CreatedAt, &rs.ExpiresAt, &rotatedFrom, &deviceInfo, &lastUsedAt, &rs.AuthMethod); err != nil {
			return nil, err
		}
		if rotatedFrom.Valid {
			rs.RotatedFrom = rotatedFrom.String
		}
		if deviceInfo.Valid {
			rs.DeviceInfo = deviceInfo.String
		}
		if lastUsedAt.Valid {
			rs.LastUsedAt = &lastUsedAt.Time
		}
		sessions = append(sessions, rs)
	}
	return sessions, rows.Err()
}

// GetRefreshSessionByID returns the refresh session with the given ID, or
// sql.ErrNoRows if not found.
func (s *Store) GetRefreshSessionByID(id string) (*RefreshSession, error) {
	rs := &RefreshSession{}
	var (
		rotatedFrom sql.NullString
		deviceInfo  sql.NullString
		lastUsedAt  sql.NullTime
	)
	err := s.db.QueryRow(
		"SELECT id, user_id, token_hash, created_at, expires_at, rotated_from, device_info, last_used_at, auth_method FROM refresh_sessions WHERE id = ? AND "+provedUserSQL("refresh_sessions.user_id"),
		id,
	).Scan(&rs.ID, &rs.UserID, &rs.TokenHash, &rs.CreatedAt, &rs.ExpiresAt, &rotatedFrom, &deviceInfo, &lastUsedAt, &rs.AuthMethod)
	if err != nil {
		return nil, err
	}
	if rotatedFrom.Valid {
		rs.RotatedFrom = rotatedFrom.String
	}
	if deviceInfo.Valid {
		rs.DeviceInfo = deviceInfo.String
	}
	if lastUsedAt.Valid {
		rs.LastUsedAt = &lastUsedAt.Time
	}
	return rs, nil
}

// TouchRefreshSessionLastUsed updates the last_used_at timestamp for the given
// session ID. This is called when a refresh token is validated (before
// rotation). Errors are non-fatal.
func (s *Store) TouchRefreshSessionLastUsed(id string) error {
	_, err := s.db.Exec(
		"UPDATE refresh_sessions SET last_used_at = ? WHERE id = ?",
		time.Now().UTC(), id,
	)
	if err != nil {
		return fmt.Errorf("touch refresh session last_used: %w", err)
	}
	return nil
}

// DeleteEmailRefreshSessions removes every refresh session made by email, so
// the harvest of a hole dies with the switch.
func (s *Store) DeleteEmailRefreshSessions(ctx context.Context) (int64, error) {
	res, err := s.db.ExecContext(ctx, "DELETE FROM refresh_sessions WHERE auth_method LIKE 'email\\_%' ESCAPE '\\'")
	if err != nil {
		return 0, fmt.Errorf("delete email refresh sessions: %w", err)
	}
	return res.RowsAffected()
}
