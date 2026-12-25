package agentcore

// Failure list for the desk egress of editorial images:
//  1. SearchImages in a research or Texture cell does not reach corpusd with
//     the run's own owner and computer; the result is not returned to the cell.
//  2. Texture's SelectStoryImage/RefuseStoryImage drops the host-bound owner,
//     computer or document, accepts a document named by the model, or is
//     served to a desk other than Texture.
//  3. The disclosure gate or run labels omit the new egress calls.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/modelpolicy"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/researchtools"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

func newImageEgressRuntime(t *testing.T, seen *[]map[string]any) *Runtime {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if seen != nil {
			*seen = append(*seen, body)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "action": body["action"], "path": r.URL.Path})
	}))
	t.Cleanup(srv.Close)
	return &Runtime{researchDeps: &researchtools.Dependencies{
		Captures: researchtools.NewCorpusdCaptureSink(srv.URL),
	}}
}

func TestResearchImageSearchEgressReachesCorpusdWithRunScope(t *testing.T) { // 1
	var seen []map[string]any
	rt := newImageEgressRuntime(t, &seen)
	exec := toolregistry.ExecutionContext{RunID: "run-r", OwnerID: "owner-paper", ComputerID: "computer-paper", ChannelID: "doc-r"}
	ctx := toolregistry.WithExecutionContext(context.Background(), exec)
	payload, _ := json.Marshal(yaegikernel.ImageSearchPayload{Query: "Harbor solar array", Entities: []string{"Harbor Authority"}, Limit: 5})
	out, err := rt.deskEgressRead(ctx, "research", exec, yaegikernel.ActionImageSearch, payload)
	if err != nil || len(seen) != 1 {
		t.Fatalf("image search egress: out=%s err=%v seen=%v", out, err, seen)
	}
	if seen[0]["owner_id"] != "owner-paper" || seen[0]["computer_id"] != "computer-paper" ||
		seen[0]["query"] != "Harbor solar array" || seen[0]["limit"] != float64(5) {
		t.Fatalf("forwarded image search: %v", seen[0])
	}
	if entities, _ := seen[0]["entities"].([]any); len(entities) != 1 || entities[0] != "Harbor Authority" {
		t.Fatalf("forwarded entities: %v", seen[0])
	}
}

func TestTextureStoryImageEgressBindsOwnerComputerAndDoc(t *testing.T) { // 2
	var seen []map[string]any
	rt := newImageEgressRuntime(t, &seen)
	exec := toolregistry.ExecutionContext{RunID: "run-t", OwnerID: "owner-paper", ComputerID: "computer-paper", ChannelID: "doc-story"}
	ctx := toolregistry.WithExecutionContext(context.Background(), exec)
	selectPayload, _ := json.Marshal(yaegikernel.SelectStoryImagePayload{
		CandidateID: "commons:File:Harbor.jpg", AltText: "The harbor solar array at dawn", Caption: "The harbor solar array", Label: "File photo",
	})
	if out, err := rt.deskEgressRead(ctx, "texture", exec, yaegikernel.ActionSelectStoryImage, selectPayload); err != nil || len(seen) != 1 {
		t.Fatalf("select egress: out=%s err=%v seen=%v", out, err, seen)
	}
	body := seen[0]
	if body["owner_id"] != "owner-paper" || body["computer_id"] != "computer-paper" || body["doc_id"] != "doc-story" ||
		body["action"] != "select" || body["candidate_id"] != "commons:File:Harbor.jpg" ||
		body["alt_text"] != "The harbor solar array at dawn" || body["caption"] != "The harbor solar array" || body["label"] != "File photo" {
		t.Fatalf("forwarded selection: %v", body)
	}
	refusePayload, _ := json.Marshal(yaegikernel.RefuseStoryImagePayload{Reason: "no candidate honestly fits"})
	if _, err := rt.deskEgressRead(ctx, "texture", exec, yaegikernel.ActionRefuseStoryImage, refusePayload); err != nil || len(seen) != 2 {
		t.Fatalf("refuse egress: err=%v seen=%v", err, seen)
	}
	if seen[1]["action"] != "refuse" || seen[1]["reason"] != "no candidate honestly fits" || seen[1]["doc_id"] != "doc-story" {
		t.Fatalf("forwarded refusal: %v", seen[1])
	}
	// Another desk cannot choose images even if it could forge a frame.
	if _, err := rt.deskEgressRead(ctx, "research", exec, yaegikernel.ActionSelectStoryImage, selectPayload); err == nil {
		t.Fatal("research desk was served SelectStoryImage")
	}
	if len(seen) != 2 {
		t.Fatalf("refused desk reached corpusd: %v", seen)
	}
	// A Texture cell whose execution context names no document cannot choose one.
	noDoc := toolregistry.ExecutionContext{RunID: "run-t2", OwnerID: "owner-paper", ComputerID: "computer-paper"}
	if _, err := rt.deskEgressRead(toolregistry.WithExecutionContext(context.Background(), noDoc), "texture", noDoc, yaegikernel.ActionSelectStoryImage, selectPayload); err == nil {
		t.Fatal("a cell naming no document chose an image")
	}
}

