package agentcore

// POST /api/chat/turns (K18 G3, docs/design/autoradio-gzhel-swipe-chat-and-
// scripta-unification-2026-12-20.md section 5.3): one chat surface that
// addresses a registered desk. The body names a thread, a turn, the desk
// (target {"kind":"desk","slug":...}), the words and/or a skill macro, and up
// to eight attachment references. Three things can answer it:
//
//   - the Autoradio desk: the one shared Autoradio turn
//     (serveAutoradioTurn, the same code POST /api/autoradio/turns runs). The
//     events are that route's events; the two records it already writes carry
//     the thread's subject refs, and `done` carries thread_id and
//     reply_turn_id. Record ids stay autoradio-turn-*.
//   - the document custodian (Texture): the prompt bar's own submit
//     (PromptBarSubmitter.SubmitPromptBar, extracted from /api/prompt-bar),
//     with the desk named so the router is not asked. The turn streams
//     status, artifact and done events.
//   - any other registered desk: one owner-private request record
//     chat-turn-req:<turn_id> committed into the desk's inbox, which wakes the
//     desk through the machinery every owner request uses. The turn streams
//     status ("Handed to <desk>") and done {"status":"queued"}; the desk's
//     answer is its own Report.
//
// A room target is refused: human rooms live on the Matrix homeserver and the
// computer never carries a room's plaintext. Attachments are references (a
// path, a document id, an address and a title); this route reads no file and
// writes no file bytes to the tape.
//
// Record ids (a turn_id has no ":", so no client string aliases another id):
//
//	chat-turn-req:<turn_id>                      the owner's prompt (chat.prompt)
//	chat-turn-rep:<turn_id>                      the settled reply (chat.reply)
//	chat-turn-fail:<turn_id>:<status>:<unixns>   a failed reply
//
// Every record of a chat turn, in either family, carries chat_role, chat_thread,
// target, mode, attachment_count and, when set, parent_turn_id and macro_slug,
// so GET /api/chat/threads reads the thread across families.

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/mail"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/skillmacro"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	// chatMaxBody is the same bound as POST /api/autoradio/turns: the sum of
	// the part maxima with room. A body bound, not a model limit.
	chatMaxBody            = autoradioMaxBody
	chatMaxWords           = autoradioMaxWords
	chatMaxAttachments     = 8
	chatMaxAttachmentRef   = 512
	chatMaxAttachmentTitle = 200

	chatRoomRefusal = "rooms are sent to the Matrix homeserver, not the computer"

	chatReqPrefix  = "chat-turn-req:"
	chatRepPrefix  = "chat-turn-rep:"
	chatFailPrefix = "chat-turn-fail:"
)

// chatIDRe is the grammar of turn_id, thread_id and parent_turn_id: the same
// one POST /api/autoradio/turns gives a turn_id.
var chatIDRe = autoradioTurnID

