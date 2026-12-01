package maild

import (
	"errors"
	"log"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
)

// HostAlertPath is the host-internal route the host's alert sweeper calls to
// mail the owner that something on the host needs a person (a model provider
// refused payment, an off-host backup failed, a unit ended failed). Like the
// recovery link it is under /internal/, accepts only loopback host-service
// callers with the host credential, and is never a signed-in user's action.
const HostAlertPath = "/internal/maild/host-alert"

const (
	hostAlertSubjectPrefix = "[choir host] "
	hostAlertSubjectMax    = 200  // runes, after sanitizing
	hostAlertBodyMax       = 8000 // bytes, after sanitizing
	hostAlertTruncated     = "\n[truncated]"
)

type hostAlertPayload struct {
	Subject string `json:"subject"`
	Body    string `json:"body"`
}

// HandleHostAlert mails one plain-text alert to MAILD_ALERT_TO. The caller
// supplies a subject and a body and nothing else: the recipient is host
// configuration, never a request field (an unknown field is refused), so a
// caller that holds the host credential still cannot choose who is mailed.
// With no valid recipient configured it answers 503 and sends nothing.
func (h *Handler) HandleHostAlert(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if !isMaildLoopbackHost(maildRemoteAddrHost(r)) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "host service caller required"})
		return
	}
	if !strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Internal-Caller")), "true") {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "internal caller required"})
		return
	}
	if !hostauth.Authorize(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "internal credential required"})
		return
	}
	if strings.TrimSpace(r.Header.Get("X-Authenticated-User")) != "" {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "not available to user requests"})
		return
	}
	to := ""
	if h != nil && h.cfg != nil {
		to = normalizedTrustedEmail(h.cfg.AlertTo)
	}
	if to == "" {
		log.Printf("maild: operation=host_alert result=refused reason=alert_recipient_not_configured")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "MAILD_ALERT_TO is not set to a valid address on this host; nothing was sent"})
		return
	}
	var in hostAlertPayload
	if err := h.decodeJSON(r, &in); err != nil {
		writeDecodeError(w, err)
		return
	}
	subject := sanitizeAlertSubject(in.Subject)
	text := sanitizeAlertBody(in.Body)
	if subject == "" || text == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "subject and body are required"})
		return
	}
	sent, err := h.resend.sendEmail(r.Context(), h.buildHostAlertMail(to, subject, text))
	if err != nil {
		// Provider error bodies can echo the rejected recipient: log the
		// class and the status only, never the text.
		var httpErr *resendHTTPError
		if errors.As(err, &httpErr) {
			log.Printf("maild: operation=host_alert result=error class=provider_http status=%d", httpErr.StatusCode)
		} else {
			log.Printf("maild: operation=host_alert result=error class=transport")
		}
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "failed to send host alert"})
		return
	}
	log.Printf("maild: operation=host_alert result=sent provider_message_id=%s", sent.ID)
	writeJSON(w, http.StatusAccepted, map[string]string{"status": "sent", "provider_message_id": sent.ID})
}

func (h *Handler) buildHostAlertMail(to, subject, text string) resendSendRequest {
	domain := DefaultPrimaryDomain
	if h != nil && h.cfg != nil && strings.TrimSpace(h.cfg.PrimaryDomain) != "" {
		domain = strings.ToLower(strings.TrimSpace(h.cfg.PrimaryDomain))
	}
	return resendSendRequest{
		From:    "Choir host alerts <updates@" + domain + ">",
		To:      []string{to},
		Subject: hostAlertSubjectPrefix + subject,
		Text:    text,
		Headers: map[string]any{"X-Choir-Maild": "v0-host-alert"},
	}
}

// sanitizeAlertSubject folds every control character, CR and LF included,
// to a space, collapses runs of space and bounds the length.
func sanitizeAlertSubject(s string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "") {
		if isAlertHidden(r) {
			r = ' '
		}
		b.WriteRune(r)
	}
	out := strings.Join(strings.Fields(b.String()), " ")
	if utf8.RuneCountInString(out) > hostAlertSubjectMax {
		out = string([]rune(out)[:hostAlertSubjectMax])
	}
	return out
}

// sanitizeAlertBody keeps newlines and tabs, drops CR and every other
// control character, and bounds the size on a rune boundary.
func sanitizeAlertBody(s string) string {
	var b strings.Builder
	for _, r := range strings.ToValidUTF8(s, "") {
		switch {
		case r == '\n' || r == '\t':
			b.WriteRune(r)
		case isAlertHidden(r):
		default:
			b.WriteRune(r)
		}
	}
	out := strings.TrimSpace(b.String())
	if len(out) > hostAlertBodyMax {
		cut := hostAlertBodyMax
		for cut > 0 && !utf8.RuneStart(out[cut]) {
			cut--
		}
		out = out[:cut] + hostAlertTruncated
	}
	return out
}

// isAlertHidden reports a rune that must not reach a mail header or body: a
// control character (Cc), a format character (Cf: zero-width characters and
// the bidi controls such as U+202E that can make text read backwards), and the
// line and paragraph separators U+2028 and U+2029 (Zl, Zp), which some mail
// clients treat as line breaks.
func isAlertHidden(r rune) bool {
	return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) || r == '\u2028' || r == '\u2029'
}
