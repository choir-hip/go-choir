package agentcore

// K15 Track 3c-1 failure list (written before the code):
//  1. The first-party oss-reporter package desk is missing from
//     firstparty.json / deskmanifest reserved slugs / prompts, or holds verbs
//     beyond Precommit, Report, Resolve, SourceAPI, Done, or a non-first-party
//     package can register under the reserved oss-reporter slug.
//  2. gateAppDeskSourceAPI still admits only github_actions for every
//     first-party app desk, so app:oss-reporter cannot call github_repo, or
//     the change widens app:lane-ci to github_repo / other providers.
//  3. oss-reporter captures ingested through ingestCapturesWorldMachine lose
//     body_ref = GitHub URL or Source.Metadata evidence_class=primary_artifact,
//     repo, sha, or count as external outlets (Law L9), or do not register
//     the desk lineage under the Choir Beat ai/multi-agent-systems/choir.
//  4. Generic source_schedule polling of github_repo captures (releases,
//     pulls, commits) does not route through ingestCapturesWorldMachine with
//     the same metadata, SourceDeskID self-report isolation and lineage.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/appdesk"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/sourcegraph"
	"github.com/yusefmosiah/go-choir/internal/sources"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/ossreporter"
)

func TestOSSReporterFirstPartyDeskManifestAndGate(t *testing.T) {
	registerFirstPartyWMDesks(t)

	// (1) First-party manifest and prompt ship and register under the reserved
	// oss-reporter slug.
	fp, ok := appdesk.FirstPartyDesk("oss-reporter")
	if !ok {
		t.Fatal("image ships no oss-reporter desk manifest")
	}
	if p, ok := appdesk.FirstPartyPrompt("oss-reporter"); !ok || len(p) < 40 {
		t.Fatalf("missing oss-reporter prompt: ok=%v len=%d", ok, len(p))
	}
	if !deskmanifest.FirstPartyAppSlug("oss-reporter") {
		t.Fatal("oss-reporter is not a reserved first-party app slug")
	}
	if rs := appdesk.Validate(fp.Manifest); len(rs) != 0 {
		t.Fatalf("oss-reporter manifest refused: %+v", rs)
	}
	wantVerbs := []string{"Precommit", "Report", "Resolve", "SourceAPI", "Done"}
	gotVerbs := map[string]bool{}
	for _, v := range fp.Manifest.Verbs {
		gotVerbs[v] = true
	}
	if len(gotVerbs) != len(wantVerbs) {
		t.Fatalf("oss-reporter verbs = %v, want %v", fp.Manifest.Verbs, wantVerbs)
	}
	for _, v := range wantVerbs {
		if !gotVerbs[v] {
			t.Fatalf("oss-reporter missing verb %s in %v", v, fp.Manifest.Verbs)
		}
	}
	d, ok := deskmanifest.Lookup("app:oss-reporter")
	if !ok || !d.FirstParty || d.Kind != deskmanifest.KindApp {
		t.Fatalf("app:oss-reporter desk not registered as first-party app: %+v ok=%v", d, ok)
	}
	if !d.HasGrant("source.api") {
		t.Fatalf("app:oss-reporter lacks source.api grant: %v", d.Grants)
	}
	for _, forbidden := range []string{"WorldView", "PollSource", "ReadCapture", "ReadMail", "Cast", "Get", "List"} {
		if d.HasVerb(forbidden) {
			t.Fatalf("app:oss-reporter holds forbidden verb %s: %v", forbidden, d.Verbs)
		}
	}
	// A third party or non-first-party manifest cannot take the reserved slug.
	if _, err := deskmanifest.NewAppDesk(deskmanifest.AppDeskSpec{
		Name: "app:oss-reporter", Verbs: wantVerbs, Taint: deskmanifest.TaintUntrustedInput,
		UID: 62990, WorkerMaxBytes: 1 << 20, FirstParty: false,
	}); err == nil {
		t.Fatal("non-first-party app:oss-reporter registered under reserved slug")
	}
	wider := fp.Manifest
	wider.Verbs = append(append([]string{}, wider.Verbs...), "ReadCapture")
	if rs := appdesk.Validate(wider); len(rs) == 0 {
		t.Fatal("widened oss-reporter manifest was admitted")
	}

	// (2) App-desk source-api gate is strictly per desk.
	if err := gateAppDeskSourceAPI("app:oss-reporter", json.RawMessage(`{"provider":"github_repo","endpoint":"releases"}`)); err != nil {
		t.Fatalf("app:oss-reporter refused github_repo: %v", err)
	}
	for _, forbidden := range []string{"github_actions", "fred", "newsapi_ai", "youtube", ""} {
		if err := gateAppDeskSourceAPI("app:oss-reporter", json.RawMessage(`{"provider":"`+forbidden+`","endpoint":"releases"}`)); err == nil {
			t.Errorf("app:oss-reporter admitted forbidden provider %q", forbidden)
		}
	}
	if err := gateAppDeskSourceAPI("app:lane-ci", json.RawMessage(`{"provider":"github_actions","endpoint":"lane_runs"}`)); err != nil {
		t.Fatalf("app:lane-ci github_actions regressed: %v", err)
	}
	for _, forbidden := range []string{"github_repo", "fred", "newsapi_ai", ""} {
		if err := gateAppDeskSourceAPI("app:lane-ci", json.RawMessage(`{"provider":"`+forbidden+`","endpoint":"x"}`)); err == nil {
			t.Errorf("app:lane-ci admitted forbidden provider %q", forbidden)
		}
	}
	for _, forbidden := range []string{"github_actions", "github_repo"} {
		if err := gateAppDeskSourceAPI("app:methods", json.RawMessage(`{"provider":"`+forbidden+`","endpoint":"x"}`)); err == nil {
			t.Errorf("app:methods source_api was admitted for %q", forbidden)
		}
	}
}