// chatDocIDRe is the grammar of a texture or story document id.
var chatDocIDRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.:-]{0,127}$`)

type chatMacroRef struct {
	Slug string `json:"slug"`
	Args string `json:"args,omitempty"`
}

// chatAttachment is one attachment reference. File takes a path, a texture a
// doc_id, a story an address or a doc_id, a mail an address. Only the
// reference and the title are kept; the content is never read here.
type chatAttachment struct {
	Kind    string `json:"kind"`
	Path    string `json:"path,omitempty"`
	DocID   string `json:"doc_id,omitempty"`
	Address string `json:"address,omitempty"`
	Title   string `json:"title,omitempty"`
}

type chatTurnRequest struct {
	TurnID       string           `json:"turn_id"`
	ThreadID     string           `json:"thread_id"`
	ParentTurnID string           `json:"parent_turn_id,omitempty"`
	Target       json.RawMessage  `json:"target"`
	Mode         string           `json:"mode,omitempty"`
	Words        string           `json:"words,omitempty"`
	Macro        *chatMacroRef    `json:"macro,omitempty"`
	Attachments  []chatAttachment `json:"attachments,omitempty"`

	// The Autoradio request's context, with the same bounds. Only the
	// Autoradio desk reads it; every desk's request is bounded by it.
	Page       autoradioPage          `json:"page"`
	Heard      *autoradioHeard        `json:"heard,omitempty"`
	Programme  string                 `json:"programme,omitempty"`
	History    []autoradioHistoryLine `json:"history,omitempty"`
	Queue      json.RawMessage        `json:"queue,omitempty"`
	Candidates json.RawMessage        `json:"candidates,omitempty"`
}

// chatTurnMeta is what a chat turn adds to the records of the desk that
// answers it.
type chatTurnMeta struct {
	ThreadID     string
	ParentTurnID string
	TargetSlug   string
	Mode         string
	MacroSlug    string
	Attachments  []chatAttachment
	// DisplayText is what the owner sent as the owner sees it: the words, or
	// "/<macro> <args>" for a macro alone. The desk is shown the full text.
	DisplayText string
}

// chatReplyTurnID is the id of a turn's reply row. The reply is the settlement
// of the prompt turn_id, so its id is derived from it.
func chatReplyTurnID(turnID string) string { return turnID + ".r" }

// addRefs puts the thread's subject refs on a record of one of the turn's two
// roles. They are what GET /api/chat/threads reads.
func (m *chatTurnMeta) addRefs(refs map[string]string, role string) {
	refs["chat_role"] = role
	refs["chat_thread"] = m.ThreadID
	refs["target"] = "desk:" + m.TargetSlug
	refs["mode"] = m.Mode
	refs["attachment_count"] = strconv.Itoa(len(m.Attachments))
	if m.ParentTurnID != "" {
		refs["parent_turn_id"] = m.ParentTurnID
	}
	if m.MacroSlug != "" {
		refs["macro_slug"] = m.MacroSlug
	}
	if role != types.ChatRolePrompt {
		return
	}
	if _, ok := refs["status"]; !ok {
		refs["status"] = "sent"
	}
	refs["chat_text"] = m.DisplayText
	if len(m.Attachments) > 0 {
		raw, _ := json.Marshal(m.Attachments)
		refs["chat_attachments"] = string(raw)
	}
}

// chatTurn is a parsed, validated chat turn.
type chatTurn struct {
	req    chatTurnRequest
	target chatTarget
	meta   *chatTurnMeta
	// text is what the desk is shown: the words and the resolved macro. It is
	// bound to the turn_id by its hash.
	text    string
	textSHA string
	// ar is the Autoradio request built from the same body, used only when the
	// target is the Autoradio desk.
	ar autoradioRequest
}

func (t *chatTurn) requestRecordID() string { return chatReqPrefix + t.req.TurnID }
func (t *chatTurn) reportRecordID() string  { return chatRepPrefix + t.req.TurnID }

// parseChatTurn validates the body. The int is the HTTP status of a refusal.
func (h *APIHandler) parseChatTurn(body []byte) (*chatTurn, int, error) {
	var req chatTurnRequest
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return nil, http.StatusBadRequest, fmt.Errorf("decode the request: %v", err)
	}
	if err := dec.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, http.StatusBadRequest, errors.New("decode the request: trailing data")
	}
	if !chatIDRe.MatchString(req.TurnID) {
		return nil, http.StatusBadRequest, errors.New("turn_id must be 1 to 64 characters of letters, digits and _ . -")
	}
	if !chatIDRe.MatchString(req.ThreadID) {
		return nil, http.StatusBadRequest, errors.New("thread_id must be 1 to 64 characters of letters, digits and _ . -")
	}
	if req.ParentTurnID != "" && !chatIDRe.MatchString(req.ParentTurnID) {
		return nil, http.StatusBadRequest, errors.New("parent_turn_id must be 1 to 64 characters of letters, digits and _ . -")
	}
	if req.ParentTurnID == req.TurnID {
		return nil, http.StatusBadRequest, errors.New("parent_turn_id must name another turn")
	}
	target, status, err := resolveChatTarget(req.Target)
	if err != nil {
		return nil, status, err
	}
	if req.Mode == "" {
		req.Mode = "manual"
	}
	if !chatModeAccepted(target, req.Mode) {
		return nil, http.StatusBadRequest, fmt.Errorf("mode must be %s", strings.Join(target.Accepts, " or "))
	}
	words := strings.TrimSpace(req.Words)
	if len(words) > chatMaxWords {
		return nil, http.StatusBadRequest, fmt.Errorf("words must be at most %d bytes", chatMaxWords)
	}
	if words == "" && req.Macro == nil {
		return nil, http.StatusBadRequest, fmt.Errorf("words (1 to %d bytes) or a macro is required", chatMaxWords)
	}
	atts, err := validateChatAttachments(req.Attachments)
	if err != nil {
		return nil, http.StatusBadRequest, err
	}
	req.Attachments = atts

	// The Autoradio request's context is bounded the same way for every
	// target, so no desk takes more than the Autoradio route does.
	ar := autoradioRequest{
		TurnID: req.TurnID, Page: req.Page, Heard: req.Heard, Programme: req.Programme,
		History: req.History, Queue: req.Queue, Candidates: req.Candidates,
	}
	if status, err := validateAutoradioFields(&ar); err != nil {
		return nil, status, err
	}

	var macro *skillmacro.Skill
	args := ""
	if req.Macro != nil {
		skill, a, err := skillmacro.Resolve(h.skillsRepoRoot(), h.skillsFiles(), strings.TrimSpace(req.Macro.Slug), req.Macro.Args)
		if err != nil {
			status := skillsErrorStatus(err)
			if skillmacro.ErrKind(err) == "" {
				status = http.StatusInternalServerError
			}
			return nil, status, fmt.Errorf("macro: %v", err)
		}
		if skill.Target != "" && skill.Target != "desk:"+target.Slug {
			return nil, http.StatusBadRequest, errors.New("macro: target does not match this desk")
		}
		if skill.Args == "required" && a == "" {
			return nil, http.StatusBadRequest, errors.New("macro: arguments required")
		}
		macro, args = &skill, a
	}
	t := &chatTurn{req: req, target: target}
	t.text = chatComposeText(words, macro, args)
	t.textSHA = sha256Hex(t.text)
	meta := &chatTurnMeta{
		ThreadID: req.ThreadID, ParentTurnID: req.ParentTurnID, TargetSlug: target.Slug, Mode: req.Mode,
		Attachments: atts, DisplayText: chatDisplayText(words, macro, args),
	}
	if macro != nil {
		meta.MacroSlug = macro.Slug
	}
	t.meta = meta
	ar.Words = t.text
	t.ar = ar
	return t, http.StatusOK, nil
}

// resolveChatTarget reads the target object: a desk that is registered and
// addressable. A room is refused before anything else is said about the body.
func resolveChatTarget(raw json.RawMessage) (chatTarget, int, error) {
	var probe struct {
		Kind string `json:"kind"`
		Slug string `json:"slug"`
	}
	if len(bytes.TrimSpace(raw)) == 0 || json.Unmarshal(raw, &probe) != nil {
		return chatTarget{}, http.StatusBadRequest, errors.New(`target must be {"kind":"desk","slug":"..."}`)
	}
	switch probe.Kind {
	case "room":
		return chatTarget{}, http.StatusBadRequest, errors.New(chatRoomRefusal)
	case "desk":
	default:
		return chatTarget{}, http.StatusBadRequest, errors.New(`target.kind must be "desk"`)
	}
	var strict struct {
		Kind string `json:"kind"`
		Slug string `json:"slug"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&strict); err != nil {
		return chatTarget{}, http.StatusBadRequest, fmt.Errorf("target: %v", err)
	}
	t, ok := chatTargetBySlug(strings.TrimSpace(strict.Slug))
	if !ok {
		return chatTarget{}, http.StatusBadRequest, errors.New("target.slug is not a registered desk that takes chat turns")
	}
	return t, http.StatusOK, nil
}

