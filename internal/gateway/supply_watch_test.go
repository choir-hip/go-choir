package gateway

// Failure list for the supply watch (station N14; round 2 after review rewrote
// the rule: every catalogued model, no notion of lead). Written before the code.
//
//  G1  a catalogued model that answered nothing but refusals for 15 minutes
//      while called writes no SUPPLY-MODEL-DOWN line, or one lacking provider,
//      model, since, minutes, refusals, last success, pools.
//  G2  the 2026-12-08 shape (last success 05:26:45, refusals about every minute
//      after) writes its first line after 05:45.
//  G3  a sequence the caller stopped calling into (a 15-minute gap) is joined
//      to the next refusal: an idle model alerts.
//  G4  one refusal then a success, or a success mid-sequence, leaves a sequence
//      that later fires early.
//  G5  a model that a computer's policy makes its lead but the catalogue lists
//      as a fallback (iceman) is not watched.
//  G6  the line is written on every refused call, not every five minutes.
//  G7  a cancelled caller, an image refused before the call: counted. A deadline
//      that expires with the provider's quota error: not counted (it is).
//  G8  watching changes a call's answer.
//  G9  a hard-failure trip's open-breaker answer (a different wording from a
//      quota's) is not counted as refusals, so a dead model answered only by its
//      breaker never alerts.
//  G10 an uncatalogued model name is tracked per name (memory grows with what
//      strangers send), or its trips are not folded into one line per provider
//      (at most one a minute) with a running count.
//  G11 a catalogued trip is not written as SUPPLY-BREAKER-TRIP, or any of the
//      three arms and the ordinary narrowing skips it.
//  G12 the lines the sweep reads (model-down, trip, the hourly spend line)
//      stop matching the sweep's anchored patterns, or stop equalling the golden
//      file the shell suite reads (scripts/testdata/gateway-supply-lines.golden).
//  G14 (round three) a model called every 20 minutes and refused every time never
//      alerts because a 15-minute gap with no call resets its sequence; a burst, a
//      20-minute lull and a burst are two sequences; an idle model writes a line.
//  G15 a catalogued model or pool label the sweep's character sets cannot match
//      (its alerts would be written and never read); pool members and supported
//      models spelled differently (a model not watched).
//  G16 a trip line is not written from the concurrency arm.
//  G17 (round four: recovery is an observed success, never a silence) a sequence
//      is ended by a silence: a model held 15m, 30m, 1h, 2h, 4h, 6h, 6h ... and
//      probed once after each hold writes no line after the first six-hour hold.
//  G18 a success after a sequence that wrote a DOWN line (or a trip) writes no
//      SUPPLY-MODEL-UP line, or more than one; a success with no sequence, or
//      after a sequence that wrote nothing, writes one.
//  G19 a boundary of the 15-minute or five-minute constants moves unseen.
//  G20 (round five) after a gateway restart a refusal and then a success before a
//      second refusal (nothing reported) writes no UP line, so the sweep's open
//      incident mails "still failing" for a healthy model: the first success of
//      each catalogued model after the process starts writes one UP line
//      (down_since=-), a second success none.
//  G21 two lone refusals more than 24 hours apart are one sequence ("no success
//      for a week"); or a reported sequence is ended by silence; the boundary of
//      24 hours is not both sides tested.
//  G13 a quoted upstream error that contains a supply or spend line matches a
//      pattern (the patterns must be anchored at the message start).

import (
	"context"
	"errors"
	"fmt"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/health"
	"github.com/yusefmosiah/go-choir/internal/modelcatalog"
	"github.com/yusefmosiah/go-choir/internal/provider"
)

type watchClock struct{ t time.Time }

func (c *watchClock) now() time.Time { return c.t }

func newTestWatch(c *watchClock) (*supplyWatch, *[]string) {
	var lines []string
	w := newSupplyWatch(map[string][]string{
		"devin/swe-2-flash":                   {"default:lead", "selfdev:lead"},
		"opencode-go/iceman-contributor-free": {"default:fallback"},
	}, c.now, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
	for k := range w.catalog {
		w.upDone[k] = true // tests that count lines are not about the first success after a start
	}
	return w, &lines
}

var quota403 = &provider.QuotaExhaustedError{Provider: "devin", Model: "swe-2-flash", Status: "403 permission_denied"}

func TestSupplyWatchModelDownFiresAfterFifteenMinutes(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), nil)
	c.t = c.t.Add(time.Minute)
	for i := 0; i < 14; i++ { // 14 minutes of refusals: not yet
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
		c.t = c.t.Add(time.Minute)
	}
	if len(*lines) != 0 {
		t.Fatalf("fired before 15 minutes: %v", *lines)
	}
	c.t = c.t.Add(time.Minute) // 05:16, 15 minutes after the first refusal
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines) != 1 {
		t.Fatalf("want one line at 15 minutes, got %v", *lines)
	}
	l := (*lines)[0]
	for _, want := range []string{"gateway: SUPPLY-MODEL-DOWN provider=devin model=swe-2-flash",
		"since=2026-12-08T05:01:00Z", "refusals=15", "minutes=15", "last_success=2026-12-08T05:00:00Z", "pools=default:lead,selfdev:lead"} {
		if !strings.Contains(l, want) {
			t.Errorf("line lacks %q: %s", want, l)
		}
	}
}

func TestSupplyWatchReplaysDec8(t *testing.T) {
	// 2026-12-08: the last devin success 05:26:45, refusals from then about
	// every minute (M2/M3: first 403 05:26:27, breaker re-tripping).
	c := &watchClock{t: time.Date(2026, 12, 8, 5, 26, 45, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), nil)
	var first time.Time
	for c.t.Before(time.Date(2026, 12, 8, 6, 30, 0, 0, time.UTC)) {
		c.t = c.t.Add(time.Minute)
		before := len(*lines)
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
		if len(*lines) > before && first.IsZero() {
			first = c.t
		}
	}
	if first.IsZero() || first.After(time.Date(2026, 12, 8, 5, 45, 0, 0, time.UTC)) {
		t.Fatalf("first line at %v, want by 05:45Z", first)
	}
	// every five minutes after: 05:42:45 and then to 06:30 about ten more
	if n := len(*lines); n < 10 || n > 12 {
		t.Fatalf("want about one line per five minutes (10..12) over 05:42..06:30, got %d", n)
	}
}

