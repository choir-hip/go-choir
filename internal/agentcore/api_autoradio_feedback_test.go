package agentcore

// Track 2, slice 1 (K14): POST /api/autoradio/feedback, the by_topic_band
// summary and the readable "How you listen" text. The failure list, written
// before the code:
//
//	F1  the same event_id twice writes two records, or answers anything but
//	    "duplicate" the second time;
//	F2  an event with a time after the computer's clock (even by a second) or
//	    7 days old, a speed
//	    outside 0.5 to 3, a negative or non-finite number of seconds, schema
//	    other than 1, an unknown surface, kind or explicit, or a bad event_id is
//	    stored, or fails the batch instead of being refused on its own;
//	F3  a batch of 0 or more than 50 events is taken; one of 50 is not;
//	F4  an event with more than 8 seeks is stored; one with 8 is refused;
//	F5  an unknown field (a device id, a client topic) anywhere in the body is
//	    taken, or the answer is not a 400;
//	F6  a caller with no authenticated owner, or a GET, reaches the route;
//	F7  an entry the sheet and the ledger do not know is stored; an entry only
//	    the ledger knows (it has left the sheet's tail) is refused;
//	F8  feedback settles a forecast, writes a settlement or a no-verdict record,
//	    or changes a settlement the run sheet's end op made;
//	F9  readOpPlaybackInfo prefers the op's number or the summary's inference
//	    over what the player said, or feedback changes what an entry without
//	    feedback reads as;
//	F10 by_topic_band counts a segment under a section the server did not
//	    record, miscounts heard and skipped, or the segment record lacks the
//	    section of the story it cites; a malformed section is taken;
//	F11 the learning read has no plain "How you listen" section, hides the
//	    topic and player rows the DJ reads, or the DJ's listening block lacks
//	    them;
//	F7b a settled entry that has left the sheet's 50-entry tail, with only its
//	    segment, forecast and settlement in the ledger, is refused;
//	F13 keep_end is sticky: a later skip, or a later play_end without keep_end,
//	    leaves it true, or an older event overrides a newer one;
//	F14 a resend of a stored event older than 7 days is refused for its age
//	    instead of answering duplicate; data after the JSON body is taken; a
//	    steer request with no notebook is not a 503 before it is read; a store
//	    that cannot be read is told as "not a take";
//	F12 an explicit more, less or mute does not take the steer route's path
//	    (the same notebook line, the same id), a mute names no publisher the
//	    server derived, or a refused tap is stored as feedback.

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/notebook"
	"github.com/yusefmosiah/go-choir/internal/runsheet"
	"github.com/yusefmosiah/go-choir/internal/types"
)

func fbPost(h *APIHandler, owner, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodPost, "/api/autoradio/feedback", strings.NewReader(body))
	if owner != "" {
		req.Header.Set("X-Authenticated-User", owner)
	}
	rec := httptest.NewRecorder()
	h.HandleAutoradioFeedback(rec, req)
	return rec
}

// fbEv is a valid event for the entry, with the overrides applied (a nil
// override deletes the field).
func fbEv(entry, id, kind string, over map[string]any) map[string]any {
	m := map[string]any{
		"schema": 1, "event_id": id, "surface": "phone", "occurred_at": time.Now().UTC().Format(time.RFC3339Nano),
		"entry_id": entry, "kind": kind,
	}
	for k, v := range over {
		if v == nil {
			delete(m, k)
		} else {
			m[k] = v
		}
	}
	return m
}

func fbBatch(events ...map[string]any) string {
	b, _ := json.Marshal(map[string]any{"events": events})
	return string(b)
}

