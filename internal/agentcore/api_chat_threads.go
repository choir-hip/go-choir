package agentcore

// GET /api/chat/threads and GET /api/chat/threads/{thread_id} (K18 G3, design
// 5.3): the owner's chat threads, read back from the tape. There is no second
// copy of a thread: a thread is the set of commitment records that carry
// chat_thread=<thread_id> in their subject refs, written by the turn routes
// (the Autoradio desk's autoradio-turn-* records and the chat-turn-* records
// of every other desk). The reads are owner-scoped by the store: another
// owner's thread id is a 404, not a 403, so a stranger learns nothing about
// which ids exist.
//
// No file bytes or keys are ever on these records, so none are returned: an
// attachment row is its kind, its reference and its title.

import (
	"context"
	"encoding/json"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	chatThreadTitleRunes = 120
	chatThreadsDefault   = 20
	chatThreadsMax       = 100
	// chatScanLimit bounds how many prompt (and reply) records a thread list
	// reads: the newest of them. A bound on one read, not on model calls.
	chatScanLimit = 2000
	// chatThreadRowLimit bounds the records one thread read returns, the newest
	// of them.
	chatThreadRowLimit = 500
)

type chatTargetRef struct {
	Kind string `json:"kind"`
	Slug string `json:"slug"`
}

type chatThreadSummary struct {
	ThreadID  string        `json:"thread_id"`
	Target    chatTargetRef `json:"target"`
	Title     string        `json:"title"`
	UpdatedAt string        `json:"updated_at"`
	TurnCount int           `json:"turn_count"`
}

type chatThreadsResponse struct {
	Threads []chatThreadSummary `json:"threads"`
	// Next is the cursor of the next page, empty when there is none.
	Next string `json:"next,omitempty"`
}

// ChatRow is one row of a thread: a prompt the owner sent or a desk's reply.
type ChatRow struct {
	TurnID       string              `json:"turn_id"`
	ThreadID     string              `json:"thread_id"`
	ParentTurnID string              `json:"parent_turn_id,omitempty"`
	Role         string              `json:"role"`
	Target       chatTargetRef       `json:"target"`
	Text         string              `json:"text"`
	Status       string              `json:"status"`
	Attachments  []chatAttachment    `json:"attachments"`
	MacroSlug    string              `json:"macro_slug,omitempty"`
	Artifacts    []map[string]string `json:"artifacts"`
	CreatedAt    string              `json:"created_at"`
}

type chatThreadResponse struct {
	ThreadID string        `json:"thread_id"`
	Target   chatTargetRef `json:"target"`
	Rows     []ChatRow     `json:"rows"`
	// Truncated is true when the thread has older rows than the ones returned.
	Truncated bool `json:"truncated"`
}

func chatTargetOf(refs map[string]string) chatTargetRef {
	slug, _ := strings.CutPrefix(refs["target"], "desk:")
	return chatTargetRef{Kind: "desk", Slug: slug}
}

func chatRecordTime(rec types.CommitmentRecord) string {
	return strings.TrimSpace(rec.Provenance.CommittedAt)
}

// chatExcerpt is a line of at most n runes: whitespace collapsed, cut on a
// rune boundary.
func chatExcerpt(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return strings.TrimSpace(string(r[:n]))
}

func chatListRecords(ctx context.Context, h *APIHandler, ownerID, key, value string, limit int) ([]types.CommitmentRecord, error) {
	recs, _, _, err := h.programmeLedger().ListCommitmentRecordsBySubjectRefOfComputer(ctx, ownerID, h.rt.cfg.ComputerID, key, value, limit)
	return recs, err
}