// G17 a sequence has no idle end: a refusal seven hours after the last one is the
// same sequence, so it writes a line at once.
func TestSupplyWatchSequenceSurvivesAnySilence(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	c.t = c.t.Add(7 * time.Hour)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "since=2026-12-08T10:00:00Z") || !strings.Contains((*lines)[0], "minutes=420") {
		t.Fatalf("a silence ended the sequence: %v", *lines)
	}
}

func TestSupplyWatchOneRefusalThenSuccessIsClean(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	c.t = c.t.Add(time.Minute)
	w.observe("devin", "swe-2-flash", context.Background(), nil)
	// 20 minutes later one more refusal: a new sequence of one
	c.t = c.t.Add(20 * time.Minute)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	// a sequence that is refusals for 10 minutes, then a success, then refusals for 10 more
	for i := 0; i < 10; i++ {
		c.t = c.t.Add(time.Minute)
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
	}
	w.observe("devin", "swe-2-flash", context.Background(), nil)
	for i := 0; i < 10; i++ {
		c.t = c.t.Add(time.Minute)
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
	}
	if len(*lines) != 0 {
		t.Fatalf("a success did not end the sequence: %v", *lines)
	}
}

func TestSupplyWatchOnlyCataloguedAndOnlyRefusals(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	for i := 0; i < 40; i++ {
		c.t = c.t.Add(time.Minute)
		w.observe("devin", "made-up-by-a-stranger", context.Background(), quota403) // not catalogued
		w.observe("devin", "swe-2-flash", canceled, errors.New("context canceled")) // caller went away
		w.observe("devin", "swe-2-flash", context.Background(), provider.ErrImageDecodeWait)
	}
	if len(*lines) != 0 {
		t.Fatalf("non-refusals or non-leads wrote a line: %v", *lines)
	}
}

func TestSupplyWatchLineIsPerFiveMinutesNotPerCall(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	for i := 0; i < 20*60; i++ { // 20 minutes, a call every second
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
		c.t = c.t.Add(time.Second)
	}
	if len(*lines) != 1 {
		t.Fatalf("want one line in minutes 15-20, got %d: %v", len(*lines), *lines)
	}
}

type scriptedProvider struct {
	name string
	err  error
	mu   sync.Mutex
	n    int
}

func (p *scriptedProvider) Name() string { return p.name }
func (p *scriptedProvider) IsReal() bool { return true }
func (p *scriptedProvider) Call(context.Context, provider.LLMRequest) (*provider.LLMResponse, error) {
	p.mu.Lock()
	p.n++
	p.mu.Unlock()
	if p.err != nil {
		return nil, p.err
	}
	return &provider.LLMResponse{}, nil
}
func (p *scriptedProvider) Stream(ctx context.Context, r provider.LLMRequest, _ func(provider.StreamChunk)) (*provider.LLMResponse, error) {
	return p.Call(ctx, r)
}

func TestSupplyWatchDoesNotChangeAnswers(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	inner := &scriptedProvider{name: "devin", err: quota403}
	cbp := NewCircuitBreakingProvider(inner, health.BreakerConfig{Now: c.now})
	cbp.supply = w
	var got []error
	for i := 0; i < 20; i++ {
		c.t = c.t.Add(time.Minute)
		_, err := cbp.Call(context.Background(), provider.LLMRequest{Model: "swe-2-flash"})
		got = append(got, err)
		if err == nil || !provider.IsQuotaExhausted(err) {
			t.Fatalf("call %d: the answer changed: %v", i, err)
		}
	}
	if !strings.Contains(strings.Join(*lines, "\n"), "SUPPLY-MODEL-DOWN") {
		t.Fatalf("breaker-refused calls were not watched: %v", *lines)
	}
	inner.err = nil
	cbp2 := NewCircuitBreakingProvider(&scriptedProvider{name: "devin"}, health.BreakerConfig{Now: c.now})
	cbp2.supply = w
	if _, err := cbp2.Call(context.Background(), provider.LLMRequest{Model: "swe-2-flash"}); err != nil {
		t.Fatalf("a success changed: %v", err)
	}
	_ = got
}

func TestSupplyCatalogNamesPoolsAsInformation(t *testing.T) {
	cat := supplyCatalogFromCatalog()
	has := func(key, want string) bool {
		for _, x := range cat[key] {
			if x == want {
				return true
			}
		}
		return false
	}
	if !has("opencode-go/iceman-contributor-free", "default:lead") {
		t.Errorf("iceman: %v", cat["opencode-go/iceman-contributor-free"])
	}
	if !has("opencode-go/beam-free", "default:fallback") {
		t.Errorf("beam: %v", cat["opencode-go/beam-free"])
	}
	// Devin left the catalogue on 2026-12-10 (owner): the watch names no
	// Devin model, so a stray call under that name is an uncatalogued name.
	for k := range cat {
		if strings.HasPrefix(k, "devin/") {
			t.Errorf("a retired provider is watched: %s", k)
		}
	}
	if _, ok := cat["devin/not-a-model"]; ok {
		t.Errorf("an invented name is catalogued")
	}
}

// G5: a fallback in the catalogue (a computer's policy may lead with it) is
// watched like any other catalogued model.
func TestSupplyWatchWatchesAFallbackToo(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	for i := 0; i < 20; i++ {
		c.t = c.t.Add(time.Minute)
		w.observe("opencode-go", "iceman-contributor-free", context.Background(), quota403)
	}
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "model=iceman-contributor-free") || !strings.Contains((*lines)[0], "pools=default:fallback") {
		t.Fatalf("a fallback was not watched: %v", *lines)
	}
}

