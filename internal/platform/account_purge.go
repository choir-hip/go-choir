package platform

// Account deletion in corpusd (docs/design/account-create-delete-2026-11-23.md,
// the owner's rulings of 2026-11-23). Three host-internal routes, called by
// the auth service's purge runner:
//
//	POST /internal/platform/account/suspend    at once, reversible: the
//	     account's live takes stop being served (state suspended); restore
//	     serves them again (a cancelled deletion)
//	POST /internal/platform/account/purge      after the grace period:
//	     takes deleted, the author detached from published pieces, the
//	     account's captures and capture projections removed, and a count of
//	     what of the account's graph rows remains, by kind
//	POST /internal/platform/account/purge-tape after the grace period: the
//	     computers' tape, snapshot chunks, file chunks and rows through the
//	     destroyed sweep, scoped to those computers, with no archive
//
// Every destructive call here refuses a request that does not carry the
// deletion record's request time at least 72 hours old (purgeguard), the hard
// refusal list of tape_purge.go (the paper, the owner's computer), and an
// invalid id. What the sweep archives or keeps by its own rules is stated in
// the receipt, not hidden.
//
// Published pieces STAY: the publication object keeps its canonical id (which
// embeds the opaque user id; it cannot be rewritten without breaking every
// link) and loses its byline. The user row and email are deleted by auth, so
// nothing maps the opaque id to a person afterwards. Links in other versions
// that pinned the byline at the time they were made are not rewritten.
//
// Ways this could go wrong, written before the code (tests in
// account_purge_test.go):
//  1. a purge runs for a request with no time, a young time or a future time;
//  2. a purge removes another account's take, capture, publication or rows;
//  3. a suspended take is served, or a restored one is not;
//  4. a published piece is deleted, or keeps its byline, or loses its text;
//  5. a protected computer (the paper, the owner) is named and not refused;
//  6. the tape purge lists a computer the request did not name, or writes an
//     archive;
//  7. a second run fails.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/purgeguard"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	AccountSuspendPath   = "/internal/platform/account/suspend"
	AccountPurgePath     = "/internal/platform/account/purge"
	AccountPurgeTapePath = "/internal/platform/account/purge-tape"

	// TakeStateSuspended is a take held back while its publisher's account
	// deletion is pending. Reads serve only live takes, so a suspended take
	// is not served; restoring puts the state back.
	TakeStateSuspended = "suspended"

	// FormerAuthorLabel is the byline a published piece carries once its
	// author's account is deleted.
	FormerAuthorLabel = "former-writer"

	// accountTapeRetryAfter is how long a failed tape purge job is reported
	// as it is before a new one is started.
	accountTapeRetryAfter = 5 * time.Minute
)

// accountPurgeScan is how many rows one scan of an account's rows reads. A
// scan that fills is read again with a larger limit until it does not, so no
// row of the account is left behind because the scan was full (a variable so
// a test can make a scan small).
var accountPurgeScan = 2000

// listAllByMetadata is ListObjectsByMetadata without a silent truncation.
func listAllByMetadata(ctx context.Context, og *ObjectGraphStore, kind, path, value string) ([]objectgraph.Object, error) {
	for limit := accountPurgeScan; ; limit *= 4 {
		objs, err := og.ListObjectsByMetadata(ctx, kind, path, value, limit)
		if err != nil {
			return nil, err
		}
		if len(objs) < limit {
			return objs, nil
		}
	}
}

// listAllOwned is ListObjects of one kind and owner without a silent
// truncation.
func listAllOwned(ctx context.Context, og *ObjectGraphStore, kind objectgraph.ObjectKind, owner string) ([]objectgraph.Object, error) {
	for limit := accountPurgeScan; ; limit *= 4 {
		objs, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: kind, OwnerID: owner, Limit: limit})
		if err != nil {
			return nil, err
		}
		if len(objs) < limit {
			return objs, nil
		}
	}
}

// ErrAccountPurgeRefused is a refusal of the rule, not a failure to retry.
var ErrAccountPurgeRefused = errors.New("platform: account purge refused")

// accountUserIDOK is the shape of an id that may name an account's rows.
func accountUserIDOK(userID string) bool {
	userID = strings.TrimSpace(userID)
	return userID != "" && !strings.ContainsAny(userID, "/\\") && len(userID) <= 200
}

func accountPurgeGuard(userID string, computerIDs []string, requestedAt, now time.Time) error {
	if err := purgeguard.CheckClaim(requestedAt, now); err != nil {
		return fmt.Errorf("%w: %v", ErrAccountPurgeRefused, err)
	}
	if !accountUserIDOK(userID) {
		return fmt.Errorf("%w: invalid user id", ErrAccountPurgeRefused)
	}
	for _, id := range computerIDs {
		if err := tapeSweepProtected(id); err != nil {
			return fmt.Errorf("%w: %v", ErrAccountPurgeRefused, err)
		}
		if !purgeIDOK(strings.TrimSpace(id)) {
			return fmt.Errorf("%w: invalid computer id", ErrAccountPurgeRefused)
		}
	}
	return nil
}

