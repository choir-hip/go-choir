package researchtools

// K15 Track 3c-1 github_repo poller failure list (written before the code):
//  1. A source whose URL is not https://github.com/<owner>/<repo> or whose
//     gateway SourceAPI client is nil must fail without an upstream call.
//  2. releases, pulls and commits are fetched read-only through provider
//     github_repo with the source repo only; each item carries the canonical
//     GitHub URL and Metadata evidence_class=primary_artifact, repo, sha.
//  3. A gateway envelope error or non-200 upstream status fails the poll
//     cleanly instead of emitting partial/blank captures.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/sources"
)

type fakeGitHubRepoAPI struct {
	calls  []string
	bodies map[string]string
}

func (f *fakeGitHubRepoAPI) SourceAPI(_ context.Context, provider, endpoint string, params map[string]any) (json.RawMessage, error) {
	if provider != "github_repo" {
		return nil, fmt.Errorf("unexpected provider %q", provider)
	}
	f.calls = append(f.calls, endpoint)
	if f.bodies == nil {
		f.bodies = map[string]string{}
	}
	status := http.StatusOK
	body := f.bodies[endpoint]
	if strings.HasPrefix(body, "STATUS:") {
		var code int
		_, _ = fmt.Sscanf(body, "STATUS:%d", &code)
		status = code
		body = ""
	}
	env := map[string]any{
		"provider": provider, "endpoint": endpoint, "upstream_status": status,
	}
	if body != "" {
		env["body"] = json.RawMessage(body)
	}
	raw, err := json.Marshal(env)
	return raw, err
}

func TestGitHubRepoPollerBuildsPrimaryArtifactItems(t *testing.T) {
	api := &fakeGitHubRepoAPI{bodies: map[string]string{
		"releases": `[{"id":1,"tag_name":"v1.0.0","name":"v1.0.0","html_url":"https://github.com/choir-hip/go-choir/releases/tag/v1.0.0","target_commitish":"abc123def456","published_at":"2026-12-19T00:00:00Z","body":"Notes"}]`,
		"pulls":    `[{"number":7,"title":"sparse beat graph","html_url":"https://github.com/choir-hip/go-choir/pull/7","state":"closed","merge_commit_sha":"merge123","head":{"sha":"head123"},"created_at":"2026-12-18T00:00:00Z","updated_at":"2026-12-19T01:00:00Z","body":"PR body"}]`,
		"commits":  `[{"sha":"0123456789abcdef0123456789abcdef01234567","html_url":"https://github.com/choir-hip/go-choir/commit/0123456789abcdef0123456789abcdef01234567","commit":{"message":"first line\n\nbody","author":{"date":"2026-12-19T02:00:00Z"}}}]`,
	}}
	src := sources.NewGitHubRepoSource("choir-hip/go-choir")
	item := sources.Item{ID: "ignored"}
	_ = item
	res, err := (&gitHubRepoPoller{api: api}).Poll(context.Background(), &src)
	if err != nil {
		t.Fatalf("Poll: %v", err)
	}
	if res.Fetch.Status != "ok" || res.Fetch.StatusCode != http.StatusOK {
		t.Fatalf("fetch = %+v", res.Fetch)
	}
	if len(res.Items) != 3 {
		t.Fatalf("items = %d, want 3", len(res.Items))
	}
	for _, it := range res.Items {
		if it.Metadata["evidence_class"] != "primary_artifact" || it.Metadata["repo"] != "choir-hip/go-choir" || strings.TrimSpace(it.Metadata["sha"]) == "" {
			t.Fatalf("item metadata = %+v", it.Metadata)
		}
		if !strings.HasPrefix(it.URL, "https://github.com/choir-hip/go-choir/") {
			t.Fatalf("item URL = %q", it.URL)
		}
		if it.SourceType != sources.SourceTypeGitHubRepo || it.BodyKind != sources.BodyKindMetadataPacket {
			t.Fatalf("item source/body kind = %q/%q", it.SourceType, it.BodyKind)
		}
	}
	if got := []string{api.calls[0], api.calls[1], api.calls[2]}; strings.Join(got, ",") != "releases,pulls,commits" {
		t.Fatalf("endpoint calls = %v", api.calls)
	}
}

func TestGitHubRepoPollerRefusesBadSourceAndEnvelopeErrors(t *testing.T) {
	if _, err := (&gitHubRepoPoller{api: nil}).Poll(context.Background(), &sources.Source{ID: "github_repo:x/y", URL: "https://github.com/x/y"}); err == nil {
		t.Fatal("nil SourceAPI client admitted")
	}
	bad := sources.Source{ID: "github_repo:x/y", URL: "https://evil.example/x/y"}
	api := &fakeGitHubRepoAPI{}
	if _, err := (&gitHubRepoPoller{api: api}).Poll(context.Background(), &bad); err == nil {
		t.Fatal("non-github source URL admitted")
	}
	if len(api.calls) != 0 {
		t.Fatalf("upstream called for bad source: %v", api.calls)
	}
	api.bodies = map[string]string{"releases": "STATUS:429"}
	src := sources.NewGitHubRepoSource("choir-hip/go-choir")
	if _, err := (&gitHubRepoPoller{api: api}).Poll(context.Background(), &src); err == nil {
		t.Fatal("429 envelope error admitted")
	}
}
