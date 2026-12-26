package store

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func desktopWindowState(ownerID, desktopID, windowID string, x int) types.DesktopState {
	now := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	return types.DesktopState{
		OwnerID:   ownerID,
		DesktopID: desktopID,
		Windows: []types.WindowState{{
			WindowID: windowID,
			AppID:    "texture",
			Title:    windowID,
			Geometry: types.WindowGeometry{X: x, Y: 20, Width: 500, Height: 400},
			Mode:     types.WindowNormal,
			ZIndex:   1,
		}},
		ActiveWindowID: windowID,
		UpdatedAt:      now,
	}
}

func driverSession(id string) types.DesktopSessionContext {
	return types.DesktopSessionContext{
		SessionID:   id,
		IsDriver:    true,
		DriverUntil: time.Date(2026, 12, 26, 10, 1, 0, 0, time.UTC),
		UpdatedAt:   time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
	}
}

func passiveSession(id string) types.DesktopSessionContext {
	return types.DesktopSessionContext{
		SessionID: id,
		IsDriver:  false,
		UpdatedAt: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
	}
}

func getDesktopStateAndToken(t *testing.T, s *Store, ownerID, desktopID, sessionID string) (types.DesktopState, string) {
	t.Helper()
	state, token, err := s.GetDesktopStateForSessionRevision(context.Background(), ownerID, desktopID, sessionID)
	if err != nil {
		t.Fatalf("get desktop state/token: %v", err)
	}
	if !strings.HasPrefix(token, "sha256:") || len(token) != len("sha256:")+64 {
		t.Fatalf("token = %q, want sha256:<64 hex>", token)
	}
	return state, token
}