// SetAccountTakesState moves the account's takes from one state to another
// and returns how many moved. Only suspend (live to suspended) and restore
// (suspended to live) are exposed to the route.
func (s *Service) SetAccountTakesState(ctx context.Context, userID, from, to string) (int, error) {
	if !accountUserIDOK(userID) {
		return 0, fmt.Errorf("%w: invalid user id", ErrAccountPurgeRefused)
	}
	og, err := s.takeStore()
	if err != nil {
		return 0, err
	}
	key := types.TakePublisherKey(userID)
	s.takeMu.Lock()
	defer s.takeMu.Unlock()
	objs, err := listAllByMetadata(ctx, og, string(ogKindTake), "$.publisher_key", key)
	if err != nil {
		return 0, err
	}
	moved := 0
	for _, o := range objs {
		var row takeRow
		if o.Tombstone || json.Unmarshal(o.Body, &row) != nil || row.PublisherKey != key || row.State != from {
			continue
		}
		row.State = to
		if err := s.putTakeRow(ctx, og, row, time.Now().UTC()); err != nil {
			return moved, err
		}
		moved++
	}
	return moved, nil
}

// AccountPurgeCounts is what a purge removed or changed, and what it did not
// reach.
type AccountPurgeCounts struct {
	TakesDeleted    int `json:"takes_deleted"`
	AuthorsDetached int `json:"authors_detached"`
	CapturesDeleted int `json:"captures_deleted"`
	// AttributionDeleted, AttributionNodesDeleted and AttributionEdgesDeleted
	// are the rows the capture writer's attribution step wrote for the account
	// (resolutions, source and publisher nodes, relayed_by and published_by
	// edges); orphans of a capture that was never written included.
	AttributionDeleted      int   `json:"attribution_deleted"`
	AttributionNodesDeleted int   `json:"attribution_nodes_deleted"`
	AttributionEdgesDeleted int64 `json:"attribution_edges_deleted"`
	// AttributionSkipped counts resolutions left in place because their capture
	// id could not be read: deleting them would strand their edges.
	AttributionSkipped int `json:"attribution_skipped"`
	// AttributionNodesSkipped counts the nodes left in place because a resolution
	// was skipped: its edges may still name them.
	AttributionNodesSkipped int `json:"attribution_nodes_skipped"`
	// The graph event identity rows of the account (choir.event_claim,
	// choir.event_projection and their in_event edges): all of them go.
	GraphClaimsDeleted int              `json:"graph_claims_deleted"`
	GraphEdgesDeleted  int64            `json:"graph_edges_deleted"`
	GraphEventsDeleted int              `json:"graph_events_deleted"`
	ProjectionRows     map[string]int64 `json:"projection_rows,omitempty"`
	// TextureDocumentsDeleted and TextureRevisionsDeleted are the person's
	// synced documents; nothing a published piece reads (a piece carries its
	// own text), so they go.
	RouteSlotsDeleted       int64 `json:"route_slots_deleted"`
	YouTubeRowsDeleted      int64 `json:"youtube_rows_deleted,omitempty"`
	TextureDocumentsDeleted int   `json:"texture_documents_deleted"`
	TextureRevisionsDeleted int   `json:"texture_revisions_deleted"`
	// RemainingByKind is every row of the account still in the object graph.
	// KeptByDecision is the part that stays on purpose: the publication layer
	// (the story, its versions, routes, provenance, the owner's consent
	// record: published stories stay with the author detached) and the take
	// rows (id, handle, times, hash, state deleted; no words, no audio).
	// Undecided is the rest: a kind nobody decided about. It is named in the
	// receipt and logged so an operator sees it.
	RemainingByKind   map[string]int64 `json:"remaining_by_kind,omitempty"`
	KeptByDecision    map[string]int64 `json:"kept_by_decision,omitempty"`
	Undecided         map[string]int64 `json:"undecided,omitempty"`
	RemainingTextures map[string]int64 `json:"remaining_texture_rows,omitempty"`
}

// deleteRouteSlotsOf removes the route slots whose owner is userID. A missing
// table is nothing to delete.
func (s *Service) deleteRouteSlotsOf(ctx context.Context, userID string, errs *[]error) int64 {
	var reg *string
	if err := s.store.db.QueryRowContext(ctx, `SELECT to_regclass($1)::text`, "public.computer_version_route_slots").Scan(&reg); err != nil || reg == nil {
		return 0
	}
	esc := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(strings.TrimSpace(userID))
	res, err := s.store.db.ExecContext(ctx, `DELETE FROM computer_version_route_slots WHERE route_slot_id LIKE ? ESCAPE '\'`, "computer:"+esc+":%")
	if err != nil {
		*errs = append(*errs, fmt.Errorf("route slots: %w", err))
		return 0
	}
	n, _ := res.RowsAffected()
	return n
}