// HandleChatThreads is GET /api/chat/threads.
func (h *APIHandler) HandleChatThreads(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := h.chatOwner(w, r, http.MethodGet)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit := chatThreadsDefault
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 || n > chatThreadsMax {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "limit is 1 to " + strconv.Itoa(chatThreadsMax)})
			return
		}
		limit = n
	}
	var afterTime, afterID string
	if raw := q.Get("after"); raw != "" {
		var ok bool
		afterTime, afterID, ok = strings.Cut(raw, "|")
		if !ok || afterTime == "" || !chatIDRe.MatchString(afterID) || len(raw) > 256 {
			writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "after is a cursor a thread list returned"})
			return
		}
	}
	ctx := r.Context()
	prompts, err := chatListRecords(ctx, h, ownerID, "chat_role", types.ChatRolePrompt, chatScanLimit)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the chat threads"})
		return
	}
	replies, err := chatListRecords(ctx, h, ownerID, "chat_role", types.ChatRoleReply, chatScanLimit)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the chat threads"})
		return
	}
	type agg struct {
		sum       chatThreadSummary
		firstAt   string
		turns     map[string]bool
		updatedAt string
	}
	threads := map[string]*agg{}
	for _, rec := range prompts {
		id := rec.SubjectRefs["chat_thread"]
		if !chatIDRe.MatchString(id) {
			continue
		}
		a := threads[id]
		if a == nil {
			a = &agg{turns: map[string]bool{}}
			a.sum.ThreadID = id
			threads[id] = a
		}
		at := chatRecordTime(rec)
		a.turns[rec.SubjectRefs["turn_id"]] = true
		if at > a.updatedAt {
			a.updatedAt = at
		}
		// The title is the first prompt's: the oldest.
		if a.firstAt == "" || at < a.firstAt {
			a.firstAt = at
			a.sum.Target = chatTargetOf(rec.SubjectRefs)
			a.sum.Title = chatExcerpt(chatPromptText(rec), chatThreadTitleRunes)
		}
	}
	for _, rec := range replies {
		if a := threads[rec.SubjectRefs["chat_thread"]]; a != nil {
			if at := chatRecordTime(rec); at > a.updatedAt {
				a.updatedAt = at
			}
		}
	}
	list := make([]chatThreadSummary, 0, len(threads))
	for _, a := range threads {
		a.sum.UpdatedAt = a.updatedAt
		a.sum.TurnCount = len(a.turns)
		list = append(list, a.sum)
	}
	// Newest first; the thread id breaks a tie so the order, and so the
	// cursor, is total.
	sort.Slice(list, func(i, j int) bool {
		if list[i].UpdatedAt != list[j].UpdatedAt {
			return list[i].UpdatedAt > list[j].UpdatedAt
		}
		return list[i].ThreadID > list[j].ThreadID
	})
	if afterTime != "" {
		kept := list[:0:0]
		for _, s := range list {
			if s.UpdatedAt < afterTime || (s.UpdatedAt == afterTime && s.ThreadID < afterID) {
				kept = append(kept, s)
			}
		}
		list = kept
	}
	resp := chatThreadsResponse{Threads: list}
	if len(list) > limit {
		resp.Threads = list[:limit]
		last := resp.Threads[limit-1]
		resp.Next = last.UpdatedAt + "|" + last.ThreadID
	}
	if resp.Threads == nil {
		resp.Threads = []chatThreadSummary{}
	}
	writeAPIJSON(w, http.StatusOK, resp)
}

// chatPromptText is a prompt record's text as the owner sent it.
func chatPromptText(rec types.CommitmentRecord) string {
	if t, ok := rec.SubjectRefs["chat_text"]; ok {
		return t
	}
	if rec.Directive != nil {
		return rec.Directive.Objective
	}
	return ""
}

// chatReplyText is a reply record's text: its claims, or its excerpt.
func chatReplyText(rec types.CommitmentRecord) string {
	if rec.Report != nil && len(rec.Report.Claims) > 0 {
		parts := make([]string, 0, len(rec.Report.Claims))
		for _, c := range rec.Report.Claims {
			parts = append(parts, c.Text)
		}
		return strings.Join(parts, " ")
	}
	return rec.Observation.Excerpt
}

func chatDecodeAttachments(raw string) []chatAttachment {
	out := []chatAttachment{}
	if raw == "" {
		return out
	}
	if json.Unmarshal([]byte(raw), &out) != nil {
		return []chatAttachment{}
	}
	return out
}