func TestEditorialImageEgressIsGatedAndLabelled(t *testing.T) { // 3
	for _, action := range []yaegikernel.BrokerAction{
		yaegikernel.ActionImageSearch, yaegikernel.ActionViewImage, yaegikernel.ActionSelectStoryImage, yaegikernel.ActionRefuseStoryImage,
	} {
		_, _, gated := egressDisclosure(action, json.RawMessage(`{}`))
		if gated != yaegikernel.DisclosureSinkActions[action] || !gated {
			t.Errorf("%s: gate sink %v, frame loop %v", action, gated, yaegikernel.DisclosureSinkActions[action])
		}
	}
	for _, action := range []yaegikernel.BrokerAction{yaegikernel.ActionImageSearch, yaegikernel.ActionViewImage, yaegikernel.ActionSelectStoryImage} {
		labels, reads := egressReadLabels(action, nil, nil)
		if !reads || !labels.Has(types.LabelWorldUntrusted) {
			t.Errorf("%s: labels %v reads %v, want world untrusted", action, labels, reads)
		}
	}
}

func tinyEditorialPNG(t *testing.T) ([]byte, string) {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 2, 2))
	img.Set(0, 0, color.RGBA{R: 10, G: 80, B: 160, A: 255})
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	raw := buf.Bytes()
	return raw, base64.StdEncoding.EncodeToString(raw)
}

