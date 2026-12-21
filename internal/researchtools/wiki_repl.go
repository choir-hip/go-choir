package researchtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/yusefmosiah/go-choir/internal/sourcefetch"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
)

// Real pictures and Wikipedia for the research desk's cell (owner, 2026-12-21;
// docs/design/capture-desk-entity-visuals-and-exact-textures-2026-12-21.md
// section 5). Two host-served, read-only verbs, neither a model call:
//
//	entity_visual  one entity of the run's owner gets its rights-filtered
//	               Wikidata/Commons picture (corpusd does the lookup and the
//	               attachment: internal/platform/image_source_entity.go);
//	wiki_query     one read-only MediaWiki/Wikibase Action API query on
//	               Wikipedia, Wikimedia Commons or Wikidata.
//
// The research desk's authority stays read-only world evidence: wiki_query
// reaches three Wikimedia site families over the guarded client and can name
// no action that edits; entity_visual writes only the image corpus's own
// attachment for the owner's own entity, by corpusd.

const (
	// wikiQueryMaxBytes bounds one answer: a desk cell's frame is 4 MiB
	// (yaegikernel.MaxFramePayload) and an answer that did not fit would be
	// lost whole, so a larger one is refused with the reason, never read short.
	wikiQueryMaxBytes  = 2 << 20
	wikiQueryTimeout   = 30 * time.Second
	wikiQueryMaxParams = 40
	wikiQueryMaxValue  = 4096
	wikiQueryUserAgent = "ChoirResearchDesk/1.0 (https://choir.news; read-only research queries) go-http-client"

	wikiInitialBackoff = 30 * time.Second
	wikiMaxBackoff     = 15 * time.Minute
)

// wikiQueryActions are the Action API modules a query may name: every one
// reads. Anything else (edit, login, move, delete, upload, wbeditentity, ...)
// is refused before a request is made.
var wikiQueryActions = map[string]bool{
	"query": true, "parse": true, "opensearch": true,
	"wbsearchentities": true, "wbgetentities": true, "wbgetclaims": true,
}

