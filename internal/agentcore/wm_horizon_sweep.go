package agentcore

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/outlet"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// K9 Station WM6: Choir story URL -> world-machine Texture revision event
// resolution (for Law L9 underlying-outlet corroboration and self-citation
// transclusion) and crash-safe periodic horizon-settlement sweep (Law L3/L6).

type choirStoryURLRef struct {
	Slug        string
	Version     int
	ExplicitID  string // explicit rev= or revision_id= query param when present
	ExplicitDoc string // explicit doc= query param when present
}

// parseChoirStoryURL extracts story slug, optional /v<n> version, and optional
// query doc/rev IDs from a Choir-owned story URL (e.g. choir.news/pub/texture/<slug>[/v<n>],
// /autopaper/<slug>[/v<n>], /stories/<docID>[/v<n>], /docs/<docID>[/v<n>]), or
// from the own-host plain-text publication export URL
// /api/platform/publications/export?route=<story route>.
func parseChoirStoryURL(rawURL string) (choirStoryURLRef, bool) {
	return parseChoirStoryURLDepth(strings.TrimSpace(rawURL), 0)
}

func parseChoirStoryURLDepth(rawURL string, depth int) (choirStoryURLRef, bool) {
	if depth > 3 {
		return choirStoryURLRef{}, false
	}
	if rawURL == "" {
		return choirStoryURLRef{}, false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return choirStoryURLRef{}, false
	}
	if !worldmachine.IsChoirOwnedHost(rawURL) {
		// Unwrap reader proxies (e.g. r.jina.ai/https://choir.news/...) if present.
		if key, _ := outlet.PublisherKey(rawURL); key == "" || !worldmachine.IsChoirOwnedHost(key) {
			return choirStoryURLRef{}, false
		}
		outerQuery := u.RawQuery
		if idx := strings.Index(u.Path, "http://"); idx >= 0 {
			if inner, ierr := url.Parse(u.Path[idx:]); ierr == nil {
				u = inner
			}
		} else if idx := strings.Index(u.Path, "https://"); idx >= 0 {
			if inner, ierr := url.Parse(u.Path[idx:]); ierr == nil {
				u = inner
			}
		}
		if u.RawQuery == "" {
			u.RawQuery = outerQuery
		}
	}

	// Publication export URLs wrap the cited story route in ?route=. The
	// export route is the exact same own-host story URL a reader cites, and
	// research reads the export to capture a story, so resolve it as the
	// story route the export names (never as a separate page). A route that
	// names no story path is refused here.
	if strings.Trim(u.Path, "/") == "api/platform/publications/export" {
		route := strings.TrimSpace(u.Query().Get("route"))
		if route == "" {
			return choirStoryURLRef{}, false
		}
		innerURL := route
		if !strings.Contains(route, "://") {
			base := &url.URL{Scheme: u.Scheme, Host: u.Host}
			if base.Scheme == "" {
				base.Scheme = "https"
			}
			resolved, rerr := base.Parse(route)
			if rerr != nil {
				return choirStoryURLRef{}, false
			}
			innerURL = resolved.String()
		}
		if parsed, perr := url.Parse(innerURL); perr != nil || !isChoirStoryRoutePath(parsed.Path) {
			return choirStoryURLRef{}, false
		}
		ref, ok := parseChoirStoryURLDepth(innerURL, depth+1)
		if !ok {
			return choirStoryURLRef{}, false
		}
		if ref.ExplicitID == "" {
			ref.ExplicitID = strings.TrimSpace(firstNonEmpty(u.Query().Get("rev"), u.Query().Get("revision_id")))
		}
		if ref.ExplicitDoc == "" {
			ref.ExplicitDoc = strings.TrimSpace(firstNonEmpty(u.Query().Get("doc"), u.Query().Get("doc_id")))
		}
		return ref, true
	}

	var ref choirStoryURLRef
	q := u.Query()
	ref.ExplicitID = strings.TrimSpace(firstNonEmpty(q.Get("rev"), q.Get("revision_id")))
	ref.ExplicitDoc = strings.TrimSpace(firstNonEmpty(q.Get("doc"), q.Get("doc_id")))

	path := strings.Trim(u.Path, "/")
	if path == "" {
		// Bare host URLs (e.g. https://choir.news/?rev=...) without a real
		// story path are never valid Choir story URLs.
		return choirStoryURLRef{}, false
	}
	parts := strings.Split(path, "/")

	parseVersionSeg := func(seg string) int {
		if len(seg) >= 2 && (seg[0] == 'v' || seg[0] == 'V') {
			if n, err := strconv.Atoi(seg[1:]); err == nil && n > 0 {
				return n
			}
		}
		return 0
	}

	switch {
	case len(parts) >= 3 && parts[0] == "pub" && parts[1] == deskmanifest.DocumentCustodianName():
		ref.Slug = strings.TrimSpace(parts[2])
		if len(parts) >= 4 {
			ref.Version = parseVersionSeg(parts[3])
		}
	case len(parts) >= 2 && (parts[0] == "autopaper" || parts[0] == "stories" || parts[0] == "docs" || parts[0] == "documents"):
		ref.Slug = strings.TrimSpace(parts[1])
		if len(parts) >= 3 {
			if parts[2] == "rev" && len(parts) >= 4 {
				ref.ExplicitID = strings.TrimSpace(parts[3])
			} else {
				ref.Version = parseVersionSeg(parts[2])
			}
		}
	case len(parts) >= 2 && parts[0] == "s":
		ref.Slug = strings.TrimSpace(parts[1])
		if len(parts) >= 3 {
			ref.Version = parseVersionSeg(parts[2])
		}
	default:
		ref.Slug = strings.TrimSpace(parts[len(parts)-1])
	}
	if ref.Slug == "" {
		return choirStoryURLRef{}, false
	}
	return ref, true
}