// accountKeptKinds are the kinds of the account's rows that stay after a
// purge, by decision (owner, 2026-11-23: published stories are kept with the
// author detached). The publication layer is what a published story is made
// of; the take rows carry no words and no audio once deleted.
var accountKeptKinds = map[string]bool{
	"choir.subject": true, "choir.publication": true, "choir.publication_version": true, "choir.publication_proposal": true,
	"choir.oped_verdict": true, "choir.public_route": true, "choir.artifact_manifest": true, "choir.artifact_blob": true,
	"choir.provenance_entity": true, "choir.provenance_activity": true, "choir.provenance_agent": true,
	"choir.consent_record": true, "choir.review_record": true,
	"choir.retrieval_source": true, "choir.retrieval_span": true, "choir.retrieval_manifest": true,
	"choir.publication_source_entity": true, "choir.publication_transclusion": true, "choir.publication_policy": true,
	"choir.verifier_attestation": true, "choir.publication_resolved_blocks": true, "choir.publication_check": true,
	"choir.support_judgement": true,
	"choir.take":              true, "choir.take_outcome": true,
}

// purgeProjectionTables are the tables of the corpus database keyed by
// owner_id that hold what a computer's research read. They are created
// lazily, so a missing one counts zero.
var purgeProjectionTables = []string{"proj_capture_index", "proj_capture_terms", "proj_capture_resolution", "capture_readiness", "vec_captures", "search_leads"}

