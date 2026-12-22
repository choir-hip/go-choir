package proxy

// Operator-only duplicate-story merge routes. Failure list, written before the
// code:
//
//  1. An unauthenticated caller, a guest on the tap, or a non-operator reaches
//     corpusd's merge/unmerge route (must be 401 anonymous, 403 non-operator,
//     and corpusd never called).
//  2. An API key bound to a computer, an email session, or a non-operator
//     account carries the operator role.
//  3. A body actor_id spoofs the operator; the proxy must override it with
//     the authenticated operator account.
//  4. A malformed body reaches corpusd; a non-POST method is not refused.
//  5. Corpusd's refusal status/body (400/404/409) is not relayed intact.

import (
	"crypto/ed25519"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/yusefmosiah/go-choir/internal/platform"
)

type mergeCorpusdCall struct {
	Path     string
	Method   string
	Internal bool
	Body     platform.MergeDuplicateRequest
	Unmerge  platform.UnmergeDuplicateRequest
}

func newMergeProxyEnv(t *testing.T) (*Handler, ed25519.PrivateKey, func(string) func(*http.Request), *[]mergeCorpusdCall, *sync.Mutex) {
	t.Helper()
	ph := &platform.Handler{}
	if _, err := ph.ConfigurePlatformOperatorUsers(opAccount); err != nil {
		t.Fatal(err)
	}
	mu := &sync.Mutex{}
	var calls []mergeCorpusdCall
	corpusd := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case platform.PlatformOperatorCheckRoute:
			ph.HandlePlatformOperatorCheck(w, r)
		case platform.PublicationMergeInternalPath:
			raw, _ := io.ReadAll(r.Body)
			var req platform.MergeDuplicateRequest
			_ = json.Unmarshal(raw, &req)
			mu.Lock()
			calls = append(calls, mergeCorpusdCall{Path: r.URL.Path, Method: r.Method, Internal: r.Header.Get("X-Internal-Caller") == "true", Body: req})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			if req.DuplicatePublicationID == "pub-conflict" {
				w.WriteHeader(http.StatusConflict)
				_, _ = w.Write([]byte(`{"error":"publication merge refused: conflict"}`))
				return
			}
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(platform.MergeDuplicateResponse{
				DuplicatePublicationID: req.DuplicatePublicationID, SurvivorPublicationID: req.SurvivorPublicationID,
				State: "merged", MergedInto: req.SurvivorPublicationID, MergedBy: req.ActorID, MergedReason: req.Reason,
			})
		case platform.PublicationUnmergeInternalPath:
			raw, _ := io.ReadAll(r.Body)
			var req platform.UnmergeDuplicateRequest
			_ = json.Unmarshal(raw, &req)
			mu.Lock()
			calls = append(calls, mergeCorpusdCall{Path: r.URL.Path, Method: r.Method, Internal: r.Header.Get("X-Internal-Caller") == "true", Unmerge: req})
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusOK)
			_ = json.NewEncoder(w).Encode(platform.MergeDuplicateResponse{
				DuplicatePublicationID: req.DuplicatePublicationID, State: "published",
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(corpusd.Close)
	autoputer := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(autoputer.Close)
	h, priv := opinionTestHandler(t, autoputer.URL, corpusd.URL)
	h.SetAPIKeyValidator(opKeys{
		"choir_sk_rw":    {ID: "k-rw", UserID: opAccount, Scopes: []string{"read:runtime", "write:runtime"}},
		"choir_sk_bound": {ID: "k-bound", UserID: opAccount, Scopes: []string{"admin"}, ComputerID: paperComputer},
		"choir_sk_other": {ID: "k-other", UserID: otherAccount, Scopes: []string{"admin"}},
	})
	session := func(user string) func(*http.Request) {
		return func(r *http.Request) {
			r.AddCookie(&http.Cookie{Name: "choir_access", Value: issueTestAccessJWT(priv, user)})
		}
	}
	return h, priv, session, &calls, mu
}

func postMergeRoute(h *Handler, path, body string, mutate func(*http.Request)) *httptest.ResponseRecorder {
	var rd io.Reader
	if body != "" {
		rd = strings.NewReader(body)
	}
	req := httptest.NewRequest(http.MethodPost, "https://choir.news"+path, rd)
	if mutate != nil {
		mutate(req)
	}
	rec := httptest.NewRecorder()
	h.HandleAPI(rec, req)
	return rec
}

func TestPublicationMergeRoutesAreOperatorOnly(t *testing.T) {
	h, priv, session, calls, mu := newMergeProxyEnv(t)
	callCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(*calls)
	}
	mergeBody := `{"duplicate_publication_id":"pub-dup","survivor_publication_id":"pub-surv","reason":"same event","actor_id":"spoofed"}`
	unmergeBody := `{"duplicate_publication_id":"pub-dup","reason":"wrong pair","actor_id":"spoofed"}`
	for _, path := range []string{platformPublicationMergePath, platformPublicationUnmergePath} {
		body := mergeBody
		if path == platformPublicationUnmergePath {
			body = unmergeBody
		}
		if rec := postMergeRoute(h, path, body, nil); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s anonymous = %d %s", path, rec.Code, rec.Body)
		}
		// A guest on the tap has no session and no operator role, even with
		// forged identity headers.
		guest := func(r *http.Request) {
			r.RemoteAddr = "10.200.1.2:40000"
			r.Header.Set("X-Authenticated-User", opAccount)
			r.Header.Set("X-Choir-Platform-Operator", opAccount)
		}
		if rec := postMergeRoute(h, path, body, guest); rec.Code != http.StatusUnauthorized {
			t.Fatalf("%s guest = %d %s", path, rec.Code, rec.Body)
		}
		if rec := postMergeRoute(h, path, body, session(otherAccount)); rec.Code != http.StatusForbidden {
			t.Fatalf("%s non-operator session = %d %s", path, rec.Code, rec.Body)
		}
		if rec := postMergeRoute(h, path, body, bearer("choir_sk_other")); rec.Code != http.StatusForbidden {
			t.Fatalf("%s non-operator key = %d %s", path, rec.Code, rec.Body)
		}
		if rec := postMergeRoute(h, path, body, bearer("choir_sk_bound")); rec.Code != http.StatusForbidden {
			t.Fatalf("%s computer-bound key = %d %s", path, rec.Code, rec.Body)
		}
		emailSession := func(r *http.Request) {
			now := time.Now().UTC()
			token := jwt.NewWithClaims(jwt.SigningMethodEdDSA, jwt.MapClaims{
				"sub": opAccount, "iat": now.Unix(), "exp": now.Add(5 * time.Minute).Unix(),
				"ev": now.Unix(), "scope": "access", "am": "email_code",
			})
			signed, err := token.SignedString(priv)
			if err != nil {
				t.Fatal(err)
			}
			r.AddCookie(&http.Cookie{Name: "choir_access", Value: signed})
		}
		if rec := postMergeRoute(h, path, body, emailSession); rec.Code != http.StatusForbidden {
			t.Fatalf("%s operator email session = %d %s", path, rec.Code, rec.Body)
		}
		if got := callCount(); got != 0 {
			t.Fatalf("%s refused callers reached corpusd %d time(s)", path, got)
		}
	}
	if rec := postMergeRoute(h, platformPublicationMergePath, mergeBody, session(opAccount)); rec.Code != http.StatusOK {
		t.Fatalf("operator merge = %d %s", rec.Code, rec.Body)
	}
	if rec := postMergeRoute(h, platformPublicationUnmergePath, unmergeBody, bearer("choir_sk_rw")); rec.Code != http.StatusOK {
		t.Fatalf("operator unmerge = %d %s", rec.Code, rec.Body)
	}
	mu.Lock()
	if len(*calls) != 2 {
		t.Fatalf("corpusd calls = %d, want 2", len(*calls))
	}
	if (*calls)[0].Path != platform.PublicationMergeInternalPath || !(*calls)[0].Internal || (*calls)[0].Body.ActorID != opAccount ||
		(*calls)[0].Body.DuplicatePublicationID != "pub-dup" || (*calls)[0].Body.SurvivorPublicationID != "pub-surv" || (*calls)[0].Body.Reason != "same event" {
		t.Fatalf("merge call = %+v; actor must be the operator, never the body", (*calls)[0])
	}
	if (*calls)[1].Path != platform.PublicationUnmergeInternalPath || !(*calls)[1].Internal || (*calls)[1].Unmerge.ActorID != opAccount ||
		(*calls)[1].Unmerge.DuplicatePublicationID != "pub-dup" {
		t.Fatalf("unmerge call = %+v; actor must be the operator, never the body", (*calls)[1])
	}
	mu.Unlock()

	// A malformed body is refused at the proxy and never reaches corpusd.
	if rec := postMergeRoute(h, platformPublicationMergePath, `{"bad":`, session(opAccount)); rec.Code != http.StatusBadRequest {
		t.Fatalf("malformed merge body = %d %s", rec.Code, rec.Body)
	}
	if rec := postMergeRoute(h, platformPublicationMergePath, `{"duplicate_publication_id":"pub-dup","survivor_publication_id":"pub-surv"}`, session(opAccount)); rec.Code != http.StatusBadRequest {
		t.Fatalf("missing reason = %d %s", rec.Code, rec.Body)
	}
	if rec := postMergeRoute(h, platformPublicationMergePath, mergeBody, func(r *http.Request) {
		r.Method = http.MethodGet
	}); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET merge = %d %s", rec.Code, rec.Body)
	}
	if got := callCount(); got != 2 {
		t.Fatalf("refused/malformed requests reached corpusd (%d calls)", got)
	}
	// Corpusd's refusal status and body relay intact.
	conflict := `{"duplicate_publication_id":"pub-conflict","survivor_publication_id":"pub-surv","reason":"same event"}`
	if rec := postMergeRoute(h, platformPublicationMergePath, conflict, session(opAccount)); rec.Code != http.StatusConflict ||
		!strings.Contains(rec.Body.String(), "conflict") {
		t.Fatalf("conflict relay = %d %s", rec.Code, rec.Body)
	}
}
