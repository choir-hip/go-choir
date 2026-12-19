package distribution

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// Failure list for the Seam 3 distribution domain (Track 4b), written before
// the code:
//  1. schema validation accepts an unknown platform, a cut over its platform
//     character bound, a non-https link, a control character or a raw
//     non-https media URL;
//  2. choir_beat_release is accepted or silently switched instead of the
//     explicit typed "source kind choir_beat_release has no configured
//     producer" refusal;
//  3. creating from the same source key duplicates a draft;
//  4. editing does not bump version/version_hash, does not reset to
//     pending_approval, or a stale version_hash still approves;
//  5. a repeated approval of the same (draft, version) reposts, or a replayed
//     owner-act receipt is accepted;
//  6. an unconfigured social adapter reports false success or marks the draft
//     published instead of returning typed ErrNotConfigured and leaving the
//     draft approved-not-published;
//  7. a configured adapter post does not record published_ref;
//  8. forecast claims are absent before approval, self-reported metrics
//     settle a forecast, a claim settles twice, or the calibration digest is
//     empty after a rule settlement;
//  9. the card renderer is not 1080x1080 PNG or ignores image/title/
//     attribution.

func TestDistributionValidationBoundsAndSourceRefusal(t *testing.T) {
	src := DistributionSource{Kind: SourceTextureStory, ID: "pub-1", Title: "Harbor reopens", Excerpt: "The harbor reopened at dawn.", DeepLink: "https://choir.news/pub/texture/harbor-1"}
	if err := ValidateSource(&src); err != nil {
		t.Fatalf("valid source refused: %v", err)
	}
	beat := DistributionSource{Kind: SourceChoirBeatRelease, ID: "beat-1", Title: "Beat"}
	err := ValidateSource(&beat)
	var srcErr *SourceError
	if !errors.As(err, &srcErr) || err.Error() != "source kind choir_beat_release has no configured producer" {
		t.Fatalf("choir_beat_release = %v, want explicit typed 422 refusal", err)
	}
	if !errors.Is(err, ErrUnsupportedKind) {
		t.Fatalf("choir_beat_release does not wrap ErrUnsupportedKind: %v", err)
	}
	cases := []struct {
		name string
		cut  DistributionCut
	}{
		{"unknown platform", DistributionCut{Platform: "threads", BodyText: "hello"}},
		{"x over 280", DistributionCut{Platform: PlatformX, BodyText: strings.Repeat("a", 281)}},
		{"bluesky over 300", DistributionCut{Platform: PlatformBluesky, BodyText: strings.Repeat("a", 301)}},
		{"mastodon over 500", DistributionCut{Platform: PlatformMastodon, BodyText: strings.Repeat("a", 501)}},
		{"http link", DistributionCut{Platform: PlatformX, BodyText: "hello", LinkURL: "http://choir.news/a"}},
		{"javascript link", DistributionCut{Platform: PlatformX, BodyText: "hello", LinkURL: "javascript:alert(1)"}},
		{"control char", DistributionCut{Platform: PlatformX, BodyText: "hello\x00world"}},
		{"http image", DistributionCut{Platform: PlatformX, BodyText: "hello", Image: &ImageFields{ImageURL: "http://choir.news/img"}}},
		{"non-https protocol-relative", DistributionCut{Platform: PlatformX, BodyText: "hello", Image: &ImageFields{ImageURL: "//evil.example/img"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cuts := []DistributionCut{tc.cut}
			if _, err := NormalizeCuts(cuts); err == nil {
				t.Fatalf("cut was accepted: %+v", tc.cut)
			}
		})
	}
	okCut := DistributionCut{Platform: PlatformX, BodyText: strings.Repeat("a", 280), LinkURL: "https://choir.news/a"}
	normalized, err := NormalizeCuts([]DistributionCut{okCut})
	if err != nil || !normalized[0].Bounds.OK || normalized[0].Bounds.MaxChars != 280 || normalized[0].Bounds.CharsUsed != 280 {
		t.Fatalf("boundary cut: %+v %v", normalized, err)
	}
	hash1, err := CanonicalVersionHash(src, normalized)
	if err != nil || !ValidSHA256(hash1) {
		t.Fatalf("version hash: %q %v", hash1, err)
	}
	edited := append([]DistributionCut(nil), normalized...)
	edited[0].BodyText = "changed"
	hash2, _ := CanonicalVersionHash(src, edited)
	if hash1 == hash2 {
		t.Fatal("version hash ignores cut changes")
	}
}

type memoryRepo struct {
	mu          sync.Mutex
	takes       map[string]takeEntry
	drafts      map[string]draftEntry
	approvals   map[string]ApprovalRow
	claims      map[string]types.CommitmentRecord
	claimDraft  map[string]string
	settlements map[string]types.CommitmentRecord
	metrics     []MetricSnapshot
	lessons     map[string]Lesson
}

type takeEntry struct {
	ownerID   string
	sourceKey string
	rec       TakeRecord
}

type draftEntry struct {
	ownerID   string
	sourceKey string
	draft     DistributionDraft
}

func newMemoryRepo() *memoryRepo {
	return &memoryRepo{
		takes: map[string]takeEntry{}, drafts: map[string]draftEntry{}, approvals: map[string]ApprovalRow{},
		claims: map[string]types.CommitmentRecord{}, claimDraft: map[string]string{},
		settlements: map[string]types.CommitmentRecord{}, lessons: map[string]Lesson{},
	}
}

func (r *memoryRepo) InsertTake(ctx context.Context, ownerID string, rec TakeRecord) (TakeRecord, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := "sha256:" + rec.SHA256
	if rec.SourceTakeID != nil {
		key = "take:" + *rec.SourceTakeID
	}
	for _, e := range r.takes {
		if e.ownerID == ownerID && e.sourceKey == key {
			return e.rec, false, nil
		}
	}
	r.takes[rec.TakeRecordID] = takeEntry{ownerID: ownerID, sourceKey: key, rec: rec}
	return rec, true, nil
}

func (r *memoryRepo) GetTake(ctx context.Context, ownerID, takeRecordID string) (*TakeRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.takes[takeRecordID]
	if !ok || e.ownerID != ownerID {
		return nil, nil
	}
	rec := e.rec
	return &rec, nil
}

func (r *memoryRepo) ListTakes(ctx context.Context, ownerID string, limit int) ([]TakeRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []TakeRecord{}
	for _, e := range r.takes {
		if e.ownerID == ownerID {
			out = append(out, e.rec)
		}
	}
	return out, nil
}

func (r *memoryRepo) InsertDraft(ctx context.Context, d DistributionDraft, sourceKey string) (DistributionDraft, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if sourceKey != "" {
		for _, e := range r.drafts {
			if e.ownerID == d.OwnerID && e.sourceKey == sourceKey {
				return e.draft, false, nil
			}
		}
	}
	r.drafts[d.DraftID] = draftEntry{ownerID: d.OwnerID, sourceKey: sourceKey, draft: cloneDraft(d)}
	return cloneDraft(d), true, nil
}

func cloneDraft(d DistributionDraft) DistributionDraft {
	raw, _ := json.Marshal(d)
	var out DistributionDraft
	_ = json.Unmarshal(raw, &out)
	return out
}

func (r *memoryRepo) GetDraft(ctx context.Context, ownerID, draftID string) (*DistributionDraft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.drafts[draftID]
	if !ok || e.ownerID != ownerID {
		return nil, nil
	}
	d := cloneDraft(e.draft)
	return &d, nil
}

func (r *memoryRepo) UpdateDraft(ctx context.Context, d DistributionDraft, expectedState string, expectedVersion int) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.drafts[d.DraftID]
	if !ok || e.draft.State != expectedState || e.draft.Version != expectedVersion {
		return ErrConflict
	}
	e.draft = cloneDraft(d)
	r.drafts[d.DraftID] = e
	return nil
}