// G7 (the cancelled-caller half; the image-refused-before-the-call half is held by
// providerFailureCounts's own tests): a caller whose deadline already expired and
// whose call got the provider's quota error is a refusal (the breaker counts a
// deadline overrun too); a cancelled caller is not.
func TestSupplyWatchDeadlineCountsCancelDoesNot(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	expired, cancel := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel()
	for i := 0; i < 20; i++ {
		c.t = c.t.Add(time.Minute)
		w.observe("devin", "swe-2-flash", expired, quota403)
	}
	if len(*lines) == 0 {
		t.Fatalf("an expired deadline with a quota error was not counted")
	}
	w2, lines2 := newTestWatch(c)
	canceled, cancel2 := context.WithCancel(context.Background())
	cancel2()
	for i := 0; i < 20; i++ {
		c.t = c.t.Add(time.Minute)
		w2.observe("devin", "swe-2-flash", canceled, quota403)
	}
	if len(*lines2) != 0 {
		t.Fatalf("a cancelled caller was counted: %v", *lines2)
	}
}

// G9 and G11 through the real breaker: a hard failure trips the breaker (404
// model_not_found); every later call is answered by the breaker's own open
// error, whose wording is not a quota's. The watch must count those, and the
// trip must be written as a structured line.
func TestSupplyWatchCountsAHardFailureBreakersOwnAnswer(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	var lines []string
	w := newSupplyWatch(supplyCatalogFromCatalog(), c.now, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
	inner := &scriptedProvider{name: "bedrock", err: errors.New("bedrock: status 404 model_not_found")}
	cbp := NewCircuitBreakingProvider(inner, health.BreakerConfig{Now: c.now})
	cbp.supply = w
	var openAnswers int
	for i := 0; i < 30; i++ {
		_, err := cbp.Call(context.Background(), provider.LLMRequest{Model: "us.anthropic.claude-haiku-5-5"})
		if err != nil && strings.Contains(err.Error(), "circuit open") {
			openAnswers++
		}
		c.t = c.t.Add(time.Minute)
	}
	if openAnswers == 0 {
		t.Fatalf("the breaker never answered with its own open error: the wording this test ties the watch to is gone")
	}
	var down, trip int
	for _, l := range lines {
		if strings.HasPrefix(l, "gateway: SUPPLY-MODEL-DOWN provider=bedrock model=us.anthropic.claude-haiku-5-5 ") {
			down++
		}
		if strings.HasPrefix(l, "gateway: SUPPLY-BREAKER-TRIP provider=bedrock model=us.anthropic.claude-haiku-5-5 trip=") {
			trip++
		}
	}
	if down == 0 {
		t.Errorf("a hard-failed model answered only by its breaker never alerted: %v", lines)
	}
	if trip == 0 {
		t.Errorf("a hard-failure trip wrote no SUPPLY-BREAKER-TRIP line: %v", lines)
	}
}

// G11: this table covers the quota arm and the ordinary narrowing ("soft", a 503);
// the hard arm is TestSupplyWatchCountsAHardFailureBreakersOwnAnswer and the
// concurrency arm has its own test.
func TestSupplyWatchWritesATripLineFromTheQuotaHardAndOrdinaryArms(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	cases := map[string]error{
		"quota": &provider.QuotaExhaustedError{Provider: "opencode-go", Model: "iceman-contributor-free", Status: "403 permission_denied"},
		"soft":  errors.New("opencode-go: status 503 unavailable"),
	}
	for name, e := range cases {
		var lines []string
		w := newSupplyWatch(supplyCatalogFromCatalog(), c.now, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
		cbp := NewCircuitBreakingProvider(&scriptedProvider{name: "opencode-go", err: e}, health.BreakerConfig{Now: c.now, FailureThreshold: 1, OpenTimeout: time.Minute})
		cbp.supply = w
		_, _ = cbp.Call(context.Background(), provider.LLMRequest{Model: "iceman-contributor-free"})
		found := false
		for _, l := range lines {
			if l == "gateway: SUPPLY-BREAKER-TRIP provider=opencode-go model=iceman-contributor-free trip=1" {
				found = true
			}
		}
		if !found {
			t.Errorf("%s arm wrote no trip line: %v", name, lines)
		}
	}
}

// G10: names made up by a caller are not tracked and fold into one line per
// provider a minute.
func TestSupplyWatchUncataloguedNamesAreBounded(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	for i := 0; i < 1000; i++ {
		m := fmt.Sprintf("stranger-%d", i)
		w.observe("devin", m, context.Background(), quota403)
		w.trip("devin", m, 1)
		c.t = c.t.Add(time.Second)
	}
	if len(w.state) != 0 || len(w.lastSuccess) != 0 || len(w.uncatalogued) != 1 {
		t.Fatalf("state grew with strangers: %d %d %d", len(w.state), len(w.lastSuccess), len(w.uncatalogued))
	}
	// 1000 seconds, a line a minute: 17 at most, all model=*, the count running
	if n := len(*lines); n == 0 || n > 17 {
		t.Fatalf("want 1..17 uncatalogued lines in 1000 s, got %d", n)
	}
	for _, l := range *lines {
		if !strings.HasPrefix(l, "gateway: SUPPLY-BREAKER-TRIP provider=devin model=* trip=0 uncatalogued=") || strings.Contains(l, "stranger") {
			t.Fatalf("bad uncatalogued line: %s", l)
		}
	}
	last := (*lines)[len(*lines)-1]
	if !regexp.MustCompile(`uncatalogued=(9\d\d|1000)$`).MatchString(last) {
		t.Fatalf("the count does not run: %s", last)
	}
}

// shellConst reads NAME='value' from the sweep script: the patterns it reads
// the gateway's lines with are its own, and these tests hold the gateway to them.
func shellConst(t *testing.T, name string) *regexp.Regexp {
	t.Helper()
	raw, err := os.ReadFile("../../scripts/node-b-host-alerts")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^` + name + `='([^']*)'`).FindSubmatch(raw)
	if m == nil {
		t.Fatalf("scripts/node-b-host-alerts has no %s='...'", name)
	}
	re, err := regexp.Compile(strings.ReplaceAll(string(m[1]), `[[:space:]]`, `\s`))
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return re
}

