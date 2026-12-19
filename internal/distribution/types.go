// Package distribution is the Automated Media Team's metaplatform
// distribution desk service (K16 Track 4b, Seam 3). It owns the Seam 3
// TakeRecord and DistributionDraft schemas, validation, the version-hash and
// approval state machine, platform adapters, the 1080x1080 card renderer and
// the four-stroke K9 engagement learning loop.
//
// Nothing in this package posts externally. Publishing is a method called
// only after corpusd verifies an owneract.ActDistributionPublish receipt and
// records the approval.
package distribution

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Source kinds of a DistributionDraft.
const (
	SourceTextureStory     = "texture_story"
	SourceAutoradioSegment = "autoradio_segment"
	SourceChoirBeatRelease = "choir_beat_release"
	SourceSpokenTake       = "spoken_take"
)

// Publishing platforms.
const (
	PlatformX          = "x"
	PlatformBluesky    = "bluesky"
	PlatformLinkedIn   = "linkedin"
	PlatformMastodon   = "mastodon"
	PlatformNewsletter = "newsletter"
	PlatformCard       = "card"
)

// Draft states.
const (
	StateDraft           = "draft"
	StatePendingApproval = "pending_approval"
	StateApproved        = "approved"
	StatePublishing      = "publishing"
	StatePublished       = "published"
	StateRejected        = "rejected"
	StateFailed          = "failed"
)

// Forecast metrics.
const (
	MetricEngagementRate   = "engagement_rate"
	MetricImpressions      = "impressions"
	MetricLikes            = "likes"
	MetricReposts          = "reposts"
	MetricReplies          = "replies"
	MetricClicks           = "clicks"
	MetricListensComplete  = "listens_complete"
	MetricListens          = "listens"
	MetricCompletions      = "completions"
	MetricOpens            = "opens"
	metricSettlementWindow = 24 * time.Hour
)

// Errors. Handlers map these to status codes; adapters return
// NotConfiguredError wrapping ErrNotConfigured (HTTP 503).
var (
	ErrInvalid         = errors.New("invalid distribution request")
	ErrUnsupportedKind = errors.New("unsupported distribution source kind")
	ErrNotConfigured   = errors.New("platform not configured")
	ErrNotFound        = errors.New("distribution record not found")
	ErrForbidden       = errors.New("distribution action forbidden")
	ErrConflict        = errors.New("distribution state conflict")
	ErrStaleVersion    = errors.New("version_hash is stale")
	ErrReceiptReplayed = errors.New("owner-act receipt already used")
	ErrAlreadyApproved = errors.New("draft version already approved")
)

// InvalidError is a typed 400/422 validation failure.
type InvalidError struct {
	Field  string
	Reason string
}

func (e *InvalidError) Error() string {
	if e.Field == "" {
		return e.Reason
	}
	return e.Field + ": " + e.Reason
}

func (e *InvalidError) Unwrap() error { return ErrInvalid }

func invalid(field, format string, args ...any) error {
	return &InvalidError{Field: field, Reason: fmt.Sprintf(format, args...)}
}

// SourceError is the explicit typed 422 refusal for a source kind that has no
// configured producer (choir_beat_release until a release record exists). It
// is never a silent switch.
type SourceError struct {
	Kind string
}

func (e *SourceError) Error() string {
	return fmt.Sprintf("source kind %s has no configured producer", e.Kind)
}

func (e *SourceError) Unwrap() error { return ErrUnsupportedKind }

// NotConfiguredError is the typed 503 for an unconfigured platform adapter.
type NotConfiguredError struct {
	Platform string
}

func (e *NotConfiguredError) Error() string {
	if e.Platform == "" {
		return "platform not configured"
	}
	return "platform not configured: " + e.Platform
}

func (e *NotConfiguredError) Unwrap() error { return ErrNotConfigured }

// ImageFields matches Seam 2 (Track 4a) exactly.
type ImageFields struct {
	ImageURL        string           `json:"image_url,omitempty"`
	ImageAlt        string           `json:"image_alt,omitempty"`
	ImageProvenance *ImageProvenance `json:"image_provenance,omitempty"`
}

type ImageProvenance struct {
	Rights      string   `json:"rights"`
	Attribution string   `json:"attribution"`
	License     string   `json:"license,omitempty"`
	LicenseURL  string   `json:"license_url,omitempty"`
	SourceURL   string   `json:"source_url,omitempty"`
	Creator     string   `json:"creator,omitempty"`
	ImageID     string   `json:"corpus_image_id,omitempty"`
	SourceKind  string   `json:"source_kind,omitempty"`
	AI          bool     `json:"ai_generated"`
	Disclosure  string   `json:"disclosure,omitempty"`
	MatchScore  *float64 `json:"match_score,omitempty"`
}