func (r *memoryRepo) ListDrafts(ctx context.Context, ownerID, state string, limit int) ([]DistributionDraft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []DistributionDraft{}
	for _, e := range r.drafts {
		if e.ownerID == ownerID && (state == "" || e.draft.State == state) {
			out = append(out, cloneDraft(e.draft))
		}
	}
	return out, nil
}

func (r *memoryRepo) ClaimDraftForPublish(ctx context.Context, ownerID, draftID string, now time.Time) (*DistributionDraft, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	e, ok := r.drafts[draftID]
	if !ok || e.ownerID != ownerID {
		return nil, false, nil
	}
	d := cloneDraft(e.draft)
	if d.State != StateApproved {
		return &d, false, nil
	}
	if d.ScheduledAt != "" {
		if at, err := time.Parse(time.RFC3339, d.ScheduledAt); err != nil || at.After(now) {
			return &d, false, nil
		}
	}
	d.State = StatePublishing
	d.UpdatedAt = stamp(now)
	e.draft = d
	r.drafts[draftID] = e
	return &d, true, nil
}

func (r *memoryRepo) ListScheduledDue(ctx context.Context, now time.Time, limit int) ([]DistributionDraft, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []DistributionDraft{}
	for _, e := range r.drafts {
		if e.draft.State != StateApproved || e.draft.ScheduledAt == "" {
			continue
		}
		if at, err := time.Parse(time.RFC3339, e.draft.ScheduledAt); err == nil && !at.After(now) {
			out = append(out, cloneDraft(e.draft))
		}
	}
	return out, nil
}