func openProjectStoreNamed(t *testing.T, name string) *Store {
	t.Helper()
	path := filepath.Join(t.TempDir(), name+".db")
	s, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func bindDesktopReplayTape(t *testing.T, live *Store, computerID string) *computerevent.ComputerEventAppender {
	t.Helper()
	genesis := prepareGenesisRequest(t, live, computerID, "genesis-desktop-r9-"+computerID)
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer := computerevent.SigningKey{SignerRef: computerevent.SignerRef{SignerDomain: "platform-control", KeyID: "test"}, PrivateKey: privateKey}
	cas := &tapeRecorder{liveTapeCAS: liveTapeCAS{signer: signer, projection: live}}
	cas.events = append(cas.events, genesis)
	reader := computerevent.NewMemoryArtifactReader()
	appender, err := computerevent.NewComputerEventAppender(
		computerID,
		payloadKeepingPinner{liveTapePinner{signer: signer}, reader},
		live,
		cas,
		liveTapeVerifier{},
	)
	if err != nil {
		t.Fatal(err)
	}
	appender.SetPayloadResolver(reader, nil)
	if err := live.BindProjectionTape(computerID, appender); err != nil {
		t.Fatal(err)
	}
	return appender
}

type desktopSealedPinner struct {
	liveTapePinner
	reader *computerevent.MemoryArtifactReader
}

func (p desktopSealedPinner) PreparePrivatePayload(_ context.Context, cipher *computerevent.PrivateArtifactCipher, computerID, eventID, mediaType string, plaintext []byte) ([]byte, computerevent.PrivateArtifactMetadata, error) {
	return cipher.Encrypt(context.Background(), computerID, eventID, mediaType, "private", plaintext)
}

func (p desktopSealedPinner) PinPrivatePayload(ctx context.Context, _ *computerevent.PrivateArtifactCipher, computerID, eventID string, envelope []byte, intent string) (computerevent.PinResult, error) {
	p.reader.Put(envelope)
	return p.liveTapePinner.PinNonPrivatePayload(ctx, computerID, envelope, computerevent.PrivateArtifactMediaType, "private", intent)
}

func bindDesktopSealedReplayTape(t *testing.T, live *Store, computerID string) (*computerevent.ComputerEventAppender, *tapeRecorder) {
	t.Helper()
	genesis := prepareGenesisRequest(t, live, computerID, "genesis-desktop-r9-sealed-"+computerID)
	_, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer := computerevent.SigningKey{SignerRef: computerevent.SignerRef{SignerDomain: "platform-control", KeyID: "test"}, PrivateKey: privateKey}
	cas := &tapeRecorder{liveTapeCAS: liveTapeCAS{signer: signer, projection: live}}
	cas.events = append(cas.events, genesis)
	cipher, err := computerevent.NewPrivateArtifactCipher(computerID, make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	reader := computerevent.NewMemoryArtifactReader()
	appender, err := computerevent.NewComputerEventAppender(
		computerID,
		desktopSealedPinner{liveTapePinner: liveTapePinner{signer: signer}, reader: reader},
		live,
		cas,
		liveTapeVerifier{},
	)
	if err != nil {
		t.Fatal(err)
	}
	appender.SetPayloadResolver(reader, cipher)
	if err := live.BindProjectionTape(computerID, appender); err != nil {
		t.Fatal(err)
	}
	if err := live.SetProjectionSealer(cipher); err != nil {
		t.Fatal(err)
	}
	return appender, cas
}

func TestDesktopConditionalDirectTokensPassiveABAAndScope(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	defer func() { _ = db.Close() }()

	// Absent state token is deterministic; absent -> empty is a canonical write that changes the full-domain token.
	_, absentToken := getDesktopStateAndToken(t, db, "owner-empty", types.PrimaryDesktopID, "tab-e")
	_, absentTokenAgain := getDesktopStateAndToken(t, db, "owner-empty", types.PrimaryDesktopID, "tab-e")
	if absentToken != absentTokenAgain {
		t.Fatalf("absent token not deterministic: %s vs %s", absentToken, absentTokenAgain)
	}
	empty := types.DesktopState{
		OwnerID: "owner-empty", DesktopID: types.PrimaryDesktopID,
		Windows: []types.WindowState{}, ActiveWindowID: "",
		UpdatedAt: time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC),
	}
	emptyToken, err := db.SaveDesktopStateForSessionIfRevision(ctx, empty, driverSession("tab-e"), &absentToken)
	if err != nil || emptyToken == absentToken {
		t.Fatalf("absent->empty save token=%q err=%v (absent %q), want changed token", emptyToken, err, absentToken)
	}
	if _, err := db.SaveDesktopStateForSessionIfRevision(ctx, empty, driverSession("tab-e2"), &absentToken); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("second absent-token empty write err=%v, want conflict", err)
	}
	if _, ok := db.desktopSessionPresence("owner-empty", types.PrimaryDesktopID, "tab-e2"); ok {
		t.Fatal("conflicting empty write mutated presence")
	}

	// Initial creation + stale conflict + no-op visible content still changes token/timestamp.
	_, tok0 := getDesktopStateAndToken(t, db, "owner-1", types.PrimaryDesktopID, "tab-a")
	first := desktopWindowState("owner-1", types.PrimaryDesktopID, "win-a", 10)
	tok1, err := db.SaveDesktopStateForSessionIfRevision(ctx, first, driverSession("tab-a"), &tok0)
	if err != nil || tok1 == tok0 {
		t.Fatalf("initial create token=%q err=%v, want changed", tok1, err)
	}
	if _, err := db.SaveDesktopStateForSessionIfRevision(ctx, desktopWindowState("owner-1", types.PrimaryDesktopID, "win-stale", 99), driverSession("tab-stale"), &tok0); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("stale driver save err=%v, want conflict", err)
	}
	if _, ok := db.desktopSessionPresence("owner-1", types.PrimaryDesktopID, "tab-stale"); ok {
		t.Fatal("conflicting save mutated presence")
	}
	got, tokGot := getDesktopStateAndToken(t, db, "owner-1", types.PrimaryDesktopID, "tab-a")
	if tokGot != tok1 || len(got.Windows) != 1 || got.Windows[0].WindowID != "win-a" {
		t.Fatalf("state changed on conflict: token=%q windows=%+v", tokGot, got.Windows)
	}
	// No-op visible content is still an accepted canonical write with a strict new timestamp/token.
	tokNoop, err := db.SaveDesktopStateForSessionIfRevision(ctx, first, driverSession("tab-a"), &tok1)
	if err != nil || tokNoop == tok1 {
		t.Fatalf("no-op visible content save token=%q err=%v, want changed token", tokNoop, err)
	}
	if _, err := db.SaveDesktopStateForSessionIfRevision(ctx, first, driverSession("tab-noop-stale"), &tok1); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("second no-op same-token save err=%v, want conflict", err)
	}
	if _, ok := db.desktopSessionPresence("owner-1", types.PrimaryDesktopID, "tab-noop-stale"); ok {
		t.Fatal("conflicting no-op save mutated presence")
	}

	// ABA: A -> B -> A gives a new token because timestamps advanced; old A token conflicts.
	stateB := desktopWindowState("owner-1", types.PrimaryDesktopID, "win-b", 20)
	tokB, err := db.SaveDesktopStateForSessionIfRevision(ctx, stateB, driverSession("tab-a"), &tokNoop)
	if err != nil || tokB == tokNoop {
		t.Fatalf("A->B save token=%q err=%v", tokB, err)
	}
	tokA2, err := db.SaveDesktopStateForSessionIfRevision(ctx, first, driverSession("tab-a"), &tokB)
	if err != nil || tokA2 == tok0 || tokA2 == tokNoop {
		t.Fatalf("B->A save token=%q err=%v; ABA token must differ from old A %q", tokA2, err, tok0)
	}
	if _, err := db.SaveDesktopStateForSessionIfRevision(ctx, stateB, driverSession("tab-aba-stale"), &tok0); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("stale old-A token after ABA err=%v, want conflict", err)
	}

	// Passive session checks token, only upserts presence, returns current token unchanged, no state write.
	passive := desktopWindowState("owner-1", types.PrimaryDesktopID, "win-passive", 55)
	passiveToken, err := db.SaveDesktopStateForSessionIfRevision(ctx, passive, passiveSession("passive-ok"), &tokA2)
	if err != nil || passiveToken != tokA2 {
		t.Fatalf("passive save token=%q err=%v, want current %q", passiveToken, err, tokA2)
	}
	if _, ok := db.desktopSessionPresence("owner-1", types.PrimaryDesktopID, "passive-ok"); !ok {
		t.Fatal("passive save did not upsert presence")
	}
	afterPassive, tokAfterPassive := getDesktopStateAndToken(t, db, "owner-1", types.PrimaryDesktopID, "tab-a")
	if tokAfterPassive != tokA2 || len(afterPassive.Windows) != 1 || afterPassive.Windows[0].WindowID != "win-a" {
		t.Fatalf("passive save changed shared state/token: %q windows=%+v", tokAfterPassive, afterPassive.Windows)
	}
	if _, err := db.SaveDesktopStateForSessionIfRevision(ctx, passive, passiveSession("passive-stale"), &tok0); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("stale passive save err=%v, want conflict", err)
	}
	if _, ok := db.desktopSessionPresence("owner-1", types.PrimaryDesktopID, "passive-stale"); ok {
		t.Fatal("conflicting passive save mutated presence")
	}

	// Scope isolation: owner and desktop tokens are independent.
	for _, tc := range []struct{ owner, desktop string }{
		{"owner-2", types.PrimaryDesktopID},
		{"owner-1", "branch-a"},
	} {
		_, base := getDesktopStateAndToken(t, db, tc.owner, tc.desktop, "tab-other")
		st := desktopWindowState(tc.owner, tc.desktop, "win-scope", 30)
		next, err := db.SaveDesktopStateForSessionIfRevision(ctx, st, driverSession("tab-other"), &base)
		if err != nil || next == base {
			t.Fatalf("scope %s/%s save token=%q err=%v", tc.owner, tc.desktop, next, err)
		}
	}
	_, tokOwner1Again := getDesktopStateAndToken(t, db, "owner-1", types.PrimaryDesktopID, "tab-a")
	if tokOwner1Again != tokA2 {
		t.Fatalf("other-scope writes changed owner-1 primary token: %q -> %q", tokA2, tokOwner1Again)
	}
}

