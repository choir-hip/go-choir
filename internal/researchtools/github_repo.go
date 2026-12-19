package researchtools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/search"
	"github.com/yusefmosiah/go-choir/internal/sources"
)

// gitHubRepoPoller polls the read-only GitHub metadata of one repository
// through the host gateway's github_repo provider (releases, pulls, commits)
// and turns each item into a primary_artifact capture carrying repo and sha
// metadata. It never holds a GitHub token: the gateway adds the host key.
type gitHubRepoPoller struct {
	api search.SourceAPIClient
}

type gitHubRepoEnvelope struct {
	Provider          string          `json:"provider"`
	Endpoint          string          `json:"endpoint"`
	UpstreamStatus    int             `json:"upstream_status"`
	Body              json.RawMessage `json:"body,omitempty"`
	Text              string          `json:"text,omitempty"`
	Truncated         bool            `json:"truncated,omitempty"`
	RetryAfterSeconds int             `json:"retry_after_seconds,omitempty"`
	Error             string          `json:"error,omitempty"`
}

func newGitHubRepoPoller(api search.SourceAPIClient) (*gitHubRepoPoller, error) {
	if api == nil {
		return nil, fmt.Errorf("github_repo poller: gateway SourceAPI client unavailable")
	}
	return &gitHubRepoPoller{api: api}, nil
}

func (p *gitHubRepoPoller) Poll(ctx context.Context, source *sources.Source) (sources.PollResult, error) {
	if p == nil || p.api == nil {
		return sources.PollResult{}, fmt.Errorf("github_repo poller: gateway SourceAPI client unavailable")
	}
	if source == nil {
		return sources.PollResult{}, fmt.Errorf("github_repo poller: nil source")
	}
	started := time.Now().UTC()
	repo, ok := sources.ParseGitHubRepoURL(source.URL)
	if !ok && strings.TrimSpace(source.URL) == "" {
		repo, ok = sources.GitHubRepoFromSourceID(source.ID)
	}
	if ok {
		if idRepo, isID := sources.GitHubRepoFromSourceID(source.ID); isID && !strings.EqualFold(idRepo, repo) {
			ok = false
		}
	}
	if !ok {
		err := fmt.Errorf("github_repo: source %q is not https://github.com/<owner>/<repo>", source.ID)
		fetch := sources.NewFetchRecord(*source, source.URL, started)
		fetch = sources.FinishFetch(fetch, 0, nil, err)
		return sources.PollResult{Fetch: fetch}, err
	}
	requestURL := "https://api.github.com/repos/" + repo
	fetch := sources.NewFetchRecord(*source, requestURL, started)

	limit := source.EffectiveMaxItemsPerPoll(100)
	if limit < 1 {
		limit = 1
	}
	perPage := limit
	if perPage > 100 {
		perPage = 100
	}

	type endpointCall struct {
		name   string
		params map[string]any
	}
	calls := []endpointCall{
		{"releases", map[string]any{"repo": repo, "per_page": perPage}},
		{"pulls", map[string]any{"repo": repo, "state": "all", "sort": "updated", "direction": "desc", "per_page": perPage}},
		{"commits", map[string]any{"repo": repo, "per_page": perPage}},
	}

	var items []sources.Item
	runError := func(endpoint, message string, cause error) (sources.PollResult, error) {
		err := errors.New(message)
		if cause != nil {
			err = fmt.Errorf("%s: %w", message, cause)
		}
		fetch = sources.FinishFetch(fetch, 0, nil, err)
		fetch.ErrorClass = "error"
		if endpoint != "" {
			fetch.Error = endpoint + ": " + err.Error()
		}
		return sources.PollResult{Fetch: fetch}, err
	}

	for _, call := range calls {
		raw, err := p.api.SourceAPI(ctx, "github_repo", call.name, call.params)
		if err != nil {
			return runError(call.name, "github_repo "+call.name+" refused", err)
		}
		var env gitHubRepoEnvelope
		if err := json.Unmarshal(raw, &env); err != nil {
			return runError(call.name, "github_repo "+call.name+" decode envelope", err)
		}
		if env.Error != "" {
			return runError(call.name, "github_repo "+call.name+": "+env.Error, nil)
		}
		if env.UpstreamStatus != 0 && env.UpstreamStatus != http.StatusOK {
			return runError(call.name, fmt.Sprintf("github_repo %s upstream status %d", call.name, env.UpstreamStatus), nil)
		}
		if env.Truncated {
			return runError(call.name, "github_repo "+call.name+" upstream response truncated", nil)
		}
		if len(env.Body) == 0 {
			continue
		}
		var parsed []sources.Item
		switch call.name {
		case "releases":
			parsed, err = parseGitHubReleases(source, fetch, repo, env.Body)
		case "pulls":
			parsed, err = parseGitHubPulls(source, fetch, repo, env.Body)
		case "commits":
			parsed, err = parseGitHubCommits(source, fetch, repo, env.Body)
		}
		if err != nil {
			return runError(call.name, "github_repo "+call.name+" payload", err)
		}
		items = append(items, parsed...)
	}

	fetch = sources.FinishFetch(fetch, http.StatusOK, nil, nil)
	return sources.PollResult{Fetch: fetch, Items: items}, nil
}

