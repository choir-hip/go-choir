package agentcore

// A computer placed on a site cannot host-build: the site relay refuses the
// host build route on purpose (403 service_restricted; owner question 6 of
// docs/design/the-paper-on-a-site-2026-12-07.md). Before this, each deploy was
// a new booted base, the clean rebase failed at the host build, and the
// rebase notice sent engineering to rebuild a change that could not build
// there (docs/problems/a-computer-on-a-site-retries-self-development-it-
// cannot-build-at-every-deploy-2026-12-09.md).
//
// The failure list, written before the code:
//   1. a relayed 403 service_restricted on the host build is a placement
//      refusal, not a build failure; a plain 403 (a capability) stays a
//      request refusal, as today (TestPlacementRefusalIsNotABuildFailure,
//      TestPlainForbiddenStaysARequestRefusal)
//   2. after a placement refusal a new booted base starts no clean rebase and
//      mints no notice, so no engineering run; a new candidate is refused
//      (TestAfterAPlacementRefusalANewBaseStartsNoEngineeringRun)
//   3. a placement change, or a relay answer that changes, lets the work
//      resume; a probe that cannot be answered keeps the refusal
//      (TestAChangedRelayAnswerLetsSelfDevelopmentResume)
// The stats line listing refused routes is in internal/siterelay.

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/hostbuild"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
)

const wantPlacementSentence = "self-development cannot build on this placement: the site relay does not carry the host build (owner question 6)"

// answeringBuilder is the guest's host build client as a placement answers it:
// the relay's typed refusal, a plain 403, an unanswerable probe, or the host.
type answeringBuilder struct {
	inner      selfdevHostBuilder
	restricted atomic.Bool
	plain403   atomic.Bool
	silent     atomic.Bool
	custom     atomic.Pointer[customAnswer]
	submits    atomic.Int32
	statuses   atomic.Int32
}

// customAnswer is one reply the placement gives to the probe.
type customAnswer struct {
	status int
	err    error
}

func (b *answeringBuilder) answer() (int, error, bool) {
	if c := b.custom.Load(); c != nil {
		return c.status, c.err, true
	}
	switch {
	case b.silent.Load():
		return 0, errors.New("computer event client: dial: connection refused"), true
	case b.restricted.Load():
		return http.StatusForbidden, fmt.Errorf("computer event client: corpusd returned 403: this route is not relayed to home: %w", computerevent.ErrServiceRestricted), true
	case b.plain403.Load():
		return http.StatusForbidden, errors.New("computer event client: corpusd returned 403: forbidden"), true
	}
	return 0, nil, false
}

func (b *answeringBuilder) Submit(ctx context.Context, req hostbuild.Request) (hostbuild.Job, int, error) {
	b.submits.Add(1)
	if status, err, ok := b.answer(); ok {
		return hostbuild.Job{}, status, err
	}
	return b.inner.Submit(ctx, req)
}

func (b *answeringBuilder) Status(ctx context.Context, computerID, jobID string) (hostbuild.Job, int, error) {
	b.statuses.Add(1)
	if status, err, ok := b.answer(); ok {
		return hostbuild.Job{}, status, err
	}
	return b.inner.Status(ctx, computerID, jobID)
}

func (b *answeringBuilder) FetchBlob(ctx context.Context, computerID, digest string) (io.ReadCloser, error) {
	return b.inner.FetchBlob(ctx, computerID, digest)
}

func placementFixture(t *testing.T) (*cleanRebaseE2E, *answeringBuilder) {
	t.Helper()
	f := newCleanRebaseE2E(t)
	builder := &answeringBuilder{}
	f.configure(func(rt *Runtime) {
		builder.inner = rt.selfdevHostBuilder
		rt.selfdevHostBuilder = builder
	})
	return f, builder
}

func (f *cleanRebaseE2E) deploy(t *testing.T, line int, text string) string {
	t.Helper()
	b := f.commitPlatform(t, map[string]string{"frontend/public/long.txt": cleanLong(map[int]string{line: text})})
	f.boot(t, b)
	return b
}