func TestOSSReporterCaptureMetadataBodyRefLineageAndLawL9(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-oss-l9", "comp-oss-l9"
	const repo = "choir-hip/go-choir"
	const sha = "0123456789abcdef0123456789abcdef01234567"
	gitURL := "https://github.com/" + repo + "/commit/" + sha
	batch := []sourcegraph.CapturedItem{{
		CaptureID: "cap-oss-commit-1",
		Title:     "worldmachine: sparse beat graph",
		Summary:   "Commit metadata for the Choir repo.",
		URL:       gitURL,
		Metadata: map[string]string{
			ossreporter.MetadataEvidenceClass: ossreporter.EvidenceClassPrimaryArtifact,
			ossreporter.MetadataRepo:          repo,
			ossreporter.MetadataSHA:           sha,
		},
	}}
	srcID := "github_repo:" + repo
	rt.ingestCapturesWorldMachine(ctx, owner, computer, srcID, batch)
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	src, ok := snap.Sources[worldmachine.CaptureSourceID("cap-oss-commit-1")]
	if !ok {
		t.Fatal("oss-reporter capture source missing")
	}
	if src.BodyRef != gitURL {
		t.Fatalf("body_ref = %q, want GitHub URL %q", src.BodyRef, gitURL)
	}
	if src.Metadata[ossreporter.MetadataEvidenceClass] != ossreporter.EvidenceClassPrimaryArtifact ||
		src.Metadata[ossreporter.MetadataRepo] != repo ||
		src.Metadata[ossreporter.MetadataSHA] != sha {
		t.Fatalf("capture metadata = %+v, want evidence_class/repo/sha", src.Metadata)
	}
	if src.SourceDeskID != ossreporter.DeskID {
		t.Fatalf("SourceDeskID = %q, want %q (Choir self-report)", src.SourceDeskID, ossreporter.DeskID)
	}
	if src.OriginPublisher != "" {
		t.Fatalf("oss-reporter capture counted as external publisher %q", src.OriginPublisher)
	}
	// Law L9: this Choir self-report capture is never an independent outlet.
	backing, ok := snap.Backings[src.ID]
	if !ok {
		t.Fatal("capture has no backing outcome event")
	}
	if uo := worldmachine.UnderlyingOutlets(snap, backing.EventID); len(uo.Outlets) != 0 || uo.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("oss-reporter capture bypassed Law L9: %+v", uo)
	}
	// Choir Beat lineage: desk:oss-reporter is a child of the seeded beat.
	beatID := worldmachine.NewsroomBeatEntityID(ossreporter.ChoirBeatSlug)
	if _, exists := snap.Entities[beatID]; !exists {
		t.Fatalf("Choir Beat entity %q missing from snapshot", beatID)
	}
	desk, exists := snap.Entities[ossreporter.DeskID]
	if !exists {
		t.Fatalf("oss-reporter desk entity %q missing", ossreporter.DeskID)
	}
	if desk.ParentEntityID != beatID {
		t.Fatalf("oss-reporter parent = %q, want Choir Beat %q", desk.ParentEntityID, beatID)
	}
}