func isChoirStoryRoutePath(path string) bool {
	path = strings.Trim(path, "/")
	for _, prefix := range []string{"pub/" + deskmanifest.DocumentCustodianName() + "/", "autopaper/", "stories/", "docs/", "documents/", "s/"} {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func shortPubIDSuffix(pubID string) string {
	var b strings.Builder
	for _, r := range pubID {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(unicode.ToLower(r))
			if b.Len() >= 12 {
				break
			}
		}
	}
	return b.String()
}

// choirStoryDocIDTagFromEvent extracts the canonical non-empty doc:<docID>
// TopicTag from a Texture revision event.
func choirStoryDocIDTagFromEvent(ev worldmachine.Event) string {
	for _, tag := range ev.Envelope.TopicTags {
		if strings.HasPrefix(tag, "doc:") {
			if id := strings.TrimSpace(strings.TrimPrefix(tag, "doc:")); id != "" {
				return id
			}
		}
	}
	return ""
}

// isResolvableChoirStoryRevEvent enforces the strict Law L9 / IFC predicate for
// Choir story revision resolution: canonical wm:texture_rev: ID, non-owner-private,
// carries a non-empty "doc:<docID>" TopicTag, and docID != excludeDocID.
func isResolvableChoirStoryRevEvent(ev worldmachine.Event, excludeDocID string) (string, bool) {
	if !strings.HasPrefix(ev.Envelope.ID, "wm:texture_rev:") {
		return "", false
	}
	if worldmachine.IsOwnerPrivateEvent(ev) {
		return "", false
	}
	docID := choirStoryDocIDTagFromEvent(ev)
	if docID == "" {
		return "", false
	}
	if ex := strings.TrimSpace(excludeDocID); ex != "" && docID == ex {
		return "", false
	}
	return docID, true
}

func eventMatchesVersionTag(ev worldmachine.Event, version int) bool {
	if version <= 0 {
		return false
	}
	want := "version:v" + strconv.Itoa(version)
	for _, tag := range ev.Envelope.TopicTags {
		if tag == want {
			return true
		}
	}
	return false
}

// resolveChoirStoryRevEventID maps a cited own-host Choir story URL (or explicit
// story/doc/rev reference) to its canonical world-machine Texture revision event
// ID (wm:texture_rev:<revID>) inside snap so Law L9 UnderlyingOutlets and
// CiteTranscludes edges point ONLY to non-owner-private Choir story revisions
// whose docID != excludeDocID.
func (rt *Runtime) resolveChoirStoryRevEventID(ctx context.Context, snap *worldmachine.Snapshot, ownerID, computerID, rawURL, refHint, excludeDocID string) string {
	if snap == nil {
		return ""
	}
	rawURL = strings.TrimSpace(rawURL)
	hint := strings.TrimSpace(refHint)
	excludeDocID = strings.TrimSpace(excludeDocID)

	isURL := strings.Contains(rawURL, "://")
	var ref choirStoryURLRef
	if isURL {
		parsed, ok := parseChoirStoryURL(rawURL)
		if !ok {
			return ""
		}
		ref = parsed
	} else {
		// Direct canonical Texture revision event ID match (non-URL refHint only),
		// strictly validated against isResolvableChoirStoryRevEvent.
		if hint != "" {
			if ev, ok := snap.Events[hint]; ok {
				if _, valid := isResolvableChoirStoryRevEvent(ev, excludeDocID); valid {
					return ev.Envelope.ID
				}
			}
			if evID := wmTextureRevEventID(hint); evID != "" {
				if ev, ok := snap.Events[evID]; ok {
					if _, valid := isResolvableChoirStoryRevEvent(ev, excludeDocID); valid {
						return ev.Envelope.ID
					}
				}
			}
		}
		slug := hint
		version := 0
		if parsed, ok := texturewrite.ParsePublishedStoryRef(rawURL); ok {
			if parsed.PublicationID != "" {
				slug = parsed.PublicationID
			} else if strings.HasPrefix(parsed.Route, "/pub/texture/") {
				slug = strings.TrimPrefix(parsed.Route, "/pub/texture/")
			}
			version = parsed.Revision
		}
		if parsedHint, ok := texturewrite.ParsePublishedStoryRef(hint); ok {
			if parsedHint.PublicationID != "" {
				slug = parsedHint.PublicationID
			} else if slug == "" && strings.HasPrefix(parsedHint.Route, "/pub/texture/") {
				slug = strings.TrimPrefix(parsedHint.Route, "/pub/texture/")
			}
			if version == 0 {
				version = parsedHint.Revision
			}
		}
		if slug == "" {
			return ""
		}
		ref = choirStoryURLRef{Slug: slug, Version: version}
	}

	// Collect all resolvable Texture revision events in snap grouped by docID.
	revsByDoc := make(map[string][]worldmachine.Event)
	for _, ev := range snap.Events {
		docID, valid := isResolvableChoirStoryRevEvent(ev, excludeDocID)
		if !valid {
			continue
		}
		revsByDoc[docID] = append(revsByDoc[docID], ev)
	}
	if len(revsByDoc) == 0 {
		return ""
	}

	slug := strings.TrimSpace(ref.Slug)
	slugLower := strings.ToLower(slug)
	matchedDocID := ""

	// 1. Explicit doc query param or direct docID match.
	if ref.ExplicitDoc != "" {
		if _, ok := revsByDoc[ref.ExplicitDoc]; ok {
			matchedDocID = ref.ExplicitDoc
		}
	}
	if matchedDocID == "" && slug != "" {
		if _, ok := revsByDoc[slug]; ok {
			matchedDocID = slug
		}
	}

	// 2. Deterministic publication ID or /pub/texture/<title>-<shortPubID> suffix match.
	if matchedDocID == "" && slugLower != "" && strings.TrimSpace(ownerID) != "" {
		docIDs := make([]string, 0, len(revsByDoc))
		for id := range revsByDoc {
			docIDs = append(docIDs, id)
		}
		sort.Strings(docIDs)
		for _, docID := range docIDs {
			pubID := strings.ToLower(types.StoryPublicationID(ownerID, docID))
			shortPub := shortPubIDSuffix(pubID)
			if slugLower == pubID || (shortPub != "" && (slugLower == shortPub || strings.HasSuffix(slugLower, "-"+shortPub))) {
				matchedDocID = docID
				break
			}
			// Also check explicit pub: or slug: tags stamped on the event.
			for _, ev := range revsByDoc[docID] {
				for _, tag := range ev.Envelope.TopicTags {
					if tag == "slug:"+slugLower || tag == "pub:"+slugLower {
						matchedDocID = docID
						break
					}
				}
				if matchedDocID != "" {
					break
				}
			}
			if matchedDocID != "" {
				break
			}
		}
	}

	if matchedDocID == "" {
		return ""
	}

	candidates := revsByDoc[matchedDocID]

	// 3. If an explicit revision ID was supplied alongside the story path, allow
	// it ONLY if it resolves to one of matchedDocID's validated candidates.
	if ref.ExplicitID != "" {
		wantFull := ref.ExplicitID
		wantPrefixed := wmTextureRevEventID(ref.ExplicitID)
		for _, ev := range candidates {
			if ev.Envelope.ID == wantFull || ev.Envelope.ID == wantPrefixed {
				return ev.Envelope.ID
			}
		}
		return ""
	}

	// 4. If a specific /v<n> version was named, check version tag first, then store revisions.
	if ref.Version > 0 {
		for _, ev := range candidates {
			if eventMatchesVersionTag(ev, ref.Version) {
				return ev.Envelope.ID
			}
		}
		if rt != nil && rt.store != nil && strings.TrimSpace(ownerID) != "" {
			var revs []types.Revision
			var err error
			readCtx := withKindReader(ctx, "choir.texture_revision")
			if strings.TrimSpace(computerID) != "" {
				revs, err = rt.store.ListRevisionsByScope(readCtx, matchedDocID, ownerID, computerID, 100)
			}
			if err != nil || len(revs) == 0 {
				revs, _ = rt.store.ListRevisionsByDoc(readCtx, matchedDocID, ownerID, 100)
			}
			for _, rev := range revs {
				if types.RevisionNumber(rev.VersionNumber) == ref.Version {
					evID := wmTextureRevEventID(rev.RevisionID)
					if ev, ok := snap.Events[evID]; ok {
						if evDoc, valid := isResolvableChoirStoryRevEvent(ev, excludeDocID); valid && evDoc == matchedDocID {
							return ev.Envelope.ID
						}
					}
				}
			}
		}
	}

	// 5. Default: pick the latest validated Texture revision event for matchedDocID.
	sort.Slice(candidates, func(i, j int) bool {
		if !candidates[i].Envelope.CreatedAt.Equal(candidates[j].Envelope.CreatedAt) {
			return candidates[i].Envelope.CreatedAt.After(candidates[j].Envelope.CreatedAt)
		}
		return candidates[i].Envelope.ID > candidates[j].Envelope.ID
	})
	return candidates[0].Envelope.ID
}

// --- Periodic crash-safe horizon settlement sweep (Laws L3 & L6) ---

const wmHorizonSweepInterval = 5 * time.Minute

type wmHorizonSweepState struct {
	mu       sync.Mutex
	stop     chan struct{}
	interval time.Duration
	now      func() time.Time
	// providerBackoff, when set, replaces the default provider-backoff reader
	// (see wmProviderBackoffActive). Tests inject it.
	providerBackoff func(ctx context.Context, now time.Time) bool
}

func (rt *Runtime) wmHorizonNow() time.Time {
	if rt != nil && rt.wmHorizon.now != nil {
		return rt.wmHorizon.now().UTC()
	}
	return time.Now().UTC()
}

// SweepDueWorldMachineForecasts runs one Law-L3 horizon-settlement pass over
// (ownerID, computerID), settling any unsettled, non-superseded, non-sealed
// forecast past horizon + grace_buffer (using ProminenceCheck for prominence
// forecasts and CheckForecast otherwise, while skipping lane-CI's own settler).
func (rt *Runtime) SweepDueWorldMachineForecasts(ctx context.Context, ownerID, computerID string, now time.Time) (worldmachine.HorizonSweepResult, error) {
	if rt == nil || rt.store == nil {
		return worldmachine.HorizonSweepResult{}, fmt.Errorf("%w: runtime store unavailable", worldmachine.ErrInvalidInput)
	}
	ownerID = strings.TrimSpace(ownerID)
	computerID = strings.TrimSpace(computerID)
	if computerID == "" {
		computerID = rt.TextureComputerID()
	}
	if ownerID == "" || computerID == "" {
		return worldmachine.HorizonSweepResult{}, fmt.Errorf("%w: owner_id and computer_id are required", worldmachine.ErrInvalidInput)
	}
	if now.IsZero() {
		now = rt.wmHorizonNow()
	}
	wmCtx := wmKernelContext(ctx)
	wm := rt.store.WorldMachine(ownerID, computerID)
	// K14: owner-private mirrored desk:autoradio forecasts (wm:autoradio:fc:*)
	// carry their 12h lapse deadline as Horizon. A pure scan of stored state
	// settles an unclosed entry VerdictLapsed here; a heard outcome's
	// owner-private witness source yields VerdictMet, and a skipped outcome
	// lapses. Already-settled forecasts are skipped, so a crash restart and a
	// repeat sweep are idempotent and never resume crashed work (Law L6).
	res, err := worldmachine.SettleDueForecasts(wmCtx, wm, now)
	if err != nil {
		return res, err
	}
	log.Printf("worldmachine: %s", res.Aggregate.LogLine(res.ProminenceSettled, res.MetTransitions))
	return res, nil
}

func (rt *Runtime) knownWorldMachineOwners(ctx context.Context) []string {
	if rt == nil || rt.store == nil {
		return nil
	}
	ownerSet := make(map[string]struct{})
	addOwner := func(id string) {
		if id = strings.TrimSpace(id); id != "" {
			ownerSet[id] = struct{}{}
		}
	}
	addOwner(rt.selfdevRouteOwnerID)
	addOwner(rt.deskLogOwner)
	if schedules, err := rt.store.ListSourceSchedules(scheduleCustodian(ctx), ""); err == nil {
		for _, s := range schedules {
			addOwner(s.OwnerID)
		}
	}
	if ciScheds, err := rt.store.ListWMCISchedules(wmCIScheduleCustodianRead(ctx), ""); err == nil {
		for _, s := range ciScheds {
			addOwner(s.OwnerID)
		}
	}
	if len(ownerSet) == 0 {
		return nil
	}
	owners := make([]string, 0, len(ownerSet))
	for id := range ownerSet {
		owners = append(owners, id)
	}
	sort.Strings(owners)
	return owners
}

func (rt *Runtime) sweepAllDueWorldMachineForecasts(ctx context.Context, now time.Time) (int, error) {
	if rt == nil || rt.store == nil {
		return 0, nil
	}
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if computerID == "" {
		return 0, nil
	}
	owners := rt.knownWorldMachineOwners(ctx)
	totalSettled := 0
	var firstErr error
	for _, ownerID := range owners {
		res, err := rt.SweepDueWorldMachineForecasts(ctx, ownerID, computerID, now)
		if err != nil {
			if firstErr == nil && !errors.Is(err, context.Canceled) {
				firstErr = err
			}
			continue
		}
		totalSettled += len(res.Settled)
		if len(res.Errors) > 0 && firstErr == nil {
			firstErr = fmt.Errorf("owner %s: %s", ownerID, strings.Join(res.Errors, "; "))
		}
	}
	return totalSettled, firstErr
}

// runWMHorizonSweepPass is one timer pass: settle every due forecast (Law L3),
// then run the K15 beat lifecycle sweep over the settled state. Both are pure
// scans of stored hypergraph state (Law L6): neither resumes interrupted work.
// It returns the number of forecasts settled.
func (rt *Runtime) runWMHorizonSweepPass(ctx context.Context, now time.Time) (int, error) {
	settled, err := rt.sweepAllDueWorldMachineForecasts(ctx, now)
	if lerr := rt.sweepAllNewsroomBeatLifecycle(ctx, now); lerr != nil && err == nil && !errors.Is(lerr, context.Canceled) {
		err = lerr
	}
	if eerr := rt.sweepAllEmergentBeats(ctx, now); eerr != nil && err == nil && !errors.Is(eerr, context.Canceled) {
		err = eerr
	}
	// Renew/ensure active ground forecasts after due forecasts settled and
	// emergent beats were promoted: expired priors come back with the stored
	// beats' real topical entity:* IDs; active ones append nothing.
	rt.sweepAllNewsroomGroundForecasts(ctx, now)
	// A new editorial question on stored evidence, never a boot resumer.
	owners := rt.knownWorldMachineOwners(ctx)
	if len(owners) == 0 {
		log.Printf("worldmachine: Front refresh result=no_scope")
	}
	for _, owner := range owners {
		result, ferr := rt.refreshStaleFront(ctx, owner, rt.TextureComputerID(), now)
		if ferr != nil {
			// Retrying the next pass must not slow settlement or other desks.
			log.Printf("worldmachine: Front refresh failed at=%s (%T)", result, ferr)
		} else {
			log.Printf("worldmachine: Front refresh result=%s", result)
		}
	}
	return settled, err
}

// sweepAllNewsroomGroundForecasts ensures/renews parent ground forecasts for
// every known world-machine owner on this computer. Owners without a newsroom
// front tree are skipped; active forecasts make it idempotent, and the due
// settlement above clears expired ones before renewal (Law L6 crash-safe).
func (rt *Runtime) sweepAllNewsroomGroundForecasts(ctx context.Context, now time.Time) {
	if rt == nil || rt.store == nil {
		return
	}
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if computerID == "" {
		return
	}
	for _, ownerID := range rt.knownWorldMachineOwners(ctx) {
		rt.ensureNewsroomGroundForecasts(ctx, ownerID, computerID, now)
	}
}

// sweepAllEmergentBeats runs DetectAndPromoteEmergentBeats for every known
// world-machine owner on this computer so recurring, Law-L9-grounded offbeats
// clusters promote into persistent beats from the live horizon sweep. Owners
// without a newsroom tree are skipped by the detector; every promotion has a
// deterministic ID, so rescans and crash restarts are idempotent (Law L6).
func (rt *Runtime) sweepAllEmergentBeats(ctx context.Context, now time.Time) error {
	if rt == nil || rt.store == nil {
		return nil
	}
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if computerID == "" {
		return nil
	}
	var firstErr error
	for _, ownerID := range rt.knownWorldMachineOwners(ctx) {
		proposals, promoted, err := rt.DetectAndPromoteEmergentBeats(ctx, ownerID, computerID, worldmachine.DefaultEmergentMinEvents, worldmachine.DefaultEmergentMinOutlets, true, now)
		if err != nil {
			if errors.Is(err, worldmachine.ErrEmergentBeatProposalRejected) {
				log.Printf("worldmachine: emergent beat sweep owner=%s skipped rejected proposal: %v", ownerID, err)
				continue
			}
			if firstErr == nil && !errors.Is(err, context.Canceled) {
				firstErr = err
			}
			continue
		}
		if len(promoted) > 0 || len(proposals) > 0 {
			log.Printf("worldmachine: emergent beat sweep owner=%s proposals=%d promoted=%d", ownerID, len(proposals), len(promoted))
		}
	}
	return firstErr
}

// sweepAllNewsroomBeatLifecycle runs RunNewsroomBeatLifecycleSweep for every
// known world-machine owner on this computer. Owners without a newsroom tree
// are skipped by the sweep itself.
func (rt *Runtime) sweepAllNewsroomBeatLifecycle(ctx context.Context, now time.Time) error {
	if rt == nil || rt.store == nil {
		return nil
	}
	computerID := strings.TrimSpace(rt.TextureComputerID())
	if computerID == "" {
		return nil
	}
	var firstErr error
	for _, ownerID := range rt.knownWorldMachineOwners(ctx) {
		res, err := rt.RunNewsroomBeatLifecycleSweep(ctx, ownerID, computerID, now)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		if n := len(res.Activated) + len(res.Rewarmed) + len(res.Dormant) + len(res.Promoted) + len(res.Deferred); n > 0 || len(res.Errors) > 0 {
			log.Printf("worldmachine: beat lifecycle sweep owner=%s activated=%d rewarmed=%d dormant=%d promoted=%d deferred=%d errors=%d",
				ownerID, len(res.Activated), len(res.Rewarmed), len(res.Dormant), len(res.Promoted), len(res.Deferred), len(res.Errors))
		}
	}
	return firstErr
}

// wmProviderBackoffActive reports whether a provider is currently refusing us,
// so beat splits defer instead of piling work onto it. It is a learned
// backoff, never a count, window or cap on our own calls: the only signal read
// is an unexpired BackoffUntil that a provider's own refusal stamped on a WM CI
// schedule. The gateway's model-provider pacer
// (docs/definitions/choir-learned-pacer-2026-12-09.md, slice 2) is not built
// yet; when it exposes an in-process reader it replaces this one through
// wmHorizon.providerBackoff.
func (rt *Runtime) wmProviderBackoffActive(ctx context.Context, now time.Time) bool {
	if rt == nil || rt.store == nil {
		return false
	}
	rt.wmHorizon.mu.Lock()
	hook := rt.wmHorizon.providerBackoff
	rt.wmHorizon.mu.Unlock()
	if hook != nil {
		return hook(ctx, now)
	}
	scheds, err := rt.store.ListWMCISchedules(wmCIScheduleCustodianRead(ctx), "")
	if err != nil {
		return false
	}
	for _, sched := range scheds {
		if sched.BackoffUntil.After(now) {
			return true
		}
	}
	return false
}

// startWMHorizonSweep starts the periodic horizon-settlement timer.
// Crash-safe (Law L6): never runs synchronously at boot to resume interrupted
// work; its first pass fires one interval after Start returns.
func (rt *Runtime) startWMHorizonSweep(ctx context.Context) {
	if rt == nil || rt.store == nil {
		return
	}
	rt.wmHorizon.mu.Lock()
	if rt.wmHorizon.stop != nil {
		rt.wmHorizon.mu.Unlock()
		return
	}
	stop := make(chan struct{})
	rt.wmHorizon.stop = stop
	interval := rt.wmHorizon.interval
	if interval <= 0 {
		interval = wmHorizonSweepInterval
	}
	rt.wmHorizon.mu.Unlock()

	rt.wg.Add(1)
	go func() {
		defer rt.wg.Done()
		wmCIScheduleSweepLoop(ctx, stop, interval, func() (int, error) {
			settled, err := rt.runWMHorizonSweepPass(ctx, rt.wmHorizonNow())
			if err != nil && !errors.Is(err, context.Canceled) {
				log.Printf("worldmachine: horizon sweep error: %v", err)
			}
			return settled, err
		}, time.After)
	}()
}

func (rt *Runtime) stopWMHorizonSweep() {
	if rt == nil {
		return
	}
	rt.wmHorizon.mu.Lock()
	stop := rt.wmHorizon.stop
	rt.wmHorizon.stop = nil
	rt.wmHorizon.mu.Unlock()
	if stop != nil {
		close(stop)
	}
}