// PurgeAccountData removes what the platform holds for the account, except
// the published pieces, which stay with the author detached.
func (s *Service) PurgeAccountData(ctx context.Context, userID string, computerIDs []string, requestedAt, now time.Time) (AccountPurgeCounts, error) {
	var c AccountPurgeCounts
	if err := accountPurgeGuard(userID, computerIDs, requestedAt, now); err != nil {
		return c, err
	}
	userID = strings.TrimSpace(userID)
	og := s.ogStore()
	if og == nil {
		return c, errors.New("platform: object graph store unavailable")
	}
	var errs []error

	// 1. Takes: live and suspended ones are deleted (audio gone, transcript
	// blanked). Deleted and yanked ones are already removed.
	takeKey := types.TakePublisherKey(userID)
	if tobjs, err := listAllByMetadata(ctx, og, string(ogKindTake), "$.publisher_key", takeKey); err != nil {
		errs = append(errs, fmt.Errorf("takes: %w", err))
	} else {
		s.takeMu.Lock()
		for _, o := range tobjs {
			var row takeRow
			if o.Tombstone || json.Unmarshal(o.Body, &row) != nil || row.PublisherKey != takeKey {
				continue
			}
			if row.State != TakeStateLive && row.State != TakeStateSuspended {
				// Already removed (deleted or yanked). If a crash fell between
				// the row's rewrite and the audio's removal, the audio row is
				// still there: finish it, idempotently.
				if row.State == TakeStateDeleted || row.State == TakeStateYanked {
					if err := s.finishRemovedTake(ctx, og, &row); err != nil {
						errs = append(errs, fmt.Errorf("take %s: %w", row.TakeID, err))
					}
				}
				continue
			}
			if err := s.removeTake(ctx, og, &row, TakeStateDeleted); err != nil {
				errs = append(errs, fmt.Errorf("take %s: %w", row.TakeID, err))
				continue
			}
			c.TakesDeleted++
		}
		s.takeMu.Unlock()
	}

	// 2. Published pieces stay; their byline goes.
	n, err := s.detachPublicationAuthors(ctx, og, userID)
	c.AuthorsDetached = n
	if err != nil {
		errs = append(errs, err)
	}

	// 2b. The graph event identity rows: edges, then claims, then events.
	if err := s.purgeGraphEvents(ctx, og, userID, &c); err != nil {
		errs = append(errs, err)
	}

	// 3. Captures the account's computers wrote: the rows go; the bodies
	// become unreferenced and the capture-bodies collector removes them past
	// its grace.
	for _, kind := range []objectgraph.ObjectKind{objectgraph.WebCaptureObjectKind} {
		for {
			objs, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: kind, OwnerID: userID, Limit: accountPurgeScan})
			if err != nil {
				errs = append(errs, fmt.Errorf("list %s: %w", kind, err))
				break
			}
			if len(objs) == 0 {
				break
			}
			progressed := false
			for _, o := range objs {
				if err := og.DeleteObject(ctx, o.CanonicalID); err != nil {
					errs = append(errs, fmt.Errorf("delete %s: %w", o.CanonicalID, err))
					continue
				}
				c.CapturesDeleted++
				progressed = true
			}
			if !progressed {
				break
			}
		}
	}
	// 3b. The attribution rows of those captures (G2a): the edges first, found
	// from each resolution's capture id (which reaches an orphan), then the
	// resolutions, then the nodes. Node ids carry the owner, so no other
	// account's row is touched.
	if err := s.purgeAttribution(ctx, og, userID, &c); err != nil {
		errs = append(errs, err)
	}
	c.ProjectionRows = map[string]int64{}
	// Vector rows of the account's takes and publications. Takes are keyed by
	// the hashed publisher key; story passages by the publication canonical id.
	if err := s.purgeVectorRowsOfAccount(ctx, og, userID, takeKey, &c); err != nil {
		errs = append(errs, err)
	}
	for _, table := range purgeProjectionTables {
		var reg *string
		if err := s.store.corpus().QueryRowContext(ctx, `SELECT to_regclass($1)::text`, "public."+table).Scan(&reg); err != nil || reg == nil {
			continue
		}
		res, err := s.store.corpus().ExecContext(ctx, `DELETE FROM `+table+` WHERE owner_id = ?`, userID)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", table, err))
			continue
		}
		n, _ := res.RowsAffected()
		c.ProjectionRows[table] = n
	}
	// Scrub owner_id/computer_id from embedding_usage_records (which carries
	// zero raw private content) so account deletion leaves zero owner-keyed
	// rows without erasing host-side embedding cost/invocation accounting.
	if err := s.store.FlushEmbeddingUsage(ctx); err != nil {
		errs = append(errs, fmt.Errorf("embedding_usage_records flush: %w", err))
	} else {
		var reg *string
		if err := s.store.corpus().QueryRowContext(ctx, `SELECT to_regclass($1)::text`, "public.embedding_usage_records").Scan(&reg); err == nil && reg != nil {
			res, err := s.store.corpus().ExecContext(ctx, `UPDATE embedding_usage_records SET owner_id = '', computer_id = '' WHERE owner_id = ?`, userID)
			if err != nil {
				errs = append(errs, fmt.Errorf("embedding_usage_records: %w", err))
			} else {
				n, _ := res.RowsAffected()
				c.ProjectionRows["embedding_usage_records"] = n
			}
		}
	}

	// 4. The person's synced documents. A published piece carries its own text
	// (it reads nothing here), so these are the person's alone and they go.
	for _, step := range []struct {
		table string
		dst   *int
	}{{"platform_texture_revisions", &c.TextureRevisionsDeleted}, {"platform_texture_documents", &c.TextureDocumentsDeleted}} {
		res, err := s.store.corpus().ExecContext(ctx, `DELETE FROM `+step.table+` WHERE owner_id = ?`, userID)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", step.table, err))
			continue
		}
		n, _ := res.RowsAffected()
		*step.dst = int(n)
	}

	// 4b. The account's route slots (computer:<owner>:<desktop>): version ids
	// and a generation, no content. They go with the account so the tape sweep
	// is not held back by a slot of a computer that no longer exists.
	c.RouteSlotsDeleted = s.deleteRouteSlotsOf(ctx, userID, &errs)

	// 4c. Podcast subscriptions and now-playing hints: private/tokenised feed
	// URLs in the account snapshot must not remain, follower counts drop, feeds
	// nobody follows are collected with their per-feed episode indexes, and
	// hints owned by the account are removed.
	if err := s.purgePodcastAccountFeeds(ctx, og, userID); err != nil {
		errs = append(errs, fmt.Errorf("podcast account feeds: %w", err))
	}

	// 4d. The YouTube grant: the credential is revoked upstream (best effort)
	// and every grant, pending transaction and cached provider row goes.
	if s.youtube != nil {
		n, err := s.youtube.PurgeOwner(ctx, userID)
		c.YouTubeRowsDeleted = n
		if err != nil {
			errs = append(errs, fmt.Errorf("youtube: %w", err))
		}
	} else if n, err := purgeYouTubeRows(ctx, s.store.corpus(), userID); err != nil {
		errs = append(errs, fmt.Errorf("youtube: %w", err))
	} else {
		c.YouTubeRowsDeleted = n
	}

	// 5. What remains of the account's rows, by kind: named in the receipt,
	// split into what stays by decision and what nobody decided.
	c.RemainingByKind = map[string]int64{}
	c.KeptByDecision = map[string]int64{}
	c.Undecided = map[string]int64{}
	if rows, err := s.store.corpus().QueryContext(ctx, `SELECT object_kind, COUNT(*) FROM og_objects WHERE owner_id = ? GROUP BY object_kind`, userID); err != nil {
		errs = append(errs, fmt.Errorf("remaining: %w", err))
	} else {
		for rows.Next() {
			var kind string
			var n int64
			if err := rows.Scan(&kind, &n); err == nil {
				c.RemainingByKind[kind] = n
				if accountKeptKinds[kind] {
					c.KeptByDecision[kind] = n
				} else {
					c.Undecided[kind] = n
				}
			}
		}
		_ = rows.Close()
	}
	c.RemainingTextures = map[string]int64{}
	for _, table := range []string{"platform_texture_documents", "platform_texture_revisions"} {
		var n int64
		if err := s.store.corpus().QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE owner_id = ?`, userID).Scan(&n); err == nil {
			c.RemainingTextures[table] = n
		}
	}
	if len(c.Undecided) > 0 {
		log.Printf("corpusd: ALERT account_purge left rows of kinds nobody decided about: %v", c.Undecided)
	}
	log.Printf("corpusd: operation=account_purge takes=%d authors_detached=%d captures=%d errors=%d", c.TakesDeleted, c.AuthorsDetached, c.CapturesDeleted, len(errs))
	return c, errors.Join(errs...)
}

// purgeVectorRowsOfAccount removes the account's vec_takes rows (by publisher
// key) and vec_story_passages rows of publications the account owns. Absent
// vector tables are skipped.
func (s *Service) purgeVectorRowsOfAccount(ctx context.Context, og *ObjectGraphStore, userID, takeKey string, c *AccountPurgeCounts) error {
	db := s.store.corpus()
	tableExists := func(name string) bool {
		var reg *string
		if err := db.QueryRowContext(ctx, `SELECT to_regclass($1)::text`, "public."+name).Scan(&reg); err != nil || reg == nil {
			return false
		}
		return true
	}
	if tableExists("vec_takes") {
		res, err := db.ExecContext(ctx, `DELETE FROM vec_takes WHERE publisher_key = ?`, takeKey)
		if err != nil {
			return fmt.Errorf("vec_takes: %w", err)
		}
		n, _ := res.RowsAffected()
		c.ProjectionRows["vec_takes"] = n
	}
	if tableExists("vec_story_passages") {
		pubs, err := listAllOwned(ctx, og, "choir.publication", userID)
		if err != nil {
			return fmt.Errorf("publications for vectors: %w", err)
		}
		var total int64
		ids := make([]string, 0, len(pubs))
		for _, o := range pubs {
			ids = append(ids, o.CanonicalID)
		}
		for start := 0; start < len(ids); start += 200 {
			chunk := ids[start:min(start+200, len(ids))]
			args := make([]any, len(chunk))
			ph := make([]string, len(chunk))
			for i, id := range chunk {
				args[i] = id
				ph[i] = "?"
			}
			res, err := db.ExecContext(ctx, `DELETE FROM vec_story_passages WHERE story_id IN (`+strings.Join(ph, ",")+`)`, args...)
			if err != nil {
				return fmt.Errorf("vec_story_passages: %w", err)
			}
			n, _ := res.RowsAffected()
			total += n
		}
		c.ProjectionRows["vec_story_passages"] = total
	}
	return nil
}

// detachPublicationAuthors rewrites the byline of every publication the
// account owns. A publication already detached is left alone (idempotent).
func (s *Service) detachPublicationAuthors(ctx context.Context, og *ObjectGraphStore, userID string) (int, error) {
	objs, err := listAllOwned(ctx, og, "choir.publication", userID)
	if err != nil {
		return 0, fmt.Errorf("publications: %w", err)
	}
	detached := 0
	var errs []error
	for _, o := range objs {
		var meta map[string]any
		if json.Unmarshal(o.Metadata, &meta) != nil {
			errs = append(errs, fmt.Errorf("publication %s: metadata unreadable", o.CanonicalID))
			continue
		}
		label, _ := meta["author_label"].(string)
		if strings.TrimSpace(label) == "" || label == FormerAuthorLabel {
			continue
		}
		meta["author_label"] = FormerAuthorLabel
		raw, err := json.Marshal(meta)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		o.Metadata = raw
		o.UpdatedAt = time.Now().UTC()
		if err := og.PutObject(corpusdWriter(ctx), o); err != nil {
			errs = append(errs, fmt.Errorf("publication %s: %w", o.CanonicalID, err))
			continue
		}
		detached++
	}
	return detached, errors.Join(errs...)
}

// --- the tape ---

// AccountTapeJob is the state of one account's tape purge.
type AccountTapeJob struct {
	State            string   `json:"state"` // running | done | failed
	Computers        []string `json:"computers"`
	Error            string   `json:"error,omitempty"`
	Refusal          string   `json:"refusal,omitempty"`
	Permanent        bool     `json:"permanent,omitempty"`
	Deleted          int      `json:"deleted"`
	BytesGone        int64    `json:"bytes_deleted"`
	ComputersDeleted int      `json:"computers_deleted"`
	Archives         int      `json:"archives"`
	StartedAt        string   `json:"started_at"`
	FinishedAt       string   `json:"finished_at,omitempty"`
	RowsDeleted      int64    `json:"rows_deleted"`
}

type accountTapeState struct {
	mu   sync.Mutex
	jobs map[string]*AccountTapeJob // keyed by sorted computer ids
}

func accountTapeKey(ids []string) string {
	cp := append([]string(nil), ids...)
	sort.Strings(cp)
	return strings.Join(cp, ",")
}

// StartAccountTapePurge starts (or reports) the tape purge of the computers.
// One job per set of computers: a second call returns the job that exists
// until it has failed or finished, so the caller can poll with the same call.
func (s *Service) StartAccountTapePurge(userID string, computerIDs []string, requestedAt, now time.Time) (AccountTapeJob, error) {
	if err := accountPurgeGuard(userID, computerIDs, requestedAt, now); err != nil {
		return AccountTapeJob{}, err
	}
	if len(computerIDs) == 0 {
		return AccountTapeJob{}, fmt.Errorf("%w: no computer named", ErrAccountPurgeRefused)
	}
	ids := make([]string, 0, len(computerIDs))
	for _, id := range computerIDs {
		ids = append(ids, strings.TrimSpace(id))
	}
	key := accountTapeKey(ids)
	st := &s.acctTape
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.jobs == nil {
		st.jobs = map[string]*AccountTapeJob{}
	}
	if j := st.jobs[key]; j != nil {
		switch {
		case j.State == "running" || j.State == "done":
			return *j, nil
		case j.State == "failed":
			// A failure stays readable for a while, so the caller sees why
			// (a named refusal, an error) before the job is started again.
			if at, err := time.Parse(time.RFC3339, j.FinishedAt); err == nil && time.Since(at) < accountTapeRetryAfter {
				return *j, nil
			}
		}
	}
	job := &AccountTapeJob{State: "running", Computers: ids, StartedAt: time.Now().UTC().Format(time.RFC3339)}
	st.jobs[key] = job
	go func() {
		res := s.runAccountTapePurge(context.Background(), ids)
		st.mu.Lock()
		defer st.mu.Unlock()
		res.StartedAt = job.StartedAt
		res.FinishedAt = time.Now().UTC().Format(time.RFC3339)
		*job = res
	}()
	return *job, nil
}

// AccountTapeJobFor reads the job of a set of computers.
func (s *Service) AccountTapeJobFor(ids []string) (AccountTapeJob, bool) {
	st := &s.acctTape
	st.mu.Lock()
	defer st.mu.Unlock()
	j := st.jobs[accountTapeKey(ids)]
	if j == nil {
		return AccountTapeJob{}, false
	}
	return *j, true
}

// runAccountTapePurge runs the named destroyed sweep (computer_ids) over the
// computers that have a tape head here, with no archive: a dry run, then the
// apply of that run's manifest. A computer with no head never wrote a tape
// here (or its tape is already gone) and is skipped. Evidence for "no
// archive": tape_sweep_apply.go archives only when the request does not say
// no_archive, and the manifest records the flag, so none is written.
//
// A named dry run refuses, as an error, any named computer it cannot delete
// (an ownership record, a registry entry, a route slot, the protected list or
// tiers, a head inside the quiet window, a shared chunk); that refusal is
// reported as the job's Refusal and halts the purge. The fork-lineage
// acknowledgement is given per computer, for exactly the named computers: an
// account's own destroyed computers, whose shared chunks the sweep still
// refuses on its own.
func (s *Service) runAccountTapePurge(ctx context.Context, ids []string) AccountTapeJob {
	job := AccountTapeJob{State: "failed", Computers: ids}
	heads, err := s.tapeHeads(ctx)
	if err != nil {
		job.Error = err.Error()
		return job
	}
	var named []string
	for _, id := range ids {
		if err := tapeSweepProtected(id); err != nil {
			job.Refusal, job.Permanent = id+": "+err.Error(), true
			return job
		}
		if _, ok := heads[id]; ok {
			named = append(named, id)
		}
	}
	sort.Strings(named)
	// The sweep takes at most tapeSweepMaxNamed computers a run.
	for len(named) > 0 {
		n := min(len(named), tapeSweepMaxNamed)
		chunk := named[:n]
		named = named[n:]
		if !s.runAccountTapeChunk(ctx, chunk, &job) {
			return job
		}
	}
	job.State = "done"
	return job
}

// accountTapeApplyRequest is the apply of a named dry run. A named apply is
// checked whole against max_deletes and max_bytes, whose defaults (2,000,000
// files, 8 GiB) a real computer's tape passes, so the apply names exactly what
// the dry run listed; the sweep honours larger caps for a named run.
func accountTapeApplyRequest(req TapeSweepRequest, dry TapeSweepReport) TapeSweepRequest {
	out := req
	out.Action, out.RunID, out.ManifestSHA256 = TapeSweepActionApply, dry.RunID, dry.ManifestSHA256
	out.MaxDeletes, out.MaxBytes = max(dry.DestroyedFiles, 1), max(dry.DestroyedBytes, 1)
	return out
}

// runAccountTapeChunk runs the dry run and the apply for one named list and
// adds the counts to job; false (with job.Error or job.Refusal set) halts.
func (s *Service) runAccountTapeChunk(ctx context.Context, chunk []string, job *AccountTapeJob) bool {
	req := TapeSweepRequest{Action: TapeSweepActionDryRun, Sweeps: []string{TapeSweepDestroyed},
		ComputerIDs: chunk, AcceptUnrecordedForkLineageFor: chunk,
		Grace: TapeSweepMinGrace.String(), Quiet: TapeSweepMinGrace.String(), NoArchive: true}
	dry, err := s.RunTapeSweep(ctx, req)
	if err != nil {
		msg := err.Error()
		if strings.Contains(msg, "named computer") || strings.Contains(msg, "named sweep refused") || strings.Contains(msg, "snapshot chunk digests") {
			job.Refusal = msg
			// A route slot, a registry entry, an ownership record or a
			// protected computer is not going to change by waiting; a quiet
			// window or a busy sweep is.
			job.Permanent = strings.Contains(msg, "route slot") || strings.Contains(msg, "protected") || strings.Contains(msg, "operator-proof")
		} else {
			job.Error = msg
		}
		return false
	}
	if dry.DestroyedRefused != "" {
		job.Refusal = "destroyed sweep refused: " + dry.DestroyedRefused
		return false
	}
	if dry.DestroyedListed == 0 {
		return true
	}
	applied, err := s.RunTapeSweep(ctx, accountTapeApplyRequest(req, dry))
	if applied.Apply != nil {
		job.Deleted += applied.Apply.Deleted
		job.BytesGone += applied.Apply.BytesDeleted
		job.ComputersDeleted += applied.Apply.ComputersDeleted
		job.Archives += len(applied.Apply.Archives)
		for _, cl := range applied.Apply.Classes {
			job.RowsDeleted += cl.Rows
		}
		if applied.Apply.Errors > 0 && err == nil {
			err = fmt.Errorf("%d errors during apply", applied.Apply.Errors)
		}
	}
	if err != nil {
		job.Error = err.Error()
		return false
	}
	return true
}

// --- HTTP ---

type accountRequest struct {
	UserID      string   `json:"user_id"`
	ComputerIDs []string `json:"computer_ids,omitempty"`
	Action      string   `json:"action,omitempty"`
	RequestedAt string   `json:"deletion_requested_at,omitempty"`
}

func (h *Handler) accountRoute(w http.ResponseWriter, r *http.Request, method string) (accountRequest, time.Time, bool) {
	var in accountRequest
	if h.podcastRefuse(w, r, method) {
		return in, time.Time{}, false
	}
	if r.Method == http.MethodPost {
		if !decodeTakeBody(w, r, &in) {
			return in, time.Time{}, false
		}
	}
	requested, err := time.Parse(time.RFC3339, in.RequestedAt)
	if err != nil {
		requested = time.Time{}
	}
	return in, requested, true
}

func accountFail(w http.ResponseWriter, what string, err error) {
	if errors.Is(err, ErrAccountPurgeRefused) {
		writeJSON(w, http.StatusForbidden, apiError{Error: err.Error()})
		return
	}
	log.Printf("corpusd: account %s: %v", what, err)
	writeJSON(w, http.StatusConflict, apiError{Error: "account " + what + " did not finish; it will be retried"})
}

// HandleAccountSuspend serves POST AccountSuspendPath {user_id, action}.
func (h *Handler) HandleAccountSuspend(w http.ResponseWriter, r *http.Request) {
	in, _, ok := h.accountRoute(w, r, http.MethodPost)
	if !ok {
		return
	}
	if strings.TrimSpace(in.UserID) == "" {
		writeJSON(w, http.StatusBadRequest, apiError{Error: "user_id is required"})
		return
	}
	from, to := TakeStateLive, TakeStateSuspended
	switch in.Action {
	case "suspend":
	case "restore":
		from, to = TakeStateSuspended, TakeStateLive
	default:
		writeJSON(w, http.StatusBadRequest, apiError{Error: "action is suspend or restore"})
		return
	}
	n, err := h.service.SetAccountTakesState(r.Context(), in.UserID, from, to)
	if err != nil {
		accountFail(w, "suspend", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]int{"takes": n})
}

// HandleAccountPurge serves POST AccountPurgePath.
func (h *Handler) HandleAccountPurge(w http.ResponseWriter, r *http.Request) {
	in, requested, ok := h.accountRoute(w, r, http.MethodPost)
	if !ok {
		return
	}
	c, err := h.service.PurgeAccountData(r.Context(), in.UserID, in.ComputerIDs, requested, time.Now().UTC())
	if err != nil {
		accountFail(w, "purge", err)
		return
	}
	writeJSON(w, http.StatusOK, c)
}

// HandleAccountPurgeTape serves POST AccountPurgeTapePath: it starts the job
// or reports the one running, and answers 202 while it runs.
func (h *Handler) HandleAccountPurgeTape(w http.ResponseWriter, r *http.Request) {
	in, requested, ok := h.accountRoute(w, r, http.MethodPost)
	if !ok {
		return
	}
	job, err := h.service.StartAccountTapePurge(in.UserID, in.ComputerIDs, requested, time.Now().UTC())
	if err != nil {
		accountFail(w, "tape purge", err)
		return
	}
	status := http.StatusOK
	if job.State == "running" {
		status = http.StatusAccepted
	}
	writeJSON(w, status, job)
}

// purgeAttribution removes the account's attribution rows: for each page of
// resolutions the relayed_by and published_by edges from their captures, then
// the resolutions; then the nodes. A resolution whose capture id cannot be read
// is left in place and counted (deleting it would strand its edges); a capture
// id of another owner is not passed to DeleteEdgesFrom (it would refuse the
// whole chunk), and that resolution is deleted. When a chunk's edges could not
// be deleted nothing else is: neither the resolutions nor the nodes the edges
// name, so a later run finds them all.
func (s *Service) purgeAttribution(ctx context.Context, og attributionPurgeStore, userID string, c *AccountPurgeCounts) error {
	var errs []error
	for {
		objs, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: sourcegraph.AttributionObjectKind, OwnerID: userID, Limit: accountPurgeScan})
		if err != nil {
			return errors.Join(append(errs, fmt.Errorf("list %s: %w", sourcegraph.AttributionObjectKind, err))...)
		}
		if len(objs) == 0 {
			break
		}
		var captureIDs []string
		var deletable []objectgraph.Object
		skipped := 0
		for _, o := range objs {
			var body struct {
				CaptureID string `json:"capture_id"`
			}
			if json.Unmarshal(o.Metadata, &body) != nil || body.CaptureID == "" {
				skipped++
				continue
			}
			if _, owner, _, err := objectgraph.ParseCanonicalID(body.CaptureID); err != nil {
				skipped++
				continue
			} else if owner == userID {
				captureIDs = append(captureIDs, body.CaptureID)
			}
			deletable = append(deletable, o)
		}
		if len(deletable) == 0 {
			c.AttributionSkipped = skipped
			if skipped > 0 {
				log.Printf("corpusd: ALERT account_purge left %d attribution rows with an unreadable capture id", skipped)
			}
			break
		}
		n, err := og.DeleteEdgesFrom(ctx, userID, captureIDs, []objectgraph.EdgeKind{sourcegraph.EdgeRelayedBy, sourcegraph.EdgePublishedBy})
		c.AttributionEdgesDeleted += n
		if err != nil {
			return errors.Join(append(errs, fmt.Errorf("attribution edges: %w", err))...)
		}
		progressed := false
		for _, o := range deletable {
			if err := og.DeleteObject(ctx, o.CanonicalID); err != nil {
				errs = append(errs, fmt.Errorf("delete %s: %w", o.CanonicalID, err))
				continue
			}
			c.AttributionDeleted++
			progressed = true
		}
		c.AttributionSkipped = skipped
		if !progressed {
			break
		}
		if len(objs) < accountPurgeScan {
			break // the page held every remaining resolution: the skipped ones are all that is left
		}
	}
	if len(errs) > 0 {
		return errors.Join(errs...) // a resolution could not be deleted: its nodes stay for the retry
	}
	if c.AttributionSkipped > 0 {
		// A skipped resolution still has edges that name nodes: delete none.
		kept, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: sourcegraph.AttributionNodeObjectKind, OwnerID: userID, Limit: accountPurgeScan})
		c.AttributionNodesSkipped = len(kept)
		return err
	}
	for {
		objs, err := og.ListObjects(ctx, objectgraph.ListFilter{Kind: sourcegraph.AttributionNodeObjectKind, OwnerID: userID, Limit: accountPurgeScan})
		if err != nil {
			return fmt.Errorf("list %s: %w", sourcegraph.AttributionNodeObjectKind, err)
		}
		if len(objs) == 0 {
			break
		}
		progressed := false
		for _, o := range objs {
			if err := og.DeleteObject(ctx, o.CanonicalID); err != nil {
				errs = append(errs, fmt.Errorf("delete %s: %w", o.CanonicalID, err))
				continue
			}
			c.AttributionNodesDeleted++
			progressed = true
		}
		if !progressed {
			break
		}
	}
	return errors.Join(errs...)
}

// attributionPurgeStore is the part of the object graph store the attribution
// purge uses; a test replaces DeleteEdgesFrom with a failing one.
type attributionPurgeStore interface {
	ListObjects(ctx context.Context, filter objectgraph.ListFilter) ([]objectgraph.Object, error)
	DeleteObject(ctx context.Context, id string) error
	DeleteEdgesFrom(ctx context.Context, ownerID string, fromIDs []string, kinds []objectgraph.EdgeKind) (int64, error)
}