func TestPlacementRefusalIsNotABuildFailure(t *testing.T) {
	f, builder := placementFixture(t)
	builder.restricted.Store(true)
	b2 := f.deploy(t, 35, "platform line 35")
	f.fire(t)
	op, found := f.cleanOp(t, b2)
	if !found || op.State != selfdev.StateFailed {
		t.Fatalf("the clean rebase did not run and fail: %+v", op)
	}
	if !strings.Contains(op.TerminalError, wantPlacementSentence) {
		t.Fatalf("the failed attempt does not say the placement cannot build: %q", op.TerminalError)
	}
	if strings.Contains(op.TerminalError, "request_refused") || strings.Contains(op.TerminalError, "host build failed") {
		t.Fatalf("a placement refusal reads as a failed build of the owner's change: %q", op.TerminalError)
	}
}

func TestPlainForbiddenStaysARequestRefusal(t *testing.T) {
	f, builder := placementFixture(t)
	builder.plain403.Store(true)
	b2 := f.deploy(t, 35, "platform line 35")
	f.fire(t)
	op, _ := f.cleanOp(t, b2)
	if op.State != selfdev.StateFailed || !strings.Contains(op.TerminalError, "host build failed (request_refused)") {
		t.Fatalf("a plain 403 changed: %+v", op)
	}
	if out := f.fire(t); out.Minted == "" || !f.noticeMinted(t, b2) {
		t.Fatalf("a plain 403 must still go to the notice as before: %+v", out)
	}
	if err := f.rt.selfDevelopmentProposalAuthorized(context.Background()); err != nil {
		t.Fatalf("a plain 403 closed proposals: %v", err)
	}
}

func TestAfterAPlacementRefusalANewBaseStartsNoEngineeringRun(t *testing.T) {
	f, builder := placementFixture(t)
	ctx := context.Background()
	builder.restricted.Store(true)
	b2 := f.deploy(t, 35, "platform line 35")
	f.fire(t) // learns the refusal: one HTTP call, no model call
	out := f.fire(t)
	if out.Minted != "" || f.noticeMinted(t, b2) {
		t.Fatalf("a notice (an engineering run) followed a placement refusal: %+v", out)
	}
	if !strings.Contains(out.Reason, wantPlacementSentence) || out.Rearm != 0 {
		t.Fatalf("the outcome must say why and set no retry timer: %+v", out)
	}
	submits := builder.submits.Load()

	// The next deploy: a new booted base.
	b3 := f.deploy(t, 36, "platform line 36")
	out = f.fire(t)
	if _, found := f.cleanOp(t, b3); found {
		t.Fatal("a new base started a clean rebase the placement cannot build")
	}
	if out.Minted != "" || f.noticeMinted(t, b3) || out.Rearm != 0 {
		t.Fatalf("a new base minted a notice or armed a retry: %+v", out)
	}
	if builder.submits.Load() != submits {
		t.Fatal("a new base submitted a host build")
	}
	if !strings.Contains(out.Reason, wantPlacementSentence) {
		t.Fatalf("the reason does not name the placement: %q", out.Reason)
	}
	// A new candidate is refused with the same words.
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err == nil || !strings.Contains(err.Error(), wantPlacementSentence) {
		t.Fatalf("a new candidate was not refused as a placement refusal: %v", err)
	}
	// The owner's applied release stays.
	if applied, err := f.operations.Get(ctx, f.computerID, f.prior); err != nil || applied.State != selfdev.StateApplied {
		t.Fatalf("the applied change moved: %+v %v", applied, err)
	}
}

func TestAChangedRelayAnswerLetsSelfDevelopmentResume(t *testing.T) {
	f, builder := placementFixture(t)
	ctx := context.Background()
	builder.restricted.Store(true)
	b2 := f.deploy(t, 35, "platform line 35")
	f.fire(t)
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err == nil {
		t.Fatal("the refusal was not learned")
	}
	// A probe nobody answers does not show the answer changed.
	builder.restricted.Store(false)
	builder.silent.Store(true)
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err == nil || !strings.Contains(err.Error(), wantPlacementSentence) {
		t.Fatalf("an unanswered probe lifted the refusal: %v", err)
	}
	b3 := f.deploy(t, 36, "platform line 36")
	if f.fire(t); func() bool { _, found := f.cleanOp(t, b3); return found }() {
		t.Fatal("an unanswered probe let a clean rebase start")
	}
	// The relay's answer changes (the computer was placed at home): the same
	// probe now reaches the host, which does not know the job.
	builder.silent.Store(false)
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err != nil {
		t.Fatalf("a changed answer did not lift the refusal: %v", err)
	}
	f.fire(t)
	if _, found := f.cleanOp(t, b3); !found {
		t.Fatalf("work did not resume on the next base after the answer changed (b2 %s, b3 %s)", b2, b3)
	}
	// The record is gone: a later refusal is learned again from the real call.
	builder.restricted.Store(true)
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err != nil {
		t.Fatalf("a cleared record refused before any refusal was learned: %v", err)
	}
}

