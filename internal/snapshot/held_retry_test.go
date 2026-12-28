package snapshot

import (
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"testing"
)

// Failure list: one refused dial aborts the stream, the second attempt
// changes the batch, a persistent failure loops, or a response/cancellation
// or restore query is retried as though the connection never opened.
type inventoryTransport func(*http.Request) (*http.Response, error)

func (f inventoryTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestCaptureInventoryRefusal(t *testing.T) {
	for _, tc := range []struct {
		name string
		want int
	}{{"recover", 2}, {"persistent", 2}, {"forbidden", 1}, {"malformed", 1}, {"cancel", 1}, {"restore", 1}, {"reset", 1}} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			attempts, capabilities := 0, 0
			var first string
			h := HTTPChunks{BaseURL: "https://host.invalid", ComputerID: "machine", Capability: func(context.Context) (string, error) {
				capabilities++
				return "fixture", nil
			}, Client: &http.Client{Transport: inventoryTransport(func(r *http.Request) (*http.Response, error) {
				attempts++
				if r.Header.Get("Authorization") != "Bearer fixture" {
					t.Fatal("missing fixture authorization")
				}
				defer r.Body.Close()
				b, err := io.ReadAll(r.Body)
				if err != nil {
					return nil, err
				}
				request := r.Method + " " + r.URL.String() + " " + string(b)
				if attempts == 1 {
					first = request
				} else if request != first {
					t.Fatal("request changed")
				}
				reply := func(status int, body string) (*http.Response, error) {
					return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
				}
				switch tc.name {
				case "recover":
					if attempts == 2 {
						return reply(200, `{"held":["a"]}`)
					}
				case "forbidden":
					return reply(403, "{}")
				case "malformed":
					return reply(200, "{")
				case "cancel":
					cancel()
				case "reset":
					return nil, syscall.ECONNRESET
				}
				return nil, &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
			})}}
			ask := h.HoldsChunks
			if tc.name == "restore" {
				ask = h.RestorableChunks
			}
			held, err := ask(ctx, []string{"a", "b"})
			if capabilities != 1 {
				t.Fatalf("capability requested %d times", capabilities)
			}
			if attempts != tc.want {
				t.Fatalf("attempts=%d want=%d err=%v", attempts, tc.want, err)
			}
			if tc.name == "recover" {
				if err != nil || len(held) != 1 || !held["a"] {
					t.Fatalf("held=%v err=%v", held, err)
				}
			} else if err == nil || len(held) != 0 {
				t.Fatal("failed probe accepted")
			}
			if tc.name == "persistent" && !errors.Is(err, syscall.ECONNREFUSED) {
				t.Fatal(err)
			}
		})
	}
}
