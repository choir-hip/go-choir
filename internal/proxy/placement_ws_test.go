package proxy

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gorilla/websocket"
)

// handlerDone wraps HandleWS so a test can see when the handler returns.
func wsProxyDone(e *routerEnv, done chan struct{}) *httptest.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/ws", func(w http.ResponseWriter, r *http.Request) {
		e.h.HandleWS(w, r)
		done <- struct{}{}
	})
	return httptest.NewServer(mux)
}

func rawWSClient(t *testing.T, e *routerEnv, srv *httptest.Server, user string) *websocket.Conn {
	t.Helper()
	return dialWS(t, e, srv, user)
}

// A placement cut must not leave the handler, its goroutines, its sockets or
// its pin behind when the client never answers the close frame.
func TestWSCutReleasesEverythingWhenTheClientNeverAnswersTheClose(t *testing.T) {
	e := newRouterEnv(t)
	e.h.wsGrace = 100 * time.Millisecond
	e.setRows(routerSites, row("computer-wsa", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("wsa", "primary", "computer-wsa")
	done := make(chan struct{}, 1)
	srv := wsProxyDone(e, done)
	defer srv.Close()

	c := rawWSClient(t, e, srv, "wsa") // never reads, never closes, never answers
	defer c.Close()
	if got := echo(t, c, "x"); got != "home:x" {
		t.Fatalf("echo = %q", got)
	}
	e.setRows(routerSites, row("computer-wsa", "node-b", "moving", 2))
	e.refresh()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("HandleWS did not return after a cut: handler, goroutines and sockets leak when the client never answers the close frame")
	}
	view := e.h.placementRouter().view
	view.mu.Lock()
	defer view.mu.Unlock()
	if len(view.pins) != 0 {
		t.Fatalf("pin leaked: %d", len(view.pins))
	}
}

// Pre-existing on origin/main: the ordinary end of a websocket waits for the
// second relay with no bound. A guest that neither answers the close frame nor
// closes held the handler forever once the client had gone.
func TestWSEndsWhenTheGuestNeverAnswersTheClose(t *testing.T) {
	e := newRouterEnv(t)
	e.h.wsGrace = 100 * time.Millisecond
	e.setRows(routerSites, row("computer-wsb", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("wsb", "primary", "computer-wsb")

	release := make(chan struct{})
	defer close(release)
	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	mute := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.UnderlyingConn().Close()
		<-release // never reads, never writes, never closes
	}))
	defer mute.Close()
	e.mu.Lock()
	e.onResolve = nil
	e.mu.Unlock()
	e.h.cfg.ComputerURL = mute.URL
	e.homeURLOverride(mute.URL)

	done := make(chan struct{}, 1)
	srv := wsProxyDone(e, done)
	defer srv.Close()
	c := rawWSClient(t, e, srv, "wsb")
	_ = c.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
	c.Close()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("HandleWS hangs when the guest never answers the close frame (pre-existing)")
	}
	_ = strings.TrimSpace
}

// A peer that stops reading (a black hole) leaves a relay blocked in a stalled
// write. The cut must still return the handler: the close frame and the close
// of the sockets must not wait on the lock that stalled write holds.
func TestWSCutReturnsWhenAPeerStopsReading(t *testing.T) {
	e := newRouterEnv(t)
	e.h.wsGrace = 100 * time.Millisecond
	e.setRows(routerSites, row("computer-bh", "node-b", "placed", 1))
	e.refresh()
	e.h.placementRouter().ids.put("bh", "primary", "computer-bh")

	up := websocket.Upgrader{CheckOrigin: func(*http.Request) bool { return true }}
	flood := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		conn, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer conn.Close()
		chunk := make([]byte, 256<<10)
		for {
			if conn.WriteMessage(websocket.BinaryMessage, chunk) != nil {
				return
			}
		}
	}))
	defer flood.Close()
	e.homeURLOverride(flood.URL)

	done := make(chan struct{}, 1)
	srv := wsProxyDone(e, done)
	defer srv.Close()
	c := rawWSClient(t, e, srv, "bh") // never reads: the proxy's write to it stalls
	defer c.Close()
	time.Sleep(700 * time.Millisecond) // let the buffers fill and the relay block
	e.setRows(routerSites, row("computer-bh", "node-b", "moving", 2))
	e.refresh()
	select {
	case <-done:
	case <-time.After(4 * time.Second):
		t.Fatal("HandleWS stayed blocked behind a stalled write to a peer that stopped reading")
	}
}
