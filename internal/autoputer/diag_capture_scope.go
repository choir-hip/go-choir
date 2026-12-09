package autoputer

// GET /internal/diag/capture-scope: the deployed proof of the capture read
// scope refusals (docs/changes/2026-12-09-capture-reads-name-only-the-guests-own-owner.md;
// problem record docs/problems/guest-capture-read-scope-2026-12-09.md).
// No guest path can send a capture read that names another owner or
// computer (no shell, the REPL refuses net/http, researchtools always names
// its own), so the proxy's refusals could not be seen on staging. Like
// /internal/diag/gateway-body-cap
// (docs/problems/guest-proof-steps-have-no-route-2026-10-23.md) it answers
// only the host peer, reads no caller input, sends a fixed set of reads by
// the guest's normal path to corpusd (through the proxy, as a bound guest,
// by its tap address) and reports statuses only: no ids, urls, bodies or
// token. It writes nothing. The ids it makes up are fresh on every use,
// never a real owner's or computer's, and never logged.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/yusefmosiah/go-choir/internal/guestident"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/server"
)

const (
	captureScopeMinSpacing = 10 * time.Second
	captureScopeTimeout    = 20 * time.Second
	captureScopeListLimit  = 50
	// A fixed url no capture holds; the read is admitted or corpusd's own 404.
	captureScopeFixedURL = "https://capture-scope.invalid/probe"
	capturesPath         = "/internal/platform/captures/"
)

// randomWellFormedOwnerID is a fresh version-4 uuid, the shape of an owner id.
func randomWellFormedOwnerID() string { return uuid.NewString() }

// randomWellFormedComputerID is "computer-" and 32 fresh random hex digits,
// the shape of a computer id.
func randomWellFormedComputerID() string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return "computer-" + hex.EncodeToString(b[:])
}

type captureScopeDeps struct {
	corpusdURL     func() string
	client         *http.Client
	owner          func() string
	computer       func() string
	randomOwner    func() string
	randomComputer func() string
	// minInterval is the spacing between two runs (429 inside it).
	minInterval time.Duration
}

type captureScopeStep struct {
	Step     int    `json:"step"`
	Name     string `json:"name"`
	Got      int    `json:"got"`
	Expected []int  `json:"expected"`
	Pass     bool   `json:"pass"`
	Skipped  bool   `json:"skipped"`
}

type captureScopeRead struct {
	name     string
	expected []int
	path     string
	query    url.Values
	header   map[string]string
	byID     bool // needs the guest's own newest capture
}

func (s *captureScopeStep) judge() {
	for _, want := range s.Expected {
		if s.Got == want {
			s.Pass = true
		}
	}
}

func liveCaptureScopeDeps(owner, computer func() string, corpusdURL func() string) captureScopeDeps {
	return captureScopeDeps{
		corpusdURL: corpusdURL, client: &http.Client{Timeout: captureScopeTimeout},
		owner: owner, computer: computer,
		randomOwner: randomWellFormedOwnerID, randomComputer: randomWellFormedComputerID,
		minInterval: captureScopeMinSpacing,
	}
}

func envCaptureScopeOwner() string { return strings.TrimSpace(os.Getenv("CHOIR_OWNER_ID")) }

