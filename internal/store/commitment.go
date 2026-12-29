package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Commitment records (mission R2): precommitment/act records persisted as
// objectgraph objects of kind choir.commitment_record — never a third store.
// The record body is the typed CommitmentRecord; scalar scores are derived
// views over it, so the rich body is retained for later rescoring.

// AppendCommitmentRecord mints a commitment record object idempotently: the
// canonical id derives from (owner, computer, recordID) and the not-exists
// condition makes a replayed commit re-mint nothing. Returns the canonical id.
func (s *Store) AppendCommitmentRecord(ctx context.Context, ownerID, computerID string, rec types.CommitmentRecord) (string, error) {
	if rec.RecordID == "" {
		return "", fmt.Errorf("commitment record requires a record_id")
	}
	if rec.Provenance.AgentID == "" {
		return "", fmt.Errorf("commitment record %s requires a committing agent", rec.RecordID)
	}
	// Every Autoradio record kind is owner-private by label (design 12.2): a
	// record of a kind outside the table, or without its label, is not stored.
	if err := types.CheckAutoradioLabel(rec); err != nil {
		return "", err
	}
	// The same rule for the chat record kinds (K18 G3).
	if err := types.CheckChatLabel(rec); err != nil {
		return "", err
	}
	now := time.Now().UTC()
	metadata := map[string]any{
		"record_id":   rec.RecordID,
		"agent_id":    rec.Provenance.AgentID,
		"model_id":    rec.Provenance.ModelID,
		"discrepancy": string(rec.Discrepancy),
		"schema_id":   rec.SchemaID,
		"created_at":  now.UTC().Format(time.RFC3339Nano),
		"updated_at":  now.UTC().Format(time.RFC3339Nano),
	}
	obj, err := lifecycleObject(ogKindCommitmentRecord, ownerID, computerID, rec.RecordID, rec, metadata, now, now)
	if err != nil {
		return "", err
	}
	condition := objectgraph.ObjectCondition{CanonicalID: obj.CanonicalID, Exists: false}
	if err := s.ogStore.PutBatchConditional(ctx, []objectgraph.ObjectCondition{condition}, objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
		if errors.Is(err, objectgraph.ErrConflict) {
			return obj.CanonicalID, nil // already committed — idempotent
		}
		return "", err
	}
	return obj.CanonicalID, nil
}

// CommitmentRecordExists reports whether the deterministic commitment-record
// identity is already durable. Reducer crash recovery uses this as the
// cross-store prepare witness before it idempotently replays the tray.
func (s *Store) CommitmentRecordExists(ctx context.Context, ownerID, computerID, recordID string) (bool, error) {
	if recordID == "" {
		return false, fmt.Errorf("commitment record requires a record_id")
	}
	canonicalID, err := lifecycleCanonicalID(ogKindCommitmentRecord, ownerID, computerID, recordID)
	if err != nil {
		return false, err
	}
	if s == nil || s.ogStore == nil {
		return false, fmt.Errorf("commitment record lookup: object graph not initialized")
	}
	var reader objectgraph.Store = s.ogStore
	if stage := inboxStage(ctx); stage != nil {
		reader = stage
	}
	obj, err := reader.GetObject(ctx, canonicalID)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return !obj.Tombstone && obj.ObjectKind == ogKindCommitmentRecord, nil
}

// ListCommitmentRecords lists commitment records for one owner/computer,
// optionally scoped to a single addressee (the ledger-side target-desk
// binding). addressee=="" returns all records. Used by the Texture
// evidence-seam dual-read; ordering is by canonical record id (stable,
// content-derived), newest-first by object update time is not meaningful for
// append-only records.
func (s *Store) ListCommitmentRecords(ctx context.Context, ownerID, computerID, addressee string, limit int) ([]types.CommitmentRecord, error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID, addressee = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(addressee)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("commitment record list requires owner and computer")
	}
	matches := []objectgraph.JSONFieldMatch{}
	if addressee != "" {
		matches = append(matches, objectgraph.JSONFieldMatch{JSONPath: "$.addressee", Value: addressee})
	}
	objs, err := s.ogListByOwnerAndBody(ctx, ogKindCommitmentRecord, ownerID, matches, limit)
	if err != nil {
		return nil, err
	}
	records := make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		if obj.Tombstone || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		var rec types.CommitmentRecord
		if err := ogDecode(obj, &rec); err != nil {
			return nil, fmt.Errorf("commitment record decode %s: %w", obj.CanonicalID, err)
		}
		records = append(records, rec)
	}
	return records, nil
}

