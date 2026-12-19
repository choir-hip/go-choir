package distribution

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Repository is the Store B persistence seam used by the distribution
// service. The host implementation is in corpusd (internal/platform); tests
// use an in-memory implementation.
type Repository interface {
	InsertTake(ctx context.Context, ownerID string, rec TakeRecord) (TakeRecord, bool, error)
	GetTake(ctx context.Context, ownerID, takeRecordID string) (*TakeRecord, error)
	ListTakes(ctx context.Context, ownerID string, limit int) ([]TakeRecord, error)

	InsertDraft(ctx context.Context, d DistributionDraft, sourceKey string) (DistributionDraft, bool, error)
	GetDraft(ctx context.Context, ownerID, draftID string) (*DistributionDraft, error)
	UpdateDraft(ctx context.Context, d DistributionDraft, expectedState string, expectedVersion int) error
	ListDrafts(ctx context.Context, ownerID, state string, limit int) ([]DistributionDraft, error)
	ClaimDraftForPublish(ctx context.Context, ownerID, draftID string, now time.Time) (*DistributionDraft, bool, error)
	ListScheduledDue(ctx context.Context, now time.Time, limit int) ([]DistributionDraft, error)

	SaveApproval(ctx context.Context, d DistributionDraft, ap ApprovalRow, expectedState string) error
	GetApproval(ctx context.Context, draftID, versionHash string) (*ApprovalRow, error)
	GetApprovalByReceipt(ctx context.Context, receiptDigest string) (*ApprovalRow, error)

	SaveClaims(ctx context.Context, ownerID, draftID string, records []types.CommitmentRecord) error
	GetClaimRecord(ctx context.Context, claimID string) (*types.CommitmentRecord, error)
	SaveSettlement(ctx context.Context, ownerID, claimID string, rec types.CommitmentRecord, outcome string, brier *float64) (bool, error)
	SettlementExists(ctx context.Context, claimID string) (bool, error)
	ListSettlementRecords(ctx context.Context, ownerID string) ([]types.CommitmentRecord, error)
	ListClaimRecords(ctx context.Context, ownerID string) ([]types.CommitmentRecord, error)
	ListForecastRecords(ctx context.Context, ownerID, draftID string) ([]types.CommitmentRecord, error)

	SaveMetric(ctx context.Context, m MetricSnapshot) (MetricSnapshot, bool, error)
	ListMetrics(ctx context.Context, ownerID, draftID string) ([]MetricSnapshot, error)

	SaveLesson(ctx context.Context, l Lesson) (bool, error)
	ListLessons(ctx context.Context, ownerID, draftID string) ([]Lesson, error)
}

// Options configures a Service.
type Options struct {
	Now           func() time.Time
	Publishers    map[string]CutPublisher
	ForecastModel string
}

// Service implements the distribution draft/approval/publish state machine
// and the K9 learning loop over a Repository.
type Service struct {
	repo       Repository
	now        func() time.Time
	publishers map[string]CutPublisher
	model      string
}

// NewService builds a writer service. No publisher runs without a verified
// owner-act approval recorded by ApproveDraft.
func NewService(repo Repository, opts Options) *Service {
	now := opts.Now
	if now == nil {
		now = func() time.Time { return time.Now().UTC() }
	}
	model := strings.TrimSpace(opts.ForecastModel)
	if model == "" {
		model = DefaultForecastModel
	}
	pubs := map[string]CutPublisher{}
	for k, v := range opts.Publishers {
		if v != nil {
			pubs[k] = v
		}
	}
	return &Service{repo: repo, now: now, publishers: pubs, model: model}
}

// SetPublishers replaces the configured adapter map. Only host wiring and
// tests call it.
func (s *Service) SetPublishers(pubs map[string]CutPublisher) {
	m := map[string]CutPublisher{}
	for k, v := range pubs {
		if v != nil {
			m[k] = v
		}
	}
	s.publishers = m
}

func (s *Service) nowUTC() time.Time { return s.now().UTC() }
func stamp(t time.Time) string       { return t.UTC().Format(time.RFC3339Nano) }

func sha256HexBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