// Only a real answer from a host build service lifts the refusal: a 2xx, a 404
// (job not found) or a 503 that names host_builder_unconfigured. A relay 5xx, a
// 429, a plain 403, a timeout or a transport error keep it.
func TestOnlyARealHostAnswerLiftsThePlacementRefusal(t *testing.T) {
	f, builder := placementFixture(t)
	ctx := context.Background()
	for _, tc := range []struct {
		name   string
		status int
		err    error
		lifts  bool
	}{
		{"2xx", http.StatusOK, nil, true},
		{"404 host build job not found", http.StatusNotFound, errors.New("computer event client: corpusd returned 404: host build job not found"), true},
		{"404 from a proxy or a replaced relay", http.StatusNotFound, errors.New("computer event client: corpusd returned 404: page not found"), false},
		{"relay site_not_active", http.StatusForbidden, errors.New("computer event client: corpusd returned 403: site node-a is not active (state \"frozen\")"), false},
		{"relay site_key_mismatch", http.StatusForbidden, errors.New("computer event client: corpusd returned 403: the signing key is not the site's enrolled key"), false},
		{"relay registry_unavailable", http.StatusServiceUnavailable, errors.New("computer event client: corpusd returned 503: the site registry could not be read; refusing"), false},
		{"relay relay_unsigned", http.StatusUnauthorized, errors.New("computer event client: corpusd returned 401: the relayed call is not signed by a site"), false},
		{"200 whose body does not decode", http.StatusOK, errors.New("computer event client: decode response: unexpected EOF"), false},
		{"503 host_builder_unconfigured", http.StatusServiceUnavailable, errors.New("computer event client: corpusd returned 503: host_builder_unconfigured: this host has no build service configured"), true},
		{"503 from the relay or a proxy", http.StatusServiceUnavailable, errors.New("computer event client: corpusd returned 503: relay_busy"), false},
		{"502", http.StatusBadGateway, errors.New("computer event client: corpusd returned 502: Bad Gateway"), false},
		{"500", http.StatusInternalServerError, errors.New("computer event client: corpusd returned 500: boom"), false},
		{"429", http.StatusTooManyRequests, errors.New("computer event client: corpusd returned 429: computer_busy"), false},
		{"plain 403", http.StatusForbidden, errors.New("computer event client: corpusd returned 403: forbidden"), false},
		{"typed 403", http.StatusForbidden, fmt.Errorf("403: %w", computerevent.ErrServiceRestricted), false},
		{"timeout", 0, context.DeadlineExceeded, false},
		{"transport error", 0, errors.New("dial tcp: connection refused"), false},
	} {
		f.rt.recordPlacementRefusal()
		builder.custom.Store(&customAnswer{status: tc.status, err: tc.err})
		err := f.rt.selfDevelopmentProposalAuthorized(ctx)
		recorded := f.rt.placementRefusalRecorded()
		if tc.lifts && (err != nil || recorded) {
			t.Errorf("%s: the refusal stood (err %v, recorded %v)", tc.name, err, recorded)
		}
		if !tc.lifts && (err == nil || !recorded) {
			t.Errorf("%s: the refusal was lifted (err %v, recorded %v)", tc.name, err, recorded)
		}
	}
}

// The prompt builder only reads: it never asks the relay and never deletes the
// record. Probing stays on the work-start paths.
func TestAdvertisingAProposalNeverProbesOrDeletes(t *testing.T) {
	f, builder := placementFixture(t)
	ctx := context.Background()
	f.rt.recordPlacementRefusal()
	builder.custom.Store(&customAnswer{status: http.StatusNotFound, err: errors.New("computer event client: corpusd returned 404: host build job not found")}) // the relay now serves the route
	before := builder.statuses.Load()
	if f.rt.selfDevelopmentProposalAdvertised(ctx) {
		t.Fatal("a recorded refusal was advertised as a possible proposal")
	}
	if builder.statuses.Load() != before || !f.rt.placementRefusalRecorded() {
		t.Fatal("the read-only check probed or deleted")
	}
	// The work-start path does probe, and clears.
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err != nil || f.rt.placementRefusalRecorded() {
		t.Fatalf("the work-start path did not clear on a served route: %v", err)
	}
	if !f.rt.selfDevelopmentProposalAdvertised(ctx) {
		t.Fatal("no record, yet a proposal is not advertised")
	}
}

