package maild

// Failure list for the host-alert route, written before the handler
// (docs/problems/model-credits-ran-out-and-the-callers-do-not-back-off-2026-11-28.md):
//
//	H1  a guest, a non-marked caller or a proxy-forwarded user can mail the
//	    owner (the route is host-internal only, like the recovery link)
//	H2  loopback and the marker without the host credential is enough
//	H3  the recipient comes from the request (it must come only from
//	    MAILD_ALERT_TO; an unknown field is refused)
//	H4  an unset or invalid MAILD_ALERT_TO sends anyway, or fails silently
//	    (it must answer 503 and send nothing)
//	H5  CR/LF or another control character in the subject reaches a header
//	H6  an unbounded subject or body is sent as given
//	H7  an empty subject or body is sent
//	H8  a provider failure answers 202 (the sweeper would record the alert
//	    as delivered and never retry)
//	H9  the body, the subject or the recipient is written to the log
//	H10 the route is not registered

import (
	"bytes"
	"encoding/json"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/hostauth"
	"github.com/yusefmosiah/go-choir/internal/server"
)

const testAlertTo = "owner-alerts@example.com"

func hostAlertHandler(t *testing.T, to string) (*Handler, *fakeResend) {
	t.Helper()
	h, fake := newAuthMailTestHandler(t)
	h.cfg.AlertTo = to
	return h, fake
}

func hostAlertRequest(body string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, HostAlertPath, strings.NewReader(body))
	// httptest's default 192.0.2.1 passes only because hostauth allows it in a
	// test binary; say loopback outright.
	req.RemoteAddr = "127.0.0.1:8000"
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Caller", "true")
	return req
}

func hostAlertBody(subject, text string) string {
	b, _ := json.Marshal(map[string]string{"subject": subject, "body": text})
	return string(b)
}

func TestHostAlertSendsToConfiguredRecipientOnly(t *testing.T) {
	h, fake := hostAlertHandler(t, testAlertTo)
	w := httptest.NewRecorder()
	h.HandleHostAlert(w, hostAlertRequest(hostAlertBody("unit x failed", "since 10:00\nlast lines")))
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d, want 202; body=%s", w.Code, w.Body.String())
	}
	if fake.count() != 1 {
		t.Fatalf("sends = %d, want 1", fake.count())
	}
	p := fake.payloads[0]
	if len(p.To) != 1 || p.To[0] != testAlertTo {
		t.Fatalf("To = %v, want only the configured recipient", p.To)
	}
	if len(p.Cc)+len(p.Bcc)+len(p.ReplyTo) != 0 {
		t.Fatalf("cc/bcc/reply_to set: %+v", p)
	}
	if !strings.Contains(p.Subject, "unit x failed") || !strings.Contains(p.Text, "last lines") {
		t.Fatalf("payload lost its content: %+v", p)
	}
	if p.HTML != "" {
		t.Fatalf("alert mail carries HTML: %q", p.HTML)
	}
}

func TestHostAlertRefusesNonHostCallers(t *testing.T) {
	cases := map[string]func(*http.Request){
		"guest tap caller":        func(r *http.Request) { r.RemoteAddr = "10.200.0.7:40000" },
		"missing internal caller": func(r *http.Request) { r.Header.Del("X-Internal-Caller") },
		"proxy-forwarded user":    func(r *http.Request) { r.Header.Set("X-Authenticated-User", "user-1") },
		"wrong method":            func(r *http.Request) { r.Method = http.MethodGet },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			h, fake := hostAlertHandler(t, testAlertTo)
			req := hostAlertRequest(hostAlertBody("s", "b"))
			mutate(req)
			w := httptest.NewRecorder()
			h.HandleHostAlert(w, req)
			if w.Code != http.StatusForbidden && w.Code != http.StatusMethodNotAllowed {
				t.Fatalf("status = %d, want 403 or 405", w.Code)
			}
			if fake.count() != 0 {
				t.Fatalf("sends = %d, want 0", fake.count())
			}
		})
	}
}