// defaultSourceKey is the idempotency key of a draft source.
func defaultSourceKey(src DistributionSource) string {
	return src.Kind + ":" + src.ID
}

// CreateTakeRecord validates and stores a Seam 3 TakeRecord. The source key
// (source_take_id when present, else owner + sha256) makes a repeat
// idempotent.
func (s *Service) CreateTakeRecord(ctx context.Context, ownerID string, rec TakeRecord) (TakeRecord, bool, error) {
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" || len(ownerID) > 255 {
		return TakeRecord{}, false, invalid("owner_id", "is required")
	}
	if err := ValidateTakeRecord(&rec); err != nil {
		return TakeRecord{}, false, err
	}
	// Title defaults from the transcript's first line if omitted is refused by
	// validation; callers supply the one-line title.
	return s.repo.InsertTake(ctx, ownerID, rec)
}

func (s *Service) GetTake(ctx context.Context, ownerID, takeRecordID string) (*TakeRecord, error) {
	if !ValidTakeRecordID(strings.TrimSpace(takeRecordID)) {
		return nil, invalid("take_record_id", "must be tr-<32 hex>")
	}
	rec, err := s.repo.GetTake(ctx, strings.TrimSpace(ownerID), strings.TrimSpace(takeRecordID))
	if errors.Is(err, ErrNotFound) {
		return nil, ErrNotFound
	}
	return rec, err
}

func (s *Service) ListTakes(ctx context.Context, ownerID string, limit int) ([]TakeRecord, error) {
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	return s.repo.ListTakes(ctx, strings.TrimSpace(ownerID), limit)
}

// CreateDraftInput is a draft creation request after the platform resolved a
// source (from Store B or a Seam 3 request payload).
type CreateDraftInput struct {
	DraftID   string             `json:"-"`
	Source    DistributionSource `json:"source"`
	SourceKey string             `json:"-"`
	Platforms []string           `json:"platforms,omitempty"`
	Cuts      []DistributionCut  `json:"cuts,omitempty"`
	Model     string             `json:"model,omitempty"`
	State     string             `json:"state,omitempty"`
}

// CreateDraft validates, hashes, forecasts and inserts a new draft. It is
// idempotent on the source key: a repeated source returns the existing draft
// with created=false. A choir_beat_release source returns the explicit typed
// SourceError (422).
func (s *Service) CreateDraft(ctx context.Context, ownerID string, in CreateDraftInput) (DistributionDraft, bool, error) {
	var zero DistributionDraft
	ownerID = strings.TrimSpace(ownerID)
	if ownerID == "" || len(ownerID) > 255 {
		return zero, false, invalid("owner_id", "is required")
	}
	if err := ValidateSource(&in.Source); err != nil {
		return zero, false, err
	}
	var cuts []DistributionCut
	if len(in.Cuts) == 0 {
		cuts = TemplateCuts(in.Source, in.Platforms)
	} else {
		cuts = append([]DistributionCut(nil), in.Cuts...)
	}
	cuts, err := NormalizeCuts(cuts)
	if err != nil {
		return zero, false, err
	}
	if err := attachSourceImageAndAudio(&in.Source, cuts); err != nil {
		return zero, false, err
	}
	state := strings.TrimSpace(in.State)
	if state == "" {
		state = StatePendingApproval
	}
	if state != StateDraft && state != StatePendingApproval {
		return zero, false, invalid("state", "a new draft starts in draft or pending_approval")
	}
	hash, err := CanonicalVersionHash(in.Source, cuts)
	if err != nil {
		return zero, false, err
	}
	now := s.nowUTC()
	draftID := strings.TrimSpace(in.DraftID)
	if draftID == "" {
		draftID = NewDraftID()
	} else if !ValidDraftID(draftID) {
		return zero, false, invalid("draft_id", "must be draft-<32 hex>")
	}
	draft := DistributionDraft{
		DraftID:     draftID,
		OwnerID:     ownerID,
		Source:      in.Source,
		Cuts:        cuts,
		State:       state,
		Version:     1,
		VersionHash: hash,
		CreatedAt:   stamp(now),
		UpdatedAt:   stamp(now),
	}
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = s.model
	}
	records, summary, err := ForecastRecordsForDraft(draft, model, now)
	if err != nil {
		return zero, false, err
	}
	draft.ForecastClaims = summary
	sourceKey := strings.TrimSpace(in.SourceKey)
	if sourceKey == "" {
		sourceKey = defaultSourceKey(in.Source)
	}
	stored, created, err := s.repo.InsertDraft(ctx, draft, sourceKey)
	if err != nil || !created {
		return stored, created, err
	}
	if err := s.repo.SaveClaims(ctx, ownerID, draft.DraftID, records); err != nil {
		return zero, false, err
	}
	return stored, true, nil
}

