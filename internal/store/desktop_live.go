package store

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

const defaultDesktopSessionID = "legacy"
const defaultDriverLease = 60 * time.Second

// ErrDesktopStateConflict reports a conditional desktop save whose expected
// opaque revision token no longer matches the authoritative persisted write
// domain (or whose token is malformed at the store boundary). The handler turns
// it into HTTP 409; no state, tape event, presence, or product event is written
// on conflict.
var ErrDesktopStateConflict = errors.New("desktop state revision conflict")

// desktopSaveAfterPrecheckHook is a test seam called after a conditional save
// passes its preliminary consistent token check and before it enters the write
// transaction / projection append. Tests hold two same-token writers here to
// prove both pass the preliminary check before either commits. Always nil in
// production.
var desktopSaveAfterPrecheckHook func()

// desktopSaveAfterAppendHook is a test seam called after a bound save's
// projection append succeeds and before it returns the dry-run-captured token.
// Tests use it to interleave a second accepted write and prove the first save
// returns the token of its own accepted write, not a later writer's token.
var desktopSaveAfterAppendHook func()

type desktopDryRunResult struct {
	token string
}

type desktopDryRunCondition struct {
	ownerID       string
	desktopID     string
	computerID    string
	sessionID     string
	expectedToken string
	requireMatch  bool
	result        *desktopDryRunResult
}

type desktopDryRunConditionKey struct{}

func withDesktopDryRunCondition(ctx context.Context, cond desktopDryRunCondition) context.Context {
	return context.WithValue(ctx, desktopDryRunConditionKey{}, cond)
}

func desktopDryRunConditionFrom(ctx context.Context) (desktopDryRunCondition, bool) {
	if ctx == nil {
		return desktopDryRunCondition{}, false
	}
	cond, ok := ctx.Value(desktopDryRunConditionKey{}).(desktopDryRunCondition)
	return cond, ok
}

func normalizeDesktopSessionID(sessionID string) string {
	sessionID = strings.TrimSpace(sessionID)
	if sessionID == "" {
		return defaultDesktopSessionID
	}
	return sessionID
}

type desktopQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// desktopSelectScope chooses the single consistent computer scope used for
// state reads, token selection metadata, and dry-run checks.
//   - Unbound test seam (computerID == ""): no filter, preserving existing
//     unscoped-read behavior for package tests.
//   - Bound store: if ANY current-scoped row exists for owner/desktop (across
//     workspaces, app instances, placements, or sessions) choose computerID
//     across ALL tables; else choose legacy unscoped computer_id=” across ALL
//     tables. Never mix current and legacy; rows under any other non-empty
//     computer_id are unrelated siblings and are never read.
func desktopSelectScope(ctx context.Context, q desktopQueryer, ownerID, desktopID, computerID string) (string, bool, error) {
	if computerID == "" {
		return "", false, nil
	}
	var exists int
	err := q.QueryRowContext(ctx,
		`SELECT CASE WHEN
		   EXISTS(SELECT 1 FROM desktop_workspaces WHERE owner_id = ? AND computer_id = ? AND desktop_id = ?)
		OR EXISTS(SELECT 1 FROM desktop_app_instances WHERE owner_id = ? AND computer_id = ? AND desktop_id = ?)
		OR EXISTS(SELECT 1 FROM desktop_window_placements WHERE owner_id = ? AND computer_id = ? AND desktop_id = ?)
		OR EXISTS(SELECT 1 FROM desktop_sessions WHERE owner_id = ? AND computer_id = ? AND desktop_id = ?)
		 THEN 1 ELSE 0 END`,
		ownerID, computerID, desktopID,
		ownerID, computerID, desktopID,
		ownerID, computerID, desktopID,
		ownerID, computerID, desktopID,
	).Scan(&exists)
	if err != nil {
		return "", true, fmt.Errorf("probe desktop state scope: %w", err)
	}
	if exists == 1 {
		return computerID, true, nil
	}
	return "", true, nil
}

func canonicalJSONText(raw string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return ""
	}
	var value any
	if err := json.Unmarshal([]byte(trimmed), &value); err != nil {
		return trimmed
	}
	canonical, err := json.Marshal(value)
	if err != nil {
		return trimmed
	}
	return string(canonical)
}

func normalizeTimestampText(raw string) (string, time.Time) {
	text := strings.TrimSpace(raw)
	if text == "" {
		return "", time.Time{}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999Z07:00",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, text); err == nil {
			utc := parsed.UTC()
			return utc.Format(time.RFC3339Nano), utc
		}
	}
	return text, time.Time{}
}

func normalizeNullableTimestamp(raw sql.NullString) string {
	if !raw.Valid {
		return "null"
	}
	normalized, _ := normalizeTimestampText(raw.String)
	if normalized == "" {
		return "null"
	}
	return normalized
}