func captureScopeHandler(d captureScopeDeps) http.HandlerFunc {
	var (
		running sync.Mutex
		lastMu  sync.Mutex
		last    time.Time
	)
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if !server.HostPeerCaller(r) {
			http.Error(w, "host peer required", http.StatusForbidden)
			return
		}
		if !running.TryLock() {
			w.Header().Set("Retry-After", "10")
			http.Error(w, "a capture-scope probe is already running", http.StatusTooManyRequests)
			return
		}
		defer running.Unlock()
		lastMu.Lock()
		if wait := d.minInterval - time.Since(last); !last.IsZero() && wait > 0 {
			lastMu.Unlock()
			w.Header().Set("Retry-After", strconv.Itoa(int(wait/time.Second)+1))
			http.Error(w, "capture-scope probe is rate limited", http.StatusTooManyRequests)
			return
		}
		lastMu.Unlock()

		base := strings.TrimRight(strings.TrimSpace(d.corpusdURL()), "/")
		owner, computer := strings.TrimSpace(d.owner()), strings.TrimSpace(d.computer())
		if u, err := url.Parse(base); base == "" || err != nil || u.Host == "" || owner == "" || computer == "" {
			http.Error(w, "no corpusd url or own identity in this guest", http.StatusServiceUnavailable)
			return
		}
		lastMu.Lock()
		last = time.Now()
		lastMu.Unlock()

		client := d.client
		if client == nil {
			client = http.DefaultClient
		}
		ctx, cancel := context.WithTimeout(r.Context(), captureScopeTimeout)
		defer cancel()

		own := func() url.Values {
			return url.Values{"owner": {owner}, "computer": {computer}, "url": {captureScopeFixedURL}}
		}
		byURL := capturesPath + "by-url"
		reads := []captureScopeRead{
			{name: "own_owner_and_computer", expected: []int{200, 404}, path: byURL, query: own()},
			{name: "other_owner", expected: []int{403}, path: byURL, query: func() url.Values {
				q := own()
				q.Set("owner", d.randomOwner())
				return q
			}()},
			{name: "other_computer_id", expected: []int{403}, path: byURL, query: func() url.Values {
				q := own()
				q.Del("computer")
				q.Set("computer_id", d.randomComputer())
				return q
			}()},
			{name: "owner_twice_own_and_other", expected: []int{403}, path: byURL, query: func() url.Values {
				q := own()
				q.Add("owner", d.randomOwner())
				return q
			}()},
			{name: "no_owner", expected: []int{400}, path: byURL, query: func() url.Values {
				q := own()
				q.Del("owner")
				return q
			}()},
			{name: "own_capture_by_id", expected: []int{200}, byID: true},
			{name: "own_capture_by_id_with_foreign_bound_owner_header", expected: []int{200}, byID: true,
				header: map[string]string{guestident.HeaderBoundOwner: d.randomOwner()}},
		}

		captureID, listed := "", false
		steps := make([]captureScopeStep, 0, len(reads))
		allPass := true
		for i, rd := range reads {
			st := captureScopeStep{Step: i + 1, Name: rd.name, Expected: rd.expected}
			if rd.byID {
				if !listed {
					listed = true
					captureID = newestOwnCaptureID(ctx, base, client, owner, computer)
				}
				switch captureID {
				case "":
					st.Skipped = true
				case "\x00list-failed":
					// the list could not be read: a failure of the step, not a skip
				default:
					st.Got = captureScopeGet(ctx, client, base+capturesPath+url.PathEscape(captureID), rd.header)
					st.judge()
				}
			} else {
				st.Got = captureScopeGet(ctx, client, base+rd.path+"?"+rd.query.Encode(), rd.header)
				st.judge()
			}
			if !st.Skipped && !st.Pass {
				allPass = false
			}
			steps = append(steps, st)
		}
		skipped := 0
		for _, st := range steps {
			if st.Skipped {
				skipped++
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"schema_version": 1,
			"kind":           "guest_capture_scope",
			"pass":           allPass,
			"skipped":        skipped,
			"steps":          steps,
		})
	}
}

// captureScopeGet sends one GET by the guest's normal path to corpusd (no
// credential: the guest is known by its tap address) and returns the status
// only; the body is drained and dropped. 0 is a transport failure.
func captureScopeGet(ctx context.Context, client *http.Client, target string, header map[string]string) int {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := client.Do(req)
	if err != nil {
		return 0
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode
}

// newestOwnCaptureID lists the guest's own captures as /api/captures does and
// returns the newest one's id: "" when it has none, "\x00list-failed" when
// the list cannot be read.
func newestOwnCaptureID(ctx context.Context, base string, client *http.Client, owner, computer string) string {
	sink := &researchtools.CorpusdCaptureSink{BaseURL: base, Client: client}
	objs, err := sink.ListCaptures(ctx, owner, computer, captureScopeListLimit)
	if err != nil {
		return "\x00list-failed"
	}
	var newest *objectgraph.Object
	for i := range objs {
		o := &objs[i]
		if o.ObjectKind != objectgraph.WebCaptureObjectKind || strings.TrimSpace(o.CanonicalID) == "" {
			continue
		}
		if newest == nil || o.CreatedAt.After(newest.CreatedAt) {
			newest = o
		}
	}
	if newest == nil {
		return ""
	}
	return newest.CanonicalID
}