// HandleChatThreadRouter is GET /api/chat/threads/{thread_id}.
func (h *APIHandler) HandleChatThreadRouter(w http.ResponseWriter, r *http.Request) {
	ownerID, ok := h.chatOwner(w, r, http.MethodGet)
	if !ok {
		return
	}
	threadID := strings.TrimPrefix(r.URL.Path, "/api/chat/threads/")
	if !chatIDRe.MatchString(threadID) {
		writeAPIJSON(w, http.StatusNotFound, apiError{Error: "thread not found"})
		return
	}
	recs, err := chatListRecords(r.Context(), h, ownerID, "chat_thread", threadID, chatThreadRowLimit+1)
	if err != nil {
		writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "cannot read the thread"})
		return
	}
	resp := chatThreadResponse{ThreadID: threadID, Rows: []ChatRow{}}
	// The store lists newest first, so a page over the bound drops the oldest.
	if len(recs) > chatThreadRowLimit {
		resp.Truncated = true
		sort.SliceStable(recs, func(i, j int) bool { return chatRecordTime(recs[i]) > chatRecordTime(recs[j]) })
		recs = recs[:chatThreadRowLimit]
	}
	// One reply row per prompt: a completed or accepted settlement beats a
	// failed one, and the latest of equals wins.
	replyOf := map[string]types.CommitmentRecord{}
	for _, rec := range recs {
		if rec.SubjectRefs["chat_role"] != types.ChatRoleReply {
			continue
		}
		turn := rec.SubjectRefs["turn_id"]
		cur, seen := replyOf[turn]
		if !seen || chatReplyBeats(rec, cur) {
			replyOf[turn] = rec
		}
	}
	for _, rec := range recs {
		refs := rec.SubjectRefs
		if refs["chat_thread"] != threadID {
			continue
		}
		turn := refs["turn_id"]
		switch refs["chat_role"] {
		case types.ChatRolePrompt:
			if resp.Target.Slug == "" {
				resp.Target = chatTargetOf(refs)
			}
			resp.Rows = append(resp.Rows, ChatRow{
				TurnID: turn, ThreadID: threadID, ParentTurnID: refs["parent_turn_id"], Role: "user",
				Target: chatTargetOf(refs), Text: chatPromptText(rec), Status: refs["status"],
				Attachments: chatDecodeAttachments(refs["chat_attachments"]), MacroSlug: refs["macro_slug"],
				Artifacts: []map[string]string{}, CreatedAt: chatRecordTime(rec),
			})
		case types.ChatRoleReply:
			if replyOf[turn].RecordID != rec.RecordID {
				continue
			}
			arts := chatDecodeArtifacts(refs["chat_artifacts"])
			if arts == nil {
				arts = []map[string]string{}
			}
			resp.Rows = append(resp.Rows, ChatRow{
				TurnID: chatReplyTurnID(turn), ThreadID: threadID, ParentTurnID: turn, Role: "desk",
				Target: chatTargetOf(refs), Text: chatReplyText(rec), Status: refs["status"],
				Attachments: []chatAttachment{}, Artifacts: arts, CreatedAt: chatRecordTime(rec),
			})
		}
	}
	if len(resp.Rows) == 0 {
		writeAPIJSON(w, http.StatusNotFound, apiError{Error: "thread not found"})
		return
	}
	// Oldest first; a prompt before its own reply when the clock ties.
	sort.SliceStable(resp.Rows, func(i, j int) bool {
		a, b := resp.Rows[i], resp.Rows[j]
		if a.CreatedAt != b.CreatedAt {
			return a.CreatedAt < b.CreatedAt
		}
		if a.Role != b.Role {
			return a.Role == "user"
		}
		return a.TurnID < b.TurnID
	})
	writeAPIJSON(w, http.StatusOK, resp)
}

// chatReplyBeats reports whether a replaces b as a turn's reply row.
func chatReplyBeats(a, b types.CommitmentRecord) bool {
	good := func(rec types.CommitmentRecord) bool {
		s := rec.SubjectRefs["status"]
		return s == "completed" || s == "accepted"
	}
	if good(a) != good(b) {
		return good(a)
	}
	return chatRecordTime(a) > chatRecordTime(b)
}