func TestDesktopTokenStableAcrossInsertionOrderAndCanonicalJSON(t *testing.T) {
	ctx := context.Background()
	seed := func(order []int, windowsJSON string) string {
		s := openTestStore(t)
		defer func() { _ = s.Close() }()
		rows := []string{
			`INSERT INTO desktop_workspaces (owner_id, computer_id, desktop_id, windows_json, active_window, updated_at)
			 VALUES ('owner-1', '', 'primary', ?, '', '2026-12-26T10:00:00Z')`,
			`INSERT INTO desktop_app_instances (owner_id, computer_id, desktop_id, app_instance_id, app_id, title, app_context_json,
			   lifecycle, shared_stack_rank, last_used_at, created_by_session_id, created_at, updated_at)
			 VALUES ('owner-1', '', 'primary', 'win-a', 'texture', 'A', '{"z":1,"a":2}', 'open', 1, '2026-12-26T10:00:00Z', 's', '2026-12-26T10:00:00Z', '2026-12-26T10:00:00Z')`,
			`INSERT INTO desktop_app_instances (owner_id, computer_id, desktop_id, app_instance_id, app_id, title, app_context_json,
			   lifecycle, shared_stack_rank, last_used_at, created_by_session_id, created_at, updated_at)
			 VALUES ('owner-1', '', 'primary', 'win-b', 'texture', 'B', '{"b":1,"a":2}', 'open', 2, '2026-12-26T10:00:01Z', 's', '2026-12-26T10:00:01Z', '2026-12-26T10:00:01Z')`,
			`INSERT INTO desktop_window_placements (owner_id, computer_id, desktop_id, session_id, app_instance_id,
			   x, y, width, height, mode, local_z_index, local_focused, restored_geometry_json, updated_at)
			 VALUES ('owner-1', '', 'primary', 'sess-b', 'win-a', 1, 2, 300, 200, 'normal', 1, 1, '{"x":1,"y":2,"width":3,"height":4}', '2026-12-26T10:00:02Z')`,
			`INSERT INTO desktop_window_placements (owner_id, computer_id, desktop_id, session_id, app_instance_id,
			   x, y, width, height, mode, local_z_index, local_focused, restored_geometry_json, updated_at)
			 VALUES ('owner-1', '', 'primary', 'sess-a', 'win-b', 3, 4, 500, 400, 'normal', 2, 0, '', '2026-12-26T10:00:03Z')`,
			`INSERT INTO desktop_sessions (owner_id, computer_id, desktop_id, session_id, device_id, viewport_profile,
			   visibility_state, last_input_at, driver_until, created_at, updated_at)
			 VALUES ('owner-1', '', 'primary', 'sess-b', 'd2', 'wide', 'visible', '2026-12-26T10:00:04Z', NULL, '2026-12-26T10:00:04Z', '2026-12-26T10:00:04Z')`,
			`INSERT INTO desktop_sessions (owner_id, computer_id, desktop_id, session_id, device_id, viewport_profile,
			   visibility_state, last_input_at, driver_until, created_at, updated_at)
			 VALUES ('owner-1', '', 'primary', 'sess-a', 'd1', 'wide', 'visible', NULL, NULL, '2026-12-26T10:00:05Z', '2026-12-26T10:00:05Z')`,
		}
		if len(order) > 1 {
			// first row has the windows JSON parameter
			if _, err := s.db.ExecContext(ctx, rows[0], windowsJSON); err != nil {
				t.Fatal(err)
			}
			for _, i := range order[1:] {
				if _, err := s.db.ExecContext(ctx, rows[i]); err != nil {
					t.Fatal(err)
				}
			}
		}
		_, token := getDesktopStateAndToken(t, s, "owner-1", types.PrimaryDesktopID, "sess-a")
		return token
	}
	t1 := seed([]int{0, 1, 2, 3, 4, 5, 6}, `[{"window_id":"win-a","app_id":"texture","title":"A","geometry":{"width":500,"x":10,"height":400,"y":20},"mode":"normal","z_index":1}]`)
	t2 := seed([]int{0, 6, 5, 2, 4, 1, 3}, `[{"z_index":1,"mode":"normal","geometry":{"y":20,"x":10,"height":400,"width":500},"title":"A","app_id":"texture","window_id":"win-a"}]`)
	if t1 != t2 {
		t.Fatalf("canonicalization/order changed token: %s vs %s", t1, t2)
	}
}

func TestDesktopConditionalConcurrentSameTokenDirect(t *testing.T) {
	ctx := context.Background()
	db := openTestStore(t)
	defer func() { _ = db.Close() }()
	_, tok0 := getDesktopStateAndToken(t, db, "owner-race", types.PrimaryDesktopID, "contender-a")

	ready := make(chan struct{}, 2)
	release := make(chan struct{})
	desktopSaveAfterPrecheckHook = func() {
		ready <- struct{}{}
		<-release
	}
	defer func() { desktopSaveAfterPrecheckHook = nil }()

	type result struct {
		token string
		err   error
	}
	results := make(chan result, 2)
	states := []types.DesktopState{
		desktopWindowState("owner-race", types.PrimaryDesktopID, "win-contender-a", 10),
		desktopWindowState("owner-race", types.PrimaryDesktopID, "win-contender-b", 20),
	}
	sessions := []string{"contender-a", "contender-b"}
	for i := range states {
		go func(i int) {
			token, err := db.SaveDesktopStateForSessionIfRevision(ctx, states[i], driverSession(sessions[i]), &tok0)
			results <- result{token: token, err: err}
		}(i)
	}
	for i := 0; i < 2; i++ {
		select {
		case <-ready:
		case <-time.After(5 * time.Second):
			t.Fatal("writer did not reach preliminary token precheck")
		}
	}
	close(release)
	accepted, conflicted := 0, 0
	winner := -1
	for i := 0; i < 2; i++ {
		res := <-results
		switch {
		case res.err == nil && res.token != "" && res.token != tok0:
			accepted++
		case errors.Is(res.err, ErrDesktopStateConflict):
			conflicted++
		default:
			t.Fatalf("unexpected concurrent save result token=%q err=%v", res.token, res.err)
		}
	}
	_ = winner
	if accepted != 1 || conflicted != 1 {
		t.Fatalf("concurrent same-token direct writers accepted=%d conflicted=%d, want 1 and 1", accepted, conflicted)
	}
	got, token := getDesktopStateAndToken(t, db, "owner-race", types.PrimaryDesktopID, "contender-a")
	if token == tok0 || len(got.Windows) != 1 {
		t.Fatalf("post-race state token=%q windows=%+v", token, got.Windows)
	}
	assertCount(t, db, `SELECT COUNT(*) FROM desktop_workspaces WHERE owner_id='owner-race' AND desktop_id='primary'`, 1)
	assertCount(t, db, `SELECT COUNT(*) FROM desktop_app_instances WHERE owner_id='owner-race' AND desktop_id='primary'`, 1)
	present := 0
	for _, sid := range sessions {
		if _, ok := db.desktopSessionPresence("owner-race", types.PrimaryDesktopID, sid); ok {
			present++
		}
	}
	if present != 1 {
		t.Fatalf("presence rows after race=%d, want only accepted writer", present)
	}
}