// supplyGoldenLines is what the gateway writes for each line the sweep reads,
// from the real code paths: the golden file the shell suite reads is these.
func supplyGoldenLines(t *testing.T) []string {
	t.Helper()
	c := &watchClock{t: time.Date(2026, 12, 8, 5, 26, 45, 0, time.UTC)}
	var out []string
	// The golden file records the lines' FORMAT. It keeps the 2026-12-08
	// incident's names, which the shell suite reads, so the catalogue handed
	// to the watch is written out here: Devin is no longer in the real one
	// (owner 2026-12-10), and the format does not depend on which models are.
	w := newSupplyWatch(map[string][]string{"devin/swe-2-flash": {"default:lead"}}, c.now, func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) })
	w.observe("devin", "swe-2-flash", context.Background(), nil) // the first success after the start: an UP with down_since=-
	for i := 0; i < 16; i++ {
		c.t = c.t.Add(time.Minute)
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
	}
	w.trip("devin", "swe-2-flash", 1)
	w.trip("devin", "invented-by-a-guest", 1)
	w.observe("devin", "swe-2-flash", context.Background(), nil) // the success that ends the sequence
	s := NewPaidSpend("", map[string]float64{"bedrock": 40, "river": 10}, c.now)
	s.rec.Today["bedrock"] = &providerDay{USD: 21.14}
	s.rec.Today["river"] = &providerDay{USD: 3.18}
	s.rec.Today["synthetic"] = &providerDay{USD: 21.35}
	return append(out, s.SummaryLine())
}

func TestSupplyLinesEqualTheGoldenFileTheShellSuiteReads(t *testing.T) {
	got := strings.Join(supplyGoldenLines(t), "\n") + "\n"
	const path = "../../scripts/testdata/gateway-supply-lines.golden"
	if os.Getenv("UPDATE_GOLDEN") != "" {
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(want) != got {
		t.Fatalf("the gateway's supply lines changed; the sweep and its tests read the golden file. UPDATE_GOLDEN=1 rewrites it after the sweep is checked.\nwant:\n%s\ngot:\n%s", want, got)
	}
}

func TestSweepPatternsMatchTheGatewaysLinesAndOnlyAtTheMessageStart(t *testing.T) {
	down := shellConst(t, "DOWN_PATTERN")
	trip := shellConst(t, "TRIP_PATTERN")
	spend := shellConst(t, "SPEND_PATTERN")
	up := shellConst(t, "UP_PATTERN")
	lines := supplyGoldenLines(t)
	if len(lines) != 6 {
		t.Fatalf("golden lines: %d", len(lines))
	}
	pats := map[string]*regexp.Regexp{"SUPPLY-MODEL-DOWN": down, "SUPPLY-BREAKER-TRIP": trip, "spend today": spend, "SUPPLY-MODEL-UP": up}
	matched := map[string]int{}
	for _, l := range lines {
		for tag, re := range pats {
			if !strings.Contains(l, tag) {
				continue
			}
			for _, prefix := range []string{"2026-12-08T05:42:45+0000 host gateway[1]: ", "1796000000.123456 host gateway[77]: 2026/12/08 05:42:45 "} {
				if !re.MatchString(prefix + l) {
					t.Errorf("%s does not match the real line %q with prefix %q", tag, l, prefix)
				}
			}
			matched[tag]++
			// G13: the same text inside a quoted upstream error, in a line another
			// message started, is not a supply line.
			forged := "2026-12-08T05:42:45+0000 host gateway[1]: gateway: provider call failed for autoputer x: " + strconv.Quote("devin: quota exhausted: "+l)
			if re.MatchString(forged) {
				t.Errorf("%s matches a forged line inside quoted text: %s", tag, forged)
			}
			if re.MatchString("2026-12-08T05:42:45+0000 host gateway[1]: xgateway: " + strings.TrimPrefix(l, "gateway: ")) {
				t.Errorf("%s is not anchored at the message start", tag)
			}
			// a field separator or shell metacharacter in a name is no line
			bad := strings.Replace(l, "provider=devin", "provider=de|vin", 1)
			bad = strings.Replace(bad, "model=swe-2-flash", "model=$(touch_x)", 1)
			if bad != l && re.MatchString("2026-12-08T05:42:45+0000 host gateway[1]: "+bad) {
				t.Errorf("%s matches a line with a separator or metacharacter in a name: %s", tag, bad)
			}
		}
	}
	for tag := range pats {
		if matched[tag] == 0 {
			t.Errorf("no golden line carried %s", tag)
		}
	}
}

// G16 the concurrency arm: ConcurrencyStreakBeforeCooldown 429s in a row trip it.
func TestSupplyWatchWritesATripLineFromTheConcurrencyArm(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	var lines []string
	w := newSupplyWatch(supplyCatalogFromCatalog(), c.now, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
	cbp := NewCircuitBreakingProvider(&scriptedProvider{name: "synthetic", err: provider.ErrUpstreamConcurrencyLimit}, health.BreakerConfig{Now: c.now})
	cbp.supply = w
	for i := 0; i < ConcurrencyStreakBeforeCooldown; i++ {
		_, _ = cbp.Call(context.Background(), provider.LLMRequest{Model: "hf:deepseek-ai/DeepSeek-V4.1-Flash-1017"})
	}
	want := "gateway: SUPPLY-BREAKER-TRIP provider=synthetic model=hf:deepseek-ai/DeepSeek-V4.1-Flash-1017 trip=1"
	for _, l := range lines {
		if l == want {
			return
		}
	}
	t.Fatalf("the concurrency arm wrote no trip line: %v", lines)
}

// G14 a slow, always-refused model alerts: the sequence ends on a success or a
// long silence, not a 15-minute gap.
func TestSupplyWatchSlowAlwaysRefusedModelAlerts(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), quota403) // 01:00, the start
	if len(*lines) != 0 {
		t.Fatalf("a line at the first refusal: %v", *lines)
	}
	c.t = c.t.Add(20 * time.Minute)
	w.observe("devin", "swe-2-flash", context.Background(), quota403) // 01:20: 20 minutes past the start
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "since=2026-12-09T01:00:00Z") || !strings.Contains((*lines)[0], "refusals=2") {
		t.Fatalf("a model called every 20 minutes and always refused did not alert on its second call: %v", *lines)
	}
}

