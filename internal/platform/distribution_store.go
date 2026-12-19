package platform

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/distribution"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// distributionRepo implements distribution.Repository on Store B.
type distributionRepo struct {
	store *Store
}

func newDistributionRepo(s *Store) *distributionRepo {
	return &distributionRepo{store: s}
}

func nullableTimeValue(raw string) any {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}
	t, err := time.Parse(time.RFC3339Nano, raw)
	if err != nil {
		t, err = time.Parse(time.RFC3339, raw)
		if err != nil {
			return nil
		}
	}
	return t.UTC()
}

func timeOrNull(t sql.NullTime) string {
	if !t.Valid {
		return ""
	}
	return t.Time.UTC().Format(time.RFC3339Nano)
}

func (r *distributionRepo) InsertTake(ctx context.Context, ownerID string, rec distribution.TakeRecord) (distribution.TakeRecord, bool, error) {
	var zero distribution.TakeRecord
	db := r.store.corpus()
	respondsJSON := ""
	if rec.RespondsTo != nil {
		raw, _ := json.Marshal(rec.RespondsTo)
		respondsJSON = string(raw)
	}
	rights, _ := json.Marshal(rec.Rights)
	imageJSON := ""
	if rec.Image != nil {
		raw, _ := json.Marshal(rec.Image)
		imageJSON = string(raw)
	}
	sourceTake := ""
	if rec.SourceTakeID != nil {
		sourceTake = *rec.SourceTakeID
	}
	publisher := ""
	if rec.PublisherHandle != nil {
		publisher = *rec.PublisherHandle
	}
	sourceKey := "sha256:" + rec.SHA256
	if sourceTake != "" {
		sourceKey = "take:" + sourceTake
	}
	recordedAt, err := time.Parse(time.RFC3339, rec.RecordedAt)
	if err != nil {
		return zero, false, err
	}
	now := time.Now().UTC()
	res, err := db.ExecContext(ctx, `INSERT INTO distribution_takes (
		take_record_id,owner_id,take_source_key,source_take_id,publisher_handle,recorded_at,duration_seconds,
		audio_url,mime_type,sha256,transcript,title,responds_to_json,rights_json,state,image_json,audio_ref,created_at,updated_at
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT (owner_id, take_source_key) DO NOTHING`,
		rec.TakeRecordID, ownerID, sourceKey, sourceTake, publisher, recordedAt.UTC(), rec.DurationSeconds,
		rec.AudioURL, rec.MimeType, rec.SHA256, rec.Transcript, rec.Title, respondsJSON, string(rights), rec.State,
		imageJSON, rec.AudioRef, now, now)
	if err != nil {
		return zero, false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		existing, err := r.getTakeBySourceKey(ctx, ownerID, sourceKey)
		if err != nil {
			return zero, false, err
		}
		return existing, false, nil
	}
	stored, err := r.GetTake(ctx, ownerID, rec.TakeRecordID)
	if err != nil || stored == nil {
		return rec, true, err
	}
	return *stored, true, nil
}

const distributionTakeColumns = `take_record_id,source_take_id,publisher_handle,recorded_at,duration_seconds,audio_url,
	mime_type,sha256,transcript,title,responds_to_json,rights_json,state,image_json,audio_ref`