func TestDesktopConditionalProjectionTapeUnconditionalReplayAndRestart(t *testing.T) {
	ctx := context.Background()
	live := openProjectStore(t)
	computerID := "computer-desktop-r9"
	appender := bindDesktopReplayTape(t, live, computerID)
	headSeq := func() uint64 {
		t.Helper()
		head, err := live.Head(ctx, computerID)
		if err != nil || head == nil {
			t.Fatalf("head: %v %#v", err, head)
		}
		return head.Sequence
	}

	_, tok0 := getDesktopStateAndToken(t, live, "owner-1", types.PrimaryDesktopID, "browser-a")
	initialSeq := headSeq()
	first := desktopWindowState("owner-1", types.PrimaryDesktopID, "win-live-a", 11)
	tok1, err := live.SaveDesktopStateForSessionIfRevision(ctx, first, driverSession("browser-a"), &tok0)
	if err != nil || tok1 == tok0 {
		t.Fatalf("bound initial save token=%q err=%v, want changed", tok1, err)
	}
	if got := headSeq(); got != initialSeq+1 {
		t.Fatalf("head moved %d -> %d on one driver save, want +1", initialSeq, got)
	}
	seqBeforeStale := headSeq()
	if _, err := live.SaveDesktopStateForSessionIfRevision(ctx, desktopWindowState("owner-1", types.PrimaryDesktopID, "win-stale", 77), driverSession("browser-stale"), &tok0); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("bound stale save err=%v, want conflict", err)
	}
	if got := headSeq(); got != seqBeforeStale {
		t.Fatalf("stale save moved head %d -> %d", seqBeforeStale, got)
	}
	if _, ok := live.desktopSessionPresence("owner-1", types.PrimaryDesktopID, "browser-stale"); ok {
		t.Fatal("stale bound save mutated presence")
	}
	gotState, tokGot := getDesktopStateAndToken(t, live, "owner-1", types.PrimaryDesktopID, "browser-a")
	if tokGot != tok1 || len(gotState.Windows) != 1 || gotState.Windows[0].WindowID != "win-live-a" {
		t.Fatalf("state after stale bound save token=%q windows=%+v", tokGot, gotState.Windows)
	}

	// No-op visible content: accepted write still appends one canonical event, advances timestamp/token; second conflicts.
	tokNoop, err := live.SaveDesktopStateForSessionIfRevision(ctx, first, driverSession("browser-b"), &tok1)
	if err != nil || tokNoop == tok1 {
		t.Fatalf("bound no-op save token=%q err=%v, want changed", tokNoop, err)
	}
	if got := headSeq(); got != seqBeforeStale+1 {
		t.Fatalf("head after no-op save = %d, want %d", got, seqBeforeStale+1)
	}
	if _, err := live.SaveDesktopStateForSessionIfRevision(ctx, first, driverSession("browser-noop-stale"), &tok1); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("second no-op same-token save err=%v, want conflict", err)
	}

	// Passive bound session: matching token only upserts presence and returns current token; stale conflicts without presence.
	passiveState := desktopWindowState("owner-1", types.PrimaryDesktopID, "win-passive-bound", 66)
	passiveToken, err := live.SaveDesktopStateForSessionIfRevision(ctx, passiveState, passiveSession("browser-passive"), &tokNoop)
	if err != nil || passiveToken != tokNoop {
		t.Fatalf("bound passive matching save token=%q err=%v, want current %q", passiveToken, err, tokNoop)
	}
	if _, ok := live.desktopSessionPresence("owner-1", types.PrimaryDesktopID, "browser-passive"); !ok {
		t.Fatal("bound passive matching save did not upsert presence")
	}
	passiveAfter, passiveAfterToken := getDesktopStateAndToken(t, live, "owner-1", types.PrimaryDesktopID, "browser-passive")
	if passiveAfterToken != tokNoop || len(passiveAfter.Windows) != 1 || passiveAfter.Windows[0].WindowID != "win-live-a" {
		t.Fatalf("bound passive save changed state token=%q windows=%+v", passiveAfterToken, passiveAfter.Windows)
	}
	if _, err := live.SaveDesktopStateForSessionIfRevision(ctx, passiveState, passiveSession("browser-passive-stale"), &tok1); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("bound passive stale save err=%v, want conflict", err)
	}
	if _, ok := live.desktopSessionPresence("owner-1", types.PrimaryDesktopID, "browser-passive-stale"); ok {
		t.Fatal("bound stale passive save mutated presence")
	}

	// Unconditional projection ops (no condition on tape): repeated/reverted states and gaps replay and apply.
	historicalWindows := desktopWindowState("owner-1", types.PrimaryDesktopID, "win-historical", 33).Windows
	historical := projectedDesktopState{
		OwnerID:            "owner-1",
		DesktopID:          types.PrimaryDesktopID,
		Windows:            historicalWindows,
		ActiveWindowID:     "win-historical",
		UpdatedAt:          time.Date(2026, 12, 26, 11, 0, 0, 0, time.UTC),
		CreatedBySessionID: "old-binary",
	}
	if err := live.projectionTape.appendDesktop(ctx, historical); err != nil {
		t.Fatalf("append historical snapshot 1: %v", err)
	}
	if err := live.projectionTape.appendDesktop(ctx, historical); err != nil {
		t.Fatalf("append repeated historical snapshot: %v", err)
	}
	reverted := historical
	reverted.Windows = first.Windows
	reverted.ActiveWindowID = "win-live-a"
	reverted.UpdatedAt = time.Date(2026, 12, 26, 11, 5, 0, 0, time.UTC)
	if err := live.projectionTape.appendDesktop(ctx, reverted); err != nil {
		t.Fatalf("append reverted snapshot: %v", err)
	}
	liveState, liveToken := getDesktopStateAndToken(t, live, "owner-1", types.PrimaryDesktopID, "browser-b")
	nextState := desktopWindowState("owner-1", types.PrimaryDesktopID, "win-after-replay", 44)
	liveNextToken, err := live.SaveDesktopStateForSessionIfRevision(ctx, nextState, driverSession("browser-next"), &liveToken)
	if err != nil || liveNextToken == liveToken {
		t.Fatalf("conditional save after historical ops token=%q err=%v", liveNextToken, err)
	}
	liveState, liveToken = getDesktopStateAndToken(t, live, "owner-1", types.PrimaryDesktopID, "browser-next")
	if len(liveState.Windows) != 1 || liveState.Windows[0].WindowID != "win-after-replay" {
		t.Fatalf("live state after conditional save=%+v", liveState.Windows)
	}

	// Replay into a fresh store: unconditional, identical state + full-domain token, never refuses historical repeats.
	replayed := openProjectStoreNamed(t, "replayed")
	if err := appender.ReconstructInto(ctx, replayed); err != nil {
		t.Fatalf("replay into fresh store: %v", err)
	}
	replayState, replayToken := getDesktopStateAndToken(t, replayed, "owner-1", types.PrimaryDesktopID, "browser-next")
	if replayToken != liveToken || len(replayState.Windows) != 1 || replayState.Windows[0].WindowID != "win-after-replay" {
		t.Fatalf("replay state token=%q windows=%+v, live token=%q windows=%+v", replayToken, replayState.Windows, liveToken, liveState.Windows)
	}
	if _, err := replayed.SaveDesktopStateForSessionIfRevision(ctx, desktopWindowState("owner-1", types.PrimaryDesktopID, "win-replay-next", 55), driverSession("browser-replay"), &liveToken); err != nil {
		t.Fatalf("conditional save after replay: %v", err)
	}

	// Restart: close/reopen preserves state and token.
	path := live.path
	if err := live.Close(); err != nil {
		t.Fatal(err)
	}
	if err := live.Reopen(path); err != nil {
		t.Fatal(err)
	}
	restartState, restartToken := getDesktopStateAndToken(t, live, "owner-1", types.PrimaryDesktopID, "browser-next")
	if restartToken != liveToken || len(restartState.Windows) != 1 || restartState.Windows[0].WindowID != "win-after-replay" {
		t.Fatalf("restart token=%q windows=%+v, want %q", restartToken, restartState.Windows, liveToken)
	}
}