func TestSupplyWatchBurstLullBurstIsOneSequence(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	for i := 0; i < 5; i++ {
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
		c.t = c.t.Add(time.Minute)
	}
	c.t = c.t.Add(20 * time.Minute) // a lull
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "since=2026-12-09T01:00:00Z") || !strings.Contains((*lines)[0], "refusals=6") {
		t.Fatalf("burst, lull, burst was not one sequence: %v", *lines)
	}
}

func TestSupplyWatchIdleModelWritesNothing(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), quota403) // one refusal, then nobody calls
	c.t = c.t.Add(24 * time.Hour)
	if len(*lines) != 0 {
		t.Fatalf("an idle model wrote a line: %v", *lines)
	}
}

// G15 every key and pool label of the watcher's catalogue is something the sweep's
// patterns can read, and pool members are spelled as the supported models are.
func TestSupplyCatalogFitsTheSweepsCharacterSetsAndSpelling(t *testing.T) {
	down := shellConst(t, "DOWN_PATTERN")
	trip := shellConst(t, "TRIP_PATTERN")
	up := shellConst(t, "UP_PATTERN")
	pre := "2026-12-08T05:42:45+0000 host gateway[1]: "
	cat := supplyCatalogFromCatalog()
	// every supported model is watched, spelled as the supported model is
	for _, m := range modelcatalog.SupportedModels() {
		if _, ok := cat[m.Provider+"/"+strings.TrimSpace(m.ID)]; !ok {
			t.Errorf("supported model %s/%s is not in the watcher's catalogue", m.Provider, m.ID)
		}
	}
	// the gateway's own lines, for every key (pool-less models included), are
	// lines the sweep reads
	for key := range cat {
		c := &watchClock{t: time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC)}
		var out []string
		w := newSupplyWatch(cat, c.now, func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) })
		i := strings.Index(key, "/")
		prov, model := key[:i], key[i+1:]
		w.observe(prov, model, context.Background(), quota403)
		c.t = c.t.Add(16 * time.Minute)
		w.observe(prov, model, context.Background(), quota403)
		w.trip(prov, model, 1)
		w.observe(prov, model, context.Background(), nil)
		if len(out) != 3 {
			t.Errorf("%s: want a down, a trip and an up line, got %v", key, out)
			continue
		}
		for j, re := range []*regexp.Regexp{down, trip, up} {
			if !re.MatchString(pre + out[j]) {
				t.Errorf("the sweep cannot read the gateway's own line for %s: %s", key, out[j])
			}
		}
	}
	for name, members := range modelcatalog.Pools() {
		for _, m := range members {
			if _, ok := modelcatalog.Lookup(m.Provider, m.Model); !ok {
				t.Errorf("pool %s member %s/%s is not a supported model under the same spelling (its key would differ)", name, m.Provider, m.Model)
			}
		}
	}
}

// G15b the sweep reads the spellings the catalogue uses today and may use next, with no help
// from the catalogue: a tilde, a colon beside a slash, capitals and dots in the model. The fixture keys
// are fixed here so this fails by itself when the sweep's character sets cannot read one of them.
func TestSupplySweepReadsFixtureModelSpellings(t *testing.T) {
	down := shellConst(t, "DOWN_PATTERN")
	trip := shellConst(t, "TRIP_PATTERN")
	up := shellConst(t, "UP_PATTERN")
	pre := "2026-12-08T05:42:45+0000 host gateway[1]: "
	keys := []string{
		"openrouter/~recursive/flint-latest:free",
		"openrouter/meta/muse-ember-1.1:free",
		"synthetic/hf:thinkingmachines/Inkling-2-Mini",
		"opencode-go/subq-savant-1.4-free",
	}
	cat := map[string][]string{}
	for _, k := range keys {
		cat[k] = []string{"default:member"}
	}
	for _, key := range keys {
		c := &watchClock{t: time.Date(2026, 12, 8, 5, 0, 0, 0, time.UTC)}
		var out []string
		w := newSupplyWatch(cat, c.now, func(f string, a ...any) { out = append(out, fmt.Sprintf(f, a...)) })
		i := strings.Index(key, "/")
		prov, model := key[:i], key[i+1:]
		w.observe(prov, model, context.Background(), quota403)
		c.t = c.t.Add(16 * time.Minute)
		w.observe(prov, model, context.Background(), quota403)
		w.trip(prov, model, 1)
		w.observe(prov, model, context.Background(), nil)
		if len(out) != 3 {
			t.Errorf("%s: want a down, a trip and an up line, got %v", key, out)
			continue
		}
		for j, re := range []*regexp.Regexp{down, trip, up} {
			m := re.FindStringSubmatch(pre + out[j])
			if m == nil {
				t.Errorf("the sweep cannot read the gateway's line for %s: %s", key, out[j])
				continue
			}
			if m[2]+"/"+m[3] != key {
				t.Errorf("the sweep reads %s/%s from the line for %s", m[2], m[3], key)
			}
		}
	}
}

