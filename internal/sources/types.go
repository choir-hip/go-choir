package sources

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"time"
)

type SourceType string

const (
	SourceTypeRSS        SourceType = "rss"
	SourceTypeTelegram   SourceType = "telegram"
	SourceTypeGDELT      SourceType = "gdelt"
	SourceTypePolymarket SourceType = "polymarket"
	// SourceTypeGitHubRepo polls a single GitHub repository's releases, pull
	// requests and commits through the host gateway's github_repo provider.
	SourceTypeGitHubRepo SourceType = "github_repo"
)

// SourceStandingSocialLead marks a row whose items are social posts (a
// Bluesky account, a Mastodon tag feed): a lead to follow, never an outlet.
// A post's URL names no outlet (internal/outlet isSocialPost), so a capture
// of one cannot count toward the two-outlet publish rule
// (agentcore.MinPublishOutlets); the account may be cited as the speaker of a
// claim (owner 2026-10-20, notes section 30). Not official, never licensed.
const SourceStandingSocialLead = "social_lead"

// TOSClassTestFixture marks a registry entry that serves test data (L2a
// R2-7). A schedule on it starts only when the request is marked as a
// fixture run, and research's PollSource refuses it.
const TOSClassTestFixture = "test_fixture"

// RelayKind says how a source row stands to the publishers of its items
// (G2a, docs/design/graph-attribution-edges-2026-12-09.md section 6). A
// person sets it in the registry file; it is independent of Official and
// SourceStanding, and an owner-added feed has none.
//
//   - original: the feed's host is the publisher of what it carries.
//   - aggregator: a list of links to, or copies of, other publishers' items
//     (a link board, an event index).
//   - relay: a channel or account that forwards or summarises others' reports
//     (a Telegram channel, an outlet's social account).
//   - mixed: a publisher that also carries syndicated copy; the conservative
//     value where a row is not clearly original (a mixed row reads unknown
//     on its own host).
type RelayKind string

const (
	RelayKindOriginal   RelayKind = "original"
	RelayKindAggregator RelayKind = "aggregator"
	RelayKindRelay      RelayKind = "relay"
	RelayKindMixed      RelayKind = "mixed"
)

// Valid reports whether k is one of the four values.
func (k RelayKind) Valid() bool {
	switch k {
	case RelayKindOriginal, RelayKindAggregator, RelayKindRelay, RelayKindMixed:
		return true
	}
	return false
}

type Source struct {
	ID   string     `json:"id"`
	Type SourceType `json:"type"`
	Name string     `json:"name"`
	URL  string     `json:"url"`
	// RelayKind: see RelayKind. Empty only on an owner-added feed.
	RelayKind           RelayKind `json:"relay_kind,omitempty"`
	Verticals           []string  `json:"verticals"`
	Languages           []string  `json:"languages,omitempty"`
	Regions             []string  `json:"regions,omitempty"`
	Jurisdictions       []string  `json:"jurisdictions,omitempty"`
	Tier                string    `json:"tier,omitempty"`
	PollIntervalSeconds int       `json:"poll_interval_seconds"`
	MaxItemsPerPoll     int       `json:"max_items_per_poll,omitempty"`
	// MaxBodyBytes is the most of a feed response the RSS poller reads.
	// Zero or negative is DefaultMaxFeedBodyBytes; a value above
	// MaxFeedBodyBytesCeiling is clamped to it.
	MaxBodyBytes    int    `json:"max_body_bytes,omitempty"`
	RateLimit       string `json:"rate_limit,omitempty"`
	ConditionalMode string `json:"conditional_request_mode,omitempty"`
	UserAgent       string `json:"user_agent,omitempty"`
	TOSClass        string `json:"tos_class,omitempty"`
	RobotsPolicy    string `json:"robots_policy,omitempty"`
	AuthPolicy      string `json:"auth_policy,omitempty"`
	StoreBodyPolicy string `json:"store_body_policy,omitempty"`
	RetentionDays   int    `json:"retention_days,omitempty"`
	// License is the licence the source's content is published under, from
	// the licence check each primary-source row passes before it is added
	// (docs/problems/primary-source-registry-wave-1-2026-10-20.md).
	License        string    `json:"license,omitempty"`
	Official       bool      `json:"official,omitempty"`
	SourceStanding string    `json:"source_standing,omitempty"`
	Status         string    `json:"status,omitempty"`
	LastPolled     time.Time `json:"last_polled,omitempty"`
	LastETag       string    `json:"last_etag,omitempty"`
	LastModified   string    `json:"last_modified,omitempty"`
	LastAuxCursor  string    `json:"last_aux_cursor,omitempty"`
}