func TestDesktopConditionalBoundConcurrentSameToken(t *testing.T) {
	ctx := context.Background()
	for _, sealed := range []bool{false, true} {
		name := "plain"
		if sealed {
			name = "sealed"
		}
		t.Run(name, func(t *testing.T) {
			live := openProjectStore(t)
			computerID := "computer-desktop-r9-race-" + name
			var appender *computerevent.ComputerEventAppender
			var cas *tapeRecorder
			if sealed {
				appender, cas = bindDesktopSealedReplayTape(t, live, computerID)
			} else {
				appender = bindDesktopReplayTape(t, live, computerID)
			}
			_, tok0 := getDesktopStateAndToken(t, live, "owner-race", types.PrimaryDesktopID, "race-a")
			headSeq := func() uint64 {
				t.Helper()
				head, err := live.Head(ctx, computerID)
				if err != nil || head == nil {
					t.Fatalf("race head: %v %#v", err, head)
				}
				return head.Sequence
			}
			startSeq := headSeq()
			ready := make(chan struct{}, 2)
			release := make(chan struct{})
			desktopSaveAfterPrecheckHook = func() {
				ready <- struct{}{}
				<-release
			}
			defer func() { desktopSaveAfterPrecheckHook = nil }()
			type result struct {
				token string
				err   error
			}
			results := make(chan result, 2)
			contenders := []types.DesktopState{
				desktopWindowState("owner-race", types.PrimaryDesktopID, "win-race-a", 10),
				desktopWindowState("owner-race", types.PrimaryDesktopID, "win-race-b", 20),
			}
			raceSessions := []string{"race-a", "race-b"}
			for i := range contenders {
				go func(i int) {
					token, err := live.SaveDesktopStateForSessionIfRevision(ctx, contenders[i], driverSession(raceSessions[i]), &tok0)
					results <- result{token: token, err: err}
				}(i)
			}
			for i := 0; i < 2; i++ {
				select {
				case <-ready:
				case <-time.After(5 * time.Second):
					t.Fatal("bound writer did not reach preliminary token precheck")
				}
			}
			close(release)
			accepted, conflicted := 0, 0
			acceptedToken := ""
			for i := 0; i < 2; i++ {
				res := <-results
				switch {
				case res.err == nil && res.token != "" && res.token != tok0:
					accepted++
					acceptedToken = res.token
				case errors.Is(res.err, ErrDesktopStateConflict):
					conflicted++
				default:
					t.Fatalf("unexpected %s concurrent save result token=%q err=%v", name, res.token, res.err)
				}
			}
			if accepted != 1 || conflicted != 1 {
				t.Fatalf("%s concurrent writers accepted=%d conflicted=%d, want 1 and 1", name, accepted, conflicted)
			}
			if got := headSeq(); got != startSeq+1 {
				t.Fatalf("%s race moved head %d -> %d, want exactly one canonical event", name, startSeq, got)
			}
			if sealed {
				if cas == nil || len(cas.events) < 2 {
					t.Fatalf("sealed tape recorded %d events, want genesis + accepted projection", len(cas.events))
				}
				last := cas.events[len(cas.events)-1]
				if last.Request.Event.PrivacyClass != "private" {
					t.Fatalf("sealed accepted event privacy=%q, want private", last.Request.Event.PrivacyClass)
				}
			}
			raceState, raceToken := getDesktopStateAndToken(t, live, "owner-race", types.PrimaryDesktopID, "race-a")
			if raceToken == tok0 || len(raceState.Windows) != 1 {
				t.Fatalf("%s race state token=%q windows=%+v", name, raceToken, raceState.Windows)
			}
			if acceptedToken != raceToken {
				t.Fatalf("%s accepted save returned token %q, authoritative state token is %q", name, acceptedToken, raceToken)
			}
			present := 0
			for _, sid := range raceSessions {
				if _, ok := live.desktopSessionPresence("owner-race", types.PrimaryDesktopID, sid); ok {
					present++
				}
			}
			if present != 1 {
				t.Fatalf("%s race presence rows=%d, want only accepted writer", name, present)
			}
			replayed := openProjectStoreNamed(t, "replayed-"+name)
			if err := appender.ReconstructInto(ctx, replayed); err != nil {
				t.Fatalf("%s replay: %v", name, err)
			}
			replayState, replayToken := getDesktopStateAndToken(t, replayed, "owner-race", types.PrimaryDesktopID, "race-a")
			if replayToken != raceToken || len(replayState.Windows) != 1 || replayState.Windows[0].WindowID != raceState.Windows[0].WindowID {
				t.Fatalf("%s replay token=%q windows=%+v, live token=%q windows=%+v", name, replayToken, replayState.Windows, raceToken, raceState.Windows)
			}
			path := live.path
			if err := live.Close(); err != nil {
				t.Fatal(err)
			}
			if err := live.Reopen(path); err != nil {
				t.Fatal(err)
			}
			restartState, restartToken := getDesktopStateAndToken(t, live, "owner-race", types.PrimaryDesktopID, "race-a")
			if restartToken != raceToken || len(restartState.Windows) != 1 {
				t.Fatalf("%s restart token=%q windows=%+v, want %q", name, restartToken, restartState.Windows, raceToken)
			}
		})
	}
}