// G2b the same day at the cadence a real computer gives it. A computer that finds
// a model refusing holds it (internal/toolregistry/toolloop.go QuotaLedger: a
// quota hold follows the breaker's 5 minutes doubling to 1 hour; a hard failure
// is held 15 minutes doubling to 6 hours, quota_ledger_state.go) and stops dialling it,
// so the gateway sees one probe a hold, not a call a minute. The first line must
// still come by 05:45 and then at each probe.
func TestSupplyWatchReplaysDec8AtTheLedgersProbeCadence(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 8, 5, 26, 45, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), nil)      // the last success
	w.observe("devin", "swe-2-flash", context.Background(), quota403) // the first refusal, then the hold
	hold := 5 * time.Minute
	var first time.Time
	probes := 0
	for c.t.Before(time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)) {
		c.t = c.t.Add(hold)
		before := len(*lines)
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
		probes++
		if len(*lines) > before && first.IsZero() {
			first = c.t
		}
		if hold < time.Hour {
			hold *= 2
		}
	}
	if first.IsZero() || first.After(time.Date(2026, 12, 8, 5, 45, 0, 0, time.UTC)) {
		t.Fatalf("first line at %v, want by 05:45Z", first)
	}
	// no line at the probe 5 minutes in; one at every probe from 15 minutes in
	if len(*lines) != probes-1 {
		t.Fatalf("lines=%d for %d probes: want a line at every probe from the 15th minute", len(*lines), probes)
	}
}

// G17 seat 1's replay: probes a few seconds after each hold of 15m, 30m, 1h, 2h,
// 4h, 6h, 6h, 6h ... out to 61 hours. A line at every probe from 15 minutes in;
// the six-hour holds must not end the sequence; no UP line without a success.
func TestSupplyWatchHardHoldReplayWritesALineAtEveryProbeTo61Hours(t *testing.T) {
	start := time.Date(2026, 12, 8, 5, 26, 45, 0, time.UTC)
	c := &watchClock{t: start}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	holds := []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, 2 * time.Hour, 4 * time.Hour}
	probes := 0
	for i := 0; c.t.Sub(start) < 61*time.Hour; i++ {
		h := 6 * time.Hour
		if i < len(holds) {
			h = holds[i]
		}
		c.t = c.t.Add(h + 3*time.Second)
		before := len(*lines)
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
		probes++
		if len(*lines) != before+1 {
			t.Fatalf("probe %d at +%v wrote no line (the sequence was ended by a silence)", probes, c.t.Sub(start))
		}
	}
	for _, l := range *lines {
		if strings.Contains(l, "SUPPLY-MODEL-UP") || !strings.Contains(l, "since=2026-12-08T05:26:45Z") {
			t.Fatalf("a probe line lost the sequence's start: %s", l)
		}
	}
	// a success: exactly one UP line; a second success writes none
	c.t = c.t.Add(time.Minute)
	w.observe("devin", "swe-2-flash", context.Background(), nil)
	w.observe("devin", "swe-2-flash", context.Background(), nil)
	var ups []string
	for _, l := range *lines {
		if strings.Contains(l, "SUPPLY-MODEL-UP") {
			ups = append(ups, l)
		}
	}
	if len(ups) != 1 || !strings.HasPrefix(ups[0], "gateway: SUPPLY-MODEL-UP provider=devin model=swe-2-flash down_since=2026-12-08T05:26:45Z refusals=") {
		t.Fatalf("want exactly one UP line, got %v", ups)
	}
}

// G18 an UP line only ends a sequence that was reported: a refusal run that never
// wrote a DOWN line (a blip) or a bare success writes none; a trip counts as reported.
func TestSupplyWatchUpLineOnlyAfterAReportedSequence(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), nil) // no sequence
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	c.t = c.t.Add(5 * time.Minute)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	w.observe("devin", "swe-2-flash", context.Background(), nil) // a blip that wrote nothing
	if len(*lines) != 0 {
		t.Fatalf("an unreported sequence or a bare success wrote a line: %v", *lines)
	}
	w.trip("devin", "swe-2-flash", 1)
	w.observe("devin", "swe-2-flash", context.Background(), nil) // a trip, then a success
	if len(*lines) != 2 || !strings.HasPrefix((*lines)[1], "gateway: SUPPLY-MODEL-UP provider=devin model=swe-2-flash down_since=") {
		t.Fatalf("a trip then a success wrote no UP line: %v", *lines)
	}
}

// G19 the boundaries of the two remaining time constants.
func TestSupplyWatchBoundaries(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	c.t = c.t.Add(15*time.Minute - time.Second)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines) != 0 {
		t.Fatalf("a line one second before 15 minutes: %v", *lines)
	}
	c.t = c.t.Add(time.Second)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines) != 1 {
		t.Fatalf("no line at exactly 15 minutes: %v", *lines)
	}
	c.t = c.t.Add(5*time.Minute - time.Second)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines) != 1 {
		t.Fatalf("a second line one second before five minutes: %v", *lines)
	}
	c.t = c.t.Add(time.Second)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines) != 2 {
		t.Fatalf("no second line at exactly five minutes: %v", *lines)
	}
}