// attachSourceImageAndAudio copies the source's Seam 2 image and audio onto
// cuts that have none so every platform cut carries the artwork fields.
func attachSourceImageAndAudio(src *DistributionSource, cuts []DistributionCut) error {
	for i := range cuts {
		if cuts[i].Image == nil && src.Image != nil {
			cuts[i].Image = src.Image
		}
		if cuts[i].AudioClip == nil && src.Audio != nil && src.Audio.URL != "" {
			cuts[i].AudioClip = &AudioClip{URL: src.Audio.URL, StartSeconds: src.Audio.StartSeconds, EndSeconds: src.Audio.EndSeconds}
		}
		if cuts[i].LinkURL == "" && src.DeepLink != "" {
			cuts[i].LinkURL = src.DeepLink
		}
		// Copying image/audio/link may change bounds? Body text unchanged.
	}
	return nil
}

// EditDraftInput is a draft edit. A non-nil Source replaces the source;
// empty Cuts regenerates template cuts for Platforms.
type EditDraftInput struct {
	Source    *DistributionSource `json:"source,omitempty"`
	Cuts      []DistributionCut   `json:"cuts,omitempty"`
	Platforms []string            `json:"platforms,omitempty"`
	Model     string              `json:"model,omitempty"`
}

// EditDraft bumps version and version_hash, resets the draft to
// pending_approval and invalidates every earlier approval. Editing an
// approved, publishing or published draft is refused.
func (s *Service) EditDraft(ctx context.Context, ownerID, draftID string, in EditDraftInput) (DistributionDraft, error) {
	var zero DistributionDraft
	draft, err := s.loadOwnedDraft(ctx, ownerID, draftID)
	if err != nil {
		return zero, err
	}
	switch draft.State {
	case StateDraft, StatePendingApproval, StateRejected, StateFailed:
	default:
		return zero, fmt.Errorf("%w: draft in state %s cannot be edited; create a new draft", ErrConflict, draft.State)
	}
	src := draft.Source
	if in.Source != nil {
		src = *in.Source
	}
	if err := ValidateSource(&src); err != nil {
		return zero, err
	}
	var cuts []DistributionCut
	if len(in.Cuts) == 0 {
		cuts = TemplateCuts(src, in.Platforms)
	} else {
		cuts = append([]DistributionCut(nil), in.Cuts...)
	}
	cuts, err = NormalizeCuts(cuts)
	if err != nil {
		return zero, err
	}
	if err := attachSourceImageAndAudio(&src, cuts); err != nil {
		return zero, err
	}
	oldState, oldVersion := draft.State, draft.Version
	now := s.nowUTC()
	next := *draft
	next.Source = src
	next.Cuts = cuts
	next.Version = draft.Version + 1
	hash, err := CanonicalVersionHash(src, cuts)
	if err != nil {
		return zero, err
	}
	next.VersionHash = hash
	next.State = StatePendingApproval
	next.Approval = nil
	next.ScheduledAt = ""
	next.RejectionReason = ""
	next.Error = ""
	next.UpdatedAt = stamp(now)
	model := strings.TrimSpace(in.Model)
	if model == "" {
		model = s.model
	}
	records, summary, err := ForecastRecordsForDraft(next, model, now)
	if err != nil {
		return zero, err
	}
	next.ForecastClaims = summary
	if err := s.repo.UpdateDraft(ctx, next, oldState, oldVersion); err != nil {
		return zero, err
	}
	if err := s.repo.SaveClaims(ctx, next.OwnerID, next.DraftID, records); err != nil {
		return zero, err
	}
	return next, nil
}