func (r *memoryRepo) SaveApproval(ctx context.Context, d DistributionDraft, ap ApprovalRow, expectedState string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.approvals {
		if existing.ReceiptDigest == ap.ReceiptDigest {
			return ErrReceiptReplayed
		}
	}
	key := ap.DraftID + ":" + ap.VersionHash
	if _, exists := r.approvals[key]; exists {
		return ErrAlreadyApproved
	}
	e, ok := r.drafts[d.DraftID]
	if !ok || e.draft.State != expectedState || e.draft.VersionHash != d.VersionHash || e.draft.Version != d.Version {
		return ErrConflict
	}
	r.approvals[key] = ap
	e.draft = cloneDraft(d)
	r.drafts[d.DraftID] = e
	return nil
}

func (r *memoryRepo) GetApproval(ctx context.Context, draftID, versionHash string) (*ApprovalRow, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	ap, ok := r.approvals[draftID+":"+versionHash]
	if !ok {
		return nil, nil
	}
	return &ap, nil
}

func (r *memoryRepo) GetApprovalByReceipt(ctx context.Context, receiptDigest string) (*ApprovalRow, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, ap := range r.approvals {
		if ap.ReceiptDigest == receiptDigest {
			copy := ap
			return &copy, nil
		}
	}
	return nil, nil
}

func (r *memoryRepo) SaveClaims(ctx context.Context, ownerID, draftID string, records []types.CommitmentRecord) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, rec := range records {
		if _, exists := r.claims[rec.RecordID]; exists {
			continue
		}
		r.claims[rec.RecordID] = rec
		r.claimDraft[rec.RecordID] = draftID
	}
	return nil
}

func (r *memoryRepo) GetClaimRecord(ctx context.Context, claimID string) (*types.CommitmentRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	rec, ok := r.claims[claimID]
	if !ok {
		return nil, nil
	}
	return &rec, nil
}

func (r *memoryRepo) SaveSettlement(ctx context.Context, ownerID, claimID string, rec types.CommitmentRecord, outcome string, brier *float64) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.settlements[claimID]; exists {
		return false, nil
	}
	r.settlements[claimID] = rec
	return true, nil
}