type fakeOSSRepoSourceAPI struct {
	mu    sync.Mutex
	calls []string
}

func (f *fakeOSSRepoSourceAPI) SourceAPI(_ context.Context, provider, endpoint string, params map[string]any) (json.RawMessage, error) {
	f.mu.Lock()
	f.calls = append(f.calls, provider+"."+endpoint)
	f.mu.Unlock()
	if provider != ossreporter.ProviderGitHubRepo {
		return nil, fmt.Errorf("unexpected provider %q", provider)
	}
	if params["repo"] != "choir-hip/go-choir" {
		return nil, fmt.Errorf("unexpected repo %v", params["repo"])
	}
	var body string
	switch endpoint {
	case "releases":
		body = `[{"id":1,"tag_name":"v1.0.0","name":"v1.0.0","html_url":"https://github.com/choir-hip/go-choir/releases/tag/v1.0.0","target_commitish":"abc123def456","published_at":"2026-12-19T00:00:00Z","created_at":"2026-12-19T00:00:00Z","body":"Release notes for Choir."}]`
	case "pulls":
		body = `[{"number":7,"title":"sparse beat graph","html_url":"https://github.com/choir-hip/go-choir/pull/7","state":"closed","merge_commit_sha":"merge1234567890","head":{"sha":"head1234567890"},"created_at":"2026-12-18T00:00:00Z","updated_at":"2026-12-19T01:00:00Z","merged_at":"2026-12-19T01:00:00Z","body":"Pull request body."}]`
	case "commits":
		body = `[{"sha":"0123456789abcdef0123456789abcdef01234567","html_url":"https://github.com/choir-hip/go-choir/commit/0123456789abcdef0123456789abcdef01234567","commit":{"message":"worldmachine: sparse beat graph\n\nDetails.","author":{"name":"Choir","date":"2026-12-19T02:00:00Z"}}}]`
	default:
		return nil, fmt.Errorf("unknown endpoint %q", endpoint)
	}
	return json.Marshal(gatewaySourceAPIEnvelope{
		Provider: provider, Endpoint: endpoint, UpstreamStatus: http.StatusOK, Body: json.RawMessage(body),
	})
}

type ossReporterTestSink struct {
	mu       sync.Mutex
	captured []sourcegraph.CapturedItem
}

func (s *ossReporterTestSink) WriteCaptures(_ context.Context, _, _ string, items []sourcegraph.CaptureItem) (sourcegraph.CaptureWriteResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out sourcegraph.CaptureWriteResult
	for _, item := range items {
		if len(item.Metadata) == 0 {
			return out, fmt.Errorf("capture %q lost metadata", item.Title)
		}
		id := fmt.Sprintf("choir.web_capture:oss-%d", len(s.captured)+1)
		cap := sourcegraph.CapturedItem{
			CaptureID: id, Title: item.Title, URL: item.URL, Summary: item.Summary, Outlet: item.Outlet,
			Metadata: item.Metadata,
		}
		if !item.Published.IsZero() {
			cap.PublishedAt = item.Published.UTC().Format(time.RFC3339)
		}
		s.captured = append(s.captured, cap)
		out.New++
		out.CaptureIDs = append(out.CaptureIDs, id)
		out.Captured = append(out.Captured, cap)
	}
	return out, nil
}