func fbResults(t *testing.T, rec *httptest.ResponseRecorder) []feedbackResult {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("feedback: %d %s", rec.Code, rec.Body.String())
	}
	var out struct {
		Results []feedbackResult `json:"results"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out.Results
}

func fbOne(t *testing.T, h *APIHandler, ev map[string]any) feedbackResult {
	t.Helper()
	rs := fbResults(t, fbPost(h, progOwner, fbBatch(ev)))
	if len(rs) != 1 {
		t.Fatalf("want one result, got %v", rs)
	}
	return rs[0]
}

func withSections(m map[string]any) {
	c := progCandidates()
	c[0]["section"] = "world_news"
	c[2]["section"] = "business"
	m["candidates"] = c
}

// fbStretch runs a three-story stretch: A and B cite harbour-1 (world_news), C
// cites budget-3 (business).
func fbStretch(t *testing.T) (*Runtime, *APIHandler, *fakeNotebook, []string, []string) {
	t.Helper()
	rt, _ := radioRuntime(t, linesScript(
		titled("Story A", nil), titled("Story B", nil), titled("Story C", map[string]any{"cites": []any{"pub:budget-3@v1"}}),
	))
	h := NewAPIHandler(rt)
	fake := &fakeNotebook{}
	h.SetNotebook(fake)
	_, evs := progRun(t, rt, progBody(withSections, withRequestID("fb-1")))
	var entries, claims []string
	for _, s := range segmentEvents(evs) {
		entries = append(entries, s["entry_id"].(string))
		c, _ := s["claim_id"].(string)
		claims = append(claims, c)
	}
	if len(entries) != 3 {
		t.Fatalf("stretch: %d entries", len(entries))
	}
	return rt, h, fake, entries, claims
}

func feedbackTape(t *testing.T, rt *Runtime) []types.CommitmentRecord {
	t.Helper()
	return tape(t, rt, kindListenerFeedback)
}

func TestF1_ADuplicateEventIdIsOneRecord(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	ev := fbEv(entries[0], "ev-1", "play_end", map[string]any{"playback": map[string]any{"seconds_heard": 30.0}})
	if r := fbOne(t, h, ev); r.Status != feedbackApplied {
		t.Fatalf("(F1) first: %+v", r)
	}
	// The same id with other content is the same event: the first stands.
	ev2 := fbEv(entries[0], "ev-1", "skip", map[string]any{"playback": map[string]any{"seconds_heard": 2.0}})
	if r := fbOne(t, h, ev2); r.Status != feedbackDuplicate {
		t.Fatalf("(F1) second: %+v", r)
	}
	recs := feedbackTape(t, rt)
	if len(recs) != 1 || recs[0].RecordID != "fb:ev-1" || recs[0].SubjectRefs["event_kind"] != "play_end" {
		t.Fatalf("(F1) tape: %+v", recs)
	}
	// A batch that repeats an id inside itself: one applied, one duplicate.
	rs := fbResults(t, fbPost(h, progOwner, fbBatch(fbEv(entries[1], "ev-2", "skip", nil), fbEv(entries[1], "ev-2", "skip", nil))))
	if rs[0].Status != feedbackApplied || rs[1].Status != feedbackDuplicate {
		t.Errorf("(F1) in-batch: %+v", rs)
	}
	// The record is owner private and says so.
	label, _ := types.AutoradioKindLabel(kindListenerFeedback)
	if !types.NewLabelSet(recs[0].Provenance.Labels...).Has(label) || recs[0].SubjectRefs["desk"] != autoradioDesk {
		t.Errorf("(F1) labels %v refs %v", recs[0].Provenance.Labels, recs[0].SubjectRefs)
	}
}

func TestF2_OutOfRangeEventsAreRefusedOneByOneAndNothingIsClamped(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	e := entries[0]
	pb := func(k string, v any) map[string]any { return map[string]any{"playback": map[string]any{k: v}} }
	bad := []map[string]any{
		fbEv(e, "b-future", "skip", map[string]any{"occurred_at": time.Now().Add(10 * time.Minute).UTC().Format(time.RFC3339)}),
		fbEv(e, "b-old", "skip", map[string]any{"occurred_at": time.Now().Add(-8 * 24 * time.Hour).UTC().Format(time.RFC3339)}),
		fbEv(e, "b-notime", "skip", map[string]any{"occurred_at": "yesterday"}),
		fbEv(e, "b-fast", "speed", pb("speed", 3.5)),
		fbEv(e, "b-slow", "speed", pb("speed", 0.1)),
		fbEv(e, "b-negsec", "skip", pb("seconds_heard", -1.0)),
		fbEv(e, "b-hugesec", "skip", pb("position_seconds", 1e9)),
		fbEv(e, "b-rewinds", "replay", pb("rewinds", -2)),
		fbEv(e, "b-schema", "skip", map[string]any{"schema": 2}),
		fbEv(e, "b-surface", "skip", map[string]any{"surface": "watch"}),
		fbEv(e, "b-kind", "dance", nil),
		fbEv(e, "b-explicit", "tap", map[string]any{"explicit": "love"}),
		fbEv(e, "-bad id", "skip", nil),
		fbEv(e, "b-entry", "skip", map[string]any{"entry_id": "bad entry!"}),
	}
	// No allowance ahead of the clock: a second or four minutes ahead is refused.
	bad = append(bad,
		fbEv(e, "b-future-1s", "skip", map[string]any{"occurred_at": time.Now().Add(1100 * time.Millisecond).UTC().Format(time.RFC3339Nano)}),
		fbEv(e, "b-future-4m", "skip", map[string]any{"occurred_at": time.Now().Add(4 * time.Minute).UTC().Format(time.RFC3339)}),
	)
	good := fbEv(e, "ok-1", "skip", map[string]any{
		"occurred_at": time.Now().Add(-time.Second).UTC().Format(time.RFC3339Nano), // at or before now
		"playback":    map[string]any{"speed": 3.0, "seconds_heard": 3.0},
	})
	rs := fbResults(t, fbPost(h, progOwner, fbBatch(append(bad, good)...)))
	if len(rs) != len(bad)+1 {
		t.Fatalf("(F2) %d results for %d events", len(rs), len(bad)+1)
	}
	for i, r := range rs[:len(bad)] {
		if r.Status != feedbackRefused || r.Reason == "" {
			t.Errorf("(F2) event %d (%v): %+v", i, bad[i]["event_id"], r)
		}
	}
	if rs[len(bad)].Status != feedbackApplied {
		t.Errorf("(F2) the one good event: %+v", rs[len(bad)])
	}
	if recs := feedbackTape(t, rt); len(recs) != 1 || recs[0].RecordID != "fb:ok-1" {
		t.Errorf("(F2) only the good event is stored: %d records", len(recs))
	}
}

func TestF3_TheBatchBounds(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	mk := func(n int) string {
		evs := make([]map[string]any, n)
		for i := range evs {
			evs[i] = fbEv(entries[0], fmt.Sprintf("bt-%d", i), "seek", nil)
		}
		return fbBatch(evs...)
	}
	for name, body := range map[string]string{"empty": `{"events":[]}`, "none": `{}`, "fifty-one": mk(51)} {
		if rec := fbPost(h, progOwner, body); rec.Code != http.StatusBadRequest {
			t.Errorf("(F3) %s: %d", name, rec.Code)
		}
	}
	if n := len(feedbackTape(t, rt)); n != 0 {
		t.Fatalf("(F3) a refused batch wrote %d records", n)
	}
	if rs := fbResults(t, fbPost(h, progOwner, mk(50))); len(rs) != 50 || rs[49].Status != feedbackApplied {
		t.Errorf("(F3) fifty: %d results", len(rs))
	}
	if n := len(feedbackTape(t, rt)); n != 50 {
		t.Errorf("(F3) fifty events wrote %d records", n)
	}
}

func TestF4_AtMostEightSeeks(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	seeks := func(n int) map[string]any {
		s := make([]map[string]any, n)
		for i := range s {
			s[i] = map[string]any{"from": float64(i), "to": float64(i + 10)}
		}
		return map[string]any{"playback": map[string]any{"seeks": s}}
	}
	if r := fbOne(t, h, fbEv(entries[0], "sk-8", "seek", seeks(8))); r.Status != feedbackApplied {
		t.Errorf("(F4) eight seeks: %+v", r)
	}
	if r := fbOne(t, h, fbEv(entries[0], "sk-9", "seek", seeks(9))); r.Status != feedbackRefused || !strings.Contains(r.Reason, "at most 8") {
		t.Errorf("(F4) nine seeks: %+v", r)
	}
	if n := len(feedbackTape(t, rt)); n != 1 {
		t.Errorf("(F4) %d records", n)
	}
}

func TestF5_UnknownFieldsAreRefusedWholesale(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	good := fbEv(entries[0], "u-0", "skip", nil)
	with := func(k string, v any) map[string]any { m := fbEv(entries[0], "u-1", "skip", nil); m[k] = v; return m }
	cases := map[string]string{
		"device id":    fbBatch(good, with("device_id", "abc")),
		"client topic": fbBatch(with("topic", "sport")),
		"client show":  fbBatch(with("show", "Deep Economy")),
		"playback":     fbBatch(with("playback", map[string]any{"volume": 11})),
		"top level":    `{"events":[` + mustJSONStr(good) + `],"extra":1}`,
		"not json":     `{"events":`,
	}
	for name, body := range cases {
		if rec := fbPost(h, progOwner, body); rec.Code != http.StatusBadRequest {
			t.Errorf("(F5) %s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if n := len(feedbackTape(t, rt)); n != 0 {
		t.Errorf("(F5) a refused body wrote %d records (the good event beside the bad one included)", n)
	}
}

func mustJSONStr(v any) string { b, _ := json.Marshal(v); return string(b) }

func TestF6_OnlyTheAuthenticatedOwnerPosts(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	body := fbBatch(fbEv(entries[0], "a-1", "skip", nil))
	if rec := fbPost(h, "", body); rec.Code != http.StatusUnauthorized {
		t.Errorf("(F6) no owner: %d", rec.Code)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/autoradio/feedback", nil)
	req.Header.Set("X-Authenticated-User", progOwner)
	rec := httptest.NewRecorder()
	h.HandleAutoradioFeedback(rec, req)
	if rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("(F6) GET: %d", rec.Code)
	}
	// Another owner's feedback is on that owner's tape, never this one's.
	if rec := fbPost(h, "other-listener", body); rec.Code == http.StatusOK {
		if rs := fbResults(t, rec); rs[0].Status != feedbackRefused {
			t.Errorf("(F6) another owner's event for this owner's entry: %+v", rs[0])
		}
	}
	if n := len(feedbackTape(t, rt)); n != 0 {
		t.Errorf("(F6) %d records written by refused callers", n)
	}
}

func TestF7_TheEntryIsOnTheSheetOrInTheLedger(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	if r := fbOne(t, h, fbEv("d-nope", "e-1", "skip", nil)); r.Status != feedbackRefused || !strings.Contains(r.Reason, "entry_id") {
		t.Errorf("(F7) unknown entry: %+v", r)
	}
	if r := fbOne(t, h, fbEv(entries[0], "e-2", "skip", nil)); r.Status != feedbackApplied {
		t.Errorf("(F7) sheet entry: %+v", r)
	}
	// An entry the sheet no longer holds but the ledger does: a no-verdict
	// notice names it.
	nv, err := noVerdictRecord(progOwner, rt.cfg.ComputerID, "run-x", "claim-x", "op-x", "d-gone", noVerdictLeft, "left", 0, "", 0, "op", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := rt.store.AppendCommitmentRecord(context.Background(), progOwner, rt.cfg.ComputerID, nv); err != nil {
		t.Fatal(err)
	}
	if r := fbOne(t, h, fbEv("d-gone", "e-3", "skip", nil)); r.Status != feedbackApplied {
		t.Errorf("(F7) ledger-only entry: %+v", r)
	}
}

// F8: feedback is never a settlement. The forecast settles by the run sheet's
// end op alone, whatever the player said.
func TestF8_FeedbackNeverSettlesAForecast(t *testing.T) {
	rt, h, _, entries, claims := fbStretch(t)
	for i, e := range entries {
		rs := fbResults(t, fbPost(h, progOwner, fbBatch(
			fbEv(e, fmt.Sprintf("s-%d-a", i), "play_end", map[string]any{"playback": map[string]any{"seconds_heard": 999.0, "keep_end": true}}),
			fbEv(e, fmt.Sprintf("s-%d-b", i), "keep_listening", nil),
			fbEv(e, fmt.Sprintf("s-%d-c", i), "tap", map[string]any{"explicit": "more"}),
		)))
		for _, r := range rs {
			if r.Status != feedbackApplied {
				t.Fatalf("(F8) %+v", r)
			}
		}
	}
	if got := len(feedbackTape(t, rt)); got != 9 {
		t.Fatalf("(F8) %d feedback records", got)
	}
	if n := len(tape(t, rt, "autoradio.settlement")); n != 0 {
		t.Errorf("(F8) feedback wrote %d settlements", n)
	}
	if nv := noVerdicts(t, rt); len(nv) != 0 {
		t.Errorf("(F8) feedback wrote no-verdict records: %v", nv)
	}
	for i, c := range claims {
		if settlementOf(t, rt, c) != "" {
			t.Errorf("(F8) claim %d settled by feedback", i)
		}
	}
	// The end op settles, and the player's words afterwards do not change it.
	mustOps(t, h, phoneEnd(entries[0], "a", "skipped", "skipped", 0)...)
	if settlementOf(t, rt, claims[0]) != "false" {
		t.Fatalf("(F8) the skip op did not settle false: %q", settlementOf(t, rt, claims[0]))
	}
	n := len(tape(t, rt, "autoradio.settlement"))
	fbOne(t, h, fbEv(entries[0], "late-1", "play_end", map[string]any{"playback": map[string]any{"seconds_heard": 500.0, "keep_end": true}}))
	if got := len(tape(t, rt, "autoradio.settlement")); got != n || settlementOf(t, rt, claims[0]) != "false" {
		t.Errorf("(F8) a later event changed the settlement: %d -> %d, %q", n, got, settlementOf(t, rt, claims[0]))
	}
}

func TestF9_ReadOpPlaybackInfoPrefersWhatThePlayerSaid(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	ctx := context.Background()
	computer := rt.cfg.ComputerID
	f64 := func(v float64) *float64 { return &v }
	postSheetOpsFor(t, rt, progOwner,
		runsheet.Op{OpID: "p-on", By: runsheet.ByPhone, Op: runsheet.OpAired, ID: entries[0], State: runsheet.StateOnAir},
		runsheet.Op{OpID: "p-end", By: runsheet.ByPhone, Op: runsheet.OpAired, ID: entries[0], State: runsheet.StateSkipped, PositionSeconds: f64(12.5),
			Ended: &runsheet.Ended{Outcome: runsheet.OutcomeSkipped, At: time.Now().UTC().Format(time.RFC3339Nano), SecondsHeard: f64(12.5)}},
	)
	// No feedback: the op's own numbers, and a nil index changes nothing.
	base := readOpPlaybackInfo(ctx, rt.store, progOwner, computer, "p-end", entries[0], nil)
	if base.SecondsHeard == nil || *base.SecondsHeard != 12.5 || base.FromFeedback || base.KeepEndKnown {
		t.Fatalf("(F9) op only: %+v", base)
	}
	if got := readOpPlaybackInfo(ctx, rt.store, progOwner, computer, "p-end", entries[0], loadFeedback(ctx, rt.store, progOwner, computer)); got.FromFeedback {
		t.Fatalf("(F9) no feedback yet: %+v", got)
	}
	t0 := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339Nano)
	t1 := time.Now().Add(-1 * time.Minute).UTC().Format(time.RFC3339Nano)
	rs := fbResults(t, fbPost(h, progOwner, fbBatch(
		// Sent out of order: the later time wins, not the later arrival.
		fbEv(entries[0], "p-2", "play_end", map[string]any{"occurred_at": t1, "playback": map[string]any{"seconds_heard": 40.0, "speed": 1.5, "seeks": []map[string]any{{"from": 5.0, "to": 20.0}}, "rewinds": 2}}),
		fbEv(entries[0], "p-1", "seek", map[string]any{"occurred_at": t0, "playback": map[string]any{"seconds_heard": 7.0, "speed": 1.0}}),
		fbEv(entries[1], "q-1", "skip", nil),
	)))
	for _, r := range rs {
		if r.Status != feedbackApplied {
			t.Fatalf("(F9) %+v", r)
		}
	}
	fb := loadFeedback(ctx, rt.store, progOwner, computer)
	got := readOpPlaybackInfo(ctx, rt.store, progOwner, computer, "p-end", entries[0], fb)
	if !got.FromFeedback || got.SecondsHeard == nil || *got.SecondsHeard != 40 || got.Speed == nil || *got.Speed != 1.5 ||
		got.Rewinds != 2 || got.Seeks != 1 || !got.KeepEndKnown || got.KeepEnd {
		t.Errorf("(F9) feedback over the op: %+v", got)
	}
	// An entry with no feedback reads exactly as before.
	if other := readOpPlaybackInfo(ctx, rt.store, progOwner, computer, "p-end", entries[2], fb); other.FromFeedback || other.SecondsHeard == nil || *other.SecondsHeard != 12.5 {
		t.Errorf("(F9) another entry: %+v", other)
	}

	// Through the summary: a clip the phone ended at 40 s of a 32 s clip reads
	// as kept listening by inference; the player says it did not.
	clip := map[string]any{"clip_id": "clip-111111111111111111111111", "show": "Brief Show", "episode_title": "Morning", "published": "2026-12-17T08:00:00Z", "seconds": 32.0, "quote": "harbour traffic resumed"}
	rt2, fake2 := radioRuntime(t, linesScript(clipLine(map[string]any{"clip": clip["clip_id"], "title": "Brief Show on harbour", "p_heard": 0.65, "caused_by": "importance"})))
	_ = fake2
	h2 := NewAPIHandler(rt2)
	_, evs := progRun(t, rt2, progBody(withClips(clip), withRequestID("fb-clip")))
	var clipEntry string
	for _, s := range segmentEvents(evs) {
		if s["kind"] == "podcast_clip" {
			clipEntry = s["entry_id"].(string)
		}
	}
	if clipEntry == "" {
		t.Fatal("(F9) no clip entry")
	}
	postSheetOpsFor(t, rt2, progOwner,
		runsheet.Op{OpID: "c-on", By: runsheet.ByPhone, Op: runsheet.OpAired, ID: clipEntry, State: runsheet.StateOnAir},
		runsheet.Op{OpID: "c-end", By: runsheet.ByPhone, Op: runsheet.OpSkip, ID: clipEntry, PositionSeconds: f64(40),
			Ended: &runsheet.Ended{Outcome: runsheet.OutcomeSkipped, At: time.Now().UTC().Format(time.RFC3339Nano), SecondsHeard: f64(40)}},
	)
	bandOf := func() clipBandListenStats {
		_, out := learningGet(t, h2, "")
		raw, _ := json.Marshal(out["listen_summary"])
		var s listenSummary
		_ = json.Unmarshal(raw, &s)
		if len(s.ByClipBand) != 1 {
			t.Fatalf("(F9) bands: %+v", s.ByClipBand)
		}
		return s.ByClipBand[0]
	}
	before := bandOf()
	if before.Kept != 1 || before.MeanSecondsHeard == nil || *before.MeanSecondsHeard != 40 {
		t.Fatalf("(F9) inferred before feedback: %+v", before)
	}
	fbOne(t, h2, fbEv(clipEntry, "c-1", "skip", map[string]any{"playback": map[string]any{"seconds_heard": 10.0, "keep_end": false}}))
	after := bandOf()
	if after.Kept != 0 || after.MeanSecondsHeard == nil || *after.MeanSecondsHeard != 10 {
		t.Errorf("(F9) the player's word did not win over the inference: %+v", after)
	}
	// A keep_listening event is the player saying so, whatever the seconds.
	fbOne(t, h2, fbEv(clipEntry, "c-2", "keep_listening", nil))
	if k := bandOf().Kept; k != 1 {
		t.Errorf("(F9) keep_listening: kept %d", k)
	}
	// A later skip is the player's later word: the ending is not kept.
	time.Sleep(5 * time.Millisecond)
	fbOne(t, h2, fbEv(clipEntry, "c-3", "skip", nil))
	if k := bandOf().Kept; k != 0 {
		t.Errorf("(F13) a later skip left keep_end sticky: kept %d", k)
	}
}

func TestF10_ByTopicBandCountsTheSectionTheServerRecorded(t *testing.T) {
	rt, h, _, entries, claims := fbStretch(t)
	// The server wrote the section of the story each segment cites.
	secs := map[string]string{}
	for _, r := range tape(t, rt, kindSegment) {
		secs[r.SubjectRefs["segment_id"]] = r.SubjectRefs["section"]
	}
	if secs[strings.TrimPrefix(entries[0], "d-")] != "world_news" || secs[strings.TrimPrefix(entries[2], "d-")] != "business" {
		t.Fatalf("(F10) sections on the segment records: %v", secs)
	}
	mustOps(t, h,
		append(append(phoneEnd(entries[0], "a", "heard", "finished", 1), phoneEnd(entries[1], "b", "skipped", "skipped", 0)...), phoneEnd(entries[2], "c", "heard", "finished", 1)...)...)
	for i, c := range claims {
		if settlementOf(t, rt, c) == "" {
			t.Fatalf("(F10) claim %d unsettled", i)
		}
	}
	_, out := learningGet(t, h, "")
	raw, _ := json.Marshal(out["listen_summary"])
	var s listenSummary
	if err := json.Unmarshal(raw, &s); err != nil {
		t.Fatal(err)
	}
	want := []topicBandListenStats{
		{Section: "world_news", Kind: "story", Label: "story", Heard: 1, Skipped: 1, Total: 2},
		{Section: "business", Kind: "story", Label: "story", Heard: 1, Skipped: 0, Total: 1},
	}
	if len(s.ByTopicBand) != len(want) {
		t.Fatalf("(F10) by_topic_band: %+v", s.ByTopicBand)
	}
	for i, w := range want {
		if g := s.ByTopicBand[i]; g != w {
			t.Errorf("(F10) row %d = %+v, want %+v", i, g, w)
		}
	}
	// A client-sent section on the feedback event is not a topic.
	bad := fbEv(entries[0], "t-1", "skip", nil)
	bad["section"] = "sport"
	if rec := fbPost(h, progOwner, fbBatch(bad)); rec.Code != http.StatusBadRequest {
		t.Errorf("(F10) a client topic: %d", rec.Code)
	}
	// A malformed section on a candidate is refused with the request.
	rec := httptest.NewRecorder()
	progServe(h, rec, progBody(withRequestID("fb-bad-section"), func(m map[string]any) {
		c := progCandidates()
		c[0]["section"] = "World News!"
		m["candidates"] = c
	}))
	if rec.Code != http.StatusBadRequest {
		t.Errorf("(F10) a malformed section: %d %s", rec.Code, rec.Body.String())
	}
	// With no section recorded, nothing is counted by topic.
	rt2, _ := radioRuntime(t, twoStoryScript())
	h2 := NewAPIHandler(rt2)
	_, entries2, _, _ := runStretch(t, rt2)
	mustOps(t, h2, phoneEnd(entries2[1], "a", "heard", "finished", 1)...)
	_, out2 := learningGet(t, h2, "")
	if tb, _ := out2["listen_summary"].(map[string]any)["by_topic_band"].([]any); len(tb) != 0 {
		t.Errorf("(F10) a topic invented for a segment with no section: %v", tb)
	}
}

func TestF11_HowYouListenIsPlainReadableText(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	// Nothing settled yet: the section is there and says so.
	_, out := learningGet(t, h, "")
	text := out["notebook"].(map[string]any)["readable_text"].(string)
	if !strings.Contains(text, "## How you listen") || !strings.Contains(text, "Nothing counted yet") {
		t.Fatalf("(F11) empty state:\n%s", text)
	}
	mustOps(t, h,
		append(append(phoneEnd(entries[0], "a", "heard", "finished", 1), phoneEnd(entries[1], "b", "skipped", "skipped", 0)...), phoneEnd(entries[2], "c", "heard", "finished", 1)...)...)
	fbOne(t, h, fbEv(entries[0], "h-1", "play_end", map[string]any{"playback": map[string]any{"seconds_heard": 30.0, "speed": 1.5, "rewinds": 1}}))
	_, out = learningGet(t, h, "")
	nb := out["notebook"].(map[string]any)
	text = nb["readable_text"].(string)
	for _, want := range []string{
		"## How you listen",
		"stay on this computer",
		"by kind (heard/settled): story 2/3",
		"by topic and length (section of the paper): world news, story: heard 1, skipped 1; business, story: heard 1, skipped 0",
		"your player reported on 1 entries; you rewound or replayed 1 of them; average speed 1.5x",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("(F11) readable_text lacks %q:\n%s", want, text)
		}
	}
	if rows, _ := nb["how_you_listen"].([]any); len(rows) < 3 {
		t.Errorf("(F11) how_you_listen rows: %v", rows)
	}
	// The DJ reads the same rows in its listening block.
	rt.provider.(*fakeRadio).script = twoStoryScript()
	fake := rt.provider.(*fakeRadio)
	progRun(t, rt, progBody(withRequestID("fb-2")))
	volatile := fake.calls[len(fake.calls)-1].req.User
	for _, want := range []string{"listening>>>", "by topic and length (section of the paper): world news, story: heard 1, skipped 1", "your player reported on 1 entries"} {
		if !strings.Contains(volatile, want) {
			t.Errorf("(F11) the DJ's listening block lacks %q:\n%s", want, volatile)
		}
	}
	// The renderer alone: a section with rows, and one with none.
	if got := RenderPersonalizationNotebookText("# My notebook\n", false, nil, nil, nil, []string{"story 1/2"}); !strings.Contains(got, "## How you listen\n") || !strings.Contains(got, "- story 1/2\n") {
		t.Errorf("(F11) renderer:\n%s", got)
	}
	if got := RenderPersonalizationNotebookText("", true, nil, nil, nil, nil); !strings.Contains(got, "(archived)") || !strings.Contains(got, "Nothing counted yet") {
		t.Errorf("(F11) archived renderer:\n%s", got)
	}
}

func TestF12_ExplicitTapsTakeTheSteerRoutesPath(t *testing.T) {
	rt, h, fake, entries, _ := fbStretch(t)
	if r := fbOne(t, h, fbEv(entries[0], "x-1", "tap", map[string]any{"explicit": "less"})); r.Status != feedbackApplied {
		t.Fatalf("(F12) less: %+v", r)
	}
	if r := fbOne(t, h, fbEv(entries[0], "x-1", "tap", map[string]any{"explicit": "less"})); r.Status != feedbackDuplicate {
		t.Fatalf("(F12) again: %+v", r)
	}
	if r := fbOne(t, h, fbEv(entries[1], "x-2", "tap", map[string]any{"explicit": "more"})); r.Status != feedbackApplied {
		t.Fatalf("(F12) more: %+v", r)
	}
	doc := notebookSteering(fake)
	if len(doc) != 2 || !strings.HasPrefix(doc[0], `Less like this: "Story A"`) || !strings.HasPrefix(doc[1], `More like this: "Story B"`) {
		t.Errorf("(F12) the notebook's steering lines: %v", doc)
	}
	// It is the steer route's own note, under the event's id, so the same tap
	// sent to the steer route is the same tap.
	if rec := steerPost(h, `{"entry_id":"`+entries[0]+`","direction":"less","id":"x-1"}`); rec.Code != 200 || !strings.Contains(rec.Body.String(), `"duplicate":true`) {
		t.Errorf("(F12) the steer route saw a new tap: %d %s", rec.Code, rec.Body.String())
	}
	// A mute on a story names no publisher: refused, and not stored.
	if r := fbOne(t, h, fbEv(entries[0], "x-3", "tap", map[string]any{"explicit": "mute"})); r.Status != feedbackRefused || !strings.Contains(r.Reason, "publisher") {
		t.Errorf("(F12) mute of a story: %+v", r)
	}
	// A tap the steering refuses (an entry the sheet does not hold, known only
	// to the ledger) is a refusal and no feedback record.
	nv, _ := noVerdictRecord(progOwner, rt.cfg.ComputerID, "run-x", "claim-x", "op-x", "d-gone", noVerdictLeft, "left", 0, "", 0, "op", time.Now())
	if _, err := rt.store.AppendCommitmentRecord(context.Background(), progOwner, rt.cfg.ComputerID, nv); err != nil {
		t.Fatal(err)
	}
	if r := fbOne(t, h, fbEv("d-gone", "x-4", "tap", map[string]any{"explicit": "more"})); r.Status != feedbackRefused {
		t.Errorf("(F12) a tap on an entry with no title: %+v", r)
	}
	for _, rec := range feedbackTape(t, rt) {
		if rec.RecordID == "fb:x-3" || rec.RecordID == "fb:x-4" {
			t.Errorf("(F12) a refused tap was stored: %s", rec.RecordID)
		}
	}
	// With no notebook the tap cannot be applied: the batch fails and may be
	// sent again; nothing is stored for it.
	h.SetNotebook(nil)
	rec := fbPost(h, progOwner, fbBatch(fbEv(entries[2], "x-5", "tap", map[string]any{"explicit": "more"})))
	if rec.Code != http.StatusServiceUnavailable {
		t.Errorf("(F12) no notebook: %d %s", rec.Code, rec.Body.String())
	}
	if getRecord(t, rt, "fb:x-5") != nil {
		t.Errorf("(F12) a tap that could not be applied was stored")
	}
}

func TestF12b_AMuteOfATakeNamesItsPublisher(t *testing.T) {
	rt, _ := radioRuntime(t, linesScript(titled("First", nil), takeLine(nil)))
	h := NewAPIHandler(rt)
	fake := &fakeNotebook{}
	h.SetNotebook(fake)
	_, evs := progRun(t, rt, progBody(withTakes(takeFixture(takeA))))
	var entryID string
	for _, s := range takeSegments(evs) {
		entryID, _ = s["entry_id"].(string)
	}
	if entryID == "" {
		t.Fatal("no take entry")
	}
	if r := fbOne(t, h, fbEv(entryID, "m-1", "tap", map[string]any{"explicit": "mute"})); r.Status != feedbackApplied {
		t.Fatalf("(F12b) mute: %+v", r)
	}
	if text := fake.text(); !strings.Contains(text, "Never play takes by "+otherVoice+".") {
		t.Errorf("(F12b) the notebook lacks the mute of %s:\n%s", otherVoice, text)
	}
}

func notebookSteering(f *fakeNotebook) []string {
	var out []string
	for _, l := range notebook.Parse(f.text()).Lines(notebook.SecSteering) {
		out = append(out, l.Text)
	}
	return out
}

// failGetLedger fails the read of every record whose id has the prefix.
type failGetLedger struct {
	autoradioLedger
	prefix string
}

func (l failGetLedger) GetCommitmentRecord(ctx context.Context, ownerID, computerID, recordID string) (*types.CommitmentRecord, error) {
	if l.prefix != "" && strings.HasPrefix(recordID, l.prefix) {
		return nil, fmt.Errorf("read of %s failed", recordID)
	}
	return l.autoradioLedger.GetCommitmentRecord(ctx, ownerID, computerID, recordID)
}

// F7b: an entry settled long ago has left the sheet's tail (runsheet.MaxTail).
// Its forecast, settlement and segment are in the ledger; no no-verdict notice
// and no feedback was ever written for it. A first feedback batch is taken.
func TestF7b_ASettledEntryThatLeftTheSheetTailIsStillKnown(t *testing.T) {
	rt, h, _, entries, claims := fbStretch(t)
	f64 := func(v float64) *float64 { return &v }
	ended := func() *runsheet.Ended {
		return &runsheet.Ended{Outcome: runsheet.OutcomeSkipped, At: time.Now().UTC().Format(time.RFC3339Nano), SecondsHeard: f64(5)}
	}
	// The desk entry is heard on air and skipped: its forecast settles.
	postSheetOpsFor(t, rt, progOwner,
		runsheet.Op{OpID: "t-on", By: runsheet.ByPhone, Op: runsheet.OpAired, ID: entries[0], State: runsheet.StateOnAir},
		runsheet.Op{OpID: "t-end", By: runsheet.ByPhone, Op: runsheet.OpAired, ID: entries[0], State: runsheet.StateSkipped, PositionSeconds: f64(5), Ended: ended()},
	)
	// More than runsheet.MaxTail later entries are placed and skipped.
	n := runsheet.MaxTail + 2
	var places, ends []runsheet.Op
	for i := 0; i < n; i++ {
		id := fmt.Sprintf("later-%d", i)
		places = append(places, runsheet.Op{OpID: "pl-" + id, By: runsheet.ByPhone, Op: runsheet.OpPlace, At: runsheet.AtEnd,
			Entry: &runsheet.Entry{ID: id, Kind: runsheet.KindStory, PlacedBy: runsheet.ByPhone, State: runsheet.StateAhead, Title: "T " + id, Text: "Words.", EstSeconds: 10}})
		ends = append(ends,
			runsheet.Op{OpID: "on-" + id, By: runsheet.ByPhone, Op: runsheet.OpAired, ID: id, State: runsheet.StateOnAir},
			runsheet.Op{OpID: "sk-" + id, By: runsheet.ByPhone, Op: runsheet.OpSkip, ID: id, Ended: ended()})
	}
	for _, ops := range [][]runsheet.Op{places, ends} {
		for len(ops) > 0 { // the route takes at most sheetMaxOps ops a post
			k := min(len(ops), sheetMaxOps)
			postSheetOpsFor(t, rt, progOwner, ops[:k]...)
			ops = ops[k:]
		}
	}
	if _, ok := h.sheetEntry(context.Background(), progOwner, entries[0]); ok {
		t.Fatalf("(F7b) the entry is still on the sheet; the test did not scroll it off")
	}
	// What the ledger holds for it: the claim and the segment; never a
	// no-verdict notice or a feedback record.
	if getRecord(t, rt, claims[0]) == nil {
		t.Fatalf("(F7b) the forecast is gone")
	}
	for _, kind := range []string{kindNoVerdict, kindListenerFeedback} {
		for _, r := range tape(t, rt, kind) {
			if r.SubjectRefs["entry_id"] == entries[0] {
				t.Fatalf("(F7b) the ledger holds a %s for the entry; the test is not the case it names", kind)
			}
		}
	}
	if r := fbOne(t, h, fbEv(entries[0], "late-1", "play_end", map[string]any{"playback": map[string]any{"seconds_heard": 5.0}})); r.Status != feedbackApplied {
		t.Errorf("(F7b) a settled entry past the tail: %+v", r)
	}
	// An id that is shaped like an entry but names no segment is still refused.
	if r := fbOne(t, h, fbEv("d-s0000000000000000.s9", "late-2", "skip", nil)); r.Status != feedbackRefused {
		t.Errorf("(F7b) an entry with no segment record: %+v", r)
	}
}

// F13: how the entry ended is the latest terminal event's word.
func TestF13_KeepEndIsTheLatestTerminalEventNotSticky(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	ctx := context.Background()
	computer := rt.cfg.ComputerID
	f64 := func(v float64) *float64 { return &v }
	postSheetOpsFor(t, rt, progOwner,
		runsheet.Op{OpID: "k-on", By: runsheet.ByPhone, Op: runsheet.OpAired, ID: entries[0], State: runsheet.StateOnAir},
		runsheet.Op{OpID: "k-end", By: runsheet.ByPhone, Op: runsheet.OpAired, ID: entries[0], State: runsheet.StateSkipped, PositionSeconds: f64(9),
			Ended: &runsheet.Ended{Outcome: runsheet.OutcomeSkipped, At: time.Now().UTC().Format(time.RFC3339Nano), SecondsHeard: f64(9)}},
	)
	t0 := time.Now().Add(-3 * time.Minute).UTC().Format(time.RFC3339Nano)
	t1 := time.Now().Add(-2 * time.Minute).UTC().Format(time.RFC3339Nano)
	t2 := time.Now().Add(-1 * time.Minute).UTC().Format(time.RFC3339Nano)
	read := func(entry string) opPlaybackInfo {
		return readOpPlaybackInfo(ctx, rt.store, progOwner, computer, "k-end", entry, loadFeedback(ctx, rt.store, progOwner, computer))
	}
	// keep_listening at t0, a skip at t2 sent BEFORE it (out of order): the
	// newer skip wins.
	fbResults(t, fbPost(h, progOwner, fbBatch(
		fbEv(entries[0], "k-2", "skip", map[string]any{"occurred_at": t2}),
		fbEv(entries[0], "k-1", "keep_listening", map[string]any{"occurred_at": t0}),
	)))
	if got := read(entries[0]); !got.KeepEndKnown || got.KeepEnd {
		t.Errorf("(F13) keep_listening then a newer skip: %+v", got)
	}
	// A later keep_listening says it again.
	fbOne(t, h, fbEv(entries[0], "k-3", "keep_listening", nil))
	if got := read(entries[0]); !got.KeepEndKnown || !got.KeepEnd {
		t.Errorf("(F13) a newer keep_listening: %+v", got)
	}
	// play_end with keep_end true, then a newer play_end without it.
	fbResults(t, fbPost(h, progOwner, fbBatch(
		fbEv(entries[1], "k-4", "play_end", map[string]any{"occurred_at": t0, "playback": map[string]any{"keep_end": true}}),
		fbEv(entries[1], "k-5", "play_end", map[string]any{"occurred_at": t1, "playback": map[string]any{"seconds_heard": 4.0, "keep_end": false}}),
	)))
	if got := read(entries[1]); !got.KeepEndKnown || got.KeepEnd {
		t.Errorf("(F13) play_end keep_end true then false: %+v", got)
	}
	// The same through the summary: the entry's keep_end the summary reads is
	// the player's latest word (entries[0] ended keep, entries[1] did not).
	fb := loadFeedback(ctx, rt.store, progOwner, computer)
	if f := fb[entries[0]]; f == nil || !f.keepEnd || !f.keepEndKnown {
		t.Errorf("(F13) entry 0 in the index: %+v", f)
	}
	if f := fb[entries[1]]; f == nil || f.keepEnd || !f.keepEndKnown {
		t.Errorf("(F13) entry 1 in the index: %+v", f)
	}
}

// F14: the cleanups of the seat review.
func TestF14_ResendsTrailingDataSteerPrecedenceAndStoreErrors(t *testing.T) {
	rt, h, _, entries, _ := fbStretch(t)
	// A resend of a stored event is a duplicate however old the event is now.
	ev := fbEv(entries[0], "old-1", "skip", nil)
	if r := fbOne(t, h, ev); r.Status != feedbackApplied {
		t.Fatalf("(F14) first: %+v", r)
	}
	ev["occurred_at"] = time.Now().Add(-9 * 24 * time.Hour).UTC().Format(time.RFC3339)
	if r := fbOne(t, h, ev); r.Status != feedbackDuplicate {
		t.Errorf("(F14) an old resend: %+v", r)
	}
	// An old event that was never stored is still refused for its age.
	ev2 := fbEv(entries[0], "old-2", "skip", map[string]any{"occurred_at": time.Now().Add(-9 * 24 * time.Hour).UTC().Format(time.RFC3339)})
	if r := fbOne(t, h, ev2); r.Status != feedbackRefused {
		t.Errorf("(F14) an old new event: %+v", r)
	}
	// Data after the JSON object is a 400 and writes nothing.
	body := fbBatch(fbEv(entries[1], "trail-1", "skip", nil)) + ` {"events":[]}`
	if rec := fbPost(h, progOwner, body); rec.Code != http.StatusBadRequest {
		t.Errorf("(F14) trailing data: %d %s", rec.Code, rec.Body.String())
	}
	if getRecord(t, rt, "fb:trail-1") != nil {
		t.Errorf("(F14) a body with trailing data was stored")
	}
	// A steer request with no notebook is a 503 before its body is read, as
	// before the feedback route shared its code.
	h.SetNotebook(nil)
	if rec := steerPost(h, `{not json`); rec.Code != http.StatusServiceUnavailable {
		t.Errorf("(F14) steer with no notebook and a bad body: %d %s", rec.Code, rec.Body.String())
	}
	h.SetNotebook(&fakeNotebook{})
	// A store that cannot be read while a mute looks for its publisher is a
	// 500 (the batch is sent again), not "not a take".
	rt2, _ := radioRuntime(t, linesScript(titled("First", nil), takeLine(nil)))
	h2 := NewAPIHandler(rt2)
	h2.SetNotebook(&fakeNotebook{})
	_, evs := progRun(t, rt2, progBody(withTakes(takeFixture(takeA))))
	var take string
	for _, s := range takeSegments(evs) {
		take, _ = s["entry_id"].(string)
	}
	if take == "" {
		t.Fatal("(F14) no take entry")
	}
	h2.autoradioLedgerOverride = failGetLedger{autoradioLedger: rt2.store, prefix: segmentRecordPrefix}
	rec := fbPost(h2, progOwner, fbBatch(fbEv(take, "m-err", "tap", map[string]any{"explicit": "mute"})))
	if rec.Code != http.StatusInternalServerError {
		t.Errorf("(F14) a failed publisher read: %d %s", rec.Code, rec.Body.String())
	}
	if getRecord(t, rt2, "fb:m-err") != nil {
		t.Errorf("(F14) a mute that could not be read was stored")
	}
}