func (r *memoryRepo) SettlementExists(ctx context.Context, claimID string) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	_, ok := r.settlements[claimID]
	return ok, nil
}

func (r *memoryRepo) ListSettlementRecords(ctx context.Context, ownerID string) ([]types.CommitmentRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []types.CommitmentRecord{}
	for _, rec := range r.settlements {
		out = append(out, rec)
	}
	return out, nil
}

func (r *memoryRepo) ListClaimRecords(ctx context.Context, ownerID string) ([]types.CommitmentRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []types.CommitmentRecord{}
	for _, rec := range r.claims {
		out = append(out, rec)
	}
	return out, nil
}

func (r *memoryRepo) ListForecastRecords(ctx context.Context, ownerID, draftID string) ([]types.CommitmentRecord, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []types.CommitmentRecord{}
	for id, rec := range r.claims {
		if r.claimDraft[id] == draftID {
			out = append(out, rec)
		}
	}
	return out, nil
}

func (r *memoryRepo) SaveMetric(ctx context.Context, m MetricSnapshot) (MetricSnapshot, bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, existing := range r.metrics {
		if existing.OwnerID == m.OwnerID && existing.DraftID == m.DraftID && existing.CutID == m.CutID &&
			existing.Metric == m.Metric && existing.WindowEnd == m.WindowEnd &&
			existing.Provenance == m.Provenance {
			return existing, false, nil
		}
	}
	r.metrics = append(r.metrics, m)
	return m, true, nil
}

func (r *memoryRepo) ListMetrics(ctx context.Context, ownerID, draftID string) ([]MetricSnapshot, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []MetricSnapshot{}
	for _, m := range r.metrics {
		if m.OwnerID == ownerID && m.DraftID == draftID {
			out = append(out, m)
		}
	}
	return out, nil
}

func (r *memoryRepo) SaveLesson(ctx context.Context, l Lesson) (bool, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.lessons[l.LessonID]; exists {
		return false, nil
	}
	r.lessons[l.LessonID] = l
	return true, nil
}

func (r *memoryRepo) ListLessons(ctx context.Context, ownerID, draftID string) ([]Lesson, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []Lesson{}
	for _, l := range r.lessons {
		if l.OwnerID == ownerID && (draftID == "" || l.DraftID == draftID) {
			out = append(out, l)
		}
	}
	return out, nil
}

type fakePublisher struct {
	platform   string
	configured bool
	calls      int
	failErr    error
	nextID     int
}

func (p *fakePublisher) Platform() string { return p.platform }
func (p *fakePublisher) Configured() bool { return p.configured }
func (p *fakePublisher) Publish(ctx context.Context, req PublishRequest) (PublishResult, error) {
	p.calls++
	if p.failErr != nil {
		return PublishResult{}, p.failErr
	}
	p.nextID++
	return PublishResult{PublishedRef: PublishedRef{
		PlatformPostID: p.platform + "-" + strings.Repeat("a", p.nextID),
		URL:            "https://example.test/" + p.platform + "/" + strings.Repeat("a", p.nextID),
		PublishedAt:    stamp(time.Now().UTC()),
	}}, nil
}