func scanDistributionTake(row interface{ Scan(...any) error }) (*distribution.TakeRecord, error) {
	var rec distribution.TakeRecord
	var sourceTake, publisher string
	var recordedAt time.Time
	var respondsJSON, rightsJSON, imageJSON sql.NullString
	if err := row.Scan(&rec.TakeRecordID, &sourceTake, &publisher, &recordedAt, &rec.DurationSeconds, &rec.AudioURL,
		&rec.MimeType, &rec.SHA256, &rec.Transcript, &rec.Title, &respondsJSON, &rightsJSON, &rec.State, &imageJSON, &rec.AudioRef); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if strings.TrimSpace(sourceTake) != "" {
		v := sourceTake
		rec.SourceTakeID = &v
	}
	if strings.TrimSpace(publisher) != "" {
		v := publisher
		rec.PublisherHandle = &v
	}
	rec.RecordedAt = recordedAt.UTC().Format(time.RFC3339)
	if respondsJSON.Valid && respondsJSON.String != "" {
		var resp distribution.TakeRespondsTo
		if err := json.Unmarshal([]byte(respondsJSON.String), &resp); err == nil {
			rec.RespondsTo = &resp
		}
	}
	if rightsJSON.Valid && rightsJSON.String != "" {
		if err := json.Unmarshal([]byte(rightsJSON.String), &rec.Rights); err != nil {
			return nil, err
		}
	}
	if imageJSON.Valid && imageJSON.String != "" {
		var img distribution.ImageFields
		if err := json.Unmarshal([]byte(imageJSON.String), &img); err == nil {
			rec.Image = &img
		}
	}
	return &rec, nil
}

func (r *distributionRepo) GetTake(ctx context.Context, ownerID, takeRecordID string) (*distribution.TakeRecord, error) {
	row := r.store.corpus().QueryRowContext(ctx, `SELECT `+distributionTakeColumns+`
		FROM distribution_takes WHERE owner_id=? AND take_record_id=?`, ownerID, takeRecordID)
	return scanDistributionTake(row)
}

func (r *distributionRepo) getTakeBySourceKey(ctx context.Context, ownerID, sourceKey string) (distribution.TakeRecord, error) {
	row := r.store.corpus().QueryRowContext(ctx, `SELECT `+distributionTakeColumns+`
		FROM distribution_takes WHERE owner_id=? AND take_source_key=?`, ownerID, sourceKey)
	rec, err := scanDistributionTake(row)
	if err != nil {
		return distribution.TakeRecord{}, err
	}
	if rec == nil {
		return distribution.TakeRecord{}, distribution.ErrNotFound
	}
	return *rec, nil
}