// subjectRefKeyRe bounds the subject_refs key a list matches on.
var subjectRefKeyRe = regexp.MustCompile(`^[a-z][a-z0-9_]{0,39}$`)

// ListCommitmentRecordsBySubjectRef lists commitment records for one
// owner/computer whose subject_refs[key] is value (the install review's
// records of one publisher, MA7.6).
func (s *Store) ListCommitmentRecordsBySubjectRef(ctx context.Context, ownerID, computerID, key, value string, limit int) ([]types.CommitmentRecord, error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID, value = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(value)
	if ownerID == "" || computerID == "" || value == "" || !subjectRefKeyRe.MatchString(key) {
		return nil, fmt.Errorf("commitment record list by subject ref requires owner, computer, a key and a value")
	}
	objs, err := s.ogListByOwnerAndBody(ctx, ogKindCommitmentRecord, ownerID, []objectgraph.JSONFieldMatch{{JSONPath: "$.subject_refs." + key, Value: value}}, limit)
	if err != nil {
		return nil, err
	}
	records := make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		if obj.Tombstone || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		var rec types.CommitmentRecord
		if err := ogDecode(obj, &rec); err != nil {
			return nil, fmt.Errorf("commitment record decode %s: %w", obj.CanonicalID, err)
		}
		records = append(records, rec)
	}
	return records, nil
}

// ListCommitmentRecordsBySubjectRefPage lists live commitment records for one
// owner/computer whose subject_refs[key] equals value in ascending obj_id
// order using keyset pagination, with strict decoding and no silent total cap.
// next is "" when the final page has been read.
func (s *Store) ListCommitmentRecordsBySubjectRefPage(ctx context.Context, ownerID, computerID, key, value, after string, limit int) (records []types.CommitmentRecord, next string, err error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID, value = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(value)
	if ownerID == "" || computerID == "" || value == "" || !subjectRefKeyRe.MatchString(key) {
		return nil, "", fmt.Errorf("commitment record page by subject ref requires owner, computer, a key and a value")
	}
	afterID, err := calibrationCursor(after)
	if err != nil {
		return nil, "", err
	}
	return s.calibrationBodyPage(ctx, objectgraph.BodyPageQuery{
		Kind:       string(ogKindCommitmentRecord),
		OwnerID:    ownerID,
		ComputerID: computerID,
		Matches: []objectgraph.JSONFieldMatch{
			{JSONPath: "$.subject_refs." + key, Value: value},
		},
		AfterObjID: afterID,
		Descending: false,
		Limit:      limit,
	})
}

// ListCommitmentRecordsBySubjectRefOfComputer is ListCommitmentRecordsBySubjectRef
// with the computer filter in the query, so the limit counts only this
// computer's rows (the run sheet replay pages by it: another identity's rows
// must not shorten its window), and lenient: a row whose envelope does not
// decode is skipped and counted, not an error. rows is every row the query
// returned (decoded or not), so a caller can tell a short page from a full
// one. Only a failed query is an error. A record written without a
// computer_id in its body does not match.
func (s *Store) ListCommitmentRecordsBySubjectRefOfComputer(ctx context.Context, ownerID, computerID, key, value string, limit int) (records []types.CommitmentRecord, undecodable, rows int, err error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID, value = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(value)
	if ownerID == "" || computerID == "" || value == "" || !subjectRefKeyRe.MatchString(key) {
		return nil, 0, 0, fmt.Errorf("commitment record list by subject ref requires owner, computer, a key and a value")
	}
	objs, err := s.ogListByOwnerAndBody(ctx, ogKindCommitmentRecord, ownerID, []objectgraph.JSONFieldMatch{
		{JSONPath: "$.subject_refs." + key, Value: value},
		{JSONPath: "$.computer_id", Value: computerID},
	}, limit)
	if err != nil {
		return nil, 0, 0, err
	}
	records = make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		rows++ // every row the query returned counts toward a full page
		if obj.Tombstone || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		var rec types.CommitmentRecord
		if err := ogDecode(obj, &rec); err != nil {
			undecodable++
			continue
		}
		records = append(records, rec)
	}
	return records, undecodable, rows, nil
}