// The handler itself checks the credential: it is called directly here, with
// no middleware around it, so removing hostauth.Authorize from it fails this.
func TestHostAlertHandlerRequiresHostCredentialInEnforce(t *testing.T) {
	const token = "maild-host-alert-gate-token-0123456789abcdef0123"
	restore := hostauth.SetForTesting(hostauth.ModeEnforce, token)
	defer restore()
	call := func(presented string) (int, int) {
		h, fake := hostAlertHandler(t, testAlertTo)
		req := hostAlertRequest(hostAlertBody("s", "b"))
		req.RemoteAddr = "127.0.0.1:8000"
		if presented != "" {
			req.Header.Set(hostauth.Header, presented)
		}
		w := httptest.NewRecorder()
		h.HandleHostAlert(w, req)
		return w.Code, fake.count()
	}
	if code, n := call(""); code != http.StatusForbidden || n != 0 {
		t.Fatalf("no credential: status=%d sends=%d", code, n)
	}
	if code, n := call("wrong-credential-0123456789abcdef0123456789"); code != http.StatusForbidden || n != 0 {
		t.Fatalf("wrong credential: status=%d sends=%d", code, n)
	}
	// The verdict that a valid credential earns is set by the middleware the
	// server wraps routes in, so a bare handler call must refuse even a valid
	// header (the registered-route test below proves the accepted path).
	if code, n := call(token); code != http.StatusForbidden || n != 0 {
		t.Fatalf("valid header without the middleware verdict: status=%d sends=%d", code, n)
	}
}

// The registered route, through the server, under enforce.
func TestHostAlertRegisteredRouteRequiresHostCredentialInEnforce(t *testing.T) {
	const token = "maild-host-alert-route-token-0123456789abcdef012"
	restore := hostauth.SetForTesting(hostauth.ModeEnforce, token)
	defer restore()
	call := func(presented string) (int, int) {
		h, fake := hostAlertHandler(t, testAlertTo)
		s := server.NewServer("maild", "0")
		RegisterRoutes(s, h)
		req := hostAlertRequest(hostAlertBody("s", "b"))
		req.RemoteAddr = "127.0.0.1:8000"
		if presented != "" {
			req.Header.Set(hostauth.Header, presented)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, req)
		return w.Code, fake.count()
	}
	if code, n := call(""); code != http.StatusForbidden || n != 0 {
		t.Fatalf("no credential: status=%d sends=%d", code, n)
	}
	if code, n := call("wrong-credential-0123456789abcdef0123456789"); code != http.StatusForbidden || n != 0 {
		t.Fatalf("wrong credential: status=%d sends=%d", code, n)
	}
	if code, n := call(token); code != http.StatusAccepted || n != 1 {
		t.Fatalf("credential: status=%d sends=%d", code, n)
	}
}

func TestHostAlertRefusesACallerSuppliedRecipient(t *testing.T) {
	for _, field := range []string{"to", "to_address", "cc", "bcc", "reply_to", "from"} {
		t.Run(field, func(t *testing.T) {
			h, fake := hostAlertHandler(t, testAlertTo)
			body := `{"subject":"s","body":"b","` + field + `":"attacker@example.net"}`
			w := httptest.NewRecorder()
			h.HandleHostAlert(w, hostAlertRequest(body))
			if w.Code != http.StatusBadRequest {
				t.Fatalf("status = %d, want 400", w.Code)
			}
			if fake.count() != 0 {
				t.Fatalf("sends = %d, want 0", fake.count())
			}
		})
	}
}

func TestHostAlertUnsetOrInvalidRecipientAnswers503AndSendsNothing(t *testing.T) {
	for name, to := range map[string]string{
		"unset":     "",
		"blank":     "   ",
		"not-mail":  "not an address",
		"injection": "a@example.com\r\nBcc: x@example.net",
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := hostAlertHandler(t, to)
			w := httptest.NewRecorder()
			h.HandleHostAlert(w, hostAlertRequest(hostAlertBody("s", "b")))
			if w.Code != http.StatusServiceUnavailable {
				t.Fatalf("status = %d, want 503", w.Code)
			}
			if !strings.Contains(w.Body.String(), "MAILD_ALERT_TO") {
				t.Fatalf("503 does not say what is missing: %s", w.Body.String())
			}
			if fake.count() != 0 {
				t.Fatalf("sends = %d, want 0", fake.count())
			}
		})
	}
}

