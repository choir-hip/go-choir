package agentcore

import (
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/server"
)

func TestInternalStorageRetireColdEdges(t *testing.T) {
	t.Setenv(server.EnvGuestTrustLoopback, "")
	rt := telemetryRuntime(t, "pc")
	h := &APIHandler{rt: rt}
	call := func(method, peer, body string, want int) {
		t.Helper()
		r := httptest.NewRequest(method, "/internal/runtime/storage/retire-cold-edges", strings.NewReader(body))
		r.RemoteAddr = peer
		r.Header.Set("X-Internal-Caller", "true")
		w := httptest.NewRecorder()
		h.HandleInternalStorageRetireColdEdges(w, r)
		if w.Code != want {
			t.Fatalf("got %d want %d: %s", w.Code, want, w.Body.String())
		}
	}
	const host = "192.0.2.1:8080"
	const batch = `{"owner_id":"o","computer_id":"pc","mode":"orphan","edge_ids":["a"]}`
	body := `{"computer_id":"pc","batches":[` + batch + `],"dry_run":true}`
	count := func() int {
		var n int
		if err := rt.store.ReadDB().QueryRow("SELECT count(*) FROM computer_event_index").Scan(&n); err != nil {
			t.Fatal(err)
		}
		return n
	}
	before := count()
	call("GET", host, body, 405)
	call("POST", "127.0.0.1:1234", body, 403)
	for _, bad := range []string{"{", body + "{}", strings.ReplaceAll(body, "pc", "other"), strings.Replace(body, batch, "", 1), strings.Replace(body, batch, strings.Repeat(batch+",", 64)+batch, 1), strings.Replace(body, batch, batch+",{}", 1), body + strings.Repeat(" ", 4<<20)} {
		call("POST", host, bad, 400)
	}
	call("POST", host, body, 200)
	if count() != before {
		t.Fatal("unexpected append")
	}
	call("POST", host, strings.Replace(body, "true", "false", 1), 200)
	if count() != before+1 {
		t.Fatal("missing append")
	}
}
