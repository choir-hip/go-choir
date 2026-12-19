package agentcore

// Seam 1 of the listener feedback design (docs/changes/2026-12-19-autoradio-
// listener-feedback-seam1.md): POST /api/autoradio/feedback.
//
// The phone or web player says what it observed the listener do with an entry:
// played it to the end, skipped it, sought, replayed, kept listening, changed
// the speed, or tapped more, less or mute. Each event becomes one record of
// kind autoradio.listener_feedback, id fb:<event_id>, on the listener's own
// computer. The records never leave it and never settle a forecast: settlement
// stays the run sheet's end-op rule (api_autoradio_settle.go), and nothing in
// this file calls it or writes a settlement. Feedback only enriches how a settled forecast is
// read (readOpPlaybackInfo), preferring what the player said over what the
// summary would infer. The run sheet's reducer stays mechanical and never sees
// this telemetry (runsheet.go).
//
// There is no device id and no client-supplied topic: the server derives the
// clip, show and section from its own segment and claim records. An explicit
// tap goes through the steer route's own code (applySteer), so a tap has one
// path.

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	kindListenerFeedback = "autoradio.listener_feedback"
	feedbackRecordPrefix = "fb:"

	feedbackSchema    = 1
	feedbackMaxEvents = 50
	feedbackMaxSeeks  = 8
	feedbackMaxBody   = 128 << 10
	// feedbackMaxSeconds bounds any one position or duration an event names:
	// a day. A longer value is a client bug, not a listener.
	feedbackMaxSeconds = 24 * 3600
	feedbackMaxRewinds = 1000
	feedbackMinSpeed   = 0.5
	feedbackMaxSpeed   = 3.0
	feedbackPast       = 7 * 24 * time.Hour
	// feedbackReadLimit bounds the records one summary reads.
	feedbackReadLimit = 5000
)

// feedback event kinds and statuses.
var feedbackKinds = map[string]bool{
	"play_end": true, "skip": true, "seek": true, "replay": true, "keep_listening": true, "speed": true, "tap": true,
}

const (
	feedbackApplied   = "applied"
	feedbackDuplicate = "duplicate"
	feedbackRefused   = "refused"
)

type feedbackSeek struct {
	From float64 `json:"from"`
	To   float64 `json:"to"`
}

// feedbackPlayback is what the player measured. A number the player did not
// measure is absent, never zero.
type feedbackPlayback struct {
	SecondsHeard    *float64       `json:"seconds_heard,omitempty"`
	PositionSeconds *float64       `json:"position_seconds,omitempty"`
	Seeks           []feedbackSeek `json:"seeks,omitempty"`
	Rewinds         int            `json:"rewinds,omitempty"`
	Speed           *float64       `json:"speed,omitempty"`
	KeepEnd         bool           `json:"keep_end,omitempty"`
}

// ListenerFeedbackEvent is the v1 event of POST /api/autoradio/feedback.
type ListenerFeedbackEvent struct {
	Schema     int               `json:"schema"`
	EventID    string            `json:"event_id"`
	Surface    string            `json:"surface"`
	OccurredAt string            `json:"occurred_at"`
	EntryID    string            `json:"entry_id"`
	Kind       string            `json:"kind"`
	Playback   *feedbackPlayback `json:"playback,omitempty"`
	Explicit   string            `json:"explicit"` // more, less, mute or empty
}

type feedbackRequest struct {
	Events []ListenerFeedbackEvent `json:"events"`
}