// SubmitDraft moves draft -> pending_approval, writing forecast claims for
// the current version before any approval can happen.
func (s *Service) SubmitDraft(ctx context.Context, ownerID, draftID string) (DistributionDraft, error) {
	draft, err := s.loadOwnedDraft(ctx, ownerID, draftID)
	if err != nil {
		return DistributionDraft{}, err
	}
	if draft.State == StatePendingApproval {
		return *draft, nil
	}
	if draft.State != StateDraft {
		return DistributionDraft{}, fmt.Errorf("%w: only a draft can be submitted (state is %s)", ErrConflict, draft.State)
	}
	now := s.nowUTC()
	next := *draft
	next.State = StatePendingApproval
	next.UpdatedAt = stamp(now)
	if len(next.ForecastClaims) == 0 {
		records, summary, err := ForecastRecordsForDraft(next, s.model, now)
		if err != nil {
			return DistributionDraft{}, err
		}
		next.ForecastClaims = summary
		if err := s.repo.SaveClaims(ctx, next.OwnerID, next.DraftID, records); err != nil {
			return DistributionDraft{}, err
		}
	}
	if err := s.repo.UpdateDraft(ctx, next, StateDraft, draft.Version); err != nil {
		return DistributionDraft{}, err
	}
	return next, nil
}

// ApproveInput is a verified owner-act approval. The platform layer verifies
// the owneract.ActDistributionPublish receipt and fills ReceiptDigest,
// ReceiptID, Nonce, ApprovedBy and AuthMethod before calling ApproveDraft.
type ApproveInput struct {
	VersionHash   string   `json:"version_hash"`
	Platforms     []string `json:"platforms,omitempty"`
	ScheduleAt    string   `json:"schedule_at,omitempty"`
	ApprovedBy    string   `json:"-"`
	AuthMethod    string   `json:"-"`
	ReceiptDigest string   `json:"-"`
	ReceiptID     string   `json:"-"`
	Nonce         string   `json:"-"`
}