// G20 the restart case, and the sweep's reading of it (J18 in the shell suite).
func TestSupplyWatchFirstSuccessAfterStartWritesOneUp(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	var lines []string
	w := newSupplyWatch(supplyCatalogFromCatalog(), c.now, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
	// restart, one refusal, a success before a second refusal: nothing was reported
	w.observe("opencode-go", "iceman-contributor-free", context.Background(), quota403)
	c.t = c.t.Add(time.Minute)
	w.observe("opencode-go", "iceman-contributor-free", context.Background(), nil)
	want := "gateway: SUPPLY-MODEL-UP provider=opencode-go model=iceman-contributor-free down_since=- refusals=0"
	if len(lines) != 1 || lines[0] != want {
		t.Fatalf("want exactly %q, got %v", want, lines)
	}
	w.observe("opencode-go", "iceman-contributor-free", context.Background(), nil)
	if len(lines) != 1 {
		t.Fatalf("a second success wrote a line: %v", lines)
	}
	// a success for a model never refused: also one, once (bounded by the catalogue)
	w.observe("opencode-go", "beam-free", context.Background(), nil)
	w.observe("opencode-go", "beam-free", context.Background(), nil)
	if len(lines) != 2 {
		t.Fatalf("the first success of another model: %v", lines)
	}
	// a reported sequence's own UP keeps its real start and is not doubled
	for i := 0; i < 20; i++ {
		c.t = c.t.Add(time.Minute)
		w.observe("openrouter", "recursive/flint-v1.0:free", context.Background(), quota403)
	}
	w.observe("openrouter", "recursive/flint-v1.0:free", context.Background(), nil)
	w.observe("openrouter", "recursive/flint-v1.0:free", context.Background(), nil)
	ups := 0
	for _, l := range lines {
		if strings.Contains(l, "model=recursive/flint-v1.0:free") && strings.Contains(l, "SUPPLY-MODEL-UP") {
			ups++
			if strings.Contains(l, "down_since=-") {
				t.Fatalf("a reported sequence's UP lost its start: %s", l)
			}
		}
	}
	if ups != 1 {
		t.Fatalf("want one UP for the reported sequence, got %d: %v", ups, lines)
	}
}

// G21 a lone, never-reported refusal expires after 24 hours; a reported sequence never.
func TestSupplyWatchLoneRefusalsExpireButReportedSequencesDoNot(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	c.t = c.t.Add(24 * time.Hour) // exactly 24 hours: still the same sequence
	w.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "since=2026-12-01T01:00:00Z") {
		t.Fatalf("at exactly 24 hours the sequence must stand: %v", *lines)
	}
	// the second model: one second past 24 hours: dropped, a new sequence of one
	c2 := &watchClock{t: time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)}
	w2, lines2 := newTestWatch(c2)
	w2.observe("devin", "swe-2-flash", context.Background(), quota403)
	c2.t = c2.t.Add(24*time.Hour + time.Second)
	w2.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines2) != 0 {
		t.Fatalf("two lone refusals more than a day apart made a line: %v", *lines2)
	}
	// a week apart, reported: the 61-hour replay covers it; here a reported sequence after 8 days
	c3 := &watchClock{t: time.Date(2026, 12, 1, 1, 0, 0, 0, time.UTC)}
	w3, lines3 := newTestWatch(c3)
	w3.observe("devin", "swe-2-flash", context.Background(), quota403)
	c3.t = c3.t.Add(20 * time.Minute)
	w3.observe("devin", "swe-2-flash", context.Background(), quota403) // reported
	c3.t = c3.t.Add(8 * 24 * time.Hour)
	w3.observe("devin", "swe-2-flash", context.Background(), quota403)
	if len(*lines3) != 2 || !strings.Contains((*lines3)[1], "since=2026-12-01T01:00:00Z") {
		t.Fatalf("silence ended a reported sequence: %v", *lines3)
	}
}

// The sweep treats a capped provider as always listed in the hourly line (an absent
// one is a baseline, an uncapped one is listed only once it has spent): paid_budget.go
// blockLocked(withEmptyCapped) from Snapshot, printed by SummaryLine for every provider
// of the snapshot. A fresh ledger prints each capped provider at $0.
func TestSpendLineListsEveryCappedProviderEvenAtZero(t *testing.T) {
	s := NewPaidSpend("", map[string]float64{"bedrock": 40, "river": 10}, func() time.Time { return time.Date(2026, 12, 9, 0, 5, 0, 0, time.UTC) })
	got := s.SummaryLine()
	if !strings.Contains(got, "bedrock $0.00/40") || !strings.Contains(got, "river $0.00/10") {
		t.Fatalf("a capped provider at zero is not listed: %s", got)
	}
	if strings.Contains(got, "synthetic") {
		t.Fatalf("an uncapped provider with no spend is listed: %s", got)
	}
}

// Round six (review of the whole tree, finding 1 and 4, 2).
//
//  H1 the gateway's own Devin pacing answer (QuotaExhaustedError{Shed:true}, built
//     before any vendor call) is counted as the model refusing: a shed answer for 16
//     minutes writes SUPPLY-MODEL-DOWN, and the sweep mails "model down" for pacing.
//  H2 a shed answer counts as a success (it must end nothing and open nothing), or
//     extends or clears a REAL refusal sequence.
//  H3 the paid budget's refusal (an answer the gateway makes without asking the vendor)
//     reaches the watch: it sits OUTSIDE the breaker (paidSpendProvider wraps the
//     breakers), so a capped provider's own refusal never counts; held by a test.
//  H4 the text "circuit open" inside an upstream error counts as the breaker's own
//     open answer; only the breaker's typed error does.
//  H5 a model's lines reach the journal in another order than the decisions: a success
//     that decides after a refusal's DOWN line logs its UP line first.