// ListCommitmentRecordsByBodyOfComputer lists the owner's newest records of
// one computer whose body holds every match (JSON path to exact value), the
// computer filter, every match, every absent path and the Since bound inside
// the query before its limit, so the limit counts only matching rows and a
// sparse match walks only the window. rows is every row the query returned (a
// full page is rows >= limit); undecodable those that did not decode. Paths
// are code constants of the caller, not input: they are checked all the same.
func (s *Store) ListCommitmentRecordsByBodyOfComputer(ctx context.Context, ownerID, computerID string, q types.BodyListQuery, limit int) (records []types.CommitmentRecord, undecodable, rows int, err error) {
	match := q.Match
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" || len(match) == 0 {
		return nil, 0, 0, fmt.Errorf("commitment record list by body requires owner, computer and a match")
	}
	paths := make([]string, 0, len(match))
	for p := range match {
		if !bodyMatchPathRe.MatchString(p) {
			return nil, 0, 0, fmt.Errorf("commitment record list by body: %q is not a body path", p)
		}
		paths = append(paths, p)
	}
	sort.Strings(paths)
	ms := make([]objectgraph.JSONFieldMatch, 0, len(paths)+1)
	for _, p := range paths {
		ms = append(ms, objectgraph.JSONFieldMatch{JSONPath: p, Value: match[p]})
	}
	// An absent path is missing or empty.
	absent := append([]string(nil), q.Absent...)
	sort.Strings(absent)
	for _, p := range absent {
		if !bodyMatchPathRe.MatchString(p) {
			return nil, 0, 0, fmt.Errorf("commitment record list by body: %q is not a body path", p)
		}
		ms = append(ms, objectgraph.JSONFieldMatch{JSONPath: p, MissingMatchesEmpty: true})
	}
	ms = append(ms, objectgraph.JSONFieldMatch{JSONPath: "$.computer_id", Value: computerID})
	objs, err := s.ogListByOwnerAndBodySince(ctx, ogKindCommitmentRecord, ownerID, ms, q.Since, limit)
	if err != nil {
		return nil, 0, 0, err
	}
	records = make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		rows++
		if obj.Tombstone || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		var rec types.CommitmentRecord
		if err := ogDecode(obj, &rec); err != nil {
			undecodable++
			continue
		}
		records = append(records, rec)
	}
	return records, undecodable, rows, nil
}

var bodyMatchPathRe = regexp.MustCompile(`^\$(\.[a-z_]+)+$`)

// ListCommitmentClaimRecords lists the newest records that are not
// directives (note, escalate, cast, retract), filtered in the query before
// its limit. Directives carry no scored claim, and every Texture control
// mints a cast (P1, record-first controls); filtering them after the limit
// would let casts push a desk's own acts out of its pack window. A record
// with no directive body (including legacy ones) matches.
func (s *Store) ListCommitmentClaimRecords(ctx context.Context, ownerID, computerID string, limit int) ([]types.CommitmentRecord, error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("commitment claim list requires owner and computer")
	}
	// The pack is read per desk cell. With the claim index live it is a
	// reverse index walk that stops at limit rows; otherwise every record's
	// body is evaluated as JSON (11% of a busy computer's CPU,
	// guest-cpu-is-unindexed-store-scans-2026-10-14).
	//
	// Agent calibration records (claims external agents write through
	// /api/precommit) are excluded too: they belong to the agent that wrote
	// them, not to a desk. The unindexed read filters them in the query; the
	// claim index predicates on the directive alone, so the indexed read
	// over-fetches and drops them here. A burst of calibration records
	// larger than the over-fetch can still shorten a desk's window; a
	// calibration-aware index column is the repair if that is ever seen.
	// Forecast precommits are excluded in both queries' WHERE, before the
	// limit (objectgraph.ForecastKindList), so they never shorten a window.
	var objs []objectgraph.Object
	indexed := false
	var err error
	fetch := limit * 2
	if graph := s.ogReadStore; graph != nil {
		objs, indexed, err = graph.ListCommitmentClaimObjects(ctx, ownerID, fetch)
	} else if s.ogStore != nil {
		objs, indexed, err = s.ogStore.ListCommitmentClaimObjects(ctx, ownerID, fetch)
	}
	if err == nil && indexed {
		objs = dropCalibrationRecords(objs, limit)
	}
	if err != nil {
		return nil, err
	}
	if !indexed {
		matches := []objectgraph.JSONFieldMatch{
			{JSONPath: "$.directive", Value: "", MissingMatchesEmpty: true},
			{JSONPath: "$.calibration", Value: "", MissingMatchesEmpty: true},
			{JSONPath: "$.subcall", Value: "", MissingMatchesEmpty: true},
			// Forecast precommits are not claims; an old row with no kind is.
			{JSONPath: "$.precommit.forecast_kind", MissingOrNotIn: objectgraph.ForecastKindList()},
		}
		if objs, err = s.ogListByOwnerAndBody(ctx, ogKindCommitmentRecord, ownerID, matches, limit); err != nil {
			return nil, err
		}
	}
	records := make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		if obj.Tombstone || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		var rec types.CommitmentRecord
		if err := ogDecode(obj, &rec); err != nil {
			return nil, fmt.Errorf("commitment record decode %s: %w", obj.CanonicalID, err)
		}
		records = append(records, rec)
	}
	return records, nil
}

