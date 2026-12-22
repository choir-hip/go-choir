package agentcore

import (
	"net/http"
	"sort"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
)

// GET /api/chat/targets (K18 G3, design 5.3): the desks a chat turn can be
// addressed to, derived from the registered desks and never from a list in
// the client or here. Human rooms are not here: they belong to the Matrix
// RoomClientPort on the phone, and the computer never carries a room.
//
// A desk is a target when a person can talk to it and a record can wake it:
//
//   - an app desk (app:<slug>, slug is the target) that has a records inbox;
//     a candidate shadow has none, so it is never listed;
//   - a system desk that is an agent profile with a stored role prompt and
//     either a standing per-owner inbox (management) or the document custodian
//     reached through SubmitPromptBar. Per-subject system desks without a
//     standing chat agent record (such as research), engineering (its inbox is
//     an assignment, opened only by the admitter), the conductor (it has no
//     inbox and routes), the newsroom front and the run roles are not
//     addressable and so are not listed.

// chatDefaultTarget is the slug the list names as its default when that desk is
// registered. Otherwise the default is the first listed target.
const chatDefaultTarget = "autoradio"

// chatModes are the turn modes the computer takes: typed words and words a
// listener spoke. Every desk takes both; the mode only says how the words
// arrived.
var chatModes = []string{"manual", "voice"}

type chatTarget struct {
	Slug    string   `json:"slug"`
	Label   string   `json:"label"`
	Accepts []string `json:"accepts"`

	desk deskmanifest.Desk
}

// chatTargets lists the addressable desks, sorted by slug.
func chatTargets() []chatTarget {
	var out []chatTarget
	for _, name := range deskmanifest.Names() {
		d, ok := deskmanifest.Lookup(name)
		if !ok {
			continue
		}
		slug, ok := chatTargetSlug(d)
		if !ok {
			continue
		}
		out = append(out, chatTarget{Slug: slug, Label: chatTargetLabel(slug), Accepts: append([]string(nil), chatModes...), desk: d})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Slug < out[j].Slug })
	return out
}

// chatTargetSlug is the slug a desk is addressed by, and whether it is a chat
// target at all.
func chatTargetSlug(d deskmanifest.Desk) (string, bool) {
	switch d.Kind {
	case deskmanifest.KindApp:
		slug, ok := strings.CutPrefix(d.Name, "app:")
		if !ok || slug == "" || d.Instance != deskmanifest.InstancePerOwner {
			return "", false
		}
		return slug, true
	case deskmanifest.KindSystem:
		if !d.Profile || !d.Prompt {
			return "", false
		}
		if d.Instance != deskmanifest.InstancePerOwner && d.Name != deskmanifest.DocumentCustodianName() {
			return "", false
		}
		return d.Name, true
	}
	return "", false
}

// chatTargetLabel is a slug as a plain label: separators become spaces and
// each word starts with a capital.
func chatTargetLabel(slug string) string {
	words := strings.FieldsFunc(slug, func(r rune) bool { return r == '-' || r == '_' || r == '.' })
	for i, w := range words {
		words[i] = strings.ToUpper(w[:1]) + w[1:]
	}
	return strings.Join(words, " ")
}

// chatTargetBySlug finds a registered, addressable desk by its slug.
func chatTargetBySlug(slug string) (chatTarget, bool) {
	for _, t := range chatTargets() {
		if t.Slug == slug {
			return t, true
		}
	}
	return chatTarget{}, false
}

type chatTargetsResponse struct {
	Default string       `json:"default"`
	Desks   []chatTarget `json:"desks"`
}

// HandleChatTargets is GET /api/chat/targets.
func (h *APIHandler) HandleChatTargets(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.chatOwner(w, r, http.MethodGet); !ok {
		return
	}
	desks := chatTargets()
	resp := chatTargetsResponse{Desks: desks}
	if resp.Desks == nil {
		resp.Desks = []chatTarget{}
	}
	for _, d := range desks {
		if d.Slug == chatDefaultTarget {
			resp.Default = chatDefaultTarget
		}
	}
	if resp.Default == "" && len(desks) > 0 {
		resp.Default = desks[0].Slug
	}
	writeAPIJSON(w, http.StatusOK, resp)
}

// chatOwner is the one door of the four chat routes: the method, then the
// signed-in owner (host-sourced identity, never the header alone), then a
// ready runtime. A request that is not the owner's own act (an in-process
// call, as a desk's choir.ProductAPI is) is refused: a chat turn writes the
// owner's words to the tape and to a desk's inbox, which only the owner may do.
func (h *APIHandler) chatOwner(w http.ResponseWriter, r *http.Request, method string) (string, bool) {
	if r.Method != method {
		writeAPIJSON(w, http.StatusMethodNotAllowed, apiError{Error: "method not allowed"})
		return "", false
	}
	ownerID, err := authenticateUser(r)
	if err != nil {
		writeAPIJSON(w, http.StatusUnauthorized, apiError{Error: "authentication required"})
		return "", false
	}
	if strings.TrimSpace(r.RemoteAddr) == "" {
		writeAPIJSON(w, http.StatusForbidden, apiError{Error: "chat is an owner act"})
		return "", false
	}
	if h.rt == nil {
		writeAPIJSON(w, http.StatusServiceUnavailable, apiError{Error: "the runtime is not ready"})
		return "", false
	}
	return ownerID, true
}