func (s Source) AllowsConditionalGET() bool {
	switch strings.TrimSpace(s.ConditionalMode) {
	case "none":
		return false
	default:
		return true
	}
}

const (
	// DefaultMaxFeedBodyBytes is the feed read limit of a source that sets
	// none.
	DefaultMaxFeedBodyBytes = 2 << 20
	// MaxFeedBodyBytesCeiling bounds what a registry row may ask for, so no
	// row can make the poller buffer an unbounded body.
	MaxFeedBodyBytesCeiling = 8 << 20
)

// EffectiveMaxBodyBytes is the most of a feed response the poller reads.
func (s Source) EffectiveMaxBodyBytes() int {
	switch {
	case s.MaxBodyBytes <= 0:
		return DefaultMaxFeedBodyBytes
	case s.MaxBodyBytes > MaxFeedBodyBytesCeiling:
		return MaxFeedBodyBytesCeiling
	default:
		return s.MaxBodyBytes
	}
}

func (s Source) EffectiveMaxItemsPerPoll(fallback int) int {
	if s.MaxItemsPerPoll > 0 {
		return s.MaxItemsPerPoll
	}
	if fallback > 0 {
		return fallback
	}
	return 100
}

type Item struct {
	ID                 string     `json:"id"`
	SourceID           string     `json:"source_id"`
	SourceType         SourceType `json:"source_type,omitempty"`
	FetchID            string     `json:"fetch_id,omitempty"`
	OriginalID         string     `json:"original_id"`
	Title              string     `json:"title"`
	Body               string     `json:"body"`
	URL                string     `json:"url"`
	CanonicalURL       string     `json:"canonical_url,omitempty"`
	Published          time.Time  `json:"published"`
	FetchedAt          time.Time  `json:"fetched_at"`
	Verticals          []string   `json:"verticals"`
	Language           string     `json:"language,omitempty"`
	Region             string     `json:"region,omitempty"`
	ContentHash        string     `json:"content_hash,omitempty"`
	BodyKind           string     `json:"body_kind,omitempty"`
	BodyLength         int        `json:"body_length,omitempty"`
	ReaderSnapshot     bool       `json:"reader_snapshot,omitempty"`
	SourceTOSClass     string     `json:"source_tos_class,omitempty"`
	SourceRobotsPolicy string     `json:"source_robots_policy,omitempty"`
	SourceAuthPolicy   string     `json:"source_auth_policy,omitempty"`
	StoreBodyPolicy    string     `json:"store_body_policy,omitempty"`
	RawJSON            string     `json:"raw_json,omitempty"`
	// Metadata carries provider-supplied capture metadata (for example
	// github_repo's evidence_class, repo and sha) through the capture writer
	// to the world machine. It is never rendered as user text.
	Metadata        map[string]string `json:"metadata,omitempty"`
	EvidenceLevel   string            `json:"evidence_level,omitempty"`
	VintagePolicy   string            `json:"vintage_policy,omitempty"`
	LookaheadStatus string            `json:"lookahead_status,omitempty"`
	ReleaseDate     string            `json:"release_date,omitempty"`
	// Summary is the feed's own summary of the item, kept beside a body a
	// reader snapshot replaced, and Outlet is the source's name. Both are
	// reported with the capture for intake labelling (L2a A5), not stored.
	Summary string `json:"summary,omitempty"`
	Outlet  string `json:"outlet,omitempty"`
}

const (
	BodyKindEmpty          = "empty"
	BodyKindFeedSummary    = "feed_summary"
	BodyKindMetadataPacket = "metadata_packet"
	BodyKindSocialPost     = "social_post"
	BodyKindSourceBody     = "source_body"
	BodyKindReaderSnapshot = "reader_snapshot"
)

func NormalizeItemBodyClassification(item Item) Item {
	body := strings.TrimSpace(item.Body)
	item.BodyLength = len([]rune(body))
	item.BodyKind = strings.TrimSpace(item.BodyKind)
	if item.BodyKind == "" {
		item.BodyKind = BodyKindForSourceType(item.SourceType, body)
	}
	item.ReaderSnapshot = item.ReaderSnapshot || item.BodyKind == BodyKindReaderSnapshot
	return item
}

