package editorial

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/sectionlist"
)

func houseScoreHashes() (sectionlist.Published, map[string]string) {
	list := sectionlist.House()
	pub := list.Published()
	hashes := map[string]string{}
	for i, e := range pub.Entries {
		hashes[list.Sections[i].ID] = e.Hash
	}
	return pub, hashes
}

func writeOverlayFile(t *testing.T, dir, name string, raw []byte, modTime time.Time) *ScoreOverlay {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, raw, 0o444); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, modTime, modTime); err != nil {
		t.Fatal(err)
	}
	ov, err := LoadScoreOverlay(path)
	if err != nil {
		t.Fatal(err)
	}
	return ov
}

func TestScoreOverlayMissingStaleInvalidExplicitZeroSectionsAndBasis(t *testing.T) {
	ctx := context.Background()
	p, err := Open(filepath.Join(t.TempDir(), "proj.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	epoch := "computer-paper:reducer-7"
	evs := []Event{
		publishStep(t, 1, "evt-a", "pub-a", "doc-a", 1, "Alpha", floatPtr(0.8), nil, nil, testClock(0), "alpha story body with enough words."),
		publishStep(t, 2, "evt-b", "pub-b", "doc-b", 1, "Beta", floatPtr(0.5), nil, nil, testClock(1), "beta story body with enough words."),
		publishStep(t, 3, "evt-c", "pub-c", "doc-c", 1, "Gamma", nil, nil, nil, testClock(2), "gamma story body with enough words."),
		publishStep(t, 4, "evt-d", "pub-d", "doc-d", 1, "Delta", floatPtr(0), nil, nil, testClock(3), "delta story body with enough words."),
	}
	cur, err := p.ApplyWithExpectation(ctx, epoch, nil, evs)
	if err != nil {
		t.Fatal(err)
	}
	clock := testClock(3600)
	baseOpts := WitnessOptions{Head: cur.HeadSequence, Clock: clock, Epoch: epoch, HeadDigest: cur.HeadDigest}

	pub, hashes := houseScoreHashes()
	rawOverlay, err := json.Marshal(map[string]any{
		"version":      1,
		"section_list": pub,
		"scores": map[string]any{
			"pub-a": map[string]any{
				"revision": 1, "prominence": 0, "promo": true,
				"section_p": map[string]any{
					hashes["world"]: 0.80, hashes["us"]: 0.65, hashes["sports"]: 0.90,
				},
			},
			"pub-b": map[string]any{
				"revision": 1, "promo": false, "section": "sports",
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	overlay := writeOverlayFile(t, t.TempDir(), "scores.json", rawOverlay, clock.Add(-time.Hour))

	opts := baseOpts
	opts.ScoreOverlay = overlay
	w, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if w.ScoreFileStatus != "applied" || w.ScoreFileSHA256 != overlay.SHA256 || w.ScoreFileModTime == "" || w.ScoreFileSource != overlay.Source {
		t.Fatalf("score file identity/status = %+v", w)
	}
	byID := map[string]WitnessStory{}
	for _, s := range w.Stories {
		byID[s.PublicationID] = s
	}
	a := byID["pub-a"]
	if !a.ProminencePresent || a.Prominence == nil || *a.Prominence != 0 || a.ProminenceSource != "score_file" || !a.Promo {
		t.Fatalf("pub-a explicit-zero overlay score = %+v", a)
	}
	if a.Section != "sports" || len(a.Sections) != 3 || a.Sections[0] != "world" || a.Sections[1] != "us" || a.Sections[2] != "sports" || a.SectionFallback {
		t.Fatalf("pub-a sections = %+v", a)
	}
	if !strings.Contains(a.ScoreBasis, "prominence_source=score_file") || !strings.Contains(a.ScoreBasis, "score_file_status=applied") || !strings.Contains(a.ScoreBasis, "score_file_sha256="+overlay.SHA256) {
		t.Fatalf("pub-a score basis = %q", a.ScoreBasis)
	}
	b := byID["pub-b"]
	if b.Prominence == nil || *b.Prominence != 0.5 || b.ProminenceSource != "manifest" {
		t.Fatalf("pub-b row without prominence keeps manifest = %+v", b)
	}
	if b.Section != "sports" || len(b.Sections) != 1 || b.Sections[0] != "sports" {
		t.Fatalf("pub-b legacy row under list = %+v", b)
	}
	c := byID["pub-c"]
	if c.ProminencePresent || c.Prominence != nil || c.ProminenceSource != "absent" || c.Section != "" || len(c.Sections) != 0 {
		t.Fatalf("pub-c absent manifest score = %+v", c)
	}
	d := byID["pub-d"]
	if !d.ProminencePresent || d.Prominence == nil || *d.Prominence != 0 || d.ProminenceSource != "manifest" {
		t.Fatalf("pub-d manifest explicit zero = %+v", d)
	}

	// Section filter restricts candidates before ranking and accounts for
	// every other publication with an explicit exclusion.
	secOpts := opts
	secOpts.Section = "sports"
	sw, err := p.Witness(ctx, secOpts)
	if err != nil {
		t.Fatal(err)
	}
	if sw.SectionFilter != "sports" || len(sw.Stories) != 2 {
		t.Fatalf("sports witness = %+v", sw)
	}
	for _, s := range sw.Stories {
		if s.PublicationID != "pub-a" && s.PublicationID != "pub-b" {
			t.Fatalf("sports witness included %s", s.PublicationID)
		}
	}
	secEx := map[string]string{}
	for _, ex := range sw.Exclusions {
		secEx[ex.PublicationID] = ex.Reason
	}
	if secEx["pub-c"] != "section_not_member" || secEx["pub-d"] != "section_not_member" {
		t.Fatalf("section exclusions = %+v", sw.Exclusions)
	}
	// Full reconstruction is identical with the same immutable overlay.
	full, err := FullWitness(evs, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(full, w) {
		t.Fatalf("full witness with overlay differs from incremental")
	}
	fullSec, err := FullWitness(evs, secOpts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fullSec, sw) {
		t.Fatalf("full section witness differs from incremental")
	}

	// Invalid new-list section is refused; a legacy section stays accepted
	// and yields no stories when the list/overlay does not place any.
	invalid := opts
	invalid.Section = "basketball"
	if _, err := p.Witness(ctx, invalid); !errors.Is(err, ErrInvalidSection) {
		t.Fatalf("invalid section err = %v, want ErrInvalidSection", err)
	}
	legacy := opts
	legacy.Section = "us_politics"
	lw, err := p.Witness(ctx, legacy)
	if err != nil || len(lw.Stories) != 0 {
		t.Fatalf("legacy empty section witness = stories %d err %v", len(lw.Stories), err)
	}

	// Missing overlay: manifest values only, no sections.
	missingOpts := baseOpts
	mw, err := p.Witness(ctx, missingOpts)
	if err != nil {
		t.Fatal(err)
	}
	if mw.ScoreFileStatus != "missing" || mw.ScoreFileSHA256 != "" {
		t.Fatalf("missing overlay identity = %+v", mw)
	}
	missByID := map[string]WitnessStory{}
	for _, s := range mw.Stories {
		missByID[s.PublicationID] = s
	}
	if got := missByID["pub-a"]; got.Prominence == nil || *got.Prominence != 0.8 || got.ProminenceSource != "manifest" || got.Promo || got.Section != "" || len(got.Sections) != 0 {
		t.Fatalf("missing overlay pub-a = %+v", got)
	}
	if got := missByID["pub-d"]; !got.ProminencePresent || got.Prominence == nil || *got.Prominence != 0 || got.ProminenceSource != "manifest" {
		t.Fatalf("missing overlay pub-d explicit zero = %+v", got)
	}
	fullMissing, err := FullWitness(evs, missingOpts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fullMissing, mw) {
		t.Fatalf("missing-overlay full witness differs")
	}

	// Stale overlay (>24h at explicit witness clock) is ignored as a whole.
	stale := &ScoreOverlay{Raw: overlay.Raw, SHA256: overlay.SHA256, ModTime: clock.Add(-25 * time.Hour), Source: overlay.Source}
	staleOpts := baseOpts
	staleOpts.ScoreOverlay = stale
	stw, err := p.Witness(ctx, staleOpts)
	if err != nil {
		t.Fatal(err)
	}
	if stw.ScoreFileStatus != "stale" || stw.ScoreFileSHA256 != overlay.SHA256 {
		t.Fatalf("stale overlay identity = %+v", stw)
	}
	staleByID := map[string]WitnessStory{}
	for _, s := range stw.Stories {
		staleByID[s.PublicationID] = s
	}
	if got := staleByID["pub-a"]; got.Prominence == nil || *got.Prominence != 0.8 || got.ProminenceSource != "manifest" || got.Promo || got.Section != "" {
		t.Fatalf("stale overlay pub-a = %+v", got)
	}
	staleSection := staleOpts
	staleSection.Section = "sports"
	if _, err := p.Witness(ctx, staleSection); !errors.Is(err, ErrInvalidSection) {
		t.Fatalf("stale sports section err = %v, want ErrInvalidSection", err)
	}
	staleLegacy := staleOpts
	staleLegacy.Section = "world"
	slw, err := p.Witness(ctx, staleLegacy)
	if err != nil || len(slw.Stories) != 0 || len(slw.Exclusions) != 4 {
		t.Fatalf("stale legacy section witness stories=%d exclusions=%d err=%v", len(slw.Stories), len(slw.Exclusions), err)
	}

	// Corrupt or unsupported-version overlay is recorded as invalid and
	// ignored, matching production's ignored bad file.
	for name, raw := range map[string][]byte{
		"corrupt": []byte(`{"version":1,"scores":{`),
		"version": []byte(`{"version":2,"scores":{}}`),
	} {
		badOverlay := &ScoreOverlay{Raw: raw, SHA256: shaHex(raw), ModTime: clock.Add(-time.Minute), Source: name + ".json"}
		badOpts := baseOpts
		badOpts.ScoreOverlay = badOverlay
		bw, err := p.Witness(ctx, badOpts)
		if err != nil {
			t.Fatalf("%s overlay witness: %v", name, err)
		}
		if bw.ScoreFileStatus != "invalid" || bw.ScoreFileSHA256 != badOverlay.SHA256 || bw.ScoreFileError == "" {
			t.Fatalf("%s overlay status = %+v", name, bw)
		}
		if got := bw.Stories; len(got) != 4 {
			t.Fatalf("%s overlay changed stories: %+v", name, got)
		}
	}

	// A declared digest that does not match the exact bytes is refused.
	tampered := baseOpts
	tampered.ScoreOverlay = &ScoreOverlay{Raw: overlay.Raw, SHA256: strings.Repeat("0", 64), ModTime: overlay.ModTime}
	if _, err := p.Witness(ctx, tampered); !errors.Is(err, ErrScoreOverlayMismatch) {
		t.Fatalf("tampered overlay err = %v, want ErrScoreOverlayMismatch", err)
	}
}

func TestWorldEventRecomputesOnlyDependentPublicationsWithFullParity(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "proj.db")
	p, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	epoch := "computer-paper:reducer-7"
	var events []Event
	seq := uint64(0)
	for i := 0; i < 10; i++ {
		seq++
		pub := fmt.Sprintf("pub-%d", i)
		doc := fmt.Sprintf("doc-%d", i)
		events = append(events, publishStep(t, seq, fmt.Sprintf("evt-base-%d", i), pub, doc, 1, "Story "+pub, floatPtr(0.4), nil, nil, testClock(i), "story body for "+pub+" with enough words."))
	}
	seq++
	events = append(events, publishStep(t, seq, "evt-shared-a", "pub-shared-a", "doc-shared", 1, "Shared A", floatPtr(0.5), nil, nil, testClock(20), "shared document story A body with enough words."))
	seq++
	events = append(events, publishStep(t, seq, "evt-shared-b", "pub-shared-b", "doc-shared", 1, "Shared B", floatPtr(0.6), nil, nil, testClock(21), "shared document story B body with enough words."))
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, events); err != nil {
		t.Fatal(err)
	}

	var calls []string
	materializeHook = func(id string) { calls = append(calls, id) }
	t.Cleanup(func() { materializeHook = nil })
	reset := func() { calls = nil }
	sortedCalls := func() []string {
		out := append([]string(nil), calls...)
		sort.Strings(out)
		return out
	}

	// One prominence forecast for doc-shared materializes only the two
	// publications whose document owns the world event.
	reset()
	fcShared := wmEventObject(t, "doc-shared", "doc-shared-rev-1", 24, 0.7, "", testClock(30))
	seq++
	evForecastShared := makeEvent(t, seq, "evt-forecast-shared", testClock(30), fcShared)
	events = append(events, evForecastShared)
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{evForecastShared}); err != nil {
		t.Fatal(err)
	}
	if got, want := sortedCalls(), []string{"pub-shared-a", "pub-shared-b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("forecast materialized %v, want %v", got, want)
	}

	// Its settlement also touches only the same dependent publications.
	reset()
	settleShared := wmSettlementObject(t, "wm:prominence:doc-shared:doc-shared-rev-1:24h", "met", testClock(90000))
	seq++
	evSettleShared := makeEvent(t, seq, "evt-settle-shared", testClock(90000), settleShared)
	events = append(events, evSettleShared)
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{evSettleShared}); err != nil {
		t.Fatal(err)
	}
	if got, want := sortedCalls(), []string{"pub-shared-a", "pub-shared-b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("settlement materialized %v, want %v", got, want)
	}

	// Forecast for doc-0 touches only pub-0; a citation linking the two
	// forecasts touches pub-0 plus the two doc-shared publications.
	reset()
	fcZero := wmEventObject(t, "doc-0", "doc-0-rev-1", 24, 0.3, "", testClock(31))
	seq++
	evForecastZero := makeEvent(t, seq, "evt-forecast-zero", testClock(31), fcZero)
	events = append(events, evForecastZero)
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{evForecastZero}); err != nil {
		t.Fatal(err)
	}
	if got, want := sortedCalls(), []string{"pub-0"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("doc-0 forecast materialized %v, want %v", got, want)
	}
	reset()
	cite := wmCitationObject(t, "wm:prominence:doc-0:doc-0-rev-1:24h", "wm:prominence:doc-shared:doc-shared-rev-1:24h", "supersedes", testClock(32))
	seq++
	evCite := makeEvent(t, seq, "evt-cite", testClock(32), cite)
	events = append(events, evCite)
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{evCite}); err != nil {
		t.Fatal(err)
	}
	if got, want := sortedCalls(), []string{"pub-0", "pub-shared-a", "pub-shared-b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("citation materialized %v, want %v", got, want)
	}

	// An unrelated edge kind and an unknown object kind do not materialize
	// any publication.
	reset()
	unrelatedEdge := objectgraph.Edge{EdgeID: "edge-unrelated", FromID: "obj:choir.publication:paper-owner:pub-0", ToID: "obj:other", Kind: "references", Metadata: mustRaw(t, map[string]any{}), CreatedAt: testClock(33)}
	edgeBundle := combineEdges(unrelatedEdge)
	seq++
	evUnrelated := makeEvent(t, seq, "evt-unrelated-edge", testClock(33), edgeBundle)
	events = append(events, evUnrelated)
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{evUnrelated}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("unrelated edge materialized %v, want none", calls)
	}
	reset()
	otherObj := objectgraph.Object{CanonicalID: "obj:test:unrelated", ObjectKind: "choir.test_unrelated", OwnerID: "paper-owner", ComputerID: "computer-paper", ContentHash: "h", Body: mustRaw(t, map[string]any{"x": 1}), Metadata: mustRaw(t, map[string]any{}), CreatedAt: testClock(34), UpdatedAt: testClock(34)}
	seq++
	evOther := makeEvent(t, seq, "evt-other-object", testClock(34), otherObj)
	events = append(events, evOther)
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{evOther}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("unrelated object materialized %v, want none", calls)
	}

	// Out-of-order: a settlement for doc-9 arrives before its forecast. The
	// settlement has no indexed document yet and materializes nothing; the
	// later forecast materializes pub-9 and its materializer sees the
	// settlement through the indexed reference join.
	reset()
	settle9 := wmSettlementObject(t, "wm:prominence:doc-9:doc-9-rev-1:24h", "missed", testClock(90010))
	seq++
	evSettle9 := makeEvent(t, seq, "evt-settle-9", testClock(90010), settle9)
	events = append(events, evSettle9)
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{evSettle9}); err != nil {
		t.Fatal(err)
	}
	if len(calls) != 0 {
		t.Fatalf("settlement before forecast materialized %v, want none", calls)
	}
	reset()
	fc9 := wmEventObject(t, "doc-9", "doc-9-rev-1", 24, 0.2, "", testClock(35))
	seq++
	evForecast9 := makeEvent(t, seq, "evt-forecast-9", testClock(35), fc9)
	events = append(events, evForecast9)
	if _, err := p.ApplyWithExpectation(ctx, epoch, nil, []Event{evForecast9}); err != nil {
		t.Fatal(err)
	}
	if got, want := sortedCalls(), []string{"pub-9"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("late forecast materialized %v, want %v", got, want)
	}

	cur, err := p.Cursor(ctx)
	if err != nil {
		t.Fatal(err)
	}
	clock := testClock(100000)
	opts := WitnessOptions{Head: cur.HeadSequence, Clock: clock, Epoch: epoch, HeadDigest: cur.HeadDigest, Calibration: "cal-1", Eligibility: "news", AutopaperOwners: []string{"paper-owner"}}
	w, err := p.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	// The out-of-order settlement is visible at the witness clock and bound
	// to the revision its forecast names.
	var story9 WitnessStory
	for _, s := range w.Stories {
		if s.PublicationID == "pub-9" {
			story9 = s
		}
	}
	if len(story9.Forecasts) != 1 || !story9.Forecasts[0].Settled || story9.Forecasts[0].Verdict != "missed" {
		t.Fatalf("pub-9 forecast settlement = %+v", story9.Forecasts)
	}
	// All reconstruction paths agree at the same head, clock and overlay.
	full, err := FullWitness(events, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(w, full) || w.Digest != full.Digest {
		t.Fatalf("incremental witness differs from full reconstruction")
	}
	rebuildPath := filepath.Join(dir, "rebuilt.db")
	rebuilt, err := RebuildWithEpoch(ctx, rebuildPath, epoch, events)
	if err != nil {
		t.Fatal(err)
	}
	rw, err := rebuilt.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(rw, w) {
		t.Fatalf("rebuilt witness differs from incremental")
	}
	if err := rebuilt.Close(); err != nil {
		t.Fatal(err)
	}

	// Isolated derived rebuild repopulates the dependency index and yields
	// the same witness.
	if err := p.Close(); err != nil {
		t.Fatal(err)
	}
	sealDB(t, path)
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	migratedPath := filepath.Join(dir, "migrated.db")
	if err := os.WriteFile(migratedPath, raw, 0o640); err != nil {
		t.Fatal(err)
	}
	if err := MigrateRebuildDerived(ctx, migratedPath); err != nil {
		t.Fatal(err)
	}
	mp, err := Open(migratedPath)
	if err != nil {
		t.Fatal(err)
	}
	defer mp.Close()
	mw, err := mp.Witness(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(mw, w) {
		t.Fatalf("migrated derived witness differs from incremental")
	}
}