func testDraftRequest(platforms ...string) CreateDraftInput {
	if len(platforms) == 0 {
		platforms = []string{PlatformBluesky, PlatformX}
	}
	var cuts []DistributionCut
	for _, p := range platforms {
		body := "The harbor reopened at dawn after a week of storms."
		if p == PlatformX {
			body = "The harbor reopened at dawn. https://choir.news/pub/texture/harbor/v1"
		}
		cuts = append(cuts, DistributionCut{Platform: p, Headline: "Harbor reopens", BodyText: body,
			LinkURL: "https://choir.news/pub/texture/harbor/v1"})
	}
	return CreateDraftInput{
		Source: DistributionSource{
			Kind: SourceTextureStory, ID: "pub-harbor-v1", Route: "/pub/texture/harbor/v1",
			Title: "Harbor reopens", Excerpt: "The harbor reopened at dawn after a week of storms.",
			DeepLink: "https://choir.news/pub/texture/harbor/v1",
			Image: &ImageFields{ImageURL: "https://choir.news/api/platform/images/img-x/square", ImageAlt: "Harbor",
				ImageProvenance: &ImageProvenance{Rights: "cc-by", Attribution: "Fixture author", ImageID: "img-x"}},
		},
		SourceKey: "texture_story:pub-harbor:pub-harbor-v1",
		Cuts:      cuts,
	}
}