// TakeRights is a TakeRecord's rights block.
type TakeRights struct {
	Basis       string `json:"basis"`
	Attribution string `json:"attribution,omitempty"`
	License     string `json:"license,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
}

type TakeRespondsTo struct {
	Route string `json:"route"`
	Title string `json:"title"`
}

// TakeRecord is the Seam 3 distribution input record (distinct from the
// publisher track-record platform.TakeRecord; that type and its route are
// unchanged).
type TakeRecord struct {
	TakeRecordID    string          `json:"take_record_id"`
	SourceTakeID    *string         `json:"source_take_id"`
	PublisherHandle *string         `json:"publisher_handle"`
	RecordedAt      string          `json:"recorded_at"`
	DurationSeconds float64         `json:"duration_seconds"`
	AudioURL        string          `json:"audio_url"`
	MimeType        string          `json:"mime_type"`
	SHA256          string          `json:"sha256"`
	Transcript      string          `json:"transcript"`
	Title           string          `json:"title"`
	RespondsTo      *TakeRespondsTo `json:"responds_to,omitempty"`
	Rights          TakeRights      `json:"rights"`
	State           string          `json:"state"`
	Image           *ImageFields    `json:"image,omitempty"`
	// AudioRef is the platform CAS storage ref of uploaded bytes; never
	// serialized on Seam 3 responses.
	AudioRef string `json:"-"`
}

type SourceAudio struct {
	URL          string  `json:"url"`
	StartSeconds float64 `json:"start_seconds"`
	EndSeconds   float64 `json:"end_seconds"`
	MimeType     string  `json:"mime_type,omitempty"`
}

// DistributionSource is the story, radio segment or spoken take a draft is
// cut from.
type DistributionSource struct {
	Kind     string       `json:"kind"`
	ID       string       `json:"id"`
	Route    string       `json:"route,omitempty"`
	Title    string       `json:"title"`
	Excerpt  string       `json:"excerpt,omitempty"`
	DeepLink string       `json:"deep_link,omitempty"`
	Image    *ImageFields `json:"image,omitempty"`
	Audio    *SourceAudio `json:"audio,omitempty"`
}

type AudioClip struct {
	URL          string    `json:"url"`
	StartSeconds float64   `json:"start_seconds"`
	EndSeconds   float64   `json:"end_seconds"`
	Waveform     []float64 `json:"waveform,omitempty"`
}

type CardAsset struct {
	AssetURL string `json:"asset_url"`
	Width    int    `json:"width"`
	Height   int    `json:"height"`
	Format   string `json:"format"`
}

type PublishedRef struct {
	PlatformPostID string `json:"platform_post_id"`
	URL            string `json:"url,omitempty"`
	PublishedAt    string `json:"published_at"`
}

type CutBounds struct {
	MaxChars  int  `json:"max_chars"`
	CharsUsed int  `json:"chars_used"`
	OK        bool `json:"ok"`
}

// DistributionCut is one platform's output cut.
type DistributionCut struct {
	Platform     string        `json:"platform"`
	CutID        string        `json:"cut_id"`
	Headline     string        `json:"headline"`
	BodyText     string        `json:"body_text"`
	Hashtags     []string      `json:"hashtags,omitempty"`
	LinkURL      string        `json:"link_url,omitempty"`
	Image        *ImageFields  `json:"image,omitempty"`
	AudioClip    *AudioClip    `json:"audio_clip,omitempty"`
	Card         *CardAsset    `json:"card,omitempty"`
	MailDraftID  string        `json:"mail_draft_id,omitempty"`
	ToAddresses  []string      `json:"to_addresses,omitempty"`
	Bounds       CutBounds     `json:"bounds"`
	PublishedRef *PublishedRef `json:"published_ref,omitempty"`
	Error        string        `json:"error,omitempty"`
}

type ForecastClaim struct {
	ClaimID   string  `json:"claim_id"`
	CutID     string  `json:"cut_id,omitempty"`
	Metric    string  `json:"metric"`
	Platform  string  `json:"platform"`
	Threshold float64 `json:"threshold"`
	P         float64 `json:"p"`
	Deadline  string  `json:"deadline"`
}

type ApprovalRecord struct {
	ApprovedBy            string   `json:"approved_by"`
	AuthMethod            string   `json:"auth_method"`
	ApprovedAt            string   `json:"approved_at"`
	OwnerActReceiptDigest string   `json:"owner_act_receipt_digest"`
	ApprovedPlatforms     []string `json:"approved_platforms"`
}

// DistributionDraft is the Seam 3 draft schema.
type DistributionDraft struct {
	DraftID         string             `json:"draft_id"`
	OwnerID         string             `json:"owner_id"`
	Source          DistributionSource `json:"source"`
	Cuts            []DistributionCut  `json:"cuts"`
	State           string             `json:"state"`
	Version         int                `json:"version"`
	VersionHash     string             `json:"version_hash"`
	ForecastClaims  []ForecastClaim    `json:"forecast_claims"`
	Approval        *ApprovalRecord    `json:"approval,omitempty"`
	ScheduledAt     string             `json:"scheduled_at,omitempty"`
	RejectionReason string             `json:"rejection_reason,omitempty"`
	CreatedAt       string             `json:"created_at"`
	UpdatedAt       string             `json:"updated_at"`
	Error           string             `json:"error,omitempty"`
}

// MetricProvenance says where an external metric came from. Self-reported /
// desk / agent metrics are refused as settlement evidence.
type MetricProvenance struct {
	Source string `json:"source"`
	Ref    string `json:"ref"`
}

// MetricSnapshot is one ingested external per-cut metric reading.
type MetricSnapshot struct {
	MetricID       string           `json:"metric_id"`
	OwnerID        string           `json:"owner_id,omitempty"`
	DraftID        string           `json:"draft_id"`
	CutID          string           `json:"cut_id"`
	Platform       string           `json:"platform"`
	Metric         string           `json:"metric"`
	Value          float64          `json:"value"`
	Threshold      float64          `json:"threshold,omitempty"`
	WindowStart    string           `json:"window_start,omitempty"`
	WindowEnd      string           `json:"window_end"`
	WindowComplete bool             `json:"window_complete"`
	Provenance     MetricProvenance `json:"provenance"`
	FetchedAt      string           `json:"fetched_at"`
}

// Lesson is the third stroke of the K9 loop: one settled draft forecast and
// the deterministic metric that taught it.
type Lesson struct {
	LessonID  string   `json:"lesson_id"`
	OwnerID   string   `json:"owner_id,omitempty"`
	DraftID   string   `json:"draft_id"`
	CutID     string   `json:"cut_id"`
	Platform  string   `json:"platform"`
	ClaimID   string   `json:"claim_id"`
	Metric    string   `json:"metric"`
	Outcome   string   `json:"outcome"`
	Value     float64  `json:"value"`
	Threshold float64  `json:"threshold"`
	Brier     *float64 `json:"brier,omitempty"`
	Text      string   `json:"text"`
	Evidence  []string `json:"evidence"`
	CreatedAt string   `json:"created_at"`
}

// ApprovalRow is the persisted approval record (choir.distribution_approval).
type ApprovalRow struct {
	ApprovalID    string   `json:"approval_id"`
	OwnerID       string   `json:"owner_id"`
	DraftID       string   `json:"draft_id"`
	VersionHash   string   `json:"version_hash"`
	Platforms     []string `json:"platforms"`
	ApprovedBy    string   `json:"approved_by"`
	AuthMethod    string   `json:"auth_method"`
	ApprovedAt    string   `json:"approved_at"`
	ReceiptDigest string   `json:"owner_act_receipt_digest"`
	ReceiptID     string   `json:"owner_act_receipt_id"`
	Nonce         string   `json:"owner_act_nonce"`
}

// PlatformMaxChars is the body_text bound per platform.
var PlatformMaxChars = map[string]int{
	PlatformX:          280,
	PlatformBluesky:    300,
	PlatformMastodon:   500,
	PlatformLinkedIn:   3000,
	PlatformNewsletter: 20000,
	PlatformCard:       1000,
}

// ValidPlatform reports whether p is in the whitelist.
func ValidPlatform(p string) bool {
	_, ok := PlatformMaxChars[p]
	return ok
}

// ValidSourceKind reports whether kind is one of the four Seam 3 kinds.
func ValidSourceKind(kind string) bool {
	switch kind {
	case SourceTextureStory, SourceAutoradioSegment, SourceChoirBeatRelease, SourceSpokenTake:
		return true
	default:
		return false
	}
}

var (
	hex32Re      = regexp.MustCompile(`^[0-9a-f]{32}$`)
	hex16Re      = regexp.MustCompile(`^[0-9a-f]{16}$`)
	sha256Re     = regexp.MustCompile(`^[0-9a-f]{64}$`)
	takeRecordRe = regexp.MustCompile(`^tr-[0-9a-f]{32}$`)
	draftIDRe    = regexp.MustCompile(`^draft-[0-9a-f]{32}$`)
	cutIDRe      = regexp.MustCompile(`^cut-[0-9a-f]{8,32}$`)
	publisherRe  = regexp.MustCompile(`^voice-[0-9a-f]{6}$`)
	hashtagRe    = regexp.MustCompile(`^#[A-Za-z0-9_]{1,63}$`)
)

func randomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		// crypto/rand failure is a system fault; fall back to time-derived
		// bytes so an ID is still unique enough to fail the write, never a
		// constant.
		now := sha256.Sum256([]byte(time.Now().UTC().Format(time.RFC3339Nano)))
		copy(b, now[:])
	}
	return hex.EncodeToString(b)
}

// NewTakeRecordID returns a fresh Seam 3 take record id (tr-<32 hex>).
func NewTakeRecordID() string { return "tr-" + randomHex(16) }

// NewDraftID returns a fresh draft id (draft-<32 hex>).
func NewDraftID() string { return "draft-" + randomHex(16) }

// NewCutID returns a fresh cut id (cut-<hex>).
func NewCutID() string { return "cut-" + randomHex(8) }

// NewApprovalID returns a fresh approval row id.
func NewApprovalID() string { return "appr-" + randomHex(16) }

// ValidSHA256 reports whether s is 64 lower-case hex digits.
func ValidSHA256(s string) bool { return sha256Re.MatchString(s) }

// ValidTakeRecordID reports whether s is a Seam 3 take record id.
func ValidTakeRecordID(s string) bool { return takeRecordRe.MatchString(s) }

// ValidDraftID reports whether s is a distribution draft id.
func ValidDraftID(s string) bool { return draftIDRe.MatchString(s) }

func hasControl(s string, allowNewline bool) bool {
	for _, r := range s {
		if !unicode.IsControl(r) {
			continue
		}
		if allowNewline && (r == '\n' || r == '\t') {
			continue
		}
		return true
	}
	return false
}

func cleanLine(field, s string, maxBytes int, required bool) (string, error) {
	s = strings.TrimSpace(s)
	if required && s == "" {
		return "", invalid(field, "is required")
	}
	if maxBytes > 0 && len(s) > maxBytes {
		return "", invalid(field, "is longer than %d bytes", maxBytes)
	}
	if !utf8.ValidString(s) || hasControl(s, false) {
		return "", invalid(field, "contains a control character")
	}
	return s, nil
}