func TestHostAlertSubjectCannotInjectHeaders(t *testing.T) {
	h, fake := hostAlertHandler(t, testAlertTo)
	w := httptest.NewRecorder()
	h.HandleHostAlert(w, hostAlertRequest(hostAlertBody("fine\r\nBcc: x@example.net\x00\x07 end", "b")))
	if w.Code != http.StatusAccepted || fake.count() != 1 {
		t.Fatalf("status=%d sends=%d", w.Code, fake.count())
	}
	subj := fake.payloads[0].Subject
	for _, r := range subj {
		if r < 0x20 || r == 0x7f {
			t.Fatalf("subject carries control character %q: %q", r, subj)
		}
	}
	if len(fake.payloads[0].Headers) != 1 {
		t.Fatalf("unexpected headers: %v", fake.payloads[0].Headers)
	}
}

func TestHostAlertBodyKeepsNewlinesDropsOtherControls(t *testing.T) {
	h, fake := hostAlertHandler(t, testAlertTo)
	w := httptest.NewRecorder()
	h.HandleHostAlert(w, hostAlertRequest(hostAlertBody("s", "line1\r\nline2\x00\x1b[31m\tred")))
	if w.Code != http.StatusAccepted {
		t.Fatalf("status = %d", w.Code)
	}
	text := fake.payloads[0].Text
	if !strings.Contains(text, "line1\nline2") {
		t.Fatalf("newlines lost: %q", text)
	}
	if strings.ContainsAny(text, "\x00\x1b\r") {
		t.Fatalf("control characters survived: %q", text)
	}
}

func TestHostAlertBoundsSubjectAndBody(t *testing.T) {
	h, fake := hostAlertHandler(t, testAlertTo)
	w := httptest.NewRecorder()
	h.HandleHostAlert(w, hostAlertRequest(hostAlertBody(strings.Repeat("s", 5000), strings.Repeat("b", hostAlertBodyMax*3))))
	if w.Code != http.StatusAccepted || fake.count() != 1 {
		t.Fatalf("status=%d sends=%d", w.Code, fake.count())
	}
	p := fake.payloads[0]
	if len([]rune(p.Subject)) > hostAlertSubjectMax+len(hostAlertSubjectPrefix) {
		t.Fatalf("subject length %d not bounded", len(p.Subject))
	}
	if len(p.Text) > hostAlertBodyMax+256 {
		t.Fatalf("body length %d not bounded", len(p.Text))
	}
	// A request body over the API cap is refused unread.
	h2, fake2 := hostAlertHandler(t, testAlertTo)
	h2.cfg.APIMaxBytes = 1024
	w2 := httptest.NewRecorder()
	h2.HandleHostAlert(w2, hostAlertRequest(hostAlertBody("s", strings.Repeat("b", 4096))))
	if w2.Code != http.StatusRequestEntityTooLarge || fake2.count() != 0 {
		t.Fatalf("oversize: status=%d sends=%d", w2.Code, fake2.count())
	}
}

func TestHostAlertRejectsEmptySubjectOrBody(t *testing.T) {
	for name, body := range map[string]string{
		"empty subject":     hostAlertBody("", "b"),
		"control-only subj": hostAlertBody("\r\n\x00", "b"),
		"empty body":        hostAlertBody("s", "  \n "),
		"not json":          "nope",
		"missing both":      "{}",
	} {
		t.Run(name, func(t *testing.T) {
			h, fake := hostAlertHandler(t, testAlertTo)
			w := httptest.NewRecorder()
			h.HandleHostAlert(w, hostAlertRequest(body))
			if w.Code != http.StatusBadRequest || fake.count() != 0 {
				t.Fatalf("status=%d sends=%d, want 400 and 0", w.Code, fake.count())
			}
		})
	}
}

func TestHostAlertProviderFailureIsNot202(t *testing.T) {
	h, fake := hostAlertHandler(t, testAlertTo)
	fake.mu.Lock()
	fake.status = http.StatusInternalServerError
	fake.mu.Unlock()
	w := httptest.NewRecorder()
	h.HandleHostAlert(w, hostAlertRequest(hostAlertBody("s", "b")))
	if w.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502", w.Code)
	}
}