type desktopDomainWorkspace struct {
	OwnerID      string `json:"owner_id"`
	ComputerID   string `json:"computer_id"`
	DesktopID    string `json:"desktop_id"`
	WindowsJSON  string `json:"windows_json"`
	ActiveWindow string `json:"active_window"`
	UpdatedAt    string `json:"updated_at"`
}

type desktopDomainAppInstance struct {
	OwnerID            string `json:"owner_id"`
	ComputerID         string `json:"computer_id"`
	DesktopID          string `json:"desktop_id"`
	AppInstanceID      string `json:"app_instance_id"`
	AppID              string `json:"app_id"`
	Title              string `json:"title"`
	AppContextJSON     string `json:"app_context_json"`
	Lifecycle          string `json:"lifecycle"`
	SharedStackRank    int    `json:"shared_stack_rank"`
	LastUsedAt         string `json:"last_used_at"`
	CreatedBySessionID string `json:"created_by_session_id"`
	CreatedAt          string `json:"created_at"`
	UpdatedAt          string `json:"updated_at"`
}

type desktopDomainPlacement struct {
	OwnerID              string `json:"owner_id"`
	ComputerID           string `json:"computer_id"`
	DesktopID            string `json:"desktop_id"`
	SessionID            string `json:"session_id"`
	AppInstanceID        string `json:"app_instance_id"`
	X                    int    `json:"x"`
	Y                    int    `json:"y"`
	Width                int    `json:"width"`
	Height               int    `json:"height"`
	Mode                 string `json:"mode"`
	LocalZIndex          int    `json:"local_z_index"`
	LocalFocused         bool   `json:"local_focused"`
	RestoredGeometryJSON string `json:"restored_geometry_json"`
	UpdatedAt            string `json:"updated_at"`
}