func TestSupplyWatchPacingShedIsNeitherARefusalNorASuccess(t *testing.T) {
	clock := &fakeClock{now: pacerT0.Add(5 * time.Minute)}
	var lines []string
	// Devin is no longer in the real catalogue (owner 2026-12-10), so a fake
	// one names the model this test drives; with the real catalogue the watch
	// half would assert nothing about a catalogued model.
	w := newSupplyWatch(map[string][]string{"devin/swe-2-flash": {"default:lead"}}, clock.Now, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
	stub := &devinStub{input: 100_000}
	cbp := NewCircuitBreakingProvider(stub, health.BreakerConfig{FailureThreshold: 5, OpenTimeout: 30 * time.Second, Now: clock.Now})
	cbp.supply = w
	// Past the reserve line: every sheddable call is answered by the gateway.
	cbp.pacer.record(int(devinCeilingStart), true)
	shed := 0
	for i := 0; i < 18; i++ {
		_, err := cbp.Call(context.Background(), provider.LLMRequest{Model: "swe-2-flash", CacheKey: fmt.Sprintf("thread-%03d", i)})
		if q, ok := provider.AsQuotaExhausted(err); ok && q.Shed {
			shed++
		}
		clock.Advance(time.Minute)
	}
	if shed != 18 {
		t.Fatalf("shed %d of 18 calls; the test needs the pacer to answer them all", shed)
	}
	if stub.calls != 0 {
		t.Fatalf("the vendor was called %d times; a shed answer is the gateway's own", stub.calls)
	}
	for _, l := range lines {
		if strings.Contains(l, "SUPPLY-") {
			t.Errorf("the gateway's own pacing wrote a supply line: %s", l)
		}
	}
	if st := w.state["devin/swe-2-flash"]; st != nil {
		t.Errorf("a shed answer opened a sequence: %+v", st)
	}
	if w.upDone["devin/swe-2-flash"] {
		t.Errorf("a shed answer was counted as the model's first success")
	}
}

func TestSupplyWatchShedDoesNotTouchARealSequence(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	w, lines := newTestWatch(c)
	shed := &provider.QuotaExhaustedError{Provider: "devin", Model: "swe-2-flash", Shed: true, RetryAt: c.t.Add(time.Minute), RetryAtEstimated: true}
	w.observe("devin", "swe-2-flash", context.Background(), quota403) // a real refusal at 01:00
	c.t = c.t.Add(16 * time.Minute)
	w.observe("devin", "swe-2-flash", context.Background(), shed) // 01:16, pacing: not a refusal, so no line
	if len(*lines) != 0 {
		t.Fatalf("a shed answer 16 minutes into a sequence wrote a line: %v", *lines)
	}
	w.observe("devin", "swe-2-flash", context.Background(), quota403) // the next real refusal: the sequence is intact
	if len(*lines) != 1 || !strings.Contains((*lines)[0], "SUPPLY-MODEL-DOWN") || !strings.Contains((*lines)[0], "refusals=2") {
		t.Fatalf("a shed answer in the middle changed the sequence: %v", *lines)
	}
	c.t = c.t.Add(time.Minute)
	w.observe("devin", "swe-2-flash", context.Background(), shed)
	if len(*lines) != 1 {
		t.Fatalf("a shed answer after a DOWN line was counted as a success or a refusal: %v", *lines)
	}
}

func TestSupplyWatchPaidBudgetRefusalNeverReachesTheWatch(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	var lines []string
	w := newSupplyWatch(supplyCatalogFromCatalog(), c.now, func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) })
	inner := &scriptedProvider{name: "bedrock"}
	cbp := NewCircuitBreakingProvider(inner, health.BreakerConfig{Now: c.now})
	cbp.supply = w
	spend := NewPaidSpend("", map[string]float64{"bedrock": 1}, c.now)
	spend.Record("bedrock", "vm-a", "us.anthropic.claude-haiku-5-5-20260101-v1:0", provider.Usage{InputTokens: 10_000_000})
	// The ledger wraps the breaker (SetPaidSpend: "after the circuit breakers are registered").
	capped := &paidSpendProvider{inner: cbp, spend: spend}
	for i := 0; i < 20; i++ {
		_, err := capped.Call(context.Background(), provider.LLMRequest{Model: "us.anthropic.claude-haiku-5-5"})
		if !provider.IsQuotaExhausted(err) {
			t.Fatalf("call %d: want the budget's quota refusal, got %v", i, err)
		}
		c.t = c.t.Add(time.Minute)
	}
	if inner.n != 0 {
		t.Fatalf("the vendor was called %d times through a spent budget", inner.n)
	}
	if len(lines) != 0 || len(w.state) != 0 || len(w.upDone) != 0 {
		t.Fatalf("the budget's own refusal reached the watch: lines=%v state=%v", lines, w.state)
	}
}

func TestSupplyRefusalIsTheBreakersTypedAnswerNotItsWording(t *testing.T) {
	ctx := context.Background()
	// An upstream error that merely contains the words (a guest's text echoed) is no refusal.
	echoed := errors.New("opencode-go: status 400 bad request: the prompt said circuit open")
	if supplyRefusal(ctx, echoed) {
		t.Errorf("an upstream error with the words 'circuit open' counted as a refusal")
	}
	// The breaker's own answers, built the way execute builds them, are.
	for _, e := range []error{
		newBreakerOpenError("bedrock", "us.anthropic.claude-haiku-5-5", false),
		newBreakerOpenError("bedrock", "", true),
		fmt.Errorf("wrapped: %w", newBreakerOpenError("bedrock", "x", false)),
	} {
		if !supplyRefusal(ctx, e) {
			t.Errorf("the breaker's own open answer %q is not counted", e)
		}
	}
	// Same text as before, for the guest that reads it.
	if got := newBreakerOpenError("bedrock", "m", false).Error(); got != "provider bedrock model m: circuit open (model unhealthy)" {
		t.Errorf("model wording changed: %q", got)
	}
	if got := newBreakerOpenError("bedrock", "", true).Error(); got != "provider bedrock: circuit open (upstream unhealthy)" {
		t.Errorf("provider wording changed: %q", got)
	}
}

// H5: the journal order of one model's lines is the order of the decisions.
func TestSupplyWatchLinesReachTheJournalInDecisionOrder(t *testing.T) {
	c := &watchClock{t: time.Date(2026, 12, 9, 1, 0, 0, 0, time.UTC)}
	var mu sync.Mutex
	var order []string
	entered, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	w := newSupplyWatch(map[string][]string{"devin/swe-2-flash": {"default:lead"}}, c.now, func(f string, a ...any) {
		l := fmt.Sprintf(f, a...)
		if strings.Contains(l, "SUPPLY-MODEL-DOWN") {
			once.Do(func() { close(entered) })
			<-release // a journal that is slow to take the line
		}
		mu.Lock()
		order = append(order, l)
		mu.Unlock()
	})
	w.upDone["devin/swe-2-flash"] = true
	for i := 0; i < 15; i++ {
		w.observe("devin", "swe-2-flash", context.Background(), quota403)
		c.t = c.t.Add(time.Minute)
	}
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); w.observe("devin", "swe-2-flash", context.Background(), quota403) }() // decides DOWN, then blocks writing
	<-entered
	upDone := make(chan struct{})
	go func() { defer wg.Done(); w.observe("devin", "swe-2-flash", context.Background(), nil); close(upDone) }() // decides UP after it
	select {
	case <-upDone: // the buggy order: the UP is written while the DOWN is still on its way
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	wg.Wait()
	mu.Lock()
	defer mu.Unlock()
	if len(order) != 2 || !strings.Contains(order[0], "SUPPLY-MODEL-DOWN") || !strings.Contains(order[1], "SUPPLY-MODEL-UP") {
		t.Fatalf("the journal holds %v; the DOWN decided first and must be written first", order)
	}
}