// ApproveDraft records the verified owner-act approval. A stale version_hash
// is refused, a reused receipt is refused, and a duplicate approval of the
// same (draft_id, version_hash) is idempotent (replayed=true) without
// reposting. The caller publishes only when the returned draft is approved.
func (s *Service) ApproveDraft(ctx context.Context, ownerID, draftID string, in ApproveInput) (DistributionDraft, ApprovalRow, bool, error) {
	var zero DistributionDraft
	var zeroRow ApprovalRow
	draft, err := s.loadOwnedDraft(ctx, ownerID, draftID)
	if err != nil {
		return zero, zeroRow, false, err
	}
	in.VersionHash = strings.TrimSpace(in.VersionHash)
	if in.VersionHash == "" || in.VersionHash != draft.VersionHash {
		return zero, zeroRow, false, ErrStaleVersion
	}
	if strings.TrimSpace(in.ReceiptDigest) == "" || strings.TrimSpace(in.ApprovedBy) == "" || strings.TrimSpace(in.AuthMethod) == "" {
		return zero, zeroRow, false, invalid("approval", "missing verified owner-act receipt")
	}
	if existingReceipt, err := s.repo.GetApprovalByReceipt(ctx, in.ReceiptDigest); err != nil {
		return zero, zeroRow, false, err
	} else if existingReceipt != nil {
		return zero, zeroRow, false, ErrReceiptReplayed
	}
	platforms, err := resolveApprovalPlatforms(*draft, in.Platforms)
	if err != nil {
		return zero, zeroRow, false, err
	}
	if in.ScheduleAt != "" {
		t, err := time.Parse(time.RFC3339, strings.TrimSpace(in.ScheduleAt))
		if err != nil {
			return zero, zeroRow, false, invalid("schedule_at", "must be RFC3339")
		}
		in.ScheduleAt = t.UTC().Format(time.RFC3339)
	}
	if existing, err := s.repo.GetApproval(ctx, draft.DraftID, draft.VersionHash); err != nil {
		return zero, zeroRow, false, err
	} else if existing != nil {
		if !samePlatforms(existing.Platforms, platforms) {
			return zero, zeroRow, false, fmt.Errorf("%w: this draft version was already approved for %v", ErrConflict, existing.Platforms)
		}
		if existing.OwnerID != draft.OwnerID {
			return zero, zeroRow, false, ErrForbidden
		}
		return *draft, *existing, true, nil
	}
	if draft.State != StatePendingApproval {
		return zero, zeroRow, false, fmt.Errorf("%w: draft in state %s cannot be approved", ErrConflict, draft.State)
	}
	now := s.nowUTC()
	next := *draft
	if len(next.ForecastClaims) == 0 {
		records, summary, err := ForecastRecordsForDraft(next, s.model, now)
		if err != nil {
			return zero, zeroRow, false, err
		}
		next.ForecastClaims = summary
		if err := s.repo.SaveClaims(ctx, next.OwnerID, next.DraftID, records); err != nil {
			return zero, zeroRow, false, err
		}
	}
	row := ApprovalRow{
		ApprovalID: NewApprovalID(), OwnerID: draft.OwnerID, DraftID: draft.DraftID,
		VersionHash: draft.VersionHash, Platforms: platforms,
		ApprovedBy: strings.TrimSpace(in.ApprovedBy), AuthMethod: strings.TrimSpace(in.AuthMethod),
		ApprovedAt: stamp(now), ReceiptDigest: strings.TrimSpace(in.ReceiptDigest),
		ReceiptID: strings.TrimSpace(in.ReceiptID), Nonce: strings.TrimSpace(in.Nonce),
	}
	next.Approval = &ApprovalRecord{
		ApprovedBy: row.ApprovedBy, AuthMethod: row.AuthMethod, ApprovedAt: row.ApprovedAt,
		OwnerActReceiptDigest: row.ReceiptDigest, ApprovedPlatforms: append([]string(nil), platforms...),
	}
	next.State = StateApproved
	next.ScheduledAt = in.ScheduleAt
	next.Error = ""
	next.UpdatedAt = stamp(now)
	if err := s.repo.SaveApproval(ctx, next, row, StatePendingApproval); err != nil {
		return zero, zeroRow, false, err
	}
	return next, row, false, nil
}

// RejectDraft moves a draft to rejected with the owner's reason.
func (s *Service) RejectDraft(ctx context.Context, ownerID, draftID, reason string) (DistributionDraft, error) {
	draft, err := s.loadOwnedDraft(ctx, ownerID, draftID)
	if err != nil {
		return DistributionDraft{}, err
	}
	switch draft.State {
	case StateDraft, StatePendingApproval, StateApproved:
	default:
		return DistributionDraft{}, fmt.Errorf("%w: draft in state %s cannot be rejected", ErrConflict, draft.State)
	}
	reason, err = cleanText("reason", reason, 1000)
	if err != nil {
		return DistributionDraft{}, err
	}
	now := s.nowUTC()
	next := *draft
	next.State = StateRejected
	next.RejectionReason = reason
	next.ScheduledAt = ""
	next.Error = ""
	next.UpdatedAt = stamp(now)
	if err := s.repo.UpdateDraft(ctx, next, draft.State, draft.Version); err != nil {
		return DistributionDraft{}, err
	}
	return next, nil
}