type desktopDomainSession struct {
	OwnerID         string `json:"owner_id"`
	ComputerID      string `json:"computer_id"`
	DesktopID       string `json:"desktop_id"`
	SessionID       string `json:"session_id"`
	DeviceID        string `json:"device_id"`
	ViewportProfile string `json:"viewport_profile"`
	VisibilityState string `json:"visibility_state"`
	LastInputAt     string `json:"last_input_at"`
	DriverUntil     string `json:"driver_until"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
}

type desktopDomainFingerprint struct {
	OwnerID      string                     `json:"owner_id"`
	DesktopID    string                     `json:"desktop_id"`
	Workspaces   []desktopDomainWorkspace   `json:"workspaces"`
	AppInstances []desktopDomainAppInstance `json:"app_instances"`
	Placements   []desktopDomainPlacement   `json:"placements"`
	Sessions     []desktopDomainSession     `json:"sessions"`
}

// desktopDomainFingerprintTx hashes the full persisted write domain a driver
// save can replace/mutate for owner/desktop. It includes BOTH the current
// computer scope and legacy unscoped computer_id=” rows (the only rows writes
// touch/clean); rows under any other non-empty computer_id are unrelated
// siblings and are excluded. It runs inside the caller's consistent read
// snapshot (GET or DryRunProjectionBatchAt) and excludes only the volatile
// in-memory sessionPresence map. Rows carry their own computer_id fields, so
// the token is independent of store binding metadata (replay/restart parity).
func (s *Store) desktopDomainFingerprintTx(ctx context.Context, q desktopQueryer, ownerID, desktopID, computerID string) (string, time.Time, error) {
	var maxTime time.Time
	noteTime := func(normalized string, parsed time.Time) string {
		if parsed.After(maxTime) {
			maxTime = parsed
		}
		return normalized
	}
	noteRawTime := func(raw string) string {
		normalized, parsed := normalizeTimestampText(raw)
		return noteTime(normalized, parsed)
	}
	noteNullableTime := func(raw sql.NullString) string {
		normalized := normalizeNullableTimestamp(raw)
		if raw.Valid {
			if _, parsed := normalizeTimestampText(raw.String); parsed.After(maxTime) {
				maxTime = parsed
			}
		}
		return normalized
	}
	filter := ""
	args := []any{ownerID, desktopID}
	if computerID != "" {
		filter = " AND (computer_id = ? OR computer_id = '')"
		args = append(args, computerID)
	}

	domain := desktopDomainFingerprint{
		OwnerID:      ownerID,
		DesktopID:    desktopID,
		Workspaces:   []desktopDomainWorkspace{},
		AppInstances: []desktopDomainAppInstance{},
		Placements:   []desktopDomainPlacement{},
		Sessions:     []desktopDomainSession{},
	}

	rows, err := q.QueryContext(ctx,
		`SELECT owner_id, computer_id, desktop_id, windows_json, active_window, updated_at
		   FROM desktop_workspaces
		  WHERE owner_id = ? AND desktop_id = ?`+filter+`
		  ORDER BY computer_id ASC`,
		args...)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("query desktop workspace fingerprint: %w", err)
	}
	for rows.Next() {
		var row desktopDomainWorkspace
		var windowsJSON, updatedAt string
		if err := rows.Scan(&row.OwnerID, &row.ComputerID, &row.DesktopID, &windowsJSON, &row.ActiveWindow, &updatedAt); err != nil {
			_ = rows.Close()
			return "", time.Time{}, fmt.Errorf("scan desktop workspace fingerprint: %w", err)
		}
		row.WindowsJSON = canonicalJSONText(windowsJSON)
		row.UpdatedAt = noteRawTime(updatedAt)
		domain.Workspaces = append(domain.Workspaces, row)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return "", time.Time{}, err
	}
	_ = rows.Close()

	instRows, err := q.QueryContext(ctx,
		`SELECT owner_id, computer_id, desktop_id, app_instance_id, app_id, title, app_context_json,
		        lifecycle, shared_stack_rank, last_used_at, created_by_session_id, created_at, updated_at
		   FROM desktop_app_instances
		  WHERE owner_id = ? AND desktop_id = ?`+filter+`
		  ORDER BY computer_id ASC, app_instance_id ASC`,
		args...)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("query desktop app instance fingerprint: %w", err)
	}
	for instRows.Next() {
		var row desktopDomainAppInstance
		var appContextJSON string
		var lastUsedAt, createdAt, updatedAt sql.NullString
		if err := instRows.Scan(&row.OwnerID, &row.ComputerID, &row.DesktopID, &row.AppInstanceID, &row.AppID,
			&row.Title, &appContextJSON, &row.Lifecycle, &row.SharedStackRank, &lastUsedAt,
			&row.CreatedBySessionID, &createdAt, &updatedAt); err != nil {
			_ = instRows.Close()
			return "", time.Time{}, fmt.Errorf("scan desktop app instance fingerprint: %w", err)
		}
		row.AppContextJSON = canonicalJSONText(appContextJSON)
		row.LastUsedAt = noteNullableTime(lastUsedAt)
		row.CreatedAt = noteRawTime(createdAt.String)
		row.UpdatedAt = noteRawTime(updatedAt.String)
		domain.AppInstances = append(domain.AppInstances, row)
	}
	if err := instRows.Err(); err != nil {
		_ = instRows.Close()
		return "", time.Time{}, err
	}
	_ = instRows.Close()

	placeRows, err := q.QueryContext(ctx,
		`SELECT owner_id, computer_id, desktop_id, session_id, app_instance_id,
		        x, y, width, height, mode, local_z_index, local_focused, restored_geometry_json, updated_at
		   FROM desktop_window_placements
		  WHERE owner_id = ? AND desktop_id = ?`+filter+`
		  ORDER BY computer_id ASC, session_id ASC, app_instance_id ASC`,
		args...)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("query desktop placement fingerprint: %w", err)
	}
	for placeRows.Next() {
		var row desktopDomainPlacement
		var restoredRaw, updatedAt string
		if err := placeRows.Scan(&row.OwnerID, &row.ComputerID, &row.DesktopID, &row.SessionID, &row.AppInstanceID,
			&row.X, &row.Y, &row.Width, &row.Height, &row.Mode, &row.LocalZIndex, &row.LocalFocused,
			&restoredRaw, &updatedAt); err != nil {
			_ = placeRows.Close()
			return "", time.Time{}, fmt.Errorf("scan desktop placement fingerprint: %w", err)
		}
		row.RestoredGeometryJSON = canonicalJSONText(restoredRaw)
		row.UpdatedAt = noteRawTime(updatedAt)
		domain.Placements = append(domain.Placements, row)
	}
	if err := placeRows.Err(); err != nil {
		_ = placeRows.Close()
		return "", time.Time{}, err
	}
	_ = placeRows.Close()

	sessRows, err := q.QueryContext(ctx,
		`SELECT owner_id, computer_id, desktop_id, session_id, device_id, viewport_profile,
		        visibility_state, last_input_at, driver_until, created_at, updated_at
		   FROM desktop_sessions
		  WHERE owner_id = ? AND desktop_id = ?`+filter+`
		  ORDER BY computer_id ASC, session_id ASC`,
		args...)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("query desktop session fingerprint: %w", err)
	}
	for sessRows.Next() {
		var row desktopDomainSession
		var lastInputAt, driverUntil sql.NullString
		var createdAt, updatedAt string
		if err := sessRows.Scan(&row.OwnerID, &row.ComputerID, &row.DesktopID, &row.SessionID,
			&row.DeviceID, &row.ViewportProfile, &row.VisibilityState, &lastInputAt, &driverUntil,
			&createdAt, &updatedAt); err != nil {
			_ = sessRows.Close()
			return "", time.Time{}, fmt.Errorf("scan desktop session fingerprint: %w", err)
		}
		row.LastInputAt = noteNullableTime(lastInputAt)
		row.DriverUntil = noteNullableTime(driverUntil)
		row.CreatedAt = noteRawTime(createdAt)
		row.UpdatedAt = noteRawTime(updatedAt)
		domain.Sessions = append(domain.Sessions, row)
	}
	if err := sessRows.Err(); err != nil {
		_ = sessRows.Close()
		return "", time.Time{}, err
	}
	_ = sessRows.Close()

	raw, err := json.Marshal(domain)
	if err != nil {
		return "", time.Time{}, fmt.Errorf("marshal desktop fingerprint: %w", err)
	}
	sum := sha256.Sum256(raw)
	return "sha256:" + hex.EncodeToString(sum[:]), maxTime, nil
}

// GetDesktopStateForSessionRevision returns the owner's latest shared desktop
// state (same fallback semantics as GetDesktopStateForSession) and its opaque
// full-domain fingerprint token, both read in one consistent snapshot
// transaction.
func (s *Store) GetDesktopStateForSessionRevision(ctx context.Context, ownerID, desktopID, sessionID string) (types.DesktopState, string, error) {
	desktopID = normalizeDesktopID(desktopID)
	sessionID = normalizeDesktopSessionID(sessionID)

	tx, err := s.ReadSnapshotTx(ctx)
	if err != nil {
		return types.DesktopState{}, "", fmt.Errorf("begin desktop state read: %w", err)
	}
	defer func() { _ = tx.Rollback() }()
	state, token, _, err := s.desktopStateForSessionTx(ctx, tx, ownerID, desktopID, s.desktopComputerID(), sessionID)
	if err != nil {
		return types.DesktopState{}, "", err
	}
	return state, token, nil
}

// GetDesktopStateForSession returns the persisted desktop state without the
// token (wrapper over GetDesktopStateForSessionRevision).
func (s *Store) GetDesktopStateForSession(ctx context.Context, ownerID, desktopID, sessionID string) (types.DesktopState, error) {
	state, _, err := s.GetDesktopStateForSessionRevision(ctx, ownerID, desktopID, sessionID)
	return state, err
}

func (s *Store) desktopStateForSessionTx(ctx context.Context, q desktopQueryer, ownerID, desktopID, computerID, sessionID string) (types.DesktopState, string, time.Time, error) {
	desktopID = normalizeDesktopID(desktopID)
	sessionID = normalizeDesktopSessionID(sessionID)
	scope, scoped, err := desktopSelectScope(ctx, q, ownerID, desktopID, computerID)
	if err != nil {
		return types.DesktopState{}, "", time.Time{}, err
	}
	state, found, err := s.getSessionAwareDesktopStateTx(ctx, q, ownerID, desktopID, sessionID, scope, scoped)
	if err != nil {
		return types.DesktopState{}, "", time.Time{}, err
	}
	if !found {
		state, err = s.getLegacyDesktopStateTx(ctx, q, ownerID, desktopID, scope, scoped)
		if err != nil {
			return types.DesktopState{}, "", time.Time{}, err
		}
	}
	token, maxTime, err := s.desktopDomainFingerprintTx(ctx, q, ownerID, desktopID, computerID)
	if err != nil {
		return types.DesktopState{}, "", time.Time{}, err
	}
	return state, token, maxTime, nil
}

// SaveDesktopStateForSession stores the owner's canonical app roster, active
// focus, and placement without a token precondition. It exists only as the
// non-HTTP test/migration wrapper around SaveDesktopStateForSessionIfRevision;
// no handler exposes unconditional mode.
func (s *Store) SaveDesktopStateForSession(ctx context.Context, state types.DesktopState, session types.DesktopSessionContext) error {
	_, err := s.SaveDesktopStateForSessionIfRevision(ctx, state, session, nil)
	return err
}

func strictWriteTimestamp(base time.Time, previous time.Time) time.Time {
	if base.IsZero() {
		base = time.Now().UTC()
	}
	base = base.UTC()
	if !previous.IsZero() && !base.After(previous) {
		base = previous.UTC().Add(time.Nanosecond)
	}
	return base.UTC()
}

// SaveDesktopStateForSessionIfRevision atomically saves desktop state when
// expectedToken matches the opaque full-domain token of the current
// authoritative rows (nil is the migration/test wrapper). It returns the new
// opaque token for a driver save, or the current token for a passive session
// (which only upserts in-memory presence). On conflict it returns
// ErrDesktopStateConflict with no state, tape event, or presence write; only
// after a successful driver save does it upsert presence.
func (s *Store) SaveDesktopStateForSessionIfRevision(ctx context.Context, state types.DesktopState, session types.DesktopSessionContext, expectedToken *string) (string, error) {
	desktopID := normalizeDesktopID(state.DesktopID)
	sessionID := normalizeDesktopSessionID(session.SessionID)
	now := state.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	if session.UpdatedAt.IsZero() {
		session.UpdatedAt = now
	}
	if session.IsDriver && session.DriverUntil.IsZero() {
		session.DriverUntil = now.Add(defaultDriverLease)
	}
	if expectedToken != nil {
		token := strings.TrimSpace(*expectedToken)
		if token == "" {
			return "", fmt.Errorf("%w: expected token is required", ErrDesktopStateConflict)
		}
		expectedToken = &token
	}
	if s.projectionTape != nil {
		return s.saveDesktopStateBound(ctx, state, desktopID, sessionID, session, expectedToken, now)
	}
	return s.saveDesktopStateDirect(ctx, state, desktopID, sessionID, session, expectedToken, now)
}

func (s *Store) saveDesktopStateBound(ctx context.Context, state types.DesktopState, desktopID, sessionID string, session types.DesktopSessionContext, expectedToken *string, now time.Time) (string, error) {
	computerID := s.desktopComputerID()
	readTx, err := s.ReadSnapshotTx(ctx)
	if err != nil {
		return "", fmt.Errorf("begin desktop precondition read: %w", err)
	}
	_, currentToken, prevWrite, err := s.desktopStateForSessionTx(ctx, readTx, state.OwnerID, desktopID, computerID, sessionID)
	_ = readTx.Rollback()
	if err != nil {
		return "", err
	}
	if expectedToken != nil && currentToken != *expectedToken {
		return "", fmt.Errorf("%w: expected token %s, current %s", ErrDesktopStateConflict, *expectedToken, currentToken)
	}
	if !session.IsDriver {
		if err := s.upsertDesktopSession(ctx, state.OwnerID, desktopID, sessionID, session); err != nil {
			return "", err
		}
		return currentToken, nil
	}
	if desktopSaveAfterPrecheckHook != nil {
		desktopSaveAfterPrecheckHook()
	}
	writeNow := strictWriteTimestamp(now, prevWrite)
	proj := desktopStateProjection(state, desktopID, sessionID, writeNow)
	dryResult := &desktopDryRunResult{}
	cond := desktopDryRunCondition{
		ownerID:      state.OwnerID,
		desktopID:    desktopID,
		computerID:   computerID,
		sessionID:    sessionID,
		requireMatch: expectedToken != nil,
		result:       dryResult,
	}
	if expectedToken != nil {
		cond.expectedToken = *expectedToken
	}
	appendCtx := withDesktopDryRunCondition(ctx, cond)
	if err := s.projectionTape.appendDesktop(appendCtx, proj); err != nil {
		if errors.Is(err, ErrDesktopStateConflict) {
			return "", fmt.Errorf("%w: %v", ErrDesktopStateConflict, err)
		}
		return "", err
	}
	if dryResult.token == "" {
		return "", fmt.Errorf("desktop state save: projection dry run returned no token")
	}
	if desktopSaveAfterAppendHook != nil {
		desktopSaveAfterAppendHook()
	}
	if err := s.upsertDesktopSession(ctx, state.OwnerID, desktopID, sessionID, session); err != nil {
		return "", err
	}
	return dryResult.token, nil
}

func (s *Store) saveDesktopStateDirect(ctx context.Context, state types.DesktopState, desktopID, sessionID string, session types.DesktopSessionContext, expectedToken *string, now time.Time) (string, error) {
	computerID := s.desktopComputerID()
	preTx, err := s.ReadSnapshotTx(ctx)
	if err != nil {
		return "", fmt.Errorf("begin desktop precondition read: %w", err)
	}
	_, preToken, _, err := s.desktopStateForSessionTx(ctx, preTx, state.OwnerID, desktopID, computerID, sessionID)
	_ = preTx.Rollback()
	if err != nil {
		return "", err
	}
	if expectedToken != nil && preToken != *expectedToken {
		return "", fmt.Errorf("%w: expected token %s, current %s", ErrDesktopStateConflict, *expectedToken, preToken)
	}
	if desktopSaveAfterPrecheckHook != nil && (session.IsDriver || expectedToken != nil) {
		desktopSaveAfterPrecheckHook()
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", fmt.Errorf("begin desktop state transaction: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	_, currentToken, prevWrite, err := s.desktopStateForSessionTx(ctx, tx, state.OwnerID, desktopID, computerID, sessionID)
	if err != nil {
		return "", err
	}
	if expectedToken != nil && currentToken != *expectedToken {
		return "", fmt.Errorf("%w: expected token %s, current %s", ErrDesktopStateConflict, *expectedToken, currentToken)
	}
	if !session.IsDriver {
		if err := tx.Rollback(); err != nil {
			return "", fmt.Errorf("finish passive desktop check: %w", err)
		}
		if err := s.upsertDesktopSession(ctx, state.OwnerID, desktopID, sessionID, session); err != nil {
			return "", err
		}
		return currentToken, nil
	}

	writeNow := strictWriteTimestamp(now, prevWrite)
	windowsJSON, err := json.Marshal(state.Windows)
	if err != nil {
		return "", fmt.Errorf("marshal desktop windows: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM desktop_workspaces WHERE owner_id = ? AND computer_id = '' AND desktop_id = ?`,
		state.OwnerID,
		desktopID,
	); err != nil {
		return "", fmt.Errorf("retire unscoped desktop workspace: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO desktop_workspaces (owner_id, computer_id, desktop_id, windows_json, active_window, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?)
		 ON CONFLICT (owner_id, computer_id, desktop_id) DO UPDATE SET
		   windows_json = excluded.windows_json,
		   active_window = excluded.active_window,
		   updated_at = excluded.updated_at`,
		state.OwnerID,
		computerID,
		desktopID,
		string(windowsJSON),
		state.ActiveWindowID,
		writeNow,
	); err != nil {
		return "", fmt.Errorf("save legacy desktop workspace mirror: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM desktop_app_instances WHERE owner_id = ? AND (computer_id = ? OR computer_id = '') AND desktop_id = ?`,
		state.OwnerID,
		computerID,
		desktopID,
	); err != nil {
		return "", fmt.Errorf("replace desktop app instances: %w", err)
	}
	if _, err := tx.ExecContext(ctx,
		`DELETE FROM desktop_window_placements WHERE owner_id = ? AND (computer_id = ? OR computer_id = '') AND desktop_id = ?`,
		state.OwnerID,
		computerID,
		desktopID,
	); err != nil {
		return "", fmt.Errorf("replace desktop window placements: %w", err)
	}

	presentIDs := make([]string, 0, len(state.Windows))
	for i, win := range state.Windows {
		appInstanceID := strings.TrimSpace(win.WindowID)
		if appInstanceID == "" {
			continue
		}
		stackRank := win.ZIndex
		if stackRank <= 0 {
			stackRank = i + 1
		}
		presentIDs = append(presentIDs, appInstanceID)
		appContextJSON, err := json.Marshal(win.AppContext)
		if err != nil {
			return "", fmt.Errorf("marshal desktop app context: %w", err)
		}
		lifecycle := "open"
		if win.Mode == types.WindowMinimized {
			lifecycle = "minimized"
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO desktop_app_instances (
				owner_id, computer_id, desktop_id, app_instance_id, app_id, title, app_context_json,
				lifecycle, shared_stack_rank, last_used_at, created_by_session_id, created_at, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			state.OwnerID,
			computerID,
			desktopID,
			appInstanceID,
			strings.TrimSpace(win.AppID),
			strings.TrimSpace(win.Title),
			string(appContextJSON),
			lifecycle,
			stackRank,
			writeNow,
			sessionID,
			writeNow,
			writeNow,
		); err != nil {
			return "", fmt.Errorf("insert desktop app instance: %w", err)
		}
		restoredGeometryJSON := ""
		if win.RestoredGeometry != nil {
			raw, err := json.Marshal(win.RestoredGeometry)
			if err != nil {
				return "", fmt.Errorf("marshal restored geometry: %w", err)
			}
			restoredGeometryJSON = string(raw)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO desktop_window_placements (
				owner_id, computer_id, desktop_id, session_id, app_instance_id,
				x, y, width, height, mode, local_z_index, local_focused,
				restored_geometry_json, updated_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			state.OwnerID,
			computerID,
			desktopID,
			sessionID,
			appInstanceID,
			win.Geometry.X,
			win.Geometry.Y,
			win.Geometry.Width,
			win.Geometry.Height,
			string(win.Mode),
			stackRank,
			win.WindowID == state.ActiveWindowID,
			restoredGeometryJSON,
			writeNow,
		); err != nil {
			return "", fmt.Errorf("insert desktop window placement: %w", err)
		}
	}
	if len(presentIDs) == 0 {
		if _, err := tx.ExecContext(ctx,
			`DELETE FROM desktop_window_placements WHERE owner_id = ? AND (computer_id = ? OR computer_id = '') AND desktop_id = ?`,
			state.OwnerID,
			computerID,
			desktopID,
		); err != nil {
			return "", fmt.Errorf("delete desktop placements for empty desktop: %w", err)
		}
	} else if err := deleteDesktopPlacementsNotIn(ctx, tx, state.OwnerID, computerID, desktopID, presentIDs); err != nil {
		return "", err
	}

	_, newToken, _, err := s.desktopStateForSessionTx(ctx, tx, state.OwnerID, desktopID, computerID, sessionID)
	if err != nil {
		return "", err
	}
	if err := tx.Commit(); err != nil {
		return "", fmt.Errorf("commit desktop state transaction: %w", err)
	}
	if err := s.upsertDesktopSession(ctx, state.OwnerID, desktopID, sessionID, session); err != nil {
		return "", err
	}
	return newToken, nil
}

func (s *Store) upsertDesktopSession(_ context.Context, ownerID, desktopID, sessionID string, session types.DesktopSessionContext) error {
	now := session.UpdatedAt
	if now.IsZero() {
		now = time.Now().UTC()
	}
	session.UpdatedAt = now.UTC()
	key := desktopPresenceKey(ownerID, desktopID, sessionID)
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	if s.sessionPresence == nil {
		s.sessionPresence = map[string]types.DesktopSessionContext{}
	}
	s.sessionPresence[key] = session
	return nil
}

func desktopPresenceKey(ownerID, desktopID, sessionID string) string {
	return ownerID + "\x00" + desktopID + "\x00" + sessionID
}

func (s *Store) desktopSessionPresence(ownerID, desktopID, sessionID string) (types.DesktopSessionContext, bool) {
	if s == nil {
		return types.DesktopSessionContext{}, false
	}
	s.presenceMu.Lock()
	defer s.presenceMu.Unlock()
	got, ok := s.sessionPresence[desktopPresenceKey(ownerID, desktopID, sessionID)]
	return got, ok
}

func deleteDesktopPlacementsNotIn(ctx context.Context, tx *sql.Tx, ownerID, computerID, desktopID string, presentIDs []string) error {
	placeholders := make([]string, 0, len(presentIDs))
	args := []any{ownerID, computerID, desktopID}
	for _, id := range presentIDs {
		placeholders = append(placeholders, "?")
		args = append(args, id)
	}
	query := fmt.Sprintf(
		`DELETE FROM desktop_window_placements
		  WHERE owner_id = ? AND (computer_id = ? OR computer_id = '') AND desktop_id = ? AND app_instance_id NOT IN (%s)`,
		strings.Join(placeholders, ","),
	)
	if _, err := tx.ExecContext(ctx, query, args...); err != nil {
		return fmt.Errorf("delete orphan desktop placements: %w", err)
	}
	return nil
}

func (s *Store) getSessionAwareDesktopStateTx(ctx context.Context, q desktopQueryer, ownerID, desktopID, sessionID, scope string, scoped bool) (types.DesktopState, bool, error) {
	query := `SELECT app_instance_id, app_id, title, app_context_json, lifecycle, shared_stack_rank, updated_at
		   FROM desktop_app_instances
		  WHERE owner_id = ? AND desktop_id = ?`
	args := []any{ownerID, desktopID}
	if scoped {
		query += ` AND computer_id = ?`
		args = append(args, scope)
	}
	query += ` ORDER BY shared_stack_rank ASC, updated_at ASC`
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return types.DesktopState{}, false, fmt.Errorf("query desktop app instances: %w", err)
	}
	defer func() { _ = rows.Close() }()

	var instances []desktopAppInstanceRow
	for rows.Next() {
		var row desktopAppInstanceRow
		if err := rows.Scan(&row.appInstanceID, &row.appID, &row.title, &row.appContextJSON, &row.lifecycle, &row.sharedStackRank, &row.updatedRaw); err != nil {
			return types.DesktopState{}, false, fmt.Errorf("scan desktop app instance: %w", err)
		}
		instances = append(instances, row)
	}
	if err := rows.Err(); err != nil {
		return types.DesktopState{}, false, fmt.Errorf("iterate desktop app instances: %w", err)
	}
	if len(instances) == 0 {
		return types.DesktopState{}, false, nil
	}
	if err := rows.Close(); err != nil {
		return types.DesktopState{}, false, fmt.Errorf("close desktop app instances: %w", err)
	}

	var windows []types.WindowState
	activeWindowID := ""
	hadSessionPlacement := false
	updatedAt := time.Now().UTC()
	for _, row := range instances {
		placement, placementFound, err := s.queryLatestDesktopPlacementTx(ctx, q, ownerID, desktopID, row.appInstanceID, scope, scoped)
		if err != nil {
			return types.DesktopState{}, false, err
		}
		win := types.WindowState{
			WindowID: row.appInstanceID,
			AppID:    row.appID,
			Title:    row.title,
			Geometry: types.WindowGeometry{X: 100, Y: 100, Width: 600, Height: 400},
			Mode:     types.WindowNormal,
			ZIndex:   row.sharedStackRank,
		}
		if row.appContextJSON != "" {
			var appContext map[string]any
			if err := json.Unmarshal([]byte(row.appContextJSON), &appContext); err != nil {
				return types.DesktopState{}, false, fmt.Errorf("unmarshal desktop app context: %w", err)
			}
			win.AppContext = appContext
		}
		if placementFound {
			win.Geometry = placement.geometry
			win.Mode = placement.mode
			win.ZIndex = placement.localZIndex
			win.RestoredGeometry = placement.restoredGeometry
			if placement.sessionID == sessionID {
				hadSessionPlacement = true
			}
			if placement.localFocused {
				activeWindowID = row.appInstanceID
			}
			if placement.updatedAt.After(updatedAt) {
				updatedAt = placement.updatedAt
			}
		} else if row.lifecycle == "minimized" {
			win.Mode = types.WindowMinimized
		}
		windows = append(windows, win)
	}
	if activeWindowID == "" && !hadSessionPlacement {
		for _, win := range windows {
			if win.ZIndex >= 0 && (activeWindowID == "" || win.ZIndex > zIndexForWindow(windows, activeWindowID)) {
				activeWindowID = win.WindowID
			}
		}
	}
	return types.DesktopState{
		OwnerID:        ownerID,
		DesktopID:      desktopID,
		Windows:        windows,
		ActiveWindowID: activeWindowID,
		UpdatedAt:      updatedAt,
	}, true, nil
}

type desktopAppInstanceRow struct {
	appInstanceID   string
	appID           string
	title           string
	appContextJSON  string
	lifecycle       string
	sharedStackRank int
	updatedRaw      string
}

type desktopPlacement struct {
	sessionID        string
	geometry         types.WindowGeometry
	mode             types.WindowMode
	localZIndex      int
	localFocused     bool
	restoredGeometry *types.WindowGeometry
	updatedAt        time.Time
}

func (s *Store) queryLatestDesktopPlacementTx(ctx context.Context, q desktopQueryer, ownerID, desktopID, appInstanceID, scope string, scoped bool) (desktopPlacement, bool, error) {
	query := `SELECT session_id, x, y, width, height, mode, local_z_index, local_focused, restored_geometry_json, updated_at
		   FROM desktop_window_placements
		  WHERE owner_id = ? AND desktop_id = ? AND app_instance_id = ?`
	args := []any{ownerID, desktopID, appInstanceID}
	if scoped {
		query += ` AND computer_id = ?`
		args = append(args, scope)
	}
	query += ` ORDER BY updated_at DESC LIMIT 1`
	row := q.QueryRowContext(ctx, query, args...)
	return scanDesktopPlacement(row)
}

func scanDesktopPlacement(row interface{ Scan(...any) error }) (desktopPlacement, bool, error) {
	var p desktopPlacement
	var mode, restoredRaw, updatedRaw string
	if err := row.Scan(
		&p.sessionID,
		&p.geometry.X,
		&p.geometry.Y,
		&p.geometry.Width,
		&p.geometry.Height,
		&mode,
		&p.localZIndex,
		&p.localFocused,
		&restoredRaw,
		&updatedRaw,
	); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return desktopPlacement{}, false, nil
		}
		return desktopPlacement{}, false, fmt.Errorf("scan desktop placement: %w", err)
	}
	p.mode = types.WindowMode(mode)
	if !p.mode.Valid() {
		p.mode = types.WindowNormal
	}
	if strings.TrimSpace(restoredRaw) != "" {
		var restored types.WindowGeometry
		if err := json.Unmarshal([]byte(restoredRaw), &restored); err != nil {
			return desktopPlacement{}, false, fmt.Errorf("unmarshal restored geometry: %w", err)
		}
		p.restoredGeometry = &restored
	}
	parsed, err := time.Parse(time.RFC3339Nano, updatedRaw)
	if err != nil {
		parsed = time.Now().UTC()
	}
	p.updatedAt = parsed
	return p, true, nil
}