type gitHubRelease struct {
	ID              int64  `json:"id"`
	TagName         string `json:"tag_name"`
	Name            string `json:"name"`
	HTMLURL         string `json:"html_url"`
	TargetCommitish string `json:"target_commitish"`
	Draft           bool   `json:"draft"`
	Prerelease      bool   `json:"prerelease"`
	PublishedAt     string `json:"published_at"`
	CreatedAt       string `json:"created_at"`
	Body            string `json:"body"`
}

type gitHubPull struct {
	Number         int    `json:"number"`
	Title          string `json:"title"`
	HTMLURL        string `json:"html_url"`
	State          string `json:"state"`
	Draft          bool   `json:"draft"`
	CreatedAt      string `json:"created_at"`
	UpdatedAt      string `json:"updated_at"`
	MergedAt       string `json:"merged_at"`
	ClosedAt       string `json:"closed_at"`
	MergeCommitSHA string `json:"merge_commit_sha"`
	Head           struct {
		SHA string `json:"sha"`
	} `json:"head"`
	Body string `json:"body"`
}

type gitHubCommit struct {
	SHA     string `json:"sha"`
	HTMLURL string `json:"html_url"`
	Commit  struct {
		Message string `json:"message"`
		Author  struct {
			Name string `json:"name"`
			Date string `json:"date"`
		} `json:"author"`
		Committer struct {
			Date string `json:"date"`
		} `json:"committer"`
	} `json:"commit"`
}

func parseGitHubReleases(source *sources.Source, fetch sources.FetchRecord, repo string, data []byte) ([]sources.Item, error) {
	var releases []gitHubRelease
	if err := json.Unmarshal(data, &releases); err != nil {
		return nil, err
	}
	out := make([]sources.Item, 0, len(releases))
	for _, r := range releases {
		if r.Draft {
			continue
		}
		tag := strings.TrimSpace(r.TagName)
		if tag == "" && r.ID == 0 {
			continue
		}
		originalID := "release:" + tag
		if tag == "" {
			originalID = fmt.Sprintf("release:%d", r.ID)
		}
		title := strings.TrimSpace(r.Name)
		if title == "" {
			title = "Release " + tag
		}
		sha := strings.TrimSpace(r.TargetCommitish)
		if sha == "" {
			sha = tag
		}
		fallback := "/releases/tag/" + url.PathEscape(tag)
		if tag == "" {
			fallback = "/releases"
		}
		itemURL := gitHubRepoItemURL(repo, r.HTMLURL, fallback)
		summary := strings.TrimSpace(r.Body)
		if summary == "" {
			summary = fmt.Sprintf("GitHub release %s for %s (target %s, prerelease=%t)", tag, repo, sha, r.Prerelease)
		}
		published := parseGitHubTime(r.PublishedAt)
		if published.IsZero() {
			published = parseGitHubTime(r.CreatedAt)
		}
		out = append(out, makeGitHubRepoItem(source, fetch, repo, "release", originalID, title, summary, itemURL, published, sha))
	}
	return out, nil
}