// The record is written whole or not at all: no temp file is left behind.
func TestPlacementRefusalRecordIsWrittenAtomically(t *testing.T) {
	f, _ := placementFixture(t)
	f.rt.recordPlacementRefusal()
	entries, err := os.ReadDir(f.rt.selfdevUpdaterRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.Contains(e.Name(), "placement-refusal") && e.Name() != placementRefusalFile {
			t.Fatalf("a temp file was left: %s", e.Name())
		}
	}
	raw, err := os.ReadFile(f.rt.placementRefusalPath())
	if err != nil || !strings.Contains(string(raw), "self-development cannot build on this placement") {
		t.Fatalf("record = %q %v", raw, err)
	}
}

// The stopgap cannot outlive the fix: when the relay starts serving the host
// build route, the next work start probes, clears the record and goes on to a
// real host build submit. No operator act, no restart.
func TestPlacementRefusalClearsItselfWhenTheRelayServesTheRoute(t *testing.T) {
	f, builder := placementFixture(t)
	ctx := context.Background()
	builder.restricted.Store(true)
	f.deploy(t, 35, "platform line 35")
	f.fire(t) // learns the refusal from a real attempt
	b3 := f.deploy(t, 36, "platform line 36")
	if out := f.fire(t); out.Minted != "" || !f.rt.placementRefusalRecorded() {
		t.Fatalf("not blocked before the route is served: %+v", out)
	}
	submits := builder.submits.Load()

	// R13: the relay now serves the route. The same probe reaches the host,
	// which answers 404 for the job that cannot exist (the inner builder).
	builder.restricted.Store(false)
	f.fire(t) // the next work start
	if f.rt.placementRefusalRecorded() {
		t.Fatal("the record outlived the fix")
	}
	op, found := f.cleanOp(t, b3)
	if !found {
		t.Fatal("no clean rebase started after the route was served")
	}
	f.waitForState(t, op.OperationID, selfdev.StateApplied)
	if builder.submits.Load() <= submits {
		t.Fatal("work resumed without a host build submit")
	}
	if err := f.rt.selfDevelopmentProposalAuthorized(ctx); err != nil {
		t.Fatalf("a new candidate is still refused: %v", err)
	}
}

// The owner's rebase retry mints a notice too, so it takes the same gate: with
// a standing record it refuses with a typed code and the sentence, mints
// nothing, and a changed answer lifts it.
func TestRebaseRetryIsGatedByThePlacementRefusal(t *testing.T) {
	f := newRebaseFixture(t)
	f.exhaust(t) // three automatic notices on the tape
	if f.rt.selfdevUpdaterRoot == "" {
		f.rt.selfdevUpdaterRoot = t.TempDir()
	}
	builder := &answeringBuilder{}
	f.rt.selfdevHostBuilder = builder
	builder.restricted.Store(true)
	f.rt.recordPlacementRefusal()
	before := f.noticeCount(t)
	_, err := f.retry(t)
	var refusal *rebaseRetryRefusal
	if !errors.As(err, &refusal) || refusal.Code != "rebase_retry_placement_refused" || !strings.Contains(refusal.Reason, wantPlacementSentence) {
		t.Fatalf("retry under a standing record: %v", err)
	}
	if f.noticeCount(t) != before {
		t.Fatal("a refused retry minted a notice")
	}
	// The relay's answer changes: the probe clears the record and the retry goes on.
	builder.restricted.Store(false)
	builder.custom.Store(&customAnswer{status: http.StatusNotFound, err: errors.New("computer event client: corpusd returned 404: host build job not found")})
	res, err := f.retry(t)
	if err != nil || res.Attempt != 4 || f.rt.placementRefusalRecorded() {
		t.Fatalf("retry after the answer changed: %+v %v (recorded %v)", res, err, f.rt.placementRefusalRecorded())
	}
}