func TestViewImageEgressStoresBlobsQueuesTurnsEnforcesGrantCapIdempotenceAndPolicy(t *testing.T) {
	pngBytes, pngB64 := tinyEditorialPNG(t)
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.URL.Path != "/internal/platform/images/view" {
			http.NotFound(w, r)
			return
		}
		_ = json.NewEncoder(w).Encode(researchtools.ImageViewResult{
			Items: []researchtools.ImageViewItem{
				{
					CandidateID:   "img-harbor",
					CorpusImageID: "img-harbor",
					Title:         strings.Repeat("Harbor ", 60),
					Alt:           "Harbor solar array",
					Width:         2,
					Height:        2,
					Rights:        "cc-by",
					License:       "CC BY 4.0",
					Attribution:   "Jane / CC BY 4.0",
					MIMEType:      "image/png",
					DataBase64:    pngB64,
				},
				{
					CandidateID:   "img-corrupt",
					CorpusImageID: "img-corrupt",
					Rights:        "cc0",
					Attribution:   "Jane",
					MIMEType:      "image/png",
					DataBase64:    "!!!not-base64!!!",
				},
			},
		})
	}))
	t.Cleanup(srv.Close)

	rt, _ := testRuntime(t)
	rt.cfg.StorePath = filepath.Join(t.TempDir(), "runtime.db")
	rt.researchDeps = &researchtools.Dependencies{Captures: researchtools.NewCorpusdCaptureSink(srv.URL)}
	// Default policy leads with text-only iceman and falls back to vision nemotron.
	rt.modelPolicy = modelpolicy.NewManager(modelpolicy.ManagerConfig{})

	exec := func(runID string) toolregistry.ExecutionContext {
		return toolregistry.ExecutionContext{RunID: runID, OwnerID: "owner-paper", ComputerID: "computer-paper", ChannelID: "doc-img"}
	}
	payload, _ := json.Marshal(yaegikernel.ViewImagePayload{CandidateIDs: []string{"img-harbor", "img-corrupt"}})

	// Disallowed desks and research children are refused without hitting corpusd.
	for _, role := range []string{"engineering", "mail", "research-web", "research-texture"} {
		e := exec("run-deny-" + role)
		if _, err := rt.deskEgressRead(toolregistry.WithExecutionContext(context.Background(), e), role, e, yaegikernel.ActionViewImage, payload); err == nil {
			t.Fatalf("desk %q was allowed to invoke ActionViewImage", role)
		}
	}
	// Raw count bounds enforced before deduplication.
	for _, bad := range [][]string{
		{},
		{"a", "a", "a", "a", "a", "a", "a"},
	} {
		bp, _ := json.Marshal(yaegikernel.ViewImagePayload{CandidateIDs: bad})
		e := exec("run-bad-len")
		if _, err := rt.deskEgressRead(toolregistry.WithExecutionContext(context.Background(), e), "research", e, yaegikernel.ActionViewImage, bp); err == nil {
			t.Fatalf("candidate_ids=%v should have been refused", bad)
		}
	}
	if calls.Load() != 0 {
		t.Fatalf("denied/invalid calls reached corpusd: %d", calls.Load())
	}

	// Research and Texture succeed: bytes stored in imageStore, zero raw base64
	// in tool output, corrupt base64 reported in errors, injected turns carry
	// artifact_ref and untrusted-content instruction with bounded labels.
	for _, tc := range []struct {
		role    string
		profile string
		runID   string
	}{
		{"research", agentprofile.Research, "run-img-research"},
		{"texture", agentprofile.Texture, "run-img-texture"},
	} {
		e := exec(tc.runID)
		out, err := rt.deskEgressRead(toolregistry.WithExecutionContext(context.Background(), e), tc.role, e, yaegikernel.ActionViewImage, payload)
		if err != nil {
			t.Fatalf("%s ViewImage failed: %v", tc.role, err)
		}
		if strings.Contains(string(out), pngB64) {
			t.Fatalf("%s tool output leaked raw base64 bytes", tc.role)
		}
		var parsed struct {
			Viewed       []viewedEditorialImage         `json:"viewed"`
			Errors       []researchtools.ImageViewError `json:"errors"`
			ImagesQueued bool                           `json:"images_queued"`
			Note         string                         `json:"note"`
		}
		if err := json.Unmarshal(out, &parsed); err != nil {
			t.Fatalf("%s decode response: %v", tc.role, err)
		}
		if !parsed.ImagesQueued || len(parsed.Viewed) != 1 || len(parsed.Errors) != 1 {
			t.Fatalf("%s unexpected response: %+v", tc.role, parsed)
		}
		gotBytes, mime, err := rt.imageStore().Get(parsed.Viewed[0].ArtifactRef)
		if err != nil || !bytes.Equal(gotBytes, pngBytes) || mime != "image/png" {
			t.Fatalf("%s imageStore mismatch: err=%v mime=%q", tc.role, err, mime)
		}
		turns, err := rt.shotImageInjector(&types.RunRecord{RunID: tc.runID, AgentProfile: tc.profile})(false)
		if err != nil || len(turns) != 1 {
			t.Fatalf("%s injector returned %d turns, err=%v", tc.role, len(turns), err)
		}
		turnStr := string(turns[0])
		if !strings.Contains(turnStr, `"kind":"artifact_ref"`) || !strings.Contains(turnStr, parsed.Viewed[0].ArtifactRef) {
			t.Fatalf("%s turn missing artifact_ref: %s", tc.role, turnStr)
		}
		if !strings.Contains(turnStr, "untrusted world content") || strings.Contains(turnStr, strings.Repeat("Harbor ", 40)) {
			t.Fatalf("%s turn missing untrusted warning or unbounded metadata: %s", tc.role, turnStr)
		}
		// FM14 idempotence: once the turn is in run memory, calling ViewImage
		// again does not enqueue a duplicate user turn.
		if _, err := rt.store.AppendRunMemoryEntry(context.Background(), types.RunMemoryEntry{
			RunID: tc.runID, OwnerID: e.OwnerID, Kind: types.RunMemoryEntryMessage, Role: "user", Message: turns[0],
		}); err != nil {
			t.Fatal(err)
		}
		if _, err := rt.deskEgressRead(toolregistry.WithExecutionContext(context.Background(), e), tc.role, e, yaegikernel.ActionViewImage, payload); err != nil {
			t.Fatalf("%s repeat ViewImage failed: %v", tc.role, err)
		}
		if dupTurns, _ := rt.shotImageInjector(&types.RunRecord{RunID: tc.runID, AgentProfile: tc.profile})(false); len(dupTurns) != 0 {
			t.Fatalf("%s duplicate turn enqueued for already-seen image: %d", tc.role, len(dupTurns))
		}
	}

	// Unauthorized desks never receive an injector.
	for _, profile := range []string{agentprofile.Engineering, agentprofile.Mail} {
		if inj := rt.shotImageInjector(&types.RunRecord{RunID: "r", AgentProfile: profile}); inj != nil {
			t.Fatalf("unexpected image injector for profile %q", profile)
		}
	}

	// Request cap (provider.MaxImagesPerRequest = 20): a run already holding 20
	// image blocks refuses enqueueing another image.
	capExec := exec("run-img-cap")
	capMsg := shotImagesMessage(shotJobRecord{JobID: "cap", OperationID: "op", shotJobResult: shotJobResult{Screens: screensOf("f", provider.MaxImagesPerRequest, 0)}})
	if _, err := rt.store.AppendRunMemoryEntry(context.Background(), types.RunMemoryEntry{
		RunID: capExec.RunID, OwnerID: capExec.OwnerID, Kind: types.RunMemoryEntryMessage, Role: "user", Message: capMsg,
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := rt.deskEgressRead(toolregistry.WithExecutionContext(context.Background(), capExec), "research", capExec, yaegikernel.ActionViewImage, payload); err == nil || !strings.Contains(err.Error(), "request cap") {
		t.Fatalf("over-cap ViewImage = %v, want request cap refusal", err)
	}

	// Text-only policy pinned on roles.research WITH the normal untouched
	// pool:default (which still carries vision models in ContinuationChain):
	// PoolChain excludes continuation, so ViewImage returns images_queued=false
	// with note and makes 0 corpusd calls instead of crashing toolloop.go.
	policyPath := filepath.Join(t.TempDir(), "text-only.toml")
	policyTOML := "# owner-edited\n[defaults]\nmodel = \"pool:default\"\n\n[roles.research]\nprovider = \"opencode-go\"\nmodel = \"iceman-contributor-free\"\n"
	if err := os.WriteFile(policyPath, []byte(policyTOML), 0o644); err != nil {
		t.Fatal(err)
	}
	rtTextOnly := &Runtime{
		cfg:          rt.cfg,
		store:        rt.store,
		researchDeps: rt.researchDeps,
		modelPolicy:  modelpolicy.NewManager(modelpolicy.ManagerConfig{PolicyPath: policyPath}),
	}
	assertNoQueue := func(name string, runtime *Runtime, e toolregistry.ExecutionContext) {
		t.Helper()
		before := calls.Load()
		out, err := runtime.deskEgressRead(toolregistry.WithExecutionContext(context.Background(), e), "research", e, yaegikernel.ActionViewImage, payload)
		if err != nil {
			t.Fatalf("%s ViewImage failed: %v", name, err)
		}
		var res struct {
			ImagesQueued bool   `json:"images_queued"`
			Note         string `json:"note"`
		}
		if err := json.Unmarshal(out, &res); err != nil {
			t.Fatal(err)
		}
		if res.ImagesQueued || res.Note == "" {
			t.Fatalf("%s expected images_queued=false and note, got %+v", name, res)
		}
		if calls.Load() != before {
			t.Fatalf("%s called corpusd: before=%d after=%d", name, before, calls.Load())
		}
	}
	assertNoQueue("pinned text-only role with untouched pool:default", rtTextOnly, exec("run-img-textonly-pin"))

	// Stamped RunRecord pinned to text-only iceman with no llm_fallbacks
	// refuses gracefully even when Runtime.modelPolicy uses pool:default.
	stampedExec := exec("run-img-stamped-textonly")
	stampedExec.RunRecord = &types.RunRecord{
		RunID:        stampedExec.RunID,
		OwnerID:      stampedExec.OwnerID,
		ComputerID:   stampedExec.ComputerID,
		AgentProfile: agentprofile.Research,
		Metadata: map[string]any{
			"llm_provider": "opencode-go",
			"llm_model":    "iceman-contributor-free",
		},
	}
	assertNoQueue("stamped text-only RunRecord without fallbacks", rt, stampedExec)

	// Nil modelPolicy with unstamped RunRecord refuses gracefully (0 calls).
	rtNilPolicy := &Runtime{cfg: rt.cfg, store: rt.store, researchDeps: rt.researchDeps}
	assertNoQueue("nil modelPolicy", rtNilPolicy, exec("run-img-nil-policy"))
}