func (s *ossReporterTestSink) ReadCapture(context.Context, string, int, int) (json.RawMessage, error) {
	return nil, fmt.Errorf("not used")
}

func (s *ossReporterTestSink) ListCaptures(context.Context, string, string, int) ([]objectgraph.Object, error) {
	return nil, fmt.Errorf("not used")
}

func TestOSSReporterPollsThroughGenericSourceSchedule(t *testing.T) {
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-oss-schedule", rt.TextureComputerID()

	api := &fakeOSSRepoSourceAPI{}
	sink := &ossReporterTestSink{}
	reg, err := sources.DefaultRegistry()
	if err != nil {
		t.Fatal(err)
	}
	rt.researchDeps = &researchtools.Dependencies{Sources: &reg, Captures: sink, SourceAPI: api}
	var wakes []armedWake
	rt.SetScheduleActor(func(_ context.Context, _, _, toAgentID, kind, content, _, _ string, notBefore time.Time) error {
		wakes = append(wakes, armedWake{mailbox: toAgentID, kind: kind, content: content, notBefore: notBefore})
		return nil
	})
	const srcID = "github_repo:choir-hip/go-choir"
	sched, err := rt.StartSourceSchedule(ctx, owner, computer, srcID, time.Hour, 10)
	if err != nil {
		t.Fatalf("StartSourceSchedule(%s): %v", srcID, err)
	}
	if sched.State != "active" || len(wakes) != 1 {
		t.Fatalf("schedule = %+v wakes=%d", sched, len(wakes))
	}
	if err := rt.HandleSourcePollDue(ctx, owner, computer, wakes[0].content); err != nil {
		t.Fatalf("HandleSourcePollDue: %v", err)
	}
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatalf("FlushWMCaptureQueue: %v", err)
	}
	got, err := rt.store.GetSourceSchedule(ctx, owner, srcID)
	if err != nil {
		t.Fatalf("GetSourceSchedule: %v", err)
	}
	if got.Totals.Polls != 1 || got.Totals.Errors != 0 || got.Totals.New != 3 {
		t.Fatalf("poll usage = %+v, recent = %+v", got.Totals, got.Recent)
	}
	if len(api.calls) != 3 || api.calls[0] != "github_repo.releases" || api.calls[1] != "github_repo.pulls" || api.calls[2] != "github_repo.commits" {
		t.Fatalf("source api calls = %v", api.calls)
	}
	if len(sink.captured) != 3 {
		t.Fatalf("captured items = %d, want 3 (release, pull, commit)", len(sink.captured))
	}
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatalf("Snapshot: %v", err)
	}
	seenSHAs := map[string]bool{}
	for _, cap := range sink.captured {
		if cap.Metadata[ossreporter.MetadataEvidenceClass] != ossreporter.EvidenceClassPrimaryArtifact ||
			cap.Metadata[ossreporter.MetadataRepo] != "choir-hip/go-choir" ||
			strings.TrimSpace(cap.Metadata[ossreporter.MetadataSHA]) == "" {
			t.Fatalf("capture metadata = %+v, want primary_artifact + repo + sha", cap.Metadata)
		}
		seenSHAs[cap.Metadata[ossreporter.MetadataSHA]] = true
		if !strings.HasPrefix(cap.URL, "https://github.com/choir-hip/go-choir/") {
			t.Fatalf("capture URL = %q, want GitHub URL", cap.URL)
		}
		src, ok := snap.Sources[worldmachine.CaptureSourceID(cap.CaptureID)]
		if !ok {
			t.Fatalf("worldmachine source missing for capture %s", cap.CaptureID)
		}
		if src.BodyRef != cap.URL {
			t.Fatalf("body_ref = %q, want %q", src.BodyRef, cap.URL)
		}
		if src.SourceDeskID != ossreporter.DeskID || src.OriginPublisher != "" {
			t.Fatalf("source isolation wrong: desk=%q publisher=%q", src.SourceDeskID, src.OriginPublisher)
		}
		if src.Metadata[ossreporter.MetadataSHA] != cap.Metadata[ossreporter.MetadataSHA] {
			t.Fatalf("worldmachine metadata sha = %q, want %q", src.Metadata[ossreporter.MetadataSHA], cap.Metadata[ossreporter.MetadataSHA])
		}
	}
	if len(seenSHAs) < 2 {
		t.Fatalf("expected distinct commit SHAs across release/pull/commit captures, got %v", seenSHAs)
	}
	beatID := worldmachine.NewsroomBeatEntityID(ossreporter.ChoirBeatSlug)
	desk, ok := snap.Entities[ossreporter.DeskID]
	if !ok || desk.ParentEntityID != beatID {
		t.Fatalf("oss-reporter lineage = %+v ok=%v, want parent %q", desk, ok, beatID)
	}

	// An owner-configured repo not present in the embedded registry still
	// gets a synthetic generic-schedule source definition; the gateway
	// allowlist decides whether its polls are served.
	synth, err := rt.StartSourceSchedule(ctx, owner, computer, "github_repo:oss/tool", time.Hour, 10)
	if err != nil {
		t.Fatalf("StartSourceSchedule github_repo:oss/tool: %v", err)
	}
	if synth.FeedURL != "https://github.com/oss/tool" || synth.FeedKind != string(sources.SourceTypeGitHubRepo) {
		t.Fatalf("synthetic github_repo schedule = %+v", synth)
	}
}