func parseGitHubPulls(source *sources.Source, fetch sources.FetchRecord, repo string, data []byte) ([]sources.Item, error) {
	var pulls []gitHubPull
	if err := json.Unmarshal(data, &pulls); err != nil {
		return nil, err
	}
	out := make([]sources.Item, 0, len(pulls))
	for _, pr := range pulls {
		if pr.Number <= 0 {
			continue
		}
		sha := strings.TrimSpace(pr.MergeCommitSHA)
		if sha == "" {
			sha = strings.TrimSpace(pr.Head.SHA)
		}
		originalID := fmt.Sprintf("pull:%d", pr.Number)
		title := fmt.Sprintf("PR #%d: %s", pr.Number, strings.TrimSpace(pr.Title))
		itemURL := gitHubRepoItemURL(repo, pr.HTMLURL, fmt.Sprintf("/pull/%d", pr.Number))
		summary := strings.TrimSpace(pr.Body)
		if summary == "" {
			summary = fmt.Sprintf("GitHub pull request #%d for %s (state=%s, draft=%t, head=%s)", pr.Number, repo, pr.State, pr.Draft, sha)
		}
		published := parseGitHubTime(pr.MergedAt)
		if published.IsZero() {
			published = parseGitHubTime(pr.UpdatedAt)
		}
		if published.IsZero() {
			published = parseGitHubTime(pr.CreatedAt)
		}
		out = append(out, makeGitHubRepoItem(source, fetch, repo, "pull", originalID, title, summary, itemURL, published, sha))
	}
	return out, nil
}

func parseGitHubCommits(source *sources.Source, fetch sources.FetchRecord, repo string, data []byte) ([]sources.Item, error) {
	var commits []gitHubCommit
	if err := json.Unmarshal(data, &commits); err != nil {
		return nil, err
	}
	out := make([]sources.Item, 0, len(commits))
	for _, c := range commits {
		sha := strings.TrimSpace(c.SHA)
		if sha == "" {
			continue
		}
		message := strings.TrimSpace(c.Commit.Message)
		title := message
		if i := strings.IndexByte(title, '\n'); i >= 0 {
			title = title[:i]
		}
		title = strings.TrimSpace(title)
		if title == "" {
			title = "Commit " + sha
		}
		originalID := "commit:" + sha
		itemURL := gitHubRepoItemURL(repo, c.HTMLURL, "/commit/"+sha)
		summary := message
		if summary == "" {
			summary = fmt.Sprintf("GitHub commit %s in %s", sha, repo)
		}
		published := parseGitHubTime(c.Commit.Author.Date)
		if published.IsZero() {
			published = parseGitHubTime(c.Commit.Committer.Date)
		}
		out = append(out, makeGitHubRepoItem(source, fetch, repo, "commit", originalID, title, summary, itemURL, published, sha))
	}
	return out, nil
}

func makeGitHubRepoItem(source *sources.Source, fetch sources.FetchRecord, repo, kind, originalID, title, body, itemURL string, published time.Time, sha string) sources.Item {
	now := time.Now().UTC()
	if published.IsZero() {
		published = now
	}
	title = clipRunes(strings.TrimSpace(title), 300)
	if title == "" {
		title = kind + " " + originalID
	}
	body = clipRunes(strings.TrimSpace(body), 4000)
	if body == "" {
		body = title
	}
	language := ""
	if len(source.Languages) > 0 {
		language = source.Languages[0]
	}
	region := ""
	if len(source.Regions) > 0 {
		region = source.Regions[0]
	}
	item := sources.Item{
		ID:            sources.StableItemID(*source, originalID, itemURL, title, body),
		SourceID:      source.ID,
		SourceType:    source.Type,
		FetchID:       fetch.FetchID,
		OriginalID:    originalID,
		Title:         title,
		Body:          body,
		URL:           itemURL,
		CanonicalURL:  sources.NormalizeURL(itemURL),
		Published:     published.UTC(),
		FetchedAt:     now,
		Verticals:     source.Verticals,
		Language:      language,
		Region:        region,
		BodyKind:      sources.BodyKindMetadataPacket,
		EvidenceLevel: "primary_artifact",
		Metadata: map[string]string{
			"evidence_class": "primary_artifact",
			"repo":           repo,
			"sha":            strings.TrimSpace(sha),
		},
	}
	item.BodyLength = len([]rune(item.Body))
	item.ContentHash = sources.ContentHash(item.Title, item.Body, item.CanonicalURL)
	return item
}

func gitHubRepoItemURL(repo, htmlURL, fallbackSuffix string) string {
	canonicalPrefix := "https://github.com/" + repo + "/"
	htmlURL = strings.TrimSpace(htmlURL)
	if strings.HasPrefix(htmlURL, canonicalPrefix) && !strings.ContainsAny(htmlURL, "?#@") {
		return htmlURL
	}
	return canonicalPrefix + strings.TrimPrefix(fallbackSuffix, "/")
}

func parseGitHubTime(raw string) time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return time.Time{}
	}
	if t, err := time.Parse(time.RFC3339, raw); err == nil {
		return t.UTC()
	}
	return time.Time{}
}