// ListRulePrecommitRecords lists the rule-settled precommits the reducer
// minted for one engineering assignment (types.PrecommitRule.AssignmentID,
// runtime-stamped), oldest first.
func (s *Store) ListRulePrecommitRecords(ctx context.Context, ownerID, computerID, assignmentID string) ([]types.CommitmentRecord, error) {
	ownerID, computerID, assignmentID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(assignmentID)
	if ownerID == "" || computerID == "" || assignmentID == "" {
		return nil, fmt.Errorf("rule precommit list requires owner, computer and assignment")
	}
	objs, err := s.ogListByOwnerAndBody(ctx, ogKindCommitmentRecord, ownerID,
		[]objectgraph.JSONFieldMatch{{JSONPath: "$.precommit.rule.assignment_id", Value: assignmentID}}, 200)
	if err != nil {
		return nil, err
	}
	records := make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		if obj.Tombstone || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		var rec types.CommitmentRecord
		if err := ogDecode(obj, &rec); err != nil {
			return nil, fmt.Errorf("commitment record decode %s: %w", obj.CanonicalID, err)
		}
		if rec.Precommit == nil || rec.Precommit.Rule == nil || rec.Resolve != nil {
			continue
		}
		records = append(records, rec)
	}
	sort.SliceStable(records, func(i, j int) bool {
		if records[i].Provenance.CommittedAt != records[j].Provenance.CommittedAt {
			return records[i].Provenance.CommittedAt < records[j].Provenance.CommittedAt
		}
		return records[i].RecordID < records[j].RecordID
	})
	return records, nil
}

// SettleRulePrecommits appends the rule scorer's resolve record for every
// open rule precommit of the assignment that settle decides. Each
// settlement has one deterministic id written with a not-exists condition,
// so the first settlement wins and a replay writes nothing (failure mode
// R4, types/commitment_rules.go). It returns the records it appended.
func (s *Store) SettleRulePrecommits(ctx context.Context, ownerID, computerID, assignmentID string, at time.Time,
	settle func(types.PrecommitRule) (types.RuleSettlement, bool)) ([]types.CommitmentRecord, error) {
	precommits, err := s.ListRulePrecommitRecords(ctx, ownerID, computerID, assignmentID)
	if err != nil {
		return nil, err
	}
	var appended []types.CommitmentRecord
	for _, precommit := range precommits {
		resolveID := types.RuleResolveRecordID(precommit.RecordID)
		settled, err := s.CommitmentRecordExists(ctx, ownerID, computerID, resolveID)
		if err != nil {
			return appended, err
		}
		if settled {
			continue
		}
		settlement, ok := settle(*precommit.Precommit.Rule)
		if !ok {
			continue
		}
		resolve := types.NewRuleResolveRecord(precommit, settlement, at)
		if _, err := s.AppendCommitmentRecord(ctx, ownerID, computerID, resolve); err != nil {
			return appended, err
		}
		appended = append(appended, resolve)
	}
	return appended, nil
}