func TestHostAlertLogsNeitherContentNorRecipient(t *testing.T) {
	for name, fail := range map[string]bool{"sent": false, "provider error": true} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			prev := log.Writer()
			log.SetOutput(&logs)
			defer log.SetOutput(prev)
			h, _ := hostAlertHandler(t, testAlertTo)
			if fail {
				// A provider that rejects the send and echoes the address back.
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.WriteHeader(http.StatusUnprocessableEntity)
					_, _ = w.Write([]byte(`{"message":"invalid to: ` + testAlertTo + `"}`))
				}))
				defer srv.Close()
				h.cfg.ResendBaseURL = srv.URL
				h.resend = newResendClient(h.cfg, srv.Client())
			}
			w := httptest.NewRecorder()
			h.HandleHostAlert(w, hostAlertRequest(hostAlertBody("SUBJECT-MARK", "BODY-MARK")))
			if fail && w.Code != http.StatusBadGateway {
				t.Fatalf("status = %d, want 502", w.Code)
			}
			out := logs.String()
			for _, secret := range []string{"SUBJECT-MARK", "BODY-MARK", "owner-alerts"} {
				if strings.Contains(out, secret) || strings.Contains(w.Body.String(), secret) {
					t.Fatalf("%q leaked: logs=%q body=%q", secret, out, w.Body.String())
				}
			}
		})
	}
}

func TestHostAlertRouteIsRegistered(t *testing.T) {
	h, fake := hostAlertHandler(t, testAlertTo)
	s := server.NewServer("maild", "0")
	RegisterRoutes(s, h)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, hostAlertRequest(hostAlertBody("s", "b")))
	if w.Code != http.StatusAccepted || fake.count() != 1 {
		t.Fatalf("status = %d sends = %d", w.Code, fake.count())
	}
}

func TestLoadConfigReadsAlertRecipientFromEnvOnly(t *testing.T) {
	t.Setenv("MAILD_VMCTL_URL", "http://127.0.0.1:8083")
	t.Setenv("MAILD_ALERT_TO", " Owner@Example.com ")
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AlertTo != "Owner@Example.com" && cfg.AlertTo != "owner@example.com" {
		t.Fatalf("AlertTo = %q", cfg.AlertTo)
	}
	t.Setenv("MAILD_ALERT_TO", "")
	cfg, err = LoadConfig()
	if err != nil || cfg.AlertTo != "" {
		t.Fatalf("unset: AlertTo=%q err=%v", cfg.AlertTo, err)
	}
}

// An address that is neither loopback nor the test network hostauth allows in a
// test binary (192.0.2.0/24) is refused, in every mode.
func TestHostAlertRefusesAnAddressThatIsNotLoopback(t *testing.T) {
	for _, addr := range []string{"198.51.100.7:4000", "10.200.0.7:40000", "[2001:db8::1]:4000"} {
		if hostauth.TestNetworkAllowed(addr) {
			t.Fatalf("%s is allowed as a test network; pick another", addr)
		}
		h, fake := hostAlertHandler(t, testAlertTo)
		req := hostAlertRequest(hostAlertBody("s", "b"))
		req.RemoteAddr = addr
		w := httptest.NewRecorder()
		h.HandleHostAlert(w, req)
		if w.Code != http.StatusForbidden || fake.count() != 0 {
			t.Fatalf("%s: status=%d sends=%d, want 403 and 0", addr, w.Code, fake.count())
		}
	}
}

func TestHostAlertStripsFormatAndSeparatorCharacters(t *testing.T) {
	h, fake := hostAlertHandler(t, testAlertTo)
	const rlo, zwsp, ls = "\u202e", "\u200b", "\u2028"
	w := httptest.NewRecorder()
	h.HandleHostAlert(w, hostAlertRequest(hostAlertBody("pay"+rlo+"ment"+ls+"x"+zwsp, "line"+rlo+"one"+ls+"\nline"+zwsp+"two")))
	if w.Code != http.StatusAccepted || fake.count() != 1 {
		t.Fatalf("status=%d sends=%d", w.Code, fake.count())
	}
	p := fake.payloads[0]
	for _, bad := range []string{rlo, zwsp, ls} {
		if strings.Contains(p.Subject, bad) || strings.Contains(p.Text, bad) {
			t.Fatalf("%q survived: subject=%q text=%q", bad, p.Subject, p.Text)
		}
	}
	if !strings.Contains(p.Text, "lineone") || !strings.Contains(p.Text, "linetwo") {
		t.Fatalf("text damaged: %q", p.Text)
	}
}