type feedbackResult struct {
	EventID string `json:"event_id"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
}

func finiteSeconds(v float64) bool {
	return !math.IsNaN(v) && !math.IsInf(v, 0) && v >= 0 && v <= feedbackMaxSeconds
}

// validate is the whole shape check of one event, against now. It names the
// first thing wrong; an event that passes is stored as it is (no value is
// clamped: a number outside its range is a refusal the player can see).
func (ev ListenerFeedbackEvent) validate(now time.Time) error {
	if ev.Schema != feedbackSchema {
		return fmt.Errorf("schema must be %d", feedbackSchema)
	}
	if !autoradioTurnID.MatchString(ev.EventID) {
		return fmt.Errorf("event_id is 1 to 64 characters of letters, digits and _ . -")
	}
	if ev.Surface != "phone" && ev.Surface != "web" {
		return fmt.Errorf("surface is phone or web")
	}
	at, err := time.Parse(time.RFC3339Nano, ev.OccurredAt)
	if err != nil {
		return fmt.Errorf("occurred_at is not an RFC 3339 time")
	}
	// An event is judged against the computer's clock as it stands: one that
	// claims to have happened after now is refused (7 days back to now, no
	// allowance ahead).
	if at.After(now) {
		return fmt.Errorf("occurred_at is ahead of this computer's clock")
	}
	if at.Before(now.Add(-feedbackPast)) {
		return fmt.Errorf("occurred_at is more than 7 days old")
	}
	if !autoradioTurnID.MatchString(ev.EntryID) {
		return fmt.Errorf("entry_id is 1 to 64 characters of letters, digits and _ . -")
	}
	if !feedbackKinds[ev.Kind] {
		return fmt.Errorf("kind is play_end, skip, seek, replay, keep_listening, speed or tap")
	}
	switch ev.Explicit {
	case "", "more", "less", "mute":
	default:
		return fmt.Errorf("explicit is more, less, mute or absent")
	}
	if p := ev.Playback; p != nil {
		for name, v := range map[string]*float64{"seconds_heard": p.SecondsHeard, "position_seconds": p.PositionSeconds} {
			if v != nil && !finiteSeconds(*v) {
				return fmt.Errorf("playback.%s is a number of seconds from 0 to %d", name, feedbackMaxSeconds)
			}
		}
		if len(p.Seeks) > feedbackMaxSeeks {
			return fmt.Errorf("playback.seeks holds at most %d seeks", feedbackMaxSeeks)
		}
		for _, s := range p.Seeks {
			if !finiteSeconds(s.From) || !finiteSeconds(s.To) {
				return fmt.Errorf("a seek is from and to seconds of 0 to %d", feedbackMaxSeconds)
			}
		}
		if p.Rewinds < 0 || p.Rewinds > feedbackMaxRewinds {
			return fmt.Errorf("playback.rewinds is 0 to %d", feedbackMaxRewinds)
		}
		if p.Speed != nil && (math.IsNaN(*p.Speed) || *p.Speed < feedbackMinSpeed || *p.Speed > feedbackMaxSpeed) {
			return fmt.Errorf("playback.speed is %.1f to %.1f", feedbackMinSpeed, feedbackMaxSpeed)
		}
	}
	return nil
}

// HandleAutoradioFeedback is POST /api/autoradio/feedback. Its body is
// {"events": [...]} of 1 to 50 events; its answer is one {event_id, status,
// reason} per event, in order. An event the server cannot judge now (a store
// that failed) answers the whole batch with an error; the events already
// written are then duplicates when the batch is sent again.
func (h *APIHandler) HandleAutoradioFeedback(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := h.sheetOwner(w, r, http.MethodPost)
	if !ok {
		return
	}
	var req feedbackRequest
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, feedbackMaxBody))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "decode the request: " + err.Error()})
		return
	}
	if dec.Decode(&struct{}{}) != io.EOF {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "decode the request: trailing data after the JSON object"})
		return
	}
	if len(req.Events) == 0 || len(req.Events) > feedbackMaxEvents {
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: fmt.Sprintf("events holds 1 to %d events", feedbackMaxEvents)})
		return
	}
	ctx := r.Context()
	results := make([]feedbackResult, 0, len(req.Events))
	for _, ev := range req.Events {
		res, status, err := h.applyFeedback(ctx, ownerID, ev, time.Now())
		if err != nil {
			log.Printf("autoradio feedback: event %s: %v", safeLine(boundText(ev.EventID, 64)), err)
			writeAPIJSON(w, status, apiError{Error: err.Error()})
			return
		}
		results = append(results, res)
	}
	writeAPIJSON(w, http.StatusOK, map[string]any{"results": results})
}

// applyFeedback judges and stores one event. The error is a failure of the
// store or the notebook, with its status; everything the event itself did
// wrong is a refused result.
func (h *APIHandler) applyFeedback(ctx context.Context, ownerID string, ev ListenerFeedbackEvent, now time.Time) (feedbackResult, int, error) {
	refuse := func(reason string) (feedbackResult, int, error) {
		return feedbackResult{EventID: ev.EventID, Status: feedbackRefused, Reason: reason}, 0, nil
	}
	// An event id that is well formed and already stored is a duplicate however
	// old the event has since become: a resend is idempotent, so the duplicate
	// check comes before the age check of validate.
	if !autoradioTurnID.MatchString(ev.EventID) {
		return refuse("event_id is 1 to 64 characters of letters, digits and _ . -")
	}
	led := h.programmeLedger()
	computer := h.rt.cfg.ComputerID
	id := feedbackRecordPrefix + ev.EventID
	prior, err := led.GetCommitmentRecord(ctx, ownerID, computer, id)
	if err != nil {
		return feedbackResult{}, http.StatusInternalServerError, fmt.Errorf("cannot read the feedback record")
	}
	if prior != nil {
		return feedbackResult{EventID: ev.EventID, Status: feedbackDuplicate}, 0, nil
	}
	if err := ev.validate(now); err != nil {
		return refuse(err.Error())
	}
	known, err := h.feedbackEntryKnown(ctx, led, ownerID, computer, ev.EntryID)
	if err != nil {
		return feedbackResult{}, http.StatusInternalServerError, fmt.Errorf("cannot read the entry")
	}
	if !known {
		return refuse("entry_id is not an entry on the run sheet or in the ledger")
	}
	// An explicit tap goes through the steer route's code first, under the
	// event's id (the same tap twice is one tap). Only a tap that the notebook
	// took, or that is already there, is recorded as feedback; a tap the
	// steering refused is the refusal's reason, and one the store could not
	// take is an error the player retries.
	if ev.Explicit != "" {
		steer := steerRequest{EntryID: ev.EntryID, Direction: ev.Explicit, ID: ev.EventID}
		if ev.Explicit == "mute" {
			// A mute names a publisher. The event carries none; the server reads
			// it from the entry's own segment record (a take's publisher).
			publisher, perr := h.feedbackPublisher(ctx, led, ownerID, computer, ev.EntryID)
			if perr != nil {
				return feedbackResult{}, http.StatusInternalServerError, fmt.Errorf("cannot read the entry's publisher; send the batch again")
			}
			if publisher == "" {
				return refuse("mute: this entry is not a listener's take, so it has no publisher to mute")
			}
			steer.Publisher = publisher
		}
		status, body := h.applySteer(ctx, ownerID, steer)
		if status >= 500 {
			return feedbackResult{}, status, fmt.Errorf("the steering could not be applied; send the batch again")
		}
		if status >= 400 {
			reason := "the steering was refused"
			if e, ok := body.(apiError); ok && e.Error != "" {
				reason = e.Error
			}
			return refuse(reason)
		}
	}
	if _, err := led.AppendCommitmentRecord(ctx, ownerID, computer, feedbackRecord(ev, ownerID, computer, now)); err != nil {
		return feedbackResult{}, http.StatusInternalServerError, fmt.Errorf("the feedback could not be recorded; send the batch again")
	}
	return feedbackResult{EventID: ev.EventID, Status: feedbackApplied}, 0, nil
}

// feedbackEntryKnown is whether the listener's computer knows the entry: it is
// on the run sheet, or the ledger holds a record of it for an entry that has
// left the sheet's tail (runsheet.MaxTail). Every desk entry is a programme
// segment's own entry (d-<segment_id>), so its segment record, at its
// deterministic id (autoradio-seg:<stretch_id>/<segment_id>), is the standing
// proof that the entry was this listener's, with or without a no-verdict
// notice or an earlier feedback record; those two are checked as well.
func (h *APIHandler) feedbackEntryKnown(ctx context.Context, led autoradioLedger, ownerID, computer, entryID string) (bool, error) {
	if _, ok := h.sheetEntry(ctx, ownerID, entryID); ok {
		return true, nil
	}
	if seg, ok := strings.CutPrefix(entryID, "d-"); ok {
		if dot := strings.LastIndex(seg, "."); dot > 0 && programmeEntryID(seg) == entryID {
			rec, err := led.GetCommitmentRecord(ctx, ownerID, computer, segmentRecordID(seg[:dot], seg))
			if err != nil {
				return false, err
			}
			if rec != nil && rec.SubjectRefs["record_kind"] == kindSegment && rec.SubjectRefs["segment_id"] == seg {
				return true, nil
			}
		}
	}
	recs, _, _, err := led.ListCommitmentRecordsBySubjectRefOfComputer(ctx, ownerID, computer, "entry_id", entryID, 50)
	if err != nil {
		return false, err
	}
	for _, r := range recs {
		switch r.SubjectRefs["record_kind"] {
		case kindNoVerdict, kindListenerFeedback:
			return true, nil
		}
	}
	return false, nil
}

// feedbackPublisher is the publisher handle of a take entry on the sheet, read
// from the segment record its forecast names; "" for any other entry. A store
// that cannot be read is an error, never "not a take".
func (h *APIHandler) feedbackPublisher(ctx context.Context, led autoradioLedger, ownerID, computer, entryID string) (string, error) {
	e, ok := h.sheetEntry(ctx, ownerID, entryID)
	if !ok || e.Forecast == nil {
		return "", nil
	}
	claim, err := led.GetCommitmentRecord(ctx, ownerID, computer, e.Forecast.ClaimID)
	if err != nil {
		return "", err
	}
	if claim == nil {
		return "", nil
	}
	stretch, seg := claimTag(*claim, "stretch:"), claimTag(*claim, "seg:")
	if stretch == "" || seg == "" || programmeEntryID(seg) != entryID {
		return "", nil
	}
	rec, err := led.GetCommitmentRecord(ctx, ownerID, computer, segmentRecordID(stretch, seg))
	if err != nil {
		return "", err
	}
	if rec == nil {
		return "", nil
	}
	if handle := rec.SubjectRefs["take_publisher"]; publisherHandleRe.MatchString(handle) {
		return handle, nil
	}
	return "", nil
}

// feedbackRecord is the owner-private record of one validated event. Its body
// is the event as sent, so the listener reads exactly what was stored.
func feedbackRecord(ev ListenerFeedbackEvent, ownerID, computer string, now time.Time) types.CommitmentRecord {
	body, _ := json.Marshal(ev)
	refs := map[string]string{
		"event_id": ev.EventID, "entry_id": ev.EntryID, "event_kind": ev.Kind, "surface": ev.Surface, "occurred_at": ev.OccurredAt,
	}
	if ev.Explicit != "" {
		refs["explicit"] = ev.Explicit
	}
	return ownerRecord(kindListenerFeedback, feedbackRecordPrefix+ev.EventID, ownerID, computer, refs, "listener feedback "+ev.Kind+" for "+ev.EntryID, string(body), now)
}

// entryFeedback is what the player said about one entry, over all its events.
type entryFeedback struct {
	secondsHeard *float64
	secondsAt    time.Time
	position     *float64
	positionAt   time.Time
	speed        *float64
	speedAt      time.Time
	rewinds      int
	seeks        int
	keepEnd      bool
	// keepEndKnown is true once an event says how the entry ended (play_end,
	// skip or keep_listening): keep_end false then is the player's word, not a
	// gap for the summary to infer over.
	keepEndKnown bool
}

// add folds one event in; events arrive oldest first. How the entry ended is
// the latest terminal event's word: keep_listening, or play_end with keep_end,
// says the listener kept the ending; a later skip, or a play_end without it,
// says they did not. It is never sticky.
func (e *entryFeedback) add(ev ListenerFeedbackEvent, at time.Time) {
	switch ev.Kind {
	case "keep_listening":
		e.keepEnd, e.keepEndKnown = true, true
	case "skip":
		e.keepEnd, e.keepEndKnown = false, true
	case "play_end":
		e.keepEnd, e.keepEndKnown = ev.Playback != nil && ev.Playback.KeepEnd, true
	}
	if ev.Kind == "replay" && (ev.Playback == nil || ev.Playback.Rewinds == 0) {
		e.rewinds++
	}
	p := ev.Playback
	if p == nil {
		return
	}
	// The latest event that measured a number is the number.
	if p.SecondsHeard != nil && !at.Before(e.secondsAt) {
		v := *p.SecondsHeard
		e.secondsHeard, e.secondsAt = &v, at
	}
	if p.PositionSeconds != nil && !at.Before(e.positionAt) {
		v := *p.PositionSeconds
		e.position, e.positionAt = &v, at
	}
	if p.Speed != nil && !at.Before(e.speedAt) {
		v := *p.Speed
		e.speed, e.speedAt = &v, at
	}
	e.rewinds += p.Rewinds
	e.seeks += len(p.Seeks)
}

// loadFeedback reads the listener's feedback records, grouped by entry. A
// failed read logs and answers nothing: the summary then infers, as before,
// and radio is never silenced by it.
func loadFeedback(ctx context.Context, led autoradioLedger, ownerID, computer string) map[string]*entryFeedback {
	recs, _, _, err := led.ListCommitmentRecordsBySubjectRefOfComputer(ctx, ownerID, computer, "record_kind", kindListenerFeedback, feedbackReadLimit)
	if err != nil {
		log.Printf("autoradio feedback: reading the feedback records failed: %v", err)
		return nil
	}
	type stamped struct {
		ev ListenerFeedbackEvent
		at time.Time
	}
	byEntry := map[string][]stamped{}
	for _, r := range recs {
		if r.Directive == nil {
			continue
		}
		var ev ListenerFeedbackEvent
		if json.Unmarshal([]byte(r.Directive.Body), &ev) != nil || ev.EntryID == "" {
			continue
		}
		at, err := time.Parse(time.RFC3339Nano, ev.OccurredAt)
		if err != nil {
			continue
		}
		byEntry[ev.EntryID] = append(byEntry[ev.EntryID], stamped{ev, at})
	}
	out := make(map[string]*entryFeedback, len(byEntry))
	for entry, list := range byEntry {
		// Oldest first, ties by event id, so the answer never depends on the
		// order the store listed the rows in.
		sort.Slice(list, func(i, j int) bool {
			if !list[i].at.Equal(list[j].at) {
				return list[i].at.Before(list[j].at)
			}
			return list[i].ev.EventID < list[j].ev.EventID
		})
		fb := &entryFeedback{}
		for _, s := range list {
			fb.add(s.ev, s.at)
		}
		out[entry] = fb
	}
	return out
}

// feedbackNote is the line "How you listen" and the DJ's listening block carry
// about what the player reported: how many entries, how many were rewound or
// replayed, and the average speed.
func feedbackNote(fbEntries, rewound int, meanSpeed *float64) string {
	parts := []string{fmt.Sprintf("your player reported on %d entries", fbEntries)}
	if rewound > 0 {
		parts = append(parts, fmt.Sprintf("you rewound or replayed %d of them", rewound))
	}
	if meanSpeed != nil {
		parts = append(parts, fmt.Sprintf("average speed %.1fx", *meanSpeed))
	}
	return strings.Join(parts, "; ")
}