func cleanText(field, s string, maxBytes int) (string, error) {
	s = strings.TrimSpace(s)
	if maxBytes > 0 && len(s) > maxBytes {
		return "", invalid(field, "is longer than %d bytes", maxBytes)
	}
	if !utf8.ValidString(s) || hasControl(s, true) {
		return "", invalid(field, "contains a control character")
	}
	return s, nil
}

// ValidateLinkURL requires an absolute https URL with a host and no userinfo.
func ValidateLinkURL(field, raw string) error {
	if raw == "" {
		return nil
	}
	if hasControl(raw, false) {
		return invalid(field, "contains a control character")
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return invalid(field, "must be an https:// link")
	}
	return nil
}

// ValidateMediaURL accepts an https URL or a host-relative path.
func ValidateMediaURL(field, raw string) error {
	if raw == "" {
		return nil
	}
	if hasControl(raw, false) {
		return invalid(field, "contains a control character")
	}
	if strings.HasPrefix(raw, "/") {
		if strings.HasPrefix(raw, "//") || strings.Contains(raw, "\\") {
			return invalid(field, "must be an https URL or a host path")
		}
		return nil
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil {
		return invalid(field, "must be an https URL or a host path")
	}
	return nil
}

// ValidateImageFields checks image URLs and attribution text.
func ValidateImageFields(field string, img *ImageFields) error {
	if img == nil {
		return nil
	}
	if err := ValidateMediaURL(field+".image_url", img.ImageURL); err != nil {
		return err
	}
	if _, err := cleanLine(field+".image_alt", img.ImageAlt, 1000, false); err != nil {
		return err
	}
	if p := img.ImageProvenance; p != nil {
		if _, err := cleanLine(field+".image_provenance.rights", p.Rights, 64, false); err != nil {
			return err
		}
		if _, err := cleanLine(field+".image_provenance.attribution", p.Attribution, 1000, false); err != nil {
			return err
		}
		for name, v := range map[string]string{
			"license": p.License, "license_url": p.LicenseURL, "source_url": p.SourceURL,
			"creator": p.Creator, "disclosure": p.Disclosure, "corpus_image_id": p.ImageID,
			"source_kind": p.SourceKind,
		} {
			if _, err := cleanLine(field+".image_provenance."+name, v, 1000, false); err != nil {
				return err
			}
		}
		if err := ValidateMediaURL(field+".image_provenance.license_url", p.LicenseURL); err != nil {
			return err
		}
		if err := ValidateMediaURL(field+".image_provenance.source_url", p.SourceURL); err != nil {
			return err
		}
	}
	return nil
}

// ValidateTakeRecord validates and normalizes a Seam 3 TakeRecord.
func ValidateTakeRecord(rec *TakeRecord) error {
	if rec == nil {
		return invalid("take_record", "is required")
	}
	rec.TakeRecordID = strings.TrimSpace(rec.TakeRecordID)
	if rec.TakeRecordID == "" {
		rec.TakeRecordID = NewTakeRecordID()
	} else if !ValidTakeRecordID(rec.TakeRecordID) {
		return invalid("take_record_id", "must be tr-<32 hex>")
	}
	if rec.SourceTakeID != nil {
		v := strings.TrimSpace(*rec.SourceTakeID)
		if v == "" {
			rec.SourceTakeID = nil
		} else {
			if len(v) > 128 || hasControl(v, false) {
				return invalid("source_take_id", "is invalid")
			}
			rec.SourceTakeID = &v
		}
	}
	if rec.PublisherHandle != nil {
		v := strings.TrimSpace(*rec.PublisherHandle)
		if v == "" {
			rec.PublisherHandle = nil
		} else {
			if !publisherRe.MatchString(v) {
				return invalid("publisher_handle", "must be voice-<6 hex>")
			}
			rec.PublisherHandle = &v
		}
	}
	if _, err := time.Parse(time.RFC3339, strings.TrimSpace(rec.RecordedAt)); err != nil {
		return invalid("recorded_at", "must be RFC3339")
	}
	rec.RecordedAt = strings.TrimSpace(rec.RecordedAt)
	if math.IsNaN(rec.DurationSeconds) || math.IsInf(rec.DurationSeconds, 0) || rec.DurationSeconds < 3 || rec.DurationSeconds > 60 {
		return invalid("duration_seconds", "must be 3 to 60")
	}
	var err error
	if rec.AudioURL, err = cleanLine("audio_url", rec.AudioURL, 2048, true); err != nil {
		return err
	}
	if err := ValidateMediaURL("audio_url", rec.AudioURL); err != nil {
		return err
	}
	rec.MimeType, err = cleanLine("mime_type", rec.MimeType, 128, true)
	if err != nil {
		return err
	}
	if rec.MimeType != "audio/mp4" && rec.MimeType != "audio/m4a" && rec.MimeType != "audio/x-m4a" {
		return invalid("mime_type", "must be audio/mp4")
	}
	rec.SHA256 = strings.ToLower(strings.TrimSpace(rec.SHA256))
	if !ValidSHA256(rec.SHA256) {
		return invalid("sha256", "must be 64 lower-case hex digits")
	}
	rec.Transcript, err = cleanText("transcript", rec.Transcript, 2000)
	if err != nil {
		return err
	}
	if rec.Transcript == "" {
		return invalid("transcript", "is required")
	}
	rec.Title, err = cleanLine("title", rec.Title, 300, true)
	if err != nil {
		return err
	}
	if r := rec.RespondsTo; r != nil {
		if r.Route, err = cleanLine("responds_to.route", r.Route, 300, true); err != nil {
			return err
		}
		if r.Title, err = cleanLine("responds_to.title", r.Title, 300, false); err != nil {
			return err
		}
	}
	rec.Rights.Basis = strings.TrimSpace(rec.Rights.Basis)
	switch rec.Rights.Basis {
	case "owner-recorded", "generated", "licensed":
	case "":
		return invalid("rights.basis", "is required")
	default:
		return invalid("rights.basis", "must be owner-recorded, generated or licensed")
	}
	if rec.Rights.Attribution, err = cleanLine("rights.attribution", rec.Rights.Attribution, 500, false); err != nil {
		return err
	}
	if rec.Rights.Attribution == "" {
		switch rec.Rights.Basis {
		case "owner-recorded":
			rec.Rights.Attribution = "Owner recording"
		case "generated":
			rec.Rights.Attribution = "Choir"
		}
	}
	if rec.Rights.License, err = cleanLine("rights.license", rec.Rights.License, 300, false); err != nil {
		return err
	}
	if rec.Rights.SourceURL, err = cleanLine("rights.source_url", rec.Rights.SourceURL, 2048, false); err != nil {
		return err
	}
	if rec.Rights.SourceURL != "" {
		if err := ValidateLinkURL("rights.source_url", rec.Rights.SourceURL); err != nil {
			return err
		}
	}
	if rec.Rights.Basis == "licensed" {
		if rec.Rights.Attribution == "" || rec.Rights.License == "" || rec.Rights.SourceURL == "" {
			return invalid("rights", "licensed rights need attribution, license and source_url")
		}
	}
	rec.State = strings.TrimSpace(rec.State)
	if rec.State == "" {
		rec.State = "live"
	}
	switch rec.State {
	case "live", "deleted", "yanked":
	default:
		return invalid("state", "must be live, deleted or yanked")
	}
	if err := ValidateImageFields("image", rec.Image); err != nil {
		return err
	}
	return nil
}

// ValidateSource checks a draft source and rejects choir_beat_release with an
// explicit typed 422.
func ValidateSource(src *DistributionSource) error {
	if src == nil {
		return invalid("source", "is required")
	}
	src.Kind = strings.TrimSpace(src.Kind)
	if src.Kind == SourceChoirBeatRelease {
		return &SourceError{Kind: src.Kind}
	}
	if !ValidSourceKind(src.Kind) {
		return invalid("source.kind", "must be texture_story, autoradio_segment, spoken_take (choir_beat_release is explicitly unsupported)")
	}
	var err error
	if src.ID, err = cleanLine("source.id", src.ID, 300, true); err != nil {
		return err
	}
	if src.Route, err = cleanLine("source.route", src.Route, 500, false); err != nil {
		return err
	}
	if src.Route != "" && !strings.HasPrefix(src.Route, "/") {
		return invalid("source.route", "must be a host path")
	}
	if src.Title, err = cleanLine("source.title", src.Title, 300, true); err != nil {
		return err
	}
	if src.Excerpt, err = cleanText("source.excerpt", src.Excerpt, 4000); err != nil {
		return err
	}
	if src.DeepLink, err = cleanLine("source.deep_link", src.DeepLink, 2048, false); err != nil {
		return err
	}
	if err := ValidateLinkURL("source.deep_link", src.DeepLink); err != nil {
		return err
	}
	if err := ValidateImageFields("source.image", src.Image); err != nil {
		return err
	}
	if a := src.Audio; a != nil {
		if a.URL, err = cleanLine("source.audio.url", a.URL, 2048, true); err != nil {
			return err
		}
		if err := ValidateMediaURL("source.audio.url", a.URL); err != nil {
			return err
		}
		a.MimeType, err = cleanLine("source.audio.mime_type", a.MimeType, 128, false)
		if err != nil {
			return err
		}
		if math.IsNaN(a.StartSeconds) || math.IsNaN(a.EndSeconds) || a.StartSeconds < 0 || a.EndSeconds < a.StartSeconds {
			return invalid("source.audio", "start_seconds/end_seconds is invalid")
		}
	}
	return nil
}

// NormalizeCut validates one cut, assigns a cut_id if missing, fills bounds
// and clears server-managed fields.
func NormalizeCut(cut *DistributionCut, index int) error {
	if cut == nil {
		return invalid("cuts", "cut %d is null", index)
	}
	cut.Platform = strings.TrimSpace(cut.Platform)
	maxChars, ok := PlatformMaxChars[cut.Platform]
	if !ok {
		return invalid(fmt.Sprintf("cuts[%d].platform", index), "must be one of x, bluesky, linkedin, mastodon, newsletter, card")
	}
	cut.CutID = strings.TrimSpace(cut.CutID)
	if cut.CutID == "" {
		cut.CutID = NewCutID()
	} else if !cutIDRe.MatchString(cut.CutID) {
		return invalid(fmt.Sprintf("cuts[%d].cut_id", index), "must be cut-<hex>")
	}
	var err error
	if cut.Headline, err = cleanLine(fmt.Sprintf("cuts[%d].headline", index), cut.Headline, 300, false); err != nil {
		return err
	}
	if cut.BodyText, err = cleanText(fmt.Sprintf("cuts[%d].body_text", index), cut.BodyText, 30000); err != nil {
		return err
	}
	if cut.BodyText == "" && cut.Headline == "" {
		return invalid(fmt.Sprintf("cuts[%d]", index), "needs body_text or headline")
	}
	if cut.BodyText == "" {
		cut.BodyText = cut.Headline
	}
	used := utf8.RuneCountInString(cut.BodyText)
	cut.Bounds = CutBounds{MaxChars: maxChars, CharsUsed: used, OK: used <= maxChars}
	if used > maxChars {
		return invalid(fmt.Sprintf("cuts[%d].body_text", index), "%s is %d characters; the limit is %d", cut.Platform, used, maxChars)
	}
	if len(cut.Hashtags) > 20 {
		return invalid(fmt.Sprintf("cuts[%d].hashtags", index), "at most 20 hashtags")
	}
	for i, tag := range cut.Hashtags {
		tag = strings.TrimSpace(tag)
		if !hashtagRe.MatchString(tag) {
			return invalid(fmt.Sprintf("cuts[%d].hashtags[%d]", index, i), "must be # followed by 1-63 letters, digits or underscore")
		}
		cut.Hashtags[i] = tag
	}
	if cut.LinkURL, err = cleanLine(fmt.Sprintf("cuts[%d].link_url", index), cut.LinkURL, 2048, false); err != nil {
		return err
	}
	if err := ValidateLinkURL(fmt.Sprintf("cuts[%d].link_url", index), cut.LinkURL); err != nil {
		return err
	}
	if err := ValidateImageFields(fmt.Sprintf("cuts[%d].image", index), cut.Image); err != nil {
		return err
	}
	if a := cut.AudioClip; a != nil {
		if a.URL, err = cleanLine(fmt.Sprintf("cuts[%d].audio_clip.url", index), a.URL, 2048, true); err != nil {
			return err
		}
		if err := ValidateMediaURL(fmt.Sprintf("cuts[%d].audio_clip.url", index), a.URL); err != nil {
			return err
		}
		if math.IsNaN(a.StartSeconds) || math.IsNaN(a.EndSeconds) || a.StartSeconds < 0 || a.EndSeconds < a.StartSeconds || a.EndSeconds > 900 {
			return invalid(fmt.Sprintf("cuts[%d].audio_clip", index), "start_seconds/end_seconds is invalid")
		}
		if len(a.Waveform) > 512 {
			return invalid(fmt.Sprintf("cuts[%d].audio_clip.waveform", index), "at most 512 bars")
		}
		for j, v := range a.Waveform {
			if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 || v > 1 {
				return invalid(fmt.Sprintf("cuts[%d].audio_clip.waveform[%d]", index, j), "must be between 0 and 1")
			}
		}
	}
	if c := cut.Card; c != nil {
		if c.AssetURL, err = cleanLine(fmt.Sprintf("cuts[%d].card.asset_url", index), c.AssetURL, 2048, false); err != nil {
			return err
		}
		if err := ValidateMediaURL(fmt.Sprintf("cuts[%d].card.asset_url", index), c.AssetURL); err != nil {
			return err
		}
		if c.Width != 0 && (c.Width != 1080 || c.Height != 1080) {
			return invalid(fmt.Sprintf("cuts[%d].card", index), "must be 1080x1080")
		}
		if c.Format != "" && c.Format != "png" {
			return invalid(fmt.Sprintf("cuts[%d].card.format", index), "must be png")
		}
	}
	if len(cut.ToAddresses) > 50 {
		return invalid(fmt.Sprintf("cuts[%d].to_addresses", index), "at most 50 recipients")
	}
	seenAddr := map[string]bool{}
	for i, addr := range cut.ToAddresses {
		addr = strings.TrimSpace(addr)
		if addr == "" || len(addr) > 254 || hasControl(addr, false) || !strings.Contains(addr, "@") || strings.ContainsAny(addr, " \t\r\n<>,;:") {
			return invalid(fmt.Sprintf("cuts[%d].to_addresses[%d]", index, i), "is not a valid email address")
		}
		if seenAddr[strings.ToLower(addr)] {
			continue
		}
		seenAddr[strings.ToLower(addr)] = true
		cut.ToAddresses[i] = addr
	}
	if cut.Platform == PlatformNewsletter && len(cut.ToAddresses) == 0 && cut.MailDraftID == "" {
		// Recipients are required when the newsletter is sent; allowing a
		// draft without them keeps manual drafting possible, but publishing
		// refuses through the mail adapter with a typed validation error.
	}
	// Server-managed fields never survive an edit.
	cut.PublishedRef = nil
	cut.Card = nil
	cut.MailDraftID = ""
	cut.Error = ""
	return nil
}

// NormalizeCuts validates every cut and rejects duplicate ids/platforms so
// the approval subject is unambiguous.
func NormalizeCuts(cuts []DistributionCut) ([]DistributionCut, error) {
	if len(cuts) > 16 {
		return nil, invalid("cuts", "at most 16 cuts")
	}
	out := make([]DistributionCut, len(cuts))
	seenCut := map[string]bool{}
	seenPlatform := map[string]bool{}
	for i := range cuts {
		out[i] = cuts[i]
		out[i].Hashtags = append([]string(nil), cuts[i].Hashtags...)
		out[i].ToAddresses = append([]string(nil), cuts[i].ToAddresses...)
		if err := NormalizeCut(&out[i], i); err != nil {
			return nil, err
		}
		if seenCut[out[i].CutID] {
			return nil, invalid(fmt.Sprintf("cuts[%d].cut_id", i), "is listed twice")
		}
		seenCut[out[i].CutID] = true
		if seenPlatform[out[i].Platform] {
			return nil, invalid(fmt.Sprintf("cuts[%d].platform", i), "is listed twice")
		}
		seenPlatform[out[i].Platform] = true
	}
	return out, nil
}

// versionPayload is the canonical content hashed for version_hash. Every
// field is deterministic (struct field order, slices in order, no maps except
// the fixed provenance struct) and server-managed fields are excluded.
type versionPayload struct {
	Source versionSource `json:"source"`
	Cuts   []versionCut  `json:"cuts"`
}

type versionSource struct {
	Kind     string       `json:"kind"`
	ID       string       `json:"id"`
	Route    string       `json:"route,omitempty"`
	Title    string       `json:"title"`
	Excerpt  string       `json:"excerpt,omitempty"`
	DeepLink string       `json:"deep_link,omitempty"`
	Image    *ImageFields `json:"image,omitempty"`
	Audio    *SourceAudio `json:"audio,omitempty"`
}

type versionCut struct {
	Platform    string       `json:"platform"`
	CutID       string       `json:"cut_id"`
	Headline    string       `json:"headline"`
	BodyText    string       `json:"body_text"`
	Hashtags    []string     `json:"hashtags,omitempty"`
	LinkURL     string       `json:"link_url,omitempty"`
	Image       *ImageFields `json:"image,omitempty"`
	AudioClip   *AudioClip   `json:"audio_clip,omitempty"`
	ToAddresses []string     `json:"to_addresses,omitempty"`
}

// CanonicalVersionHash computes the SHA-256 of canonical JSON over source and
// cuts. It is the value owneract.ActDistributionPublish binds.
func CanonicalVersionHash(src DistributionSource, cuts []DistributionCut) (string, error) {
	p := versionPayload{
		Source: versionSource{
			Kind: src.Kind, ID: src.ID, Route: src.Route, Title: src.Title, Excerpt: src.Excerpt,
			DeepLink: src.DeepLink, Image: src.Image, Audio: src.Audio,
		},
		Cuts: make([]versionCut, 0, len(cuts)),
	}
	for _, c := range cuts {
		p.Cuts = append(p.Cuts, versionCut{
			Platform: c.Platform, CutID: c.CutID, Headline: c.Headline, BodyText: c.BodyText,
			Hashtags: c.Hashtags, LinkURL: c.LinkURL, Image: c.Image, AudioClip: c.AudioClip,
			ToAddresses: c.ToAddresses,
		})
	}
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(p); err != nil {
		return "", fmt.Errorf("distribution: version hash: %w", err)
	}
	raw := strings.TrimSuffix(buf.String(), "\n")
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:]), nil
}