// GetCommitmentRecord returns the stored record body for one record id,
// or nil when absent. Read-only — used by the learning-claims gate to
// check whether a verifier ref names a scored record.
//
// It reads the record's object by its key: every writer keys a commitment
// record on (owner, computer, record id), the identity CommitmentRecordExists
// already trusts as the crash-recovery witness. It used to scan every record
// body of the owner for $.record_id, 2.3 s per call under the engine mutex on
// the paper (docs/problems/research-more-slow-and-hidden-2026-10-21.md, E6).
func (s *Store) GetCommitmentRecord(ctx context.Context, ownerID, computerID, recordID string) (*types.CommitmentRecord, error) {
	ownerID, computerID, recordID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(recordID)
	if ownerID == "" || computerID == "" || recordID == "" {
		return nil, nil
	}
	if s == nil || s.ogStore == nil {
		return nil, fmt.Errorf("commitment record lookup: object graph not initialized")
	}
	canonicalID, err := lifecycleCanonicalID(ogKindCommitmentRecord, ownerID, computerID, recordID)
	if err != nil {
		return nil, err
	}
	obj, err := s.ogStore.GetObject(ctx, canonicalID)
	if errors.Is(err, objectgraph.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if obj.Tombstone || obj.ObjectKind != ogKindCommitmentRecord || strings.TrimSpace(obj.ComputerID) != computerID {
		return nil, nil
	}
	var rec types.CommitmentRecord
	if err := ogDecode(obj, &rec); err != nil {
		return nil, fmt.Errorf("commitment record decode %s: %w", obj.CanonicalID, err)
	}
	if rec.RecordID != recordID {
		return nil, nil
	}
	return &rec, nil
}

// ListCalibrationRecords lists agent calibration records (claims and their
// settlements, calibration level 2) for one owner/computer, optionally for
// one claimant agent, newest first. It returns at most limit records; the
// caller reports truncation when the count reaches it.
func (s *Store) ListCalibrationRecords(ctx context.Context, ownerID, computerID, agent string, limit int) ([]types.CommitmentRecord, error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID, agent = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(agent)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("calibration record list requires owner and computer")
	}
	matches := []objectgraph.JSONFieldMatch{{JSONPath: "$.calibration.schema", Value: types.CalibrationSchemaV1}}
	if agent != "" {
		matches = append(matches, objectgraph.JSONFieldMatch{JSONPath: "$.calibration.agent", Value: agent})
	}
	objs, err := s.ogListByOwnerAndBody(ctx, ogKindCommitmentRecord, ownerID, matches, limit)
	if err != nil {
		return nil, err
	}
	records := make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		if obj.Tombstone || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		var rec types.CommitmentRecord
		if err := ogDecode(obj, &rec); err != nil {
			return nil, fmt.Errorf("calibration record decode %s: %w", obj.CanonicalID, err)
		}
		records = append(records, rec)
	}
	return records, nil
}

// calibrationBodyPage runs a BodyPageQuery over the owner's calibration
// records of one computer and decodes them. It asks for one row more than
// limit: next is the cursor of the last returned row when that extra row
// exists, and "" when this page is the last (an exact multiple of the page
// size costs no extra page).
func (s *Store) calibrationBodyPage(ctx context.Context, q objectgraph.BodyPageQuery) (records []types.CommitmentRecord, next string, err error) {
	graph := s.ogReadStore
	if graph == nil {
		graph = s.ogStore
	}
	if graph == nil {
		return nil, "", fmt.Errorf("store: object graph not initialized")
	}
	limit := q.Limit
	q.Limit = limit + 1
	rows, err := graph.ListObjectsByOwnerBodyPage(ctx, q)
	if err != nil {
		return nil, "", err
	}
	more := len(rows) > limit
	if more {
		rows = rows[:limit]
	}
	records = make([]types.CommitmentRecord, 0, len(rows))
	for _, row := range rows {
		var rec types.CommitmentRecord
		if err := ogDecode(row.Object, &rec); err != nil {
			return nil, "", fmt.Errorf("calibration record decode %s: %w", row.Object.CanonicalID, err)
		}
		records = append(records, rec)
	}
	if more {
		next = strconv.FormatInt(rows[len(rows)-1].ObjID, 10)
	}
	return records, next, nil
}

func calibrationCursor(after string) (int64, error) {
	after = strings.TrimSpace(after)
	if after == "" {
		return 0, nil
	}
	id, err := strconv.ParseInt(after, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("calibration page cursor %q is not a cursor this store issued", after)
	}
	return id, nil
}