func TestDesktopScopeSiblingIsolationMixedLegacyAndSiblingSessions(t *testing.T) {
	ctx := context.Background()
	live := openProjectStore(t)
	computerID := "computer-a"
	bindDesktopReplayTape(t, live, computerID)

	// Sibling rows under computer-b for the same owner/desktop are never read/hashed/deleted.
	siblingBefore := func() string {
		t.Helper()
		var windowsJSON, active, updated string
		if err := live.db.QueryRowContext(ctx,
			`SELECT windows_json, active_window, updated_at FROM desktop_workspaces
			  WHERE owner_id='owner-scope' AND computer_id='computer-b' AND desktop_id='primary'`).Scan(&windowsJSON, &active, &updated); err != nil {
			t.Fatal(err)
		}
		return windowsJSON + "|" + active + "|" + updated
	}
	_, tokenBeforeSibling := getDesktopStateAndToken(t, live, "owner-scope", types.PrimaryDesktopID, "sess-a")
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_workspaces (owner_id, computer_id, desktop_id, windows_json, active_window, updated_at)
		 VALUES ('owner-scope', 'computer-b', 'primary', '[{"window_id":"win-sibling","app_id":"texture","title":"Sibling","geometry":{"x":1,"y":2,"width":3,"height":4},"mode":"normal","z_index":1}]', 'win-sibling', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_app_instances (owner_id, computer_id, desktop_id, app_instance_id, app_id, title, app_context_json,
		   lifecycle, shared_stack_rank, last_used_at, created_by_session_id, created_at, updated_at)
		 VALUES ('owner-scope', 'computer-b', 'primary', 'win-sibling', 'texture', 'Sibling', '{}', 'open', 1,
		         '2026-12-26T12:00:00Z', 'sib', '2026-12-26T12:00:00Z', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_sessions (owner_id, computer_id, desktop_id, session_id, device_id, viewport_profile,
		   visibility_state, last_input_at, driver_until, created_at, updated_at)
		 VALUES ('owner-scope', 'computer-b', 'primary', 'sib-session', 'd', 'wide', 'visible', NULL, NULL,
		         '2026-12-26T12:00:00Z', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	siblingSeed := siblingBefore()
	state, tokenAfterSibling := getDesktopStateAndToken(t, live, "owner-scope", types.PrimaryDesktopID, "sess-a")
	if len(state.Windows) != 0 {
		t.Fatalf("sibling rows leaked into GET state: %+v", state.Windows)
	}
	if tokenAfterSibling != tokenBeforeSibling {
		t.Fatalf("sibling rows changed token: %q -> %q", tokenBeforeSibling, tokenAfterSibling)
	}

	// Mixed current + legacy rows: current scope selected consistently across ALL tables; token covers both affected scopes.
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_workspaces (owner_id, computer_id, desktop_id, windows_json, active_window, updated_at)
		 VALUES ('owner-scope', '', 'primary', '[{"window_id":"win-legacy","app_id":"texture","title":"Legacy","geometry":{"x":9,"y":9,"width":300,"height":200},"mode":"normal","z_index":1}]', 'win-legacy', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_app_instances (owner_id, computer_id, desktop_id, app_instance_id, app_id, title, app_context_json,
		   lifecycle, shared_stack_rank, last_used_at, created_by_session_id, created_at, updated_at)
		 VALUES ('owner-scope', '', 'primary', 'win-legacy', 'texture', 'Legacy', '{}', 'open', 1,
		         '2026-12-26T12:00:00Z', 'leg', '2026-12-26T12:00:00Z', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_app_instances (owner_id, computer_id, desktop_id, app_instance_id, app_id, title, app_context_json,
		   lifecycle, shared_stack_rank, last_used_at, created_by_session_id, created_at, updated_at)
		 VALUES ('owner-scope', 'computer-a', 'primary', 'win-current', 'texture', 'Current', '{}', 'open', 1,
		         '2026-12-26T12:00:00Z', 'cur', '2026-12-26T12:00:00Z', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_window_placements (owner_id, computer_id, desktop_id, session_id, app_instance_id,
		   x, y, width, height, mode, local_z_index, local_focused, restored_geometry_json, updated_at)
		 VALUES ('owner-scope', '', 'primary', 'leg-sess', 'win-legacy', 1, 2, 300, 200, 'normal', 1, 1, '', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_window_placements (owner_id, computer_id, desktop_id, session_id, app_instance_id,
		   x, y, width, height, mode, local_z_index, local_focused, restored_geometry_json, updated_at)
		 VALUES ('owner-scope', 'computer-a', 'primary', 'cur-sess', 'win-current', 10, 20, 400, 300, 'normal', 1, 1, '', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}
	// A distinct sibling desktop's session must survive projection.
	if _, err := live.db.ExecContext(ctx,
		`INSERT INTO desktop_sessions (owner_id, computer_id, desktop_id, session_id, device_id, viewport_profile,
		   visibility_state, last_input_at, driver_until, created_at, updated_at)
		 VALUES ('owner-scope', 'computer-a', 'other-desktop', 'other-session', 'd', 'wide', 'visible', NULL, NULL,
		         '2026-12-26T12:00:00Z', '2026-12-26T12:00:00Z')`); err != nil {
		t.Fatal(err)
	}

	mixedState, mixedToken := getDesktopStateAndToken(t, live, "owner-scope", types.PrimaryDesktopID, "cur-sess")
	if len(mixedState.Windows) != 1 || mixedState.Windows[0].WindowID != "win-current" {
		t.Fatalf("mixed current+legacy GET mixed scopes: %+v", mixedState.Windows)
	}
	// Token covers legacy rows too: changing a legacy row invalidates the old token.
	if _, err := live.db.ExecContext(ctx,
		`UPDATE desktop_workspaces SET updated_at='2026-12-26T12:30:00Z' WHERE owner_id='owner-scope' AND computer_id='' AND desktop_id='primary'`); err != nil {
		t.Fatal(err)
	}
	if _, err := live.SaveDesktopStateForSessionIfRevision(ctx, desktopWindowState("owner-scope", types.PrimaryDesktopID, "win-new", 50), driverSession("cur-driver"), &mixedToken); !errors.Is(err, ErrDesktopStateConflict) {
		t.Fatalf("stale token after legacy row change err=%v, want conflict", err)
	}
	_, mixedToken = getDesktopStateAndToken(t, live, "owner-scope", types.PrimaryDesktopID, "cur-sess")
	nextToken, err := live.SaveDesktopStateForSessionIfRevision(ctx, desktopWindowState("owner-scope", types.PrimaryDesktopID, "win-new", 50), driverSession("cur-driver"), &mixedToken)
	if err != nil || nextToken == mixedToken {
		t.Fatalf("mixed conditional save token=%q err=%v", nextToken, err)
	}
	// Legacy rows were cleaned; current rows exist; sibling computer-b bytes untouched; sibling desktop session survives.
	assertCount(t, live, `SELECT COUNT(*) FROM desktop_workspaces WHERE owner_id='owner-scope' AND computer_id='' AND desktop_id='primary'`, 0)
	assertCount(t, live, `SELECT COUNT(*) FROM desktop_workspaces WHERE owner_id='owner-scope' AND computer_id='computer-a' AND desktop_id='primary'`, 1)
	assertCount(t, live, `SELECT COUNT(*) FROM desktop_app_instances WHERE owner_id='owner-scope' AND computer_id='' AND desktop_id='primary'`, 0)
	assertCount(t, live, `SELECT COUNT(*) FROM desktop_window_placements WHERE owner_id='owner-scope' AND computer_id='' AND desktop_id='primary'`, 0)
	assertCount(t, live, `SELECT COUNT(*) FROM desktop_sessions WHERE owner_id='owner-scope' AND desktop_id='other-desktop' AND session_id='other-session'`, 1)
	if siblingNow := siblingBefore(); siblingNow != siblingSeed {
		t.Fatalf("sibling workspace changed: %q -> %q", siblingSeed, siblingNow)
	}
	assertCount(t, live, `SELECT COUNT(*) FROM desktop_sessions WHERE owner_id='owner-scope' AND computer_id='computer-b' AND desktop_id='primary' AND session_id='sib-session'`, 1)
	assertCount(t, live, `SELECT COUNT(*) FROM desktop_workspaces WHERE owner_id='owner-scope' AND computer_id='computer-b' AND desktop_id='primary'`, 1)
	assertCount(t, live, `SELECT COUNT(*) FROM desktop_app_instances WHERE owner_id='owner-scope' AND computer_id='computer-b' AND desktop_id='primary'`, 1)
}

func TestDesktopReturnedTokenBelongsToAcceptedWrite(t *testing.T) {
	ctx := context.Background()
	live := openProjectStore(t)
	computerID := "computer-desktop-r9-returned-token"
	bindDesktopReplayTape(t, live, computerID)
	_, tok0 := getDesktopStateAndToken(t, live, "owner-token", types.PrimaryDesktopID, "first")

	var firstStateToken, secondToken string
	var secondErr error
	hookRan := false
	desktopSaveAfterAppendHook = func() {
		if hookRan {
			return
		}
		hookRan = true
		_, firstStateToken = getDesktopStateAndToken(t, live, "owner-token", types.PrimaryDesktopID, "first")
		secondToken, secondErr = live.SaveDesktopStateForSessionIfRevision(
			ctx,
			desktopWindowState("owner-token", types.PrimaryDesktopID, "win-second", 22),
			driverSession("second"),
			&firstStateToken,
		)
	}
	defer func() { desktopSaveAfterAppendHook = nil }()

	firstToken, err := live.SaveDesktopStateForSessionIfRevision(
		ctx,
		desktopWindowState("owner-token", types.PrimaryDesktopID, "win-first", 11),
		driverSession("first"),
		&tok0,
	)
	if err != nil {
		t.Fatalf("first save: %v", err)
	}
	if secondErr != nil {
		t.Fatalf("interleaved second save: %v", secondErr)
	}
	if firstStateToken == "" || secondToken == "" {
		t.Fatalf("captured tokens first=%q second=%q", firstStateToken, secondToken)
	}
	if firstToken != firstStateToken {
		t.Fatalf("first save returned token %q, its accepted-write token was %q (second writer token %q)", firstToken, firstStateToken, secondToken)
	}
	if firstToken == secondToken {
		t.Fatalf("first save returned the second writer's token %q", secondToken)
	}
	finalState, finalToken := getDesktopStateAndToken(t, live, "owner-token", types.PrimaryDesktopID, "first")
	if finalToken != secondToken || len(finalState.Windows) != 1 || finalState.Windows[0].WindowID != "win-second" {
		t.Fatalf("final state token=%q windows=%+v, want second accepted write %q", finalToken, finalState.Windows, secondToken)
	}
}

func TestDesktopSealedControlledOrderSameToken(t *testing.T) {
	ctx := context.Background()
	live := openProjectStore(t)
	computerID := "computer-desktop-r9-sealed-controlled"
	appender, cas := bindDesktopSealedReplayTape(t, live, computerID)
	_, tok0 := getDesktopStateAndToken(t, live, "owner-sealed", types.PrimaryDesktopID, "writer-a")
	headSeq := func(s *Store) uint64 {
		t.Helper()
		head, err := s.Head(ctx, computerID)
		if err != nil || head == nil {
			t.Fatalf("head: %v %#v", err, head)
		}
		return head.Sequence
	}
	startSeq := headSeq(live)

	type result struct {
		index int
		token string
		err   error
	}
	releases := make(chan chan struct{}, 2)
	desktopSaveAfterPrecheckHook = func() {
		release := make(chan struct{})
		releases <- release
		<-release
	}
	defer func() { desktopSaveAfterPrecheckHook = nil }()

	results := make(chan result, 2)
	states := []types.DesktopState{
		desktopWindowState("owner-sealed", types.PrimaryDesktopID, "win-a", 10),
		desktopWindowState("owner-sealed", types.PrimaryDesktopID, "win-b", 20),
	}
	sessions := []string{"writer-a", "writer-b"}
	for i := range states {
		go func(i int) {
			token, err := live.SaveDesktopStateForSessionIfRevision(ctx, states[i], driverSession(sessions[i]), &tok0)
			results <- result{index: i, token: token, err: err}
		}(i)
	}
	// Both writers reach the barrier with the same observed token before either appends.
	rel1 := <-releases
	rel2 := <-releases
	// Release the first writer only; it becomes the deterministic winner.
	close(rel1)
	first := <-results
	if first.err != nil || first.token == "" || first.token == tok0 {
		t.Fatalf("first sealed writer result token=%q err=%v, want accepted changed token", first.token, first.err)
	}
	// Release the second writer only after the first accepted; same token must conflict.
	close(rel2)
	second := <-results
	if !errors.Is(second.err, ErrDesktopStateConflict) {
		t.Fatalf("second sealed writer err=%v, want ErrDesktopStateConflict", second.err)
	}
	if second.token != "" {
		t.Fatalf("losing sealed writer returned token %q, want empty", second.token)
	}
	if got := headSeq(live); got != startSeq+1 {
		t.Fatalf("head moved %d -> %d, want exactly one canonical winner event", startSeq, got)
	}
	if cas == nil || len(cas.events) != 2 {
		t.Fatalf("sealed tape events=%d, want genesis + one winner event", len(cas.events))
	}
	if last := cas.events[len(cas.events)-1]; last.Request.Event.PrivacyClass != "private" {
		t.Fatalf("sealed winner privacy=%q, want private", last.Request.Event.PrivacyClass)
	}
	winnerSession := sessions[first.index]
	loserSession := sessions[second.index]
	finalState, finalToken := getDesktopStateAndToken(t, live, "owner-sealed", types.PrimaryDesktopID, winnerSession)
	if finalToken != first.token || len(finalState.Windows) != 1 {
		t.Fatalf("live state token=%q windows=%+v, winner returned %q", finalToken, finalState.Windows, first.token)
	}
	if _, ok := live.desktopSessionPresence("owner-sealed", types.PrimaryDesktopID, winnerSession); !ok {
		t.Fatalf("winner presence missing for %s", winnerSession)
	}
	if _, ok := live.desktopSessionPresence("owner-sealed", types.PrimaryDesktopID, loserSession); ok {
		t.Fatalf("loser presence written for %s", loserSession)
	}

	replayed := openProjectStoreNamed(t, "sealed-replayed")
	if err := appender.ReconstructInto(ctx, replayed); err != nil {
		t.Fatalf("sealed replay into distinct store: %v", err)
	}
	replayState, replayToken := getDesktopStateAndToken(t, replayed, "owner-sealed", types.PrimaryDesktopID, winnerSession)
	if replayToken != finalToken || len(replayState.Windows) != 1 || replayState.Windows[0].WindowID != finalState.Windows[0].WindowID {
		t.Fatalf("sealed replay token=%q windows=%+v, live token=%q windows=%+v", replayToken, replayState.Windows, finalToken, finalState.Windows)
	}
}