func TestOSSReporterChoirSelfReportCannotCorroborateStory(t *testing.T) {
	// Conservative L9 default: oss-reporter captures and Choir Beat story
	// citations never bypass the >= 2 independent external outlets rule.
	rt, _ := testRuntime(t)
	ctx := context.Background()
	owner, computer := "owner-oss-publish", "comp-oss-publish"
	const repo = "choir-hip/go-choir"
	const sha = "abcdef0123456789abcdef0123456789abcdef01"
	gitURL := "https://github.com/" + repo + "/releases/tag/v2.0.0"
	rt.ingestCapturesWorldMachine(ctx, owner, computer, "github_repo:"+repo, []sourcegraph.CapturedItem{{
		CaptureID: "cap-oss-release-1",
		Title:     "Release v2.0.0",
		Summary:   "Release metadata for v2.0.0.",
		URL:       gitURL,
		Metadata: map[string]string{
			ossreporter.MetadataEvidenceClass: ossreporter.EvidenceClassPrimaryArtifact,
			ossreporter.MetadataRepo:          repo,
			ossreporter.MetadataSHA:           sha,
		},
	}})
	if err := rt.FlushWMCaptureQueue(ctx); err != nil {
		t.Fatal(err)
	}
	snap, err := rt.store.WorldMachine(owner, computer).Snapshot(wmKernelContext(ctx))
	if err != nil {
		t.Fatal(err)
	}
	src, ok := snap.Sources[worldmachine.CaptureSourceID("cap-oss-release-1")]
	if !ok {
		t.Fatal("capture source missing")
	}
	backing := snap.Backings[src.ID]
	uo := worldmachine.UnderlyingOutlets(snap, backing.EventID)
	if len(uo.Outlets) != 0 || uo.Corroborated(worldmachine.CorroborationMinOutlets) {
		t.Fatalf("oss-reporter primary artifact satisfied L9: %+v", uo)
	}
	// Ensure no story/publish event was opened by capture ingestion.
	for id := range snap.Events {
		if strings.HasPrefix(id, "wm:texture_rev:") || strings.HasPrefix(id, "ev:story") {
			t.Fatalf("capture ingestion unexpectedly opened story event %q", id)
		}
	}
}