var (
	wikiLanguageSiteRE = regexp.MustCompile(`^[a-z]{2,12}(?:-[a-z]{2,12}){0,2}\.wikipedia\.org$`)
	wikiParamNameRE    = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,63}$`)
)

// wikiSiteHost resolves a site name to its host: wikipedia, commons, wikidata,
// or <language>.wikipedia.org. Anything else is refused.
func wikiSiteHost(site string) (string, error) {
	switch s := strings.ToLower(strings.TrimSpace(site)); s {
	case "", "wikipedia", "en.wikipedia", "en.wikipedia.org":
		return "en.wikipedia.org", nil
	case "commons", "commons.wikimedia.org":
		return "commons.wikimedia.org", nil
	case "wikidata", "www.wikidata.org":
		return "www.wikidata.org", nil
	default:
		if strings.HasSuffix(s, ".wikipedia") {
			s += ".org"
		}
		if wikiLanguageSiteRE.MatchString(s) {
			return s, nil
		}
		return "", fmt.Errorf("wiki_query: site %q is not wikipedia, commons, wikidata or <language>.wikipedia.org", site)
	}
}

// wikiParamValue renders one parameter: a string, a number, a boolean or a list
// of them joined with |. A true boolean is the API's flag (present, empty); a
// false one is absent.
func wikiParamValue(v any) (value string, present bool, err error) {
	switch x := v.(type) {
	case string:
		return x, true, nil
	case bool:
		return "", x, nil
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64), true, nil
	case json.Number:
		return x.String(), true, nil
	case int:
		return strconv.Itoa(x), true, nil
	case []any:
		parts := make([]string, 0, len(x))
		for _, item := range x {
			switch it := item.(type) {
			case string:
				parts = append(parts, it)
			case float64:
				parts = append(parts, strconv.FormatFloat(it, 'f', -1, 64))
			default:
				return "", false, errors.New("a list holds strings and numbers only")
			}
		}
		return strings.Join(parts, "|"), true, nil
	default:
		return "", false, errors.New("a value is a string, number, boolean or list")
	}
}

// wikiQueryURL builds the request for a validated site and params.
func wikiQueryURL(site string, params map[string]any) (string, error) {
	host, err := wikiSiteHost(site)
	if err != nil {
		return "", err
	}
	if len(params) > wikiQueryMaxParams {
		return "", fmt.Errorf("wiki_query: at most %d params", wikiQueryMaxParams)
	}
	q := url.Values{}
	names := make([]string, 0, len(params))
	for name := range params {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		if !wikiParamNameRE.MatchString(name) {
			return "", fmt.Errorf("wiki_query: %q is not a parameter name", name)
		}
		switch strings.ToLower(name) {
		case "format", "formatversion":
			// Forced below: the host answers JSON and the cell reads one shape.
			continue
		}
		value, present, err := wikiParamValue(params[name])
		if err != nil {
			return "", fmt.Errorf("wiki_query: param %s: %w", name, err)
		}
		if len(value) > wikiQueryMaxValue {
			return "", fmt.Errorf("wiki_query: param %s is over %d bytes", name, wikiQueryMaxValue)
		}
		if present {
			q.Set(name, value)
		}
	}
	action := strings.ToLower(strings.TrimSpace(q.Get("action")))
	if !wikiQueryActions[action] {
		return "", fmt.Errorf("wiki_query: action %q is not a read-only action (query, parse, opensearch, wbsearchentities, wbgetentities, wbgetclaims)", q.Get("action"))
	}
	if strings.HasSuffix(host, ".wikipedia.org") && strings.HasPrefix(action, "wb") {
		return "", fmt.Errorf("wiki_query: %s is a Wikibase action; use site \"wikidata\" or \"commons\"", action)
	}
	q.Set("format", "json")
	if action != "opensearch" {
		q.Set("formatversion", "2")
	}
	// Anonymous reads of a cacheable page are the polite way to ask.
	q.Set("maxlag", "5")
	return "https://" + host + "/w/api.php?" + q.Encode(), nil
}

// wikiPacer is the learned pace of Wikimedia's API: after a refusal (HTTP 429
// or 503) nothing is called until the provider's Retry-After, or a backoff that
// doubles per consecutive refusal, has passed. The observation is the provider's
// own refusal; there is no call quota (docs/definitions/choir-learned-pacer-2026-12-09.md).
var wikiPacer struct {
	sync.Mutex
	until   time.Time
	backoff time.Duration
}

func wikiBackoffLeft() time.Duration {
	wikiPacer.Lock()
	defer wikiPacer.Unlock()
	return max(time.Until(wikiPacer.until), 0)
}

func wikiNoteRefusal(retryAfter string) time.Duration {
	wikiPacer.Lock()
	defer wikiPacer.Unlock()
	wait := time.Duration(0)
	if secs, err := strconv.Atoi(strings.TrimSpace(retryAfter)); err == nil && secs > 0 {
		wait = time.Duration(secs) * time.Second
	} else if at, err := http.ParseTime(retryAfter); err == nil {
		wait = time.Until(at)
	}
	if wikiPacer.backoff == 0 {
		wikiPacer.backoff = wikiInitialBackoff
	} else {
		wikiPacer.backoff = min(wikiPacer.backoff*2, wikiMaxBackoff)
	}
	if wait <= 0 {
		wait = wikiPacer.backoff
	}
	wait = min(wait, wikiMaxBackoff)
	if until := time.Now().Add(wait); until.After(wikiPacer.until) {
		wikiPacer.until = until
	}
	return wait
}

func wikiNoteSuccess() {
	wikiPacer.Lock()
	wikiPacer.backoff = 0
	wikiPacer.Unlock()
}

// wikiHostAllowed keeps a redirect on the Wikimedia sites a query may name.
func wikiHostAllowed(host string) bool {
	_, err := wikiSiteHost(strings.ToLower(host))
	return err == nil && host != ""
}

func newWikiQueryTool(deps Dependencies) toolregistry.Tool {
	type args struct {
		Site   string         `json:"site"`
		Params map[string]any `json:"params,omitempty"`
	}
	return toolregistry.Tool{Name: "wiki_query",
		Description: "One read-only query of the MediaWiki or Wikibase Action API on Wikipedia, Wikimedia Commons or Wikidata; returns the API's JSON.",
		Parameters: toolregistry.JSONSchemaObject(map[string]any{
			"site":   map[string]any{"type": "string"},
			"params": map[string]any{"type": "object"},
		}, []string{"site"}, false),
		Func: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var in args
			if err := json.Unmarshal(raw, &in); err != nil {
				return "", fmt.Errorf("decode wiki_query args: %w", err)
			}
			target, err := wikiQueryURL(in.Site, in.Params)
			if err != nil {
				return "", err
			}
			if left := wikiBackoffLeft(); left > 0 {
				return "", fmt.Errorf("wiki_query: Wikimedia asked clients to back off; try again in %s", left.Round(time.Second))
			}
			client := deps.HTTP
			if client == nil {
				client = sourcefetch.Client(wikiQueryTimeout)
			}
			guarded := *client
			guarded.CheckRedirect = func(req *http.Request, via []*http.Request) error {
				if len(via) >= 3 || req.URL.Scheme != "https" || !wikiHostAllowed(req.URL.Hostname()) {
					return http.ErrUseLastResponse
				}
				return nil
			}
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
			if err != nil {
				return "", fmt.Errorf("wiki_query: %w", err)
			}
			req.Header.Set("User-Agent", wikiQueryUserAgent)
			req.Header.Set("Accept", "application/json")
			resp, err := guarded.Do(req)
			if err != nil {
				// The request URL carries the query text; keep it out of the error.
				var ue *url.Error
				if errors.As(err, &ue) && ue.Err != nil {
					return "", fmt.Errorf("wiki_query: request failed: %w", ue.Err)
				}
				return "", errors.New("wiki_query: request failed")
			}
			defer func() { _ = resp.Body.Close() }()
			if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == http.StatusServiceUnavailable {
				wait := wikiNoteRefusal(resp.Header.Get("Retry-After"))
				return "", fmt.Errorf("wiki_query: Wikimedia refused with HTTP %d and asks clients to wait; try again in %s", resp.StatusCode, wait.Round(time.Second))
			}
			if resp.StatusCode != http.StatusOK {
				return "", fmt.Errorf("wiki_query: Wikimedia returned HTTP %d", resp.StatusCode)
			}
			body, err := io.ReadAll(io.LimitReader(resp.Body, wikiQueryMaxBytes+1))
			if err != nil {
				return "", fmt.Errorf("wiki_query: %w", err)
			}
			if len(body) > wikiQueryMaxBytes {
				return "", fmt.Errorf("wiki_query: the answer is over %d MiB; narrow the query (a smaller limit, fewer props, one title)", wikiQueryMaxBytes>>20)
			}
			if !json.Valid(body) {
				return "", errors.New("wiki_query: Wikimedia did not answer JSON")
			}
			wikiNoteSuccess()
			return string(body), nil
		}}
}

// entityVisualCaller is a capture sink that can post to corpusd's entity visual
// route.
type entityVisualCaller interface {
	EntityVisualCall(ctx context.Context, body any) (json.RawMessage, error)
}

// EntityVisualCall posts one entity visual request to corpusd's
// /internal/platform/entities/visual.
func (c *CorpusdCaptureSink) EntityVisualCall(ctx context.Context, body any) (json.RawMessage, error) {
	if c == nil || c.BaseURL == "" {
		return nil, errors.New("entity visual: corpusd URL is not configured")
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	out, err := c.do(ctx, http.MethodPost, c.BaseURL+"/internal/platform/entities/visual", raw, entityVisualResponseBytes+1)
	if err != nil {
		return nil, fmt.Errorf("entity visual: %w", err)
	}
	if len(out) > entityVisualResponseBytes {
		return nil, errors.New("entity visual: the answer is over its byte bound")
	}
	return json.RawMessage(out), nil
}

const entityVisualResponseBytes = 64 << 10

func newEntityVisualTool(deps Dependencies) toolregistry.Tool {
	type args struct {
		Entity string `json:"entity"`
	}
	return toolregistry.Tool{Name: "entity_visual",
		Description: "The rights-filtered Wikidata/Commons picture of one of this owner's entities, attached once to the entity in the image corpus.",
		Parameters:  toolregistry.JSONSchemaObject(map[string]any{"entity": map[string]any{"type": "string"}}, []string{"entity"}, false),
		Func: func(ctx context.Context, raw json.RawMessage) (string, error) {
			var in args
			if err := json.Unmarshal(raw, &in); err != nil {
				return "", fmt.Errorf("decode entity_visual args: %w", err)
			}
			entity := strings.TrimSpace(in.Entity)
			if entity == "" {
				return "", errors.New("entity_visual: entity is required: a canonical id, a Wikidata id (wd:Q42), a minted id or a name")
			}
			owner, computer, err := corpusScope(ctx, "entity_visual")
			if err != nil {
				return "", err
			}
			c, ok := deps.Captures.(entityVisualCaller)
			if !ok || deps.Captures == nil {
				return "", errors.New("entity_visual: the shared capture store is not configured")
			}
			out, err := c.EntityVisualCall(ctx, map[string]any{"owner_id": owner, "computer_id": computer, "entity": entity})
			return string(out), err
		}}
}