func BodyKindForSourceType(sourceType SourceType, body string) string {
	if strings.TrimSpace(body) == "" {
		return BodyKindEmpty
	}
	switch sourceType {
	case SourceTypeRSS:
		return BodyKindFeedSummary
	case SourceTypeGDELT:
		return BodyKindMetadataPacket
	case SourceTypeTelegram:
		return BodyKindSocialPost
	case SourceTypeGitHubRepo:
		return BodyKindMetadataPacket
	default:
		return BodyKindSourceBody
	}
}

type Registry struct {
	UserAgent string   `json:"user_agent"`
	Sources   []Source `json:"sources"`
}

type FetchRecord struct {
	FetchID          string     `json:"fetch_id"`
	SourceID         string     `json:"source_id"`
	SourceType       SourceType `json:"source_type"`
	RequestURL       string     `json:"request_url"`
	CanonicalURL     string     `json:"canonical_url,omitempty"`
	StatusCode       int        `json:"status_code,omitempty"`
	Status           string     `json:"status"`
	StartedAt        time.Time  `json:"started_at"`
	EndedAt          time.Time  `json:"ended_at"`
	ResponseETag     string     `json:"response_etag,omitempty"`
	ResponseModified string     `json:"response_modified,omitempty"`
	ContentHash      string     `json:"content_hash,omitempty"`
	RawSnapshotRef   string     `json:"raw_snapshot_ref,omitempty"`
	ErrorClass       string     `json:"error_class,omitempty"`
	Error            string     `json:"error,omitempty"`
	ItemCount        int        `json:"item_count"`
}

type PollResult struct {
	Fetch FetchRecord `json:"fetch"`
	Items []Item      `json:"items"`
}

func (s Source) EffectiveUserAgent(registryUserAgent string) string {
	if strings.TrimSpace(s.UserAgent) != "" {
		return strings.TrimSpace(s.UserAgent)
	}
	return strings.TrimSpace(registryUserAgent)
}

func NormalizeURL(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	parsed.Fragment = ""
	return strings.TrimRight(parsed.String(), "/")
}

func ContentHash(parts ...string) string {
	h := sha256.New()
	for _, part := range parts {
		h.Write([]byte(strings.TrimSpace(part)))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))
}

func StableItemID(source Source, originalID, itemURL, title, body string) string {
	sourceID := strings.TrimSpace(source.ID)
	identity := strings.TrimSpace(originalID)
	if identity == "" {
		identity = NormalizeURL(itemURL)
	}
	if identity == "" {
		identity = ContentHash(title, body)
	}
	sum := sha256.Sum256([]byte(sourceID + "|" + string(source.Type) + "|" + identity))
	return fmt.Sprintf("srcitem_%s", hex.EncodeToString(sum[:12]))
}

func NewFetchRecord(source Source, requestURL string, started time.Time) FetchRecord {
	requestURL = strings.TrimSpace(requestURL)
	sum := sha256.Sum256([]byte(source.ID + "|" + requestURL + "|" + started.UTC().Format(time.RFC3339Nano)))
	return FetchRecord{
		FetchID:      fmt.Sprintf("fetch_%s", hex.EncodeToString(sum[:12])),
		SourceID:     source.ID,
		SourceType:   source.Type,
		RequestURL:   requestURL,
		CanonicalURL: NormalizeURL(requestURL),
		Status:       "started",
		StartedAt:    started.UTC(),
	}
}

func FinishFetch(fetch FetchRecord, statusCode int, body []byte, err error) FetchRecord {
	fetch.EndedAt = time.Now().UTC()
	fetch.StatusCode = statusCode
	if len(body) > 0 {
		fetch.ContentHash = ContentHash(string(body))
		fetch.RawSnapshotRef = "sha256:" + fetch.ContentHash
	}
	if err != nil {
		fetch.Status = "error"
		fetch.ErrorClass = errorClass(err)
		fetch.Error = err.Error()
		return fetch
	}
	if statusCode == 304 {
		fetch.Status = "not_modified"
		return fetch
	}
	if statusCode >= 200 && statusCode < 300 {
		fetch.Status = "ok"
		return fetch
	}
	fetch.Status = "http_error"
	return fetch
}

func errorClass(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.ToLower(err.Error())
	switch {
	case strings.Contains(msg, "timeout"), strings.Contains(msg, "deadline"):
		return "timeout"
	case strings.Contains(msg, "parse"):
		return "parse_error"
	case strings.Contains(msg, "status"):
		return "http_error"
	default:
		return "error"
	}
}