// PublishDraft publishes the approved platforms of a draft. It atomically
// claims approved -> publishing so a schedule tick and a duplicate call can
// never both post. An unconfigured platform returns ErrNotConfigured and
// leaves the draft approved-not-published; any other adapter failure marks
// the draft failed with a sanitized error and never retries automatically.
func (s *Service) PublishDraft(ctx context.Context, ownerID, draftID string) (DistributionDraft, error) {
	now := s.nowUTC()
	draft, claimed, err := s.repo.ClaimDraftForPublish(ctx, ownerID, draftID, now)
	if err != nil {
		return DistributionDraft{}, err
	}
	if draft == nil {
		return DistributionDraft{}, ErrNotFound
	}
	if !claimed {
		if draft.State == StatePublished {
			return *draft, nil
		}
		return *draft, fmt.Errorf("%w: draft in state %s cannot be published", ErrConflict, draft.State)
	}
	approval, err := s.repo.GetApproval(ctx, draft.DraftID, draft.VersionHash)
	if err != nil {
		return DistributionDraft{}, err
	}
	if approval == nil {
		failed := *draft
		failed.State = StateFailed
		failed.Error = "no verified approval for this version"
		failed.UpdatedAt = stamp(s.nowUTC())
		_ = s.repo.UpdateDraft(ctx, failed, StatePublishing, draft.Version)
		return failed, fmt.Errorf("%w: no verified approval for this version", ErrConflict)
	}
	approved := map[string]bool{}
	for _, p := range approval.Platforms {
		approved[p] = true
	}
	current := *draft
	for i := range current.Cuts {
		cut := &current.Cuts[i]
		if !approved[cut.Platform] || cut.PublishedRef != nil {
			continue
		}
		publisher := s.publishers[cut.Platform]
		if publisher == nil {
			return s.publishNotConfigured(ctx, &current, cut, &NotConfiguredError{Platform: cut.Platform})
		}
		if !publisher.Configured() {
			return s.publishNotConfigured(ctx, &current, cut, &NotConfiguredError{Platform: cut.Platform})
		}
		req := PublishRequest{
			OwnerID: current.OwnerID, DraftID: current.DraftID, VersionHash: current.VersionHash,
			Platform: cut.Platform, Cut: *cut, Draft: current,
			ApprovedBy: approval.ApprovedBy, ApprovalTime: approval.ApprovedAt,
		}
		result, err := publisher.Publish(ctx, req)
		if err != nil {
			if IsNotConfigured(err) {
				return s.publishNotConfigured(ctx, &current, cut, err)
			}
			cut.Error = SanitizedError(err)
			current.State = StateFailed
			current.Error = SanitizedError(err)
			current.UpdatedAt = stamp(s.nowUTC())
			if saveErr := s.repo.UpdateDraft(ctx, current, StatePublishing, current.Version); saveErr != nil {
				return current, errors.Join(err, saveErr)
			}
			return current, fmt.Errorf("publish %s failed: %w", cut.Platform, err)
		}
		if result.PublishedRef.PublishedAt == "" {
			result.PublishedRef.PublishedAt = stamp(s.nowUTC())
		}
		cut.PublishedRef = &result.PublishedRef
		if result.MailDraftID != "" {
			cut.MailDraftID = result.MailDraftID
		}
		if result.Card != nil {
			cut.Card = result.Card
		}
		cut.Error = ""
		current.UpdatedAt = stamp(s.nowUTC())
		// Persist each published_ref immediately so a crash after a platform
		// accepted a post leaves the evidence in place.
		if saveErr := s.repo.UpdateDraft(ctx, current, StatePublishing, current.Version); saveErr != nil {
			return current, saveErr
		}
	}
	nowEnd := s.nowUTC()
	for i := range current.Cuts {
		cut := &current.Cuts[i]
		if approved[cut.Platform] && cut.PublishedRef == nil {
			current.State = StateFailed
			current.Error = "approved platform cut did not publish"
			current.UpdatedAt = stamp(nowEnd)
			if err := s.repo.UpdateDraft(ctx, current, StatePublishing, current.Version); err != nil {
				return current, err
			}
			return current, fmt.Errorf("publish %s failed: approved cut did not publish", cut.Platform)
		}
	}
	current.State = StatePublished
	current.Error = ""
	current.UpdatedAt = stamp(nowEnd)
	if err := s.repo.UpdateDraft(ctx, current, StatePublishing, current.Version); err != nil {
		return current, err
	}
	return current, nil
}

func (s *Service) publishNotConfigured(ctx context.Context, current *DistributionDraft, cut *DistributionCut, err error) (DistributionDraft, error) {
	cut.Error = SanitizedError(err)
	current.State = StateApproved
	current.Error = SanitizedError(err)
	current.UpdatedAt = stamp(s.nowUTC())
	if saveErr := s.repo.UpdateDraft(ctx, *current, StatePublishing, current.Version); saveErr != nil {
		return *current, errors.Join(err, saveErr)
	}
	return *current, err
}