func (r *distributionRepo) ListTakes(ctx context.Context, ownerID string, limit int) ([]distribution.TakeRecord, error) {
	rows, err := r.store.corpus().QueryContext(ctx, `SELECT `+distributionTakeColumns+`
		FROM distribution_takes WHERE owner_id=? ORDER BY created_at DESC LIMIT ?`, ownerID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []distribution.TakeRecord{}
	for rows.Next() {
		rec, err := scanDistributionTake(rows)
		if err != nil {
			return nil, err
		}
		if rec != nil {
			out = append(out, *rec)
		}
	}
	return out, rows.Err()
}

const distributionDraftColumns = `draft_id,owner_id,source_json,cuts_json,state,version,version_hash,
	forecast_claims_json,approval_json,scheduled_at,rejection_reason,error,created_at,updated_at`

func scanDistributionDraft(row interface{ Scan(...any) error }) (*distribution.DistributionDraft, error) {
	var d distribution.DistributionDraft
	var sourceJSON, cutsJSON, claimsJSON, approvalJSON, rejection, errText string
	var scheduled sql.NullTime
	var createdAt, updatedAt time.Time
	if err := row.Scan(&d.DraftID, &d.OwnerID, &sourceJSON, &cutsJSON, &d.State, &d.Version, &d.VersionHash,
		&claimsJSON, &approvalJSON, &scheduled, &rejection, &errText, &createdAt, &updatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if err := json.Unmarshal([]byte(sourceJSON), &d.Source); err != nil {
		return nil, fmt.Errorf("distribution draft %s source: %w", d.DraftID, err)
	}
	if err := json.Unmarshal([]byte(cutsJSON), &d.Cuts); err != nil {
		return nil, fmt.Errorf("distribution draft %s cuts: %w", d.DraftID, err)
	}
	if strings.TrimSpace(claimsJSON) != "" {
		if err := json.Unmarshal([]byte(claimsJSON), &d.ForecastClaims); err != nil {
			return nil, fmt.Errorf("distribution draft %s claims: %w", d.DraftID, err)
		}
	}
	if d.ForecastClaims == nil {
		d.ForecastClaims = []distribution.ForecastClaim{}
	}
	if strings.TrimSpace(approvalJSON) != "" {
		var ap distribution.ApprovalRecord
		if err := json.Unmarshal([]byte(approvalJSON), &ap); err == nil {
			d.Approval = &ap
		}
	}
	d.ScheduledAt = timeOrNull(scheduled)
	d.RejectionReason = rejection
	d.Error = errText
	d.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
	d.UpdatedAt = updatedAt.UTC().Format(time.RFC3339Nano)
	return &d, nil
}

func (r *distributionRepo) InsertDraft(ctx context.Context, d distribution.DistributionDraft, sourceKey string) (distribution.DistributionDraft, bool, error) {
	var zero distribution.DistributionDraft
	if d.ForecastClaims == nil {
		d.ForecastClaims = []distribution.ForecastClaim{}
	}
	sourceJSON, err := json.Marshal(d.Source)
	if err != nil {
		return zero, false, err
	}
	cutsJSON, err := json.Marshal(d.Cuts)
	if err != nil {
		return zero, false, err
	}
	claimsJSON, _ := json.Marshal(d.ForecastClaims)
	approvalJSON := ""
	if d.Approval != nil {
		raw, _ := json.Marshal(d.Approval)
		approvalJSON = string(raw)
	}
	createdAt := parseTimeOrNow(d.CreatedAt)
	updatedAt := parseTimeOrNow(d.UpdatedAt)
	var key any
	if strings.TrimSpace(sourceKey) != "" {
		key = strings.TrimSpace(sourceKey)
	}
	res, err := r.store.corpus().ExecContext(ctx, `INSERT INTO distribution_drafts (
		draft_id,owner_id,source_key,source_json,cuts_json,state,version,version_hash,
		forecast_claims_json,approval_json,scheduled_at,rejection_reason,error,created_at,updated_at
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT (owner_id, source_key) DO NOTHING`,
		d.DraftID, d.OwnerID, key, string(sourceJSON), string(cutsJSON), d.State, d.Version, d.VersionHash,
		string(claimsJSON), approvalJSON, nullableTimeValue(d.ScheduledAt), d.RejectionReason, d.Error, createdAt, updatedAt)
	if err != nil {
		return zero, false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 && key != nil {
		existing, err := r.getDraftBySourceKey(ctx, d.OwnerID, strings.TrimSpace(sourceKey))
		if err != nil {
			return zero, false, err
		}
		return existing, false, nil
	}
	stored, err := r.GetDraft(ctx, d.OwnerID, d.DraftID)
	if err != nil || stored == nil {
		return d, true, err
	}
	return *stored, true, nil
}

func parseTimeOrNow(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Now().UTC()
	}
	if t, err := time.Parse(time.RFC3339Nano, raw); err == nil {
		return t.UTC()
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC()
	}
	return time.Now().UTC()
}

func (r *distributionRepo) GetDraft(ctx context.Context, ownerID, draftID string) (*distribution.DistributionDraft, error) {
	row := r.store.corpus().QueryRowContext(ctx, `SELECT `+distributionDraftColumns+`
		FROM distribution_drafts WHERE owner_id=? AND draft_id=?`, ownerID, draftID)
	return scanDistributionDraft(row)
}

func (r *distributionRepo) getDraftBySourceKey(ctx context.Context, ownerID, sourceKey string) (distribution.DistributionDraft, error) {
	row := r.store.corpus().QueryRowContext(ctx, `SELECT `+distributionDraftColumns+`
		FROM distribution_drafts WHERE owner_id=? AND source_key=?`, ownerID, sourceKey)
	d, err := scanDistributionDraft(row)
	if err != nil {
		return distribution.DistributionDraft{}, err
	}
	if d == nil {
		return distribution.DistributionDraft{}, distribution.ErrNotFound
	}
	return *d, nil
}

func (r *distributionRepo) UpdateDraft(ctx context.Context, d distribution.DistributionDraft, expectedState string, expectedVersion int) error {
	sourceJSON, err := json.Marshal(d.Source)
	if err != nil {
		return err
	}
	cutsJSON, err := json.Marshal(d.Cuts)
	if err != nil {
		return err
	}
	if d.ForecastClaims == nil {
		d.ForecastClaims = []distribution.ForecastClaim{}
	}
	claimsJSON, _ := json.Marshal(d.ForecastClaims)
	approvalJSON := ""
	if d.Approval != nil {
		raw, _ := json.Marshal(d.Approval)
		approvalJSON = string(raw)
	}
	res, err := r.store.corpus().ExecContext(ctx, `UPDATE distribution_drafts SET
		source_json=?,cuts_json=?,state=?,version=?,version_hash=?,forecast_claims_json=?,approval_json=?,
		scheduled_at=?,rejection_reason=?,error=?,updated_at=?
		WHERE draft_id=? AND owner_id=? AND state=? AND version=?`,
		string(sourceJSON), string(cutsJSON), d.State, d.Version, d.VersionHash, string(claimsJSON), approvalJSON,
		nullableTimeValue(d.ScheduledAt), d.RejectionReason, d.Error, parseTimeOrNow(d.UpdatedAt),
		d.DraftID, d.OwnerID, expectedState, expectedVersion)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return fmt.Errorf("%w: draft %s changed concurrently (state %s, version %d)", distribution.ErrConflict, d.DraftID, expectedState, expectedVersion)
	}
	return nil
}

func (r *distributionRepo) ListDrafts(ctx context.Context, ownerID, state string, limit int) ([]distribution.DistributionDraft, error) {
	query := `SELECT ` + distributionDraftColumns + ` FROM distribution_drafts WHERE owner_id=?`
	args := []any{ownerID}
	if state != "" {
		query += ` AND state=?`
		args = append(args, state)
	}
	query += ` ORDER BY updated_at DESC LIMIT ?`
	args = append(args, limit)
	rows, err := r.store.corpus().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []distribution.DistributionDraft{}
	for rows.Next() {
		d, err := scanDistributionDraft(rows)
		if err != nil {
			return nil, err
		}
		if d != nil {
			out = append(out, *d)
		}
	}
	return out, rows.Err()
}

func (r *distributionRepo) ClaimDraftForPublish(ctx context.Context, ownerID, draftID string, now time.Time) (*distribution.DistributionDraft, bool, error) {
	res, err := r.store.corpus().ExecContext(ctx, `UPDATE distribution_drafts
		SET state='publishing', updated_at=?
		WHERE owner_id=? AND draft_id=? AND state='approved' AND (scheduled_at IS NULL OR scheduled_at <= ?)`,
		now.UTC(), ownerID, draftID, now.UTC())
	if err != nil {
		return nil, false, err
	}
	n, _ := res.RowsAffected()
	draft, err := r.GetDraft(ctx, ownerID, draftID)
	if err != nil {
		return nil, false, err
	}
	if draft == nil {
		return nil, false, nil
	}
	return draft, n == 1, nil
}

func (r *distributionRepo) ListScheduledDue(ctx context.Context, now time.Time, limit int) ([]distribution.DistributionDraft, error) {
	rows, err := r.store.corpus().QueryContext(ctx, `SELECT `+distributionDraftColumns+`
		FROM distribution_drafts WHERE state='approved' AND scheduled_at IS NOT NULL AND scheduled_at <= ?
		ORDER BY scheduled_at LIMIT ?`, now.UTC(), limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []distribution.DistributionDraft{}
	for rows.Next() {
		d, err := scanDistributionDraft(rows)
		if err != nil {
			return nil, err
		}
		if d != nil {
			out = append(out, *d)
		}
	}
	return out, rows.Err()
}

func (r *distributionRepo) SaveApproval(ctx context.Context, d distribution.DistributionDraft, ap distribution.ApprovalRow, expectedState string) error {
	tx, err := r.store.corpus().BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	platformsJSON, _ := json.Marshal(ap.Platforms)
	approvedAt := parseTimeOrNow(ap.ApprovedAt)
	if _, err := tx.ExecContext(ctx, `INSERT INTO distribution_approvals (
		approval_id,owner_id,draft_id,version_hash,platforms_json,approved_by,auth_method,approved_at,
		owner_act_receipt_digest,owner_act_receipt_id,owner_act_nonce,created_at
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?)`,
		ap.ApprovalID, ap.OwnerID, ap.DraftID, ap.VersionHash, string(platformsJSON), ap.ApprovedBy,
		ap.AuthMethod, approvedAt, ap.ReceiptDigest, ap.ReceiptID, ap.Nonce, time.Now().UTC()); err != nil {
		if isUniqueViolation(err, "distribution_approvals_receipt_uq") {
			return distribution.ErrReceiptReplayed
		}
		if isUniqueViolation(err, "distribution_approvals_draft_version_uq") {
			return distribution.ErrAlreadyApproved
		}
		return err
	}
	cutsJSON, err := json.Marshal(d.Cuts)
	if err != nil {
		return err
	}
	sourceJSON, _ := json.Marshal(d.Source)
	claimsJSON, _ := json.Marshal(d.ForecastClaims)
	approvalJSON := ""
	if d.Approval != nil {
		raw, _ := json.Marshal(d.Approval)
		approvalJSON = string(raw)
	}
	res, err := tx.ExecContext(ctx, `UPDATE distribution_drafts SET
		source_json=?,cuts_json=?,state=?,version_hash=?,forecast_claims_json=?,approval_json=?,
		scheduled_at=?,error=?,updated_at=?
		WHERE draft_id=? AND owner_id=? AND state=? AND version_hash=? AND version=?`,
		string(sourceJSON), string(cutsJSON), d.State, d.VersionHash, string(claimsJSON), approvalJSON,
		nullableTimeValue(d.ScheduledAt), d.Error, parseTimeOrNow(d.UpdatedAt),
		d.DraftID, d.OwnerID, expectedState, d.VersionHash, d.Version)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n != 1 {
		return fmt.Errorf("%w: draft %s changed concurrently before approval", distribution.ErrConflict, d.DraftID)
	}
	return tx.Commit()
}

func isUniqueViolation(err error, constraint string) bool {
	if err == nil {
		return false
	}
	return strings.Contains(err.Error(), constraint)
}

const distributionApprovalColumns = `approval_id,owner_id,draft_id,version_hash,platforms_json,approved_by,auth_method,
	approved_at,owner_act_receipt_digest,owner_act_receipt_id,owner_act_nonce`

func scanApproval(row interface{ Scan(...any) error }) (*distribution.ApprovalRow, error) {
	var ap distribution.ApprovalRow
	var platformsJSON string
	var approvedAt time.Time
	if err := row.Scan(&ap.ApprovalID, &ap.OwnerID, &ap.DraftID, &ap.VersionHash, &platformsJSON, &ap.ApprovedBy,
		&ap.AuthMethod, &approvedAt, &ap.ReceiptDigest, &ap.ReceiptID, &ap.Nonce); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if err := json.Unmarshal([]byte(platformsJSON), &ap.Platforms); err != nil {
		return nil, err
	}
	ap.ApprovedAt = approvedAt.UTC().Format(time.RFC3339Nano)
	return &ap, nil
}

func (r *distributionRepo) GetApproval(ctx context.Context, draftID, versionHash string) (*distribution.ApprovalRow, error) {
	row := r.store.corpus().QueryRowContext(ctx, `SELECT `+distributionApprovalColumns+`
		FROM distribution_approvals WHERE draft_id=? AND version_hash=?`, draftID, versionHash)
	return scanApproval(row)
}

func (r *distributionRepo) GetApprovalByReceipt(ctx context.Context, receiptDigest string) (*distribution.ApprovalRow, error) {
	row := r.store.corpus().QueryRowContext(ctx, `SELECT `+distributionApprovalColumns+`
		FROM distribution_approvals WHERE owner_act_receipt_digest=?`, receiptDigest)
	return scanApproval(row)
}

func claimTag(rec types.CommitmentRecord, prefix string) string {
	if rec.Calibration == nil || rec.Calibration.Claim == nil {
		return ""
	}
	for _, tag := range rec.Calibration.Claim.Tags {
		if v, ok := strings.CutPrefix(tag, prefix); ok {
			return v
		}
	}
	return ""
}

func (r *distributionRepo) SaveClaims(ctx context.Context, ownerID, draftID string, records []types.CommitmentRecord) error {
	if len(records) == 0 {
		return nil
	}
	now := time.Now().UTC()
	for _, rec := range records {
		raw, err := json.Marshal(rec)
		if err != nil {
			return err
		}
		_, err = r.store.corpus().ExecContext(ctx, `INSERT INTO distribution_claims (
			claim_id,owner_id,draft_id,cut_id,platform,metric,record_json,created_at
		) VALUES (?,?,?,?,?,?,?,?) ON CONFLICT (claim_id) DO NOTHING`,
			rec.RecordID, ownerID, draftID, claimTag(rec, "cut:"), claimTag(rec, "platform:"),
			claimTag(rec, "metric:"), string(raw), now)
		if err != nil {
			return err
		}
	}
	return nil
}

func (r *distributionRepo) GetClaimRecord(ctx context.Context, claimID string) (*types.CommitmentRecord, error) {
	var raw string
	err := r.store.corpus().QueryRowContext(ctx, `SELECT record_json FROM distribution_claims WHERE claim_id=?`, claimID).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var rec types.CommitmentRecord
	if err := json.Unmarshal([]byte(raw), &rec); err != nil {
		return nil, err
	}
	return &rec, nil
}

func (r *distributionRepo) listClaimRecords(ctx context.Context, query string, args ...any) ([]types.CommitmentRecord, error) {
	rows, err := r.store.corpus().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []types.CommitmentRecord{}
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var rec types.CommitmentRecord
		if err := json.Unmarshal([]byte(raw), &rec); err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, rows.Err()
}

func (r *distributionRepo) ListClaimRecords(ctx context.Context, ownerID string) ([]types.CommitmentRecord, error) {
	return r.listClaimRecords(ctx, `SELECT record_json FROM distribution_claims WHERE owner_id=? ORDER BY created_at ASC`, ownerID)
}

func (r *distributionRepo) ListForecastRecords(ctx context.Context, ownerID, draftID string) ([]types.CommitmentRecord, error) {
	return r.listClaimRecords(ctx, `SELECT record_json FROM distribution_claims WHERE owner_id=? AND draft_id=? ORDER BY created_at ASC`, ownerID, draftID)
}

func (r *distributionRepo) SaveSettlement(ctx context.Context, ownerID, claimID string, rec types.CommitmentRecord, outcome string, brier *float64) (bool, error) {
	raw, err := json.Marshal(rec)
	if err != nil {
		return false, err
	}
	var brierValue any
	if brier != nil {
		brierValue = *brier
	}
	res, err := r.store.corpus().ExecContext(ctx, `INSERT INTO distribution_claim_settlements (
		claim_id,settlement_id,owner_id,record_json,outcome,brier,created_at
	) VALUES (?,?,?,?,?,?,?) ON CONFLICT (claim_id) DO NOTHING`,
		claimID, rec.RecordID, ownerID, string(raw), outcome, brierValue, time.Now().UTC())
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (r *distributionRepo) SettlementExists(ctx context.Context, claimID string) (bool, error) {
	var count int
	if err := r.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM distribution_claim_settlements WHERE claim_id=?`, claimID).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *distributionRepo) ListSettlementRecords(ctx context.Context, ownerID string) ([]types.CommitmentRecord, error) {
	return r.listClaimRecords(ctx, `SELECT record_json FROM distribution_claim_settlements WHERE owner_id=? ORDER BY created_at ASC`, ownerID)
}

func (r *distributionRepo) SaveMetric(ctx context.Context, m distribution.MetricSnapshot) (distribution.MetricSnapshot, bool, error) {
	var zero distribution.MetricSnapshot
	windowStart := nullableTimeValue(m.WindowStart)
	windowEnd, err := time.Parse(time.RFC3339, m.WindowEnd)
	if err != nil {
		return zero, false, err
	}
	fetchedAt, err := time.Parse(time.RFC3339, m.FetchedAt)
	if err != nil {
		return zero, false, err
	}
	res, err := r.store.corpus().ExecContext(ctx, `INSERT INTO distribution_metrics (
		metric_id,owner_id,draft_id,cut_id,platform,metric,value,threshold,window_start,window_end,
		window_complete,provenance_source,provenance_ref,fetched_at,created_at
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT (owner_id, draft_id, cut_id, metric, window_end, provenance_source, provenance_ref) DO NOTHING`,
		m.MetricID, m.OwnerID, m.DraftID, m.CutID, m.Platform, m.Metric, m.Value, m.Threshold, windowStart,
		windowEnd.UTC(), m.WindowComplete, m.Provenance.Source, m.Provenance.Ref, fetchedAt.UTC(), time.Now().UTC())
	if err != nil {
		return zero, false, err
	}
	n, _ := res.RowsAffected()
	if n == 1 {
		return m, true, nil
	}
	existing, err := r.getMetricByKey(ctx, m, windowEnd.UTC())
	if err != nil {
		return zero, false, err
	}
	return existing, false, nil
}

const distributionMetricColumns = `metric_id,owner_id,draft_id,cut_id,platform,metric,value,threshold,
	window_start,window_end,window_complete,provenance_source,provenance_ref,fetched_at`

func scanMetric(row interface{ Scan(...any) error }) (*distribution.MetricSnapshot, error) {
	var m distribution.MetricSnapshot
	var windowStart sql.NullTime
	var windowEnd, fetchedAt time.Time
	if err := row.Scan(&m.MetricID, &m.OwnerID, &m.DraftID, &m.CutID, &m.Platform, &m.Metric, &m.Value, &m.Threshold,
		&windowStart, &windowEnd, &m.WindowComplete, &m.Provenance.Source, &m.Provenance.Ref, &fetchedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil
		}
		return nil, err
	}
	if windowStart.Valid {
		m.WindowStart = windowStart.Time.UTC().Format(time.RFC3339)
	}
	m.WindowEnd = windowEnd.UTC().Format(time.RFC3339)
	m.FetchedAt = fetchedAt.UTC().Format(time.RFC3339)
	return &m, nil
}

func (r *distributionRepo) getMetricByKey(ctx context.Context, m distribution.MetricSnapshot, windowEnd time.Time) (distribution.MetricSnapshot, error) {
	row := r.store.corpus().QueryRowContext(ctx, `SELECT `+distributionMetricColumns+`
		FROM distribution_metrics WHERE owner_id=? AND draft_id=? AND cut_id=? AND metric=? AND window_end=?
		AND provenance_source=? AND provenance_ref=?`,
		m.OwnerID, m.DraftID, m.CutID, m.Metric, windowEnd, m.Provenance.Source, m.Provenance.Ref)
	stored, err := scanMetric(row)
	if err != nil {
		return distribution.MetricSnapshot{}, err
	}
	if stored == nil {
		return distribution.MetricSnapshot{}, distribution.ErrNotFound
	}
	return *stored, nil
}

func (r *distributionRepo) ListMetrics(ctx context.Context, ownerID, draftID string) ([]distribution.MetricSnapshot, error) {
	rows, err := r.store.corpus().QueryContext(ctx, `SELECT `+distributionMetricColumns+`
		FROM distribution_metrics WHERE owner_id=? AND draft_id=? ORDER BY fetched_at ASC`, ownerID, draftID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []distribution.MetricSnapshot{}
	for rows.Next() {
		m, err := scanMetric(rows)
		if err != nil {
			return nil, err
		}
		if m != nil {
			out = append(out, *m)
		}
	}
	return out, rows.Err()
}

func (r *distributionRepo) SaveLesson(ctx context.Context, l distribution.Lesson) (bool, error) {
	evidence, _ := json.Marshal(l.Evidence)
	if l.Evidence == nil {
		evidence = []byte("[]")
	}
	var brier any
	if l.Brier != nil {
		brier = *l.Brier
	}
	res, err := r.store.corpus().ExecContext(ctx, `INSERT INTO distribution_lessons (
		lesson_id,owner_id,draft_id,cut_id,platform,claim_id,metric,outcome,value,threshold,brier,text,evidence_json,created_at
	) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?)
	ON CONFLICT (lesson_id) DO NOTHING`,
		l.LessonID, l.OwnerID, l.DraftID, l.CutID, l.Platform, l.ClaimID, l.Metric, l.Outcome, l.Value,
		l.Threshold, brier, l.Text, string(evidence), parseTimeOrNow(l.CreatedAt))
	if err != nil {
		return false, err
	}
	n, _ := res.RowsAffected()
	return n == 1, nil
}

func (r *distributionRepo) ListLessons(ctx context.Context, ownerID, draftID string) ([]distribution.Lesson, error) {
	query := `SELECT lesson_id,owner_id,draft_id,cut_id,platform,claim_id,metric,outcome,value,threshold,
		brier,text,evidence_json,created_at FROM distribution_lessons WHERE owner_id=?`
	args := []any{ownerID}
	if strings.TrimSpace(draftID) != "" {
		query += ` AND draft_id=?`
		args = append(args, draftID)
	}
	query += ` ORDER BY created_at ASC`
	rows, err := r.store.corpus().QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []distribution.Lesson{}
	for rows.Next() {
		var l distribution.Lesson
		var brier sql.NullFloat64
		var evidenceJSON string
		var createdAt time.Time
		if err := rows.Scan(&l.LessonID, &l.OwnerID, &l.DraftID, &l.CutID, &l.Platform, &l.ClaimID, &l.Metric,
			&l.Outcome, &l.Value, &l.Threshold, &brier, &l.Text, &evidenceJSON, &createdAt); err != nil {
			return nil, err
		}
		if brier.Valid {
			b := brier.Float64
			l.Brier = &b
		}
		_ = json.Unmarshal([]byte(evidenceJSON), &l.Evidence)
		if l.Evidence == nil {
			l.Evidence = []string{}
		}
		l.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
		out = append(out, l)
	}
	return out, rows.Err()
}

func (r *distributionRepo) SaveCard(ctx context.Context, digest, draftID, cutID string, bytesLen, width, height int) error {
	_, err := r.store.corpus().ExecContext(ctx, `INSERT INTO distribution_cards
		(digest,draft_id,cut_id,bytes,width,height,created_at) VALUES (?,?,?,?,?,?,?)
		ON CONFLICT (digest) DO NOTHING`,
		digest, draftID, cutID, bytesLen, width, height, time.Now().UTC())
	return err
}

func (r *distributionRepo) GetCard(ctx context.Context, digest string) (bool, error) {
	var count int
	if err := r.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM distribution_cards WHERE digest=?`, digest).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

func (r *distributionRepo) distributionCardsLiveSet(ctx context.Context, live map[string]struct{}) error {
	rows, err := r.store.corpus().QueryContext(ctx, `SELECT digest FROM distribution_cards`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var digest string
		if err := rows.Scan(&digest); err != nil {
			return err
		}
		live[digest] = struct{}{}
	}
	return rows.Err()
}