func zIndexForWindow(windows []types.WindowState, windowID string) int {
	for _, win := range windows {
		if win.WindowID == windowID {
			return win.ZIndex
		}
	}
	return -1
}

func (s *Store) getLegacyDesktopStateTx(ctx context.Context, q desktopQueryer, ownerID, desktopID, scope string, scoped bool) (types.DesktopState, error) {
	var windowsJSON, updatedAt string
	var activeWindow string

	query := `SELECT windows_json, active_window, updated_at FROM desktop_workspaces WHERE owner_id = ? AND desktop_id = ?`
	args := []any{ownerID, desktopID}
	if scoped {
		query += ` AND computer_id = ?`
		args = append(args, scope)
	}
	query += ` LIMIT 1`
	row := q.QueryRowContext(ctx, query, args...)

	err := row.Scan(&windowsJSON, &activeWindow, &updatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return types.DesktopState{
				OwnerID:        ownerID,
				DesktopID:      desktopID,
				Windows:        []types.WindowState{},
				ActiveWindowID: "",
				UpdatedAt:      time.Now().UTC(),
			}, nil
		}
		return types.DesktopState{}, fmt.Errorf("query legacy desktop state: %w", err)
	}

	var windows []types.WindowState
	if err := json.Unmarshal([]byte(windowsJSON), &windows); err != nil {
		return types.DesktopState{}, fmt.Errorf("unmarshal legacy desktop windows: %w", err)
	}
	parsedTime, err := time.Parse(time.RFC3339Nano, updatedAt)
	if err != nil {
		parsedTime = time.Now().UTC()
	}
	return types.DesktopState{
		OwnerID:        ownerID,
		DesktopID:      desktopID,
		Windows:        windows,
		ActiveWindowID: activeWindow,
		UpdatedAt:      parsedTime,
	}, nil
}

func (s *Store) desktopComputerID() string {
	if s == nil || s.projectionTape == nil {
		return ""
	}
	return strings.TrimSpace(s.projectionTape.computerID)
}