func TestDistributionServiceVersioningApprovalAndPublish(t *testing.T) {
	ctx := context.Background()
	repo := newMemoryRepo()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	bluesky := &fakePublisher{platform: PlatformBluesky, configured: true}
	x := &fakePublisher{platform: PlatformX, configured: false}
	svc := NewService(repo, Options{
		Now:        func() time.Time { return now },
		Publishers: map[string]CutPublisher{PlatformBluesky: bluesky, PlatformX: x},
	})
	draft, created, err := svc.CreateDraft(ctx, "owner-1", testDraftRequest())
	if err != nil || !created {
		t.Fatalf("create draft: %+v created=%v err=%v", draft, created, err)
	}
	if draft.State != StatePendingApproval || draft.Version != 1 || !ValidSHA256(draft.VersionHash) {
		t.Fatalf("new draft state/version/hash: %+v", draft)
	}
	if len(draft.ForecastClaims) == 0 {
		t.Fatal("forecast claims were not written before approval")
	}
	for _, cut := range draft.Cuts {
		if cut.Image == nil || cut.Image.ImageProvenance == nil || cut.Image.ImageProvenance.ImageID != "img-x" {
			t.Fatalf("cut lacks Seam 2 image fields: %+v", cut)
		}
	}
	if !draft.Cuts[0].Bounds.OK {
		t.Fatalf("cut bounds not computed: %+v", draft.Cuts[0].Bounds)
	}
	// Idempotent on source key.
	again, created, err := svc.CreateDraft(ctx, "owner-1", testDraftRequest())
	if err != nil || created || again.DraftID != draft.DraftID {
		t.Fatalf("duplicate source key: created=%v id=%s vs %s err=%v", created, again.DraftID, draft.DraftID, err)
	}
	// choir_beat_release explicit refusal.
	beatReq := testDraftRequest()
	beatReq.Source = DistributionSource{Kind: SourceChoirBeatRelease, ID: "beat-1", Title: "Beat"}
	beatReq.SourceKey = "beat-1"
	var srcErr *SourceError
	if _, _, err := svc.CreateDraft(ctx, "owner-1", beatReq); !errors.As(err, &srcErr) || err.Error() != "source kind choir_beat_release has no configured producer" {
		t.Fatalf("choir_beat_release = %v", err)
	}
	// Approve requires pending approval, version hash and verified receipt.
	staleRec := ApproveInput{VersionHash: strings.Repeat("0", 64), ApprovedBy: "owner-1", AuthMethod: "session", ReceiptDigest: strings.Repeat("1", 64)}
	if _, _, _, err := svc.ApproveDraft(ctx, "owner-1", draft.DraftID, staleRec); !errors.Is(err, ErrStaleVersion) {
		t.Fatalf("stale version approve = %v", err)
	}
	// Edit invalidates old hash and resets to pending_approval.
	editedCuts := append([]DistributionCut(nil), draft.Cuts...)
	for i := range editedCuts {
		editedCuts[i].BodyText = editedCuts[i].BodyText + " updated"
	}
	edited, err := svc.EditDraft(ctx, "owner-1", draft.DraftID, EditDraftInput{Cuts: editedCuts})
	if err != nil {
		t.Fatalf("edit: %v", err)
	}
	if edited.Version != 2 || edited.VersionHash == draft.VersionHash || edited.State != StatePendingApproval {
		t.Fatalf("edit did not bump version/hash/reset: %+v", edited)
	}
	if _, _, _, err := svc.ApproveDraft(ctx, "owner-1", draft.DraftID, ApproveInput{
		VersionHash: draft.VersionHash, ApprovedBy: "owner-1", AuthMethod: "session", ReceiptDigest: strings.Repeat("2", 64),
	}); !errors.Is(err, ErrStaleVersion) {
		t.Fatalf("old version hash after edit = %v", err)
	}
	// Approve only bluesky on the edited draft and publish it.
	approved, approval, replayed, err := svc.ApproveDraft(ctx, "owner-1", edited.DraftID, ApproveInput{
		VersionHash: edited.VersionHash, Platforms: []string{PlatformBluesky, PlatformX},
		ApprovedBy: "owner-1", AuthMethod: "session", ReceiptDigest: strings.Repeat("3", 64),
		ReceiptID: "rcpt-3", Nonce: strings.Repeat("a", 32),
	})
	if err != nil || replayed || approved.State != StateApproved || approval.ReceiptDigest != strings.Repeat("3", 64) {
		t.Fatalf("approve: draft=%+v ap=%+v replayed=%v err=%v", approved, approval, replayed, err)
	}
	// Replaying the same receipt is refused.
	if _, _, _, err := svc.ApproveDraft(ctx, "owner-1", edited.DraftID, ApproveInput{
		VersionHash: edited.VersionHash, Platforms: []string{PlatformBluesky, PlatformX},
		ApprovedBy: "owner-1", AuthMethod: "session", ReceiptDigest: strings.Repeat("3", 64),
		ReceiptID: "rcpt-3", Nonce: strings.Repeat("a", 32),
	}); !errors.Is(err, ErrReceiptReplayed) {
		t.Fatalf("replayed receipt = %v", err)
	}
	// Publish: bluesky succeeds, x is unconfigured -> ErrNotConfigured,
	// draft remains approved-not-published, x never publishes.
	published, err := svc.PublishDraft(ctx, "owner-1", edited.DraftID)
	if !IsNotConfigured(err) {
		t.Fatalf("unconfigured x publish err = %v, want ErrNotConfigured", err)
	}
	if published.State != StateApproved {
		t.Fatalf("draft state after unconfigured = %s, want approved", published.State)
	}
	if x.calls != 0 {
		t.Fatalf("unconfigured x called %d times", x.calls)
	}
	if bluesky.calls != 1 {
		t.Fatalf("bluesky calls = %d, want 1", bluesky.calls)
	}
	var bluePublished bool
	for _, c := range published.Cuts {
		if c.Platform == PlatformBluesky && c.PublishedRef != nil && strings.HasPrefix(c.PublishedRef.PlatformPostID, "bluesky-") {
			bluePublished = true
		}
		if c.Platform == PlatformX && c.PublishedRef != nil {
			t.Fatal("unconfigured x acquired a published_ref")
		}
	}
	if !bluePublished {
		t.Fatalf("bluesky published_ref missing: %+v", published.Cuts)
	}
	// A duplicate approval of the same version with a new receipt is
	// idempotent and does not repost.
	dup, _, replayed, err := svc.ApproveDraft(ctx, "owner-1", edited.DraftID, ApproveInput{
		VersionHash: edited.VersionHash, Platforms: []string{PlatformBluesky, PlatformX},
		ApprovedBy: "owner-1", AuthMethod: "api_key", ReceiptDigest: strings.Repeat("4", 64),
		ReceiptID: "rcpt-4", Nonce: strings.Repeat("b", 32),
	})
	if err != nil || !replayed || dup.DraftID != edited.DraftID {
		t.Fatalf("duplicate approval: replayed=%v err=%v", replayed, err)
	}
	if bluesky.calls != 1 {
		t.Fatalf("duplicate approval reposted: bluesky calls = %d", bluesky.calls)
	}

	// A schedule becomes a standing intent; due-only scheduler publishes it.
	bluesky2 := &fakePublisher{platform: PlatformBluesky, configured: true}
	svc.SetPublishers(map[string]CutPublisher{PlatformBluesky: bluesky2})
	schedReq := testDraftRequest(PlatformBluesky)
	schedReq.SourceKey = "texture_story:scheduled"
	schedDraft, _, err := svc.CreateDraft(ctx, "owner-1", schedReq)
	if err != nil {
		t.Fatal(err)
	}
	due := now.Add(time.Hour)
	if _, _, _, err := svc.ApproveDraft(ctx, "owner-1", schedDraft.DraftID, ApproveInput{
		VersionHash: schedDraft.VersionHash, Platforms: []string{PlatformBluesky},
		ScheduleAt: due.Format(time.RFC3339), ApprovedBy: "owner-1", AuthMethod: "session",
		ReceiptDigest: strings.Repeat("5", 64), ReceiptID: "rcpt-5", Nonce: strings.Repeat("c", 32),
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := svc.PublishScheduledDistribution(ctx); err != nil || n != 0 || bluesky2.calls != 0 {
		t.Fatalf("scheduled before due: n=%d calls=%d err=%v", n, bluesky2.calls, err)
	}
	now = due.Add(time.Minute)
	n, err := svc.PublishScheduledDistribution(ctx)
	if err != nil || n != 1 || bluesky2.calls != 1 {
		t.Fatalf("scheduled at due: n=%d calls=%d err=%v", n, bluesky2.calls, err)
	}
	dueDraft, _ := svc.GetDraft(ctx, "owner-1", schedDraft.DraftID)
	if dueDraft.State != StatePublished {
		t.Fatalf("scheduled draft state = %s", dueDraft.State)
	}

	// Metrics: self-reported refused; external metric settles once and
	// writes a lesson; digest reports it; repeat ingest does not double-settle.
	// dueDraft is the fully published draft (the earlier one stayed
	// approved-not-published when X was unconfigured).
	cutID := ""
	for _, c := range dueDraft.Cuts {
		if c.Platform == PlatformBluesky {
			cutID = c.CutID
		}
	}
	selfMetric := MetricSnapshot{
		DraftID: dueDraft.DraftID, CutID: cutID, Platform: PlatformBluesky, Metric: MetricEngagementRate,
		Value: 0.03, WindowEnd: due.Format(time.RFC3339), WindowComplete: true,
		Provenance: MetricProvenance{Source: "self_reported", Ref: "desk-claim"}, FetchedAt: due.Format(time.RFC3339),
	}
	if _, _, err := svc.IngestMetric(ctx, "owner-1", selfMetric); err == nil {
		t.Fatal("self-reported metric settled a forecast")
	}
	extMetric := selfMetric
	extMetric.Provenance = MetricProvenance{Source: "bluesky_api", Ref: "post-1"}
	stored, lessons, err := svc.IngestMetric(ctx, "owner-1", extMetric)
	if err != nil || len(lessons) != 1 || lessons[0].Outcome != types.CalibrationOutcomeTrue || stored.MetricID == "" {
		t.Fatalf("ingest external: metric=%+v lessons=%+v err=%v", stored, lessons, err)
	}
	settledBefore := len(repo.settlements)
	if _, lessons, err := svc.IngestMetric(ctx, "owner-1", extMetric); err != nil || len(lessons) != 0 || len(repo.settlements) != settledBefore {
		t.Fatalf("repeat ingest: lessons=%d settlements=%d err=%v", len(lessons), len(repo.settlements), err)
	}
	summary, err := svc.CalibrationDigest(ctx, "owner-1")
	if err != nil || summary.Overall.N < 1 || summary.Settled < 1 || len(summary.Lessons) < 1 || summary.ByPlatform[PlatformBluesky].N < 1 {
		t.Fatalf("calibration digest: %+v err=%v", summary, err)
	}
	if summary.Overall.Brier < 0 || summary.Overall.Brier > 1 {
		t.Fatalf("digest brier = %v", summary.Overall.Brier)
	}
}

func TestDistributionVersionHashBindsNewsletterToAddresses(t *testing.T) {
	src := DistributionSource{
		Kind: SourceTextureStory, ID: "pub-1", Title: "Harbor reopens",
		Excerpt: "The harbor reopened at dawn.", DeepLink: "https://choir.news/pub/texture/harbor-1",
	}
	cuts, err := NormalizeCuts([]DistributionCut{{
		Platform: PlatformNewsletter, Headline: "Harbor reopens", BodyText: "The harbor reopened at dawn.",
		ToAddresses: []string{"reader-a@example.com"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	before, err := CanonicalVersionHash(src, cuts)
	if err != nil {
		t.Fatal(err)
	}
	edited := append([]DistributionCut(nil), cuts...)
	edited[0].ToAddresses = []string{"reader-b@example.com"}
	normalized, err := NormalizeCuts(edited)
	if err != nil {
		t.Fatal(err)
	}
	after, err := CanonicalVersionHash(src, normalized)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Fatalf("to_addresses-only edit did not change version_hash: %s", before)
	}
}

func TestDistributionIngestMetricRequiresPublishedDraft(t *testing.T) {
	ctx := context.Background()
	repo := newMemoryRepo()
	now := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	bluesky := &fakePublisher{platform: PlatformBluesky, configured: true}
	svc := NewService(repo, Options{
		Now:        func() time.Time { return now },
		Publishers: map[string]CutPublisher{PlatformBluesky: bluesky},
	})
	draft, _, err := svc.CreateDraft(ctx, "owner-1", testDraftRequest(PlatformBluesky))
	if err != nil {
		t.Fatal(err)
	}
	metric := MetricSnapshot{
		DraftID: draft.DraftID, CutID: draft.Cuts[0].CutID, Platform: PlatformBluesky,
		Metric: MetricEngagementRate, Value: 0.03, WindowEnd: now.Add(time.Hour).Format(time.RFC3339),
		WindowComplete: true, Provenance: MetricProvenance{Source: "bluesky_api", Ref: "post-1"},
		FetchedAt: now.Format(time.RFC3339),
	}
	if _, _, err := svc.IngestMetric(ctx, "owner-1", metric); !errors.Is(err, ErrConflict) {
		t.Fatalf("pending draft metric ingest err = %v, want ErrConflict", err)
	}
	if _, _, _, err := svc.ApproveDraft(ctx, "owner-1", draft.DraftID, ApproveInput{
		VersionHash: draft.VersionHash, Platforms: []string{PlatformBluesky},
		ApprovedBy: "owner-1", AuthMethod: "session", ReceiptDigest: strings.Repeat("9", 64),
		ReceiptID: "rcpt-9", Nonce: strings.Repeat("d", 32),
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := svc.IngestMetric(ctx, "owner-1", metric); !errors.Is(err, ErrConflict) {
		t.Fatalf("approved-not-published metric ingest err = %v, want ErrConflict", err)
	}
	published, err := svc.PublishDraft(ctx, "owner-1", draft.DraftID)
	if err != nil || published.State != StatePublished {
		t.Fatalf("publish = %+v err=%v", published, err)
	}
	stored, lessons, err := svc.IngestMetric(ctx, "owner-1", metric)
	if err != nil || stored.MetricID == "" || len(lessons) != 1 {
		t.Fatalf("published metric ingest: stored=%+v lessons=%d err=%v", stored, len(lessons), err)
	}
}