func calibrationScope(ownerID, computerID string) (string, string, error) {
	ownerID, computerID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID)
	if ownerID == "" || computerID == "" {
		return "", "", fmt.Errorf("calibration record list requires owner and computer")
	}
	return ownerID, computerID, nil
}

func calibrationSchemaMatch() objectgraph.JSONFieldMatch {
	return objectgraph.JSONFieldMatch{JSONPath: "$.calibration.schema", Value: types.CalibrationSchemaV1}
}

// ListCalibrationRecordsExcludingAgentPrefixPage reads the owner's calibration
// records, newest first, one page at a time, leaving out in the query every
// record whose stored claimant agent, trimmed and lower-cased, begins with
// excludePrefix: such a record does not use up a place in limit. The generic
// claims routes read through it so that one listener's day of Autoradio
// forecasts cannot evict another agent's calibration (design 4.3). before is
// "" for the first page and the previous call's next after that; next is ""
// on the last page. The SQL test is a prefix of the trimmed lower-cased agent;
// a variant that only calibration.Slug folds in (a hyphen-led name) comes
// through, so the caller drops what its own test reserves and pages on until
// its limit is filled.
func (s *Store) ListCalibrationRecordsExcludingAgentPrefixPage(ctx context.Context, ownerID, computerID, agent, excludePrefix, before string, limit int) ([]types.CommitmentRecord, string, error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID, err := calibrationScope(ownerID, computerID)
	if err != nil {
		return nil, "", err
	}
	cursor, err := calibrationCursor(before)
	if err != nil {
		return nil, "", err
	}
	q := objectgraph.BodyPageQuery{
		Kind: string(ogKindCommitmentRecord), OwnerID: ownerID, ComputerID: computerID,
		Matches: []objectgraph.JSONFieldMatch{calibrationSchemaMatch()}, Descending: true, AfterObjID: cursor, Limit: limit,
	}
	if agent = strings.TrimSpace(agent); agent != "" {
		q.Matches = append(q.Matches, objectgraph.JSONFieldMatch{JSONPath: "$.calibration.agent", Value: agent})
	}
	if prefix := strings.ToLower(strings.TrimSpace(excludePrefix)); prefix != "" {
		q.ExcludePrefix = []objectgraph.JSONPrefix{{JSONPath: "$.calibration.agent", LowerPrefix: prefix}}
	}
	return s.calibrationBodyPage(ctx, q)
}

// ListCalibrationRecordsPage reads the owner's calibration records (claims
// and settlements) of one claimant agent, oldest first, one page at a time.
// after is "" for the first page and the previous call's next after that;
// next is "" on the last page. A record written between two pages is read by
// a later one, never skipped. This is the read the notebook and the
// measurement page through, so neither is cut at a record limit.
func (s *Store) ListCalibrationRecordsPage(ctx context.Context, ownerID, computerID, agent, after string, limit int) ([]types.CommitmentRecord, string, error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID, err := calibrationScope(ownerID, computerID)
	if err != nil {
		return nil, "", err
	}
	cursor, err := calibrationCursor(after)
	if err != nil {
		return nil, "", err
	}
	q := objectgraph.BodyPageQuery{
		Kind: string(ogKindCommitmentRecord), OwnerID: ownerID, ComputerID: computerID,
		Matches: []objectgraph.JSONFieldMatch{calibrationSchemaMatch()}, AfterObjID: cursor, Limit: limit,
	}
	if agent = strings.TrimSpace(agent); agent != "" {
		q.Matches = append(q.Matches, objectgraph.JSONFieldMatch{JSONPath: "$.calibration.agent", Value: agent})
	}
	return s.calibrationBodyPage(ctx, q)
}