// SortPlatforms returns the unique sorted platform list.
func SortPlatforms(platforms []string) []string {
	out := make([]string, 0, len(platforms))
	seen := map[string]bool{}
	for _, p := range platforms {
		p = strings.TrimSpace(p)
		if p == "" || seen[p] {
			continue
		}
		seen[p] = true
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

// TemplateCuts builds deterministic cuts from a source when no model call is
// available (never fails drafting). It respects every platform char bound.
func TemplateCuts(src DistributionSource, platforms []string) []DistributionCut {
	if len(platforms) == 0 {
		platforms = []string{PlatformBluesky, PlatformX, PlatformMastodon, PlatformLinkedIn, PlatformNewsletter, PlatformCard}
	}
	seen := map[string]bool{}
	var out []DistributionCut
	var attachment string
	if src.Image != nil && src.Image.ImageProvenance != nil {
		if strings.HasPrefix(src.Image.ImageProvenance.Rights, "cc-") || src.Image.ImageProvenance.Rights == "source-licensed" || strings.HasPrefix(src.Image.ImageProvenance.Rights, "source-") {
			attachment = "Image: " + src.Image.ImageProvenance.Attribution
		}
	}
	for _, platform := range SortPlatforms(platforms) {
		if seen[platform] || !ValidPlatform(platform) {
			continue
		}
		seen[platform] = true
		headline := src.Title
		if len([]rune(headline)) > 120 {
			headline = truncateRunes(headline, 119) + "…"
		}
		var parts []string
		if src.Excerpt != "" {
			parts = append(parts, strings.TrimSpace(src.Excerpt))
		}
		if attachment != "" {
			parts = append(parts, attachment)
		}
		if platform == PlatformNewsletter {
			body := src.Excerpt
			if src.DeepLink != "" {
				body = strings.TrimSpace(body + "\n\nRead it here: " + src.DeepLink)
			}
			if attachment != "" {
				body = strings.TrimSpace(body + "\n\n" + attachment)
			}
			if body == "" {
				body = headline
			}
			body = truncateRunes(body, PlatformMaxChars[platform])
			cut := DistributionCut{Platform: platform, Headline: headline, BodyText: body,
				LinkURL: src.DeepLink, Image: src.Image, ToAddresses: nil}
			if src.Audio != nil {
				cut.AudioClip = &AudioClip{URL: src.Audio.URL, StartSeconds: src.Audio.StartSeconds, EndSeconds: src.Audio.EndSeconds}
			}
			out = append(out, cut)
			continue
		}
		if platform == PlatformCard {
			body := strings.TrimSpace(src.Excerpt)
			if body == "" {
				body = headline
			}
			cut := DistributionCut{Platform: platform, Headline: headline, BodyText: truncateRunes(body, PlatformMaxChars[platform]),
				LinkURL: src.DeepLink, Image: src.Image}
			if src.Audio != nil {
				cut.AudioClip = &AudioClip{URL: src.Audio.URL, StartSeconds: src.Audio.StartSeconds, EndSeconds: src.Audio.EndSeconds}
			}
			out = append(out, cut)
			continue
		}
		body := strings.TrimSpace(strings.Join(nonEmpty(parts), "\n\n"))
		if body == "" {
			body = headline
		}
		if src.DeepLink != "" && !strings.Contains(body, src.DeepLink) {
			body = body + " " + src.DeepLink
		}
		max := PlatformMaxChars[platform]
		if len([]rune(body)) > max {
			if src.DeepLink != "" && len([]rune(src.DeepLink)) < max/2 {
				keep := max - len([]rune(src.DeepLink)) - 2
				if keep > 0 {
					body = truncateRunes(strings.TrimSpace(strings.Join(nonEmpty(parts), " ")), keep) + " … " + src.DeepLink
				}
				if len([]rune(body)) > max {
					body = truncateRunes(body, max)
				}
			} else {
				body = truncateRunes(body, max-1) + "…"
			}
		}
		cut := DistributionCut{Platform: platform, Headline: headline, BodyText: body,
			LinkURL: src.DeepLink, Image: src.Image}
		if src.Audio != nil {
			cut.AudioClip = &AudioClip{URL: src.Audio.URL, StartSeconds: src.Audio.StartSeconds, EndSeconds: src.Audio.EndSeconds}
		}
		out = append(out, cut)
	}
	return out
}

func nonEmpty(in []string) []string {
	var out []string
	for _, s := range in {
		if strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

// ExternalMetricSource reports whether an ingested metric source is external
// evidence (never self-reported, desk, agent or empty).
func ExternalMetricSource(source string) bool {
	source = strings.ToLower(strings.TrimSpace(source))
	switch source {
	case "bluesky_api", "mastodon_api", "x_api", "linkedin_api", "maild_webhook", "platform_webhook":
		return true
	}
	return strings.HasPrefix(source, "external:")
}

// ValidateMetricSnapshot validates a metric reading and its external
// provenance. Self-reported metrics are refused.
func ValidateMetricSnapshot(m *MetricSnapshot) error {
	if m == nil {
		return invalid("metric", "is required")
	}
	m.MetricID = strings.TrimSpace(m.MetricID)
	if m.MetricID == "" {
		m.MetricID = "distmetric-" + randomHex(12)
	} else if len(m.MetricID) > 128 || hasControl(m.MetricID, false) {
		return invalid("metric_id", "is invalid")
	}
	m.DraftID = strings.TrimSpace(m.DraftID)
	if !ValidDraftID(m.DraftID) {
		return invalid("draft_id", "must be draft-<32 hex>")
	}
	m.CutID = strings.TrimSpace(m.CutID)
	if !cutIDRe.MatchString(m.CutID) {
		return invalid("cut_id", "must be cut-<hex>")
	}
	m.Platform = strings.TrimSpace(m.Platform)
	if !ValidPlatform(m.Platform) {
		return invalid("platform", "is not a distribution platform")
	}
	m.Metric = strings.TrimSpace(m.Metric)
	switch m.Metric {
	case MetricEngagementRate, MetricImpressions, MetricLikes, MetricReposts, MetricReplies,
		MetricClicks, MetricListensComplete, MetricListens, MetricCompletions, MetricOpens:
	default:
		return invalid("metric", "is not a supported metric")
	}
	if math.IsNaN(m.Value) || math.IsInf(m.Value, 0) || m.Value < 0 {
		return invalid("value", "must be a non-negative number")
	}
	if math.IsNaN(m.Threshold) || math.IsInf(m.Threshold, 0) || m.Threshold < 0 {
		return invalid("threshold", "must be a non-negative number")
	}
	windowEnd, err := time.Parse(time.RFC3339, strings.TrimSpace(m.WindowEnd))
	if err != nil {
		return invalid("window_end", "must be RFC3339")
	}
	m.WindowEnd = windowEnd.UTC().Format(time.RFC3339)
	if m.WindowStart != "" {
		windowStart, err := time.Parse(time.RFC3339, strings.TrimSpace(m.WindowStart))
		if err != nil || windowStart.After(windowEnd) {
			return invalid("window_start", "must be RFC3339 and not after window_end")
		}
		m.WindowStart = windowStart.UTC().Format(time.RFC3339)
	}
	if m.FetchedAt == "" {
		m.FetchedAt = time.Now().UTC().Format(time.RFC3339)
	} else {
		fetched, err := time.Parse(time.RFC3339, strings.TrimSpace(m.FetchedAt))
		if err != nil {
			return invalid("fetched_at", "must be RFC3339")
		}
		m.FetchedAt = fetched.UTC().Format(time.RFC3339)
	}
	m.Provenance.Source = strings.ToLower(strings.TrimSpace(m.Provenance.Source))
	m.Provenance.Ref = strings.TrimSpace(m.Provenance.Ref)
	if m.Provenance.Source == "" || !ExternalMetricSource(m.Provenance.Source) {
		return invalid("provenance.source", "must be an external metric source (never self-reported)")
	}
	if m.Provenance.Ref == "" || len(m.Provenance.Ref) > 512 || hasControl(m.Provenance.Ref, false) {
		return invalid("provenance.ref", "is required")
	}
	return nil
}