// PublishScheduledDistribution publishes approved drafts whose scheduled_at
// is due. Standing scheduled_at intents survive a restart; an in-flight
// publishing row from a prior process is marked failed at boot and never
// picked up here.
func (s *Service) PublishScheduledDistribution(ctx context.Context) (int, error) {
	due, err := s.repo.ListScheduledDue(ctx, s.nowUTC(), 50)
	if err != nil {
		return 0, err
	}
	published := 0
	var errs []error
	for _, d := range due {
		next, err := s.PublishDraft(ctx, d.OwnerID, d.DraftID)
		if err != nil {
			errs = append(errs, fmt.Errorf("draft %s: %w", d.DraftID, err))
			if IsNotConfigured(err) {
				continue
			}
			continue
		}
		if next.State == StatePublished {
			published++
		}
	}
	return published, errors.Join(errs...)
}

func (s *Service) loadOwnedDraft(ctx context.Context, ownerID, draftID string) (*DistributionDraft, error) {
	ownerID = strings.TrimSpace(ownerID)
	draftID = strings.TrimSpace(draftID)
	if ownerID == "" {
		return nil, invalid("owner_id", "is required")
	}
	if !ValidDraftID(draftID) {
		return nil, invalid("draft_id", "must be draft-<32 hex>")
	}
	draft, err := s.repo.GetDraft(ctx, ownerID, draftID)
	if err != nil {
		return nil, err
	}
	if draft == nil {
		return nil, ErrNotFound
	}
	if draft.OwnerID != ownerID {
		return nil, ErrForbidden
	}
	return draft, nil
}

// GetDraft returns one owned draft.
func (s *Service) GetDraft(ctx context.Context, ownerID, draftID string) (*DistributionDraft, error) {
	return s.loadOwnedDraft(ctx, ownerID, draftID)
}

// ListDrafts lists one owner's drafts, newest first, optionally filtered by
// state.
func (s *Service) ListDrafts(ctx context.Context, ownerID, state string, limit int) ([]DistributionDraft, error) {
	state = strings.TrimSpace(state)
	if state != "" {
		switch state {
		case StateDraft, StatePendingApproval, StateApproved, StatePublishing, StatePublished, StateRejected, StateFailed:
		default:
			return nil, invalid("state", "is not a distribution state")
		}
	}
	if limit <= 0 {
		limit = 50
	}
	if limit > 100 {
		limit = 100
	}
	return s.repo.ListDrafts(ctx, strings.TrimSpace(ownerID), state, limit)
}

func resolveApprovalPlatforms(d DistributionDraft, requested []string) ([]string, error) {
	available := map[string]bool{}
	for _, c := range d.Cuts {
		available[c.Platform] = true
	}
	if len(requested) == 0 {
		var all []string
		for p := range available {
			all = append(all, p)
		}
		return SortPlatforms(all), nil
	}
	for _, p := range requested {
		p = strings.TrimSpace(p)
		if !ValidPlatform(p) {
			return nil, invalid("platforms", "%q is not a distribution platform", p)
		}
		if !available[p] {
			return nil, invalid("platforms", "draft has no %s cut", p)
		}
	}
	out := SortPlatforms(requested)
	if len(out) == 0 {
		return nil, invalid("platforms", "at least one platform is required")
	}
	return out, nil
}

func samePlatforms(a, b []string) bool {
	as, bs := SortPlatforms(a), SortPlatforms(b)
	if len(as) != len(bs) {
		return false
	}
	for i := range as {
		if as[i] != bs[i] {
			return false
		}
	}
	return true
}

// ResolveApprovalPlatforms exposes the platform list normalization for the
// proxy/handler layer so the owner-act subject binds the exact list.
func ResolveApprovalPlatforms(d DistributionDraft, requested []string) ([]string, error) {
	return resolveApprovalPlatforms(d, requested)
}

// AllPlatforms lists the sorted platform whitelist.
func AllPlatforms() []string {
	out := make([]string, 0, len(PlatformMaxChars))
	for p := range PlatformMaxChars {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}