// ListCalibrationClaimsByTagPage reads the owner's calibration claims of one
// claimant agent and one record_kind that carry tag (an exact element of the
// claim's tags, never a prefix), oldest first, one page at a time, as
// ListCalibrationRecordsPage does. JSONFieldMatch has only an exact value, so
// a tag held in an array needs this query: it is how a stretch's forecasts are
// listed (design 3.3, 12.1). agent and recordKind are required, so an ordinary
// claim that happens to carry the tag is not a forecast. Cost: json_each runs
// over each of the owner's calibration bodies, linear in them per listing;
// revisit with an index when one listing is seen to take over a second.
func (s *Store) ListCalibrationClaimsByTagPage(ctx context.Context, ownerID, computerID, agent, recordKind, tag, after string, limit int) ([]types.CommitmentRecord, string, error) {
	if limit <= 0 {
		limit = 200
	}
	ownerID, computerID, err := calibrationScope(ownerID, computerID)
	if err != nil {
		return nil, "", err
	}
	agent, recordKind, tag = strings.TrimSpace(agent), strings.TrimSpace(recordKind), strings.TrimSpace(tag)
	if tag == "" || agent == "" || recordKind == "" {
		return nil, "", fmt.Errorf("calibration claims by tag requires an agent, a record kind and a tag")
	}
	cursor, err := calibrationCursor(after)
	if err != nil {
		return nil, "", err
	}
	return s.calibrationBodyPage(ctx, objectgraph.BodyPageQuery{
		Kind: string(ogKindCommitmentRecord), OwnerID: ownerID, ComputerID: computerID,
		Matches: []objectgraph.JSONFieldMatch{
			calibrationSchemaMatch(),
			{JSONPath: "$.calibration.agent", Value: agent},
			{JSONPath: "$.subject_refs.record_kind", Value: recordKind},
		},
		ArrayHas:   []objectgraph.JSONArrayHas{{JSONPath: "$.calibration.claim.tags", Value: tag}},
		AfterObjID: cursor, Limit: limit,
	})
}

// dropCalibrationRecords removes agent calibration records (a non-empty
// "calibration" body field) and keeps at most limit of the rest, in order.
func dropCalibrationRecords(objs []objectgraph.Object, limit int) []objectgraph.Object {
	out := objs[:0]
	for _, obj := range objs {
		var probe struct {
			Calibration json.RawMessage `json:"calibration"`
			SubCall     json.RawMessage `json:"subcall"`
		}
		if len(obj.Body) > 0 && json.Unmarshal(obj.Body, &probe) == nil {
			if c := strings.TrimSpace(string(probe.Calibration)); c != "" && c != "null" && c != `""` {
				continue
			}
			// A sub-call's Reports, settlements and judge work belong to the
			// sub-call plane (MA1.5), not to a desk's pack.
			if c := strings.TrimSpace(string(probe.SubCall)); c != "" && c != "null" && c != `""` {
				continue
			}
		}
		out = append(out, obj)
		if len(out) == limit {
			break
		}
	}
	return out
}

// ListSubCallRecords lists one computer's sub-call records of a kind (MA1.5:
// cast, report, settlement, self_score, judge_work, judge_close,
// disagreement), at most limit, in the store's stable order. kind "" lists
// every sub-call record.
func (s *Store) ListSubCallRecords(ctx context.Context, ownerID, computerID, kind string, limit int) ([]types.CommitmentRecord, error) {
	if limit <= 0 {
		limit = 500
	}
	ownerID, computerID, kind = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(kind)
	if ownerID == "" || computerID == "" {
		return nil, fmt.Errorf("sub-call record list requires owner and computer")
	}
	if kind == "" {
		var all []types.CommitmentRecord
		for _, k := range []string{types.SubCallCast, types.SubCallReport, types.SubCallSettlement, types.SubCallSelfScore,
			types.SubCallJudgeWork, types.SubCallJudgeClose, types.SubCallInertJudgement} {
			recs, err := s.ListSubCallRecords(ctx, ownerID, computerID, k, limit)
			if err != nil {
				return nil, err
			}
			all = append(all, recs...)
		}
		return all, nil
	}
	matches := []objectgraph.JSONFieldMatch{{JSONPath: "$.subcall.kind", Value: kind}}
	objs, err := s.ogListByOwnerAndBody(ctx, ogKindCommitmentRecord, ownerID, matches, limit)
	if err != nil {
		return nil, err
	}
	records := make([]types.CommitmentRecord, 0, len(objs))
	for _, obj := range objs {
		if obj.Tombstone || strings.TrimSpace(obj.ComputerID) != computerID {
			continue
		}
		var rec types.CommitmentRecord
		if err := ogDecode(obj, &rec); err != nil {
			return nil, fmt.Errorf("sub-call record decode %s: %w", obj.CanonicalID, err)
		}
		if rec.SubCall == nil {
			continue
		}
		records = append(records, rec)
	}
	return records, nil
}