func chatModeAccepted(t chatTarget, mode string) bool {
	for _, m := range t.Accepts {
		if m == mode {
			return true
		}
	}
	return false
}

func hasChatControl(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

// validateChatAttachments bounds and normalises the references. A reference
// is never opened: no path is read, no document fetched.
func validateChatAttachments(in []chatAttachment) ([]chatAttachment, error) {
	if len(in) > chatMaxAttachments {
		return nil, fmt.Errorf("attachments hold at most %d references", chatMaxAttachments)
	}
	out := make([]chatAttachment, 0, len(in))
	// A document attachment's kind is the document custodian's registered name,
	// so no desk name is written here.
	docKind := deskmanifest.DocumentCustodianName()
	for i, a := range in {
		a.Path, a.DocID, a.Address = strings.TrimSpace(a.Path), strings.TrimSpace(a.DocID), strings.TrimSpace(a.Address)
		a.Title = strings.TrimSpace(a.Title)
		bad := func(why string) error { return fmt.Errorf("attachments[%d]: %s", i, why) }
		if len(a.Title) > chatMaxAttachmentTitle || !utf8.ValidString(a.Title) || hasChatControl(a.Title) {
			return nil, bad(fmt.Sprintf("title is a plain line of at most %d bytes", chatMaxAttachmentTitle))
		}
		okRef := func(s string) bool {
			return s != "" && len(s) <= chatMaxAttachmentRef && utf8.ValidString(s) && !hasChatControl(s)
		}
		switch a.Kind {
		case "file":
			if !okRef(a.Path) || a.DocID != "" || a.Address != "" {
				return nil, bad("a file takes a path alone")
			}
			if strings.Contains(a.Path, `\`) {
				return nil, bad("path must use /")
			}
			for _, part := range strings.Split(strings.TrimPrefix(a.Path, "/"), "/") {
				if part == "" || part == "." || part == ".." {
					return nil, bad("path must not be empty, relative or climb out of the files root")
				}
			}
		case docKind:
			if !chatDocIDRe.MatchString(a.DocID) || a.Path != "" || a.Address != "" {
				return nil, bad("a " + docKind + " takes a doc_id alone")
			}
		case "story":
			if a.Path != "" || (a.DocID == "") == (a.Address == "") {
				return nil, bad("a story takes a doc_id or an address")
			}
			if a.DocID != "" && !chatDocIDRe.MatchString(a.DocID) {
				return nil, bad("doc_id is not a document id")
			}
			if a.Address != "" && !okRef(a.Address) {
				return nil, bad("address is a plain line of at most 512 bytes")
			}
		case "mail":
			if !okRef(a.Address) || a.Path != "" || a.DocID != "" {
				return nil, bad("a mail takes an address alone")
			}
		default:
			return nil, bad(fmt.Sprintf(`kind must be "file", %q, "story" or "mail"`, docKind))
		}
		out = append(out, a)
	}
	return out, nil
}

// chatComposeText is what the desk is shown: the owner's words, then the
// resolved macro (its text and its arguments, labelled), as one block. The
// Autoradio frame fences all of it as the listener's own words.
func chatComposeText(words string, macro *skillmacro.Skill, args string) string {
	if macro == nil {
		return words
	}
	var b strings.Builder
	if words != "" {
		b.WriteString(words)
		b.WriteString("\n\n")
	}
	b.WriteString("The listener ran their saved skill \"" + macro.Slug + "\". Its instructions:\n")
	b.WriteString(strings.TrimSpace(macro.Body))
	if args != "" {
		b.WriteString("\n\nThe listener's arguments to it:\n")
		b.WriteString(args)
	}
	return b.String()
}

// chatDisplayText is the turn as the owner sees it in the thread.
func chatDisplayText(words string, macro *skillmacro.Skill, args string) string {
	if words != "" || macro == nil {
		return words
	}
	if args != "" {
		return "/" + macro.Slug + " " + args
	}
	return "/" + macro.Slug
}

// PromptBarSubmission is one owner prompt for the document desk: the input of
// the prompt bar's submit, whichever door it came in by.
type PromptBarSubmission struct {
	OwnerID    string
	OwnerEmail string
	Text       string
	CommandID  string
	// Direct names the document desk as the addressee: the prompt router is
	// not asked and the content-URL rule does not run. /api/prompt-bar leaves
	// it false; a chat turn addressed to the desk sets it.
	Direct bool
	// InProcess marks a desk's own call (choir.ProductAPI): its text keeps the
	// document authoring rules and it is never routed.
	InProcess bool
}

// PromptBarReceipt is the durable receipt of a prompt-bar submit.
type PromptBarReceipt struct {
	SubmissionID       string
	State              types.RunState
	CreatedAt          time.Time
	StatusURL          string
	CommandID          string
	StartRequestDigest string
	TrajectoryID       string
	DocID              string
	RevisionID         string
	SubjectID          string
	ObligationIDs      []string
	ReducerSeq         int64
	SnapshotCursor     int64
}

// PromptBarError is a submit's failure with the status and message its
// caller shows. It wraps the cause, so errors.Is still finds it.
type PromptBarError struct {
	Status  int
	Message string
	Err     error
}

func (e *PromptBarError) Error() string {
	if e.Err != nil {
		return e.Message + ": " + e.Err.Error()
	}
	return e.Message
}
func (e *PromptBarError) Unwrap() error { return e.Err }

// PromptBarSubmitter is the document custodian's submit service
// (textureowner.Handler.SubmitPromptBar). agentcore cannot import the owner,
// so it is bound at route registration, as the notebook is.
type PromptBarSubmitter interface {
	SubmitPromptBar(ctx context.Context, in PromptBarSubmission) (PromptBarReceipt, error)
}

// SetPromptBar binds the document custodian's submit service. Without one a
// chat turn addressed to that desk is a 503, never a silent drop.
func (h *APIHandler) SetPromptBar(s PromptBarSubmitter) { h.promptBar = s }

// HandleChatTurns is POST /api/chat/turns.
func (h *APIHandler) HandleChatTurns(w http.ResponseWriter, r *http.Request) {
	received := time.Now()
	ownerID, ok := h.chatOwner(w, r, http.MethodPost)
	if !ok {
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, chatMaxBody))
	if err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			writeAPIJSON(w, http.StatusRequestEntityTooLarge, apiError{Error: fmt.Sprintf("body exceeds %d bytes", chatMaxBody)})
			return
		}
		writeAPIJSON(w, http.StatusBadRequest, apiError{Error: "cannot read the body"})
		return
	}
	t, status, err := h.parseChatTurn(body)
	if err != nil {
		writeAPIJSON(w, status, apiError{Error: err.Error()})
		return
	}
	switch {
	case t.target.desk.Name == autoradioDesk:
		streamer, ok := h.rt.provider.(provideriface.TextStreamProvider)
		if !ok {
			writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "no streaming model is bound on this computer"})
			return
		}
		h.serveAutoradioTurn(w, r, ownerID, streamer, t.ar, t.meta, received)
	case deskmanifest.IsDocumentCustodian(t.target.desk.Name):
		h.serveChatDocumentTurn(w, r, ownerID, t)
	default:
		h.serveChatDeskTurn(w, r, ownerID, t)
	}
}

// chatStream is the turn's SSE response.
type chatStream struct {
	w http.ResponseWriter
}

func (s chatStream) begin() {
	h := s.w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	h.Set("X-Accel-Buffering", "no")
	_ = http.NewResponseController(s.w).SetWriteDeadline(time.Time{})
	s.w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(s.w, ": chat\n\n")
	s.flush()
}

func (s chatStream) flush() {
	if f, ok := s.w.(http.Flusher); ok {
		f.Flush()
	}
}

func (s chatStream) event(name string, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		log.Printf("chat: marshal %s event: %v", name, err)
		return
	}
	fmt.Fprintf(s.w, "event: %s\ndata: %s\n\n", name, data)
	s.flush()
}

func (t *chatTurn) doneData(status string, replayed bool) map[string]any {
	d := map[string]any{
		"turn_id": t.req.TurnID, "thread_id": t.req.ThreadID, "reply_turn_id": chatReplyTurnID(t.req.TurnID),
		"status": status, "replayed": replayed, "target": "desk:" + t.target.Slug,
		"turn_record_id": t.requestRecordID(),
	}
	if t.req.ParentTurnID != "" {
		d["parent_turn_id"] = t.req.ParentTurnID
	}
	return d
}

func (t *chatTurn) statusData(text string) map[string]any {
	return map[string]any{"turn_id": t.req.TurnID, "thread_id": t.req.ThreadID, "text": text}
}

// chatPrior reads the turn's request record and refuses a turn_id that names
// other words or another thread. A turn_id names one prompt: a different set
// of words, or the same words in another thread, is never answered with the old
// answer or recorded over the old request.
func (h *APIHandler) chatPrior(ctx context.Context, ownerID string, t *chatTurn) (*types.CommitmentRecord, int, error) {
	prior, err := h.programmeLedger().GetCommitmentRecord(ctx, ownerID, h.rt.cfg.ComputerID, t.requestRecordID())
	if err != nil {
		return nil, http.StatusInternalServerError, errors.New("cannot read the turn record")
	}
	if prior == nil {
		return nil, http.StatusOK, nil
	}
	if prior.SubjectRefs["words_sha256"] != t.textSHA {
		return nil, http.StatusConflict, errors.New("this turn_id was used for different words; use a new turn_id")
	}
	if prior.SubjectRefs["chat_thread"] != t.req.ThreadID || prior.SubjectRefs["target"] != "desk:"+t.target.Slug {
		return nil, http.StatusConflict, errors.New("this turn_id belongs to another thread or desk; use a new turn_id")
	}
	return prior, http.StatusOK, nil
}

func (h *APIHandler) chatRecordLabels(kind string) []string {
	label, _ := types.ChatKindLabel(kind)
	return types.NewLabelSet(label).Strings()
}

// chatRequestRecord builds the owner's prompt record. It is a Cast directive
// to the desk's inbox, like every owner request; the objective is the text the
// desk is shown.
func (h *APIHandler) chatRequestRecord(ownerID string, t *chatTurn, deskName, inbox, status string) types.CommitmentRecord {
	now := time.Now().UTC().Format(time.RFC3339Nano)
	refs := map[string]string{
		"desk": deskName, "record_kind": types.ChatKindPrompt, "turn_id": t.req.TurnID,
		"words_sha256": t.textSHA, "status": status,
	}
	t.meta.addRefs(refs, types.ChatRolePrompt)
	labels := types.NewLabelSet(ownerTextLabel, mustChatLabel(types.ChatKindPrompt))
	rec := types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: t.requestRecordID(), Kind: types.CommitmentKindDirective,
		Discrepancy: types.DiscrepancyUnresolved,
		Directive:   &types.CommitmentDirective{Subtype: types.CommitmentDirectiveCast, Objective: t.text},
		Provenance: types.CommitmentProvenance{
			AgentID: ownerID, ModelID: "owner", RunID: t.req.TurnID, Origin: types.OriginOwner, CommittedAt: now, Labels: labels.Strings(),
		},
		Prediction:  types.CommitmentPrediction{Hypothesis: "the owner's chat turn to " + deskName, CommittedAt: now},
		EmitterKind: types.CommitmentEmitterOwner, ComputerID: h.rt.cfg.ComputerID, SubjectRefs: refs,
	}
	if inbox != "" {
		rec.Inbox, rec.SenderInbox, rec.Addressee = inbox, "owner:"+ownerID, inbox
	}
	return rec
}

func mustChatLabel(kind string) string {
	label, _ := types.ChatKindLabel(kind)
	return label
}

// chatReportRecord builds the settlement of a turn. A completed or accepted
// reply has the deterministic id; any other settlement has its own.
func (h *APIHandler) chatReportRecord(ownerID string, t *chatTurn, deskName, status, text string, artifacts []map[string]string) types.CommitmentRecord {
	now := time.Now().UTC()
	id := t.reportRecordID()
	if status != "accepted" && status != "completed" {
		id = fmt.Sprintf("%s%s:%s:%d", chatFailPrefix, t.req.TurnID, status, now.UnixNano())
	}
	refs := map[string]string{
		"desk": deskName, "record_kind": types.ChatKindReply, "turn_id": t.req.TurnID,
		"words_sha256": t.textSHA, "status": status,
	}
	t.meta.addRefs(refs, types.ChatRoleReply)
	if len(artifacts) > 0 {
		raw, _ := json.Marshal(artifacts)
		refs["chat_artifacts"] = string(raw)
	}
	labels := types.NewLabelSet(mustChatLabel(types.ChatKindReply))
	return types.CommitmentRecord{
		SchemaID: types.CommitmentRecordSchemaV1, RecordID: id, Kind: types.CommitmentKindReport,
		Discrepancy: types.DiscrepancyUnresolved,
		Provenance: types.CommitmentProvenance{
			AgentID: deskName + ":" + ownerID, ModelID: "host", RunID: t.req.TurnID, CommittedAt: now.Format(time.RFC3339Nano), Labels: labels.Strings(),
		},
		Observation: types.CommitmentObservation{Excerpt: text, SourceRef: t.requestRecordID(), ObservedAt: now.Format(time.RFC3339Nano)},
		Report:      &types.CommitmentReport{Claims: []types.ReportClaim{{Text: text}}, StopReason: status},
		EmitterKind: types.CommitmentEmitterAgent, ComputerID: h.rt.cfg.ComputerID,
		RelatedIDs: []string{t.requestRecordID()}, SubjectRefs: refs,
	}
}

// chatCommitRequest puts the prompt on the tape and, when the desk has an
// inbox, into it: the inbox head moves and the wake row every desk gets is
// minted, so the desk's run starts. The commit is idempotent on the record id.
func (h *APIHandler) chatCommitRequest(ctx context.Context, ownerID string, rec types.CommitmentRecord) error {
	ctx = context.WithoutCancel(ctx)
	if rec.Inbox == "" {
		_, err := h.programmeLedger().AppendCommitmentRecord(ctx, ownerID, h.rt.cfg.ComputerID, rec)
		return err
	}
	req := types.CommitInboxRecordsRequest{OwnerID: ownerID, ComputerID: h.rt.cfg.ComputerID, CommandID: rec.RecordID, Records: []types.CommitmentRecord{rec}}
	digest, err := store.ComputeCommitInboxRecordsDigest(req)
	if err != nil {
		return err
	}
	req.CommandDigest = digest
	_, err = h.rt.store.CommitInboxRecords(ctx, req)
	return err
}

// chatDeskInbox is the inbox a record to the desk lands in: the owner's
// instance of a per-owner desk. The document custodian goes through
// serveChatDocumentTurn, and other subject-instance desks are not chat targets.
func chatDeskInbox(d deskmanifest.Desk, ownerID, _ string) string {
	if d.Instance == deskmanifest.InstancePerOwner {
		if id, ok := d.OwnerInstance(ownerID); ok {
			return id
		}
	}
	return ""
}

// serveChatDeskTurn hands a turn to a registered desk by a request record in
// its inbox. It calls no model: the desk answers on its own run.
func (h *APIHandler) serveChatDeskTurn(w http.ResponseWriter, r *http.Request, ownerID string, t *chatTurn) {
	d := t.target.desk
	prior, status, err := h.chatPrior(r.Context(), ownerID, t)
	if err != nil {
		writeAPIJSON(w, status, apiError{Error: err.Error()})
		return
	}
	replayed := prior != nil
	if !replayed {
		inbox := chatDeskInbox(d, ownerID, t.req.ThreadID)
		if inbox == "" {
			writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "this desk has no inbox on this computer"})
			return
		}
		rec := h.chatRequestRecord(ownerID, t, d.Name, inbox, "queued")
		if err := h.chatCommitRequest(r.Context(), ownerID, rec); err != nil {
			log.Printf("chat: turn %s: request to %s not written: %v", t.req.TurnID, d.Name, err)
			writeAPIJSON(w, http.StatusInternalServerError, apiError{Error: "the request could not be recorded"})
			return
		}
	}
	s := chatStream{w}
	s.begin()
	s.event("status", t.statusData("Handed to "+t.target.Label))
	s.event("done", t.doneData("queued", replayed))
}

// serveChatDocumentTurn submits the turn to the document desk through the
// prompt bar's own submit, addressed to the desk directly. The submit is
// idempotent on the turn_id (its command id), so a retry re-mints nothing.
func (h *APIHandler) serveChatDocumentTurn(w http.ResponseWriter, r *http.Request, ownerID string, t *chatTurn) {
	if h.promptBar == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "the document desk is not available on this computer"})
		return
	}
	d := t.target.desk
	prior, status, err := h.chatPrior(r.Context(), ownerID, t)
	if err != nil {
		writeAPIJSON(w, status, apiError{Error: err.Error()})
		return
	}
	s := chatStream{w}
	if prior != nil {
		rep, _ := h.programmeLedger().GetCommitmentRecord(r.Context(), ownerID, h.rt.cfg.ComputerID, t.reportRecordID())
		if rep != nil && rep.SubjectRefs["words_sha256"] == t.textSHA && rep.SubjectRefs["status"] == "accepted" {
			s.begin()
			s.event("status", t.statusData("Sent to "+t.target.Label))
			for _, a := range chatDecodeArtifacts(rep.SubjectRefs["chat_artifacts"]) {
				s.event("artifact", a)
			}
			s.event("done", t.doneData("accepted", true))
			return
		}
	}
	recordErr := ""
	if prior == nil {
		rec := h.chatRequestRecord(ownerID, t, d.Name, "", "submitted")
		if err := h.chatCommitRequest(r.Context(), ownerID, rec); err != nil {
			recordErr = err.Error()
			log.Printf("chat: turn %s: request record not written: %v", t.req.TurnID, err)
		}
	}
	s.begin()
	s.event("status", t.statusData("Sending to "+t.target.Label))

	receipt, err := h.promptBar.SubmitPromptBar(r.Context(), PromptBarSubmission{
		OwnerID: ownerID, OwnerEmail: chatOwnerEmail(r), Text: t.text, CommandID: t.req.TurnID, Direct: true,
	})
	if err != nil {
		failure := "failed to submit prompt"
		var pe *PromptBarError
		if errors.As(err, &pe) {
			failure = pe.Message
		}
		log.Printf("chat: turn %s: submit to %s: %v", t.req.TurnID, d.Name, err)
		reportErr := ""
		if _, werr := h.programmeLedger().AppendCommitmentRecord(context.WithoutCancel(r.Context()), ownerID, h.rt.cfg.ComputerID,
			h.chatReportRecord(ownerID, t, d.Name, "failed", failure, nil)); werr != nil {
			reportErr = werr.Error()
		}
		s.event("error", map[string]any{"turn_id": t.req.TurnID, "thread_id": t.req.ThreadID, "reason": failure})
		done := t.doneData("failed", false)
		chatNoteRecordErrors(done, recordErr, reportErr)
		s.event("done", done)
		return
	}
	artifact := map[string]string{"kind": d.Name}
	for k, v := range map[string]string{
		"doc_id": receipt.DocID, "revision_id": receipt.RevisionID, "trajectory_id": receipt.TrajectoryID,
		"submission_id": receipt.SubmissionID, "status_url": receipt.StatusURL,
	} {
		if v != "" {
			artifact[k] = v
		}
	}
	s.event("artifact", artifact)
	reportErr := ""
	rep := h.chatReportRecord(ownerID, t, d.Name, "accepted", "Sent to "+t.target.Label+"; it is working on it.", []map[string]string{artifact})
	if _, werr := h.programmeLedger().AppendCommitmentRecord(context.WithoutCancel(r.Context()), ownerID, h.rt.cfg.ComputerID, rep); werr != nil {
		reportErr = werr.Error()
		log.Printf("chat: turn %s: report not written: %v", t.req.TurnID, werr)
	}
	done := t.doneData("accepted", false)
	done["submission_id"] = receipt.SubmissionID
	if receipt.DocID != "" {
		done["doc_id"] = receipt.DocID
	}
	if receipt.RevisionID != "" {
		done["revision_id"] = receipt.RevisionID
	}
	chatNoteRecordErrors(done, recordErr, reportErr)
	s.event("done", done)
}

func chatNoteRecordErrors(done map[string]any, recordErr, reportErr string) {
	if recordErr != "" {
		done["record_error"] = recordErr
	}
	if reportErr != "" {
		done["report_error"] = reportErr
	}
}

func chatDecodeArtifacts(raw string) []map[string]string {
	if raw == "" {
		return nil
	}
	var out []map[string]string
	if json.Unmarshal([]byte(raw), &out) != nil {
		return nil
	}
	return out
}

// chatOwnerEmail is the owner's address as the proxy carried it, or "".
func chatOwnerEmail(r *http.Request) string {
	value := strings.TrimSpace(r.Header.Get("X-Authenticated-Email"))
	if value == "" || strings.ContainsAny(value, "\r\n") {
		return ""
	}
	addr, err := mail.ParseAddress(value)
	if err != nil {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(addr.Address))
}
