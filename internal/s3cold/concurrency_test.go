package s3cold

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// Parallel tiering shares one Client. Failure: the transport keeps only two
// idle connections per host (Go's default), so every round of concurrent
// requests past two dials (and, against S3, TLS-handshakes) anew.
func TestClientReusesConnectionsAcrossConcurrentRounds(t *testing.T) {
	const parallel, rounds = 16, 5
	var mu sync.Mutex
	arrived := 0
	release := make(chan struct{})
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		// Hold each request until the whole round is in flight.
		mu.Lock()
		arrived++
		ch := release
		if arrived == parallel {
			arrived, release = 0, make(chan struct{})
			close(ch)
		}
		mu.Unlock()
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	var dialed atomic.Int32
	srv.Config.ConnState = func(_ net.Conn, s http.ConnState) {
		if s == http.StateNew {
			dialed.Add(1)
		}
	}
	srv.Start()
	defer srv.Close()

	client, err := NewClient(&Config{
		Endpoint: strings.TrimPrefix(srv.URL, "http://"), Scheme: "http", PathStyle: true,
		Bucket: "bucket", Region: "us-east-1", ResticPrefix: "restic",
		AccessKeyID: "AKIATEST", SecretAccessKey: "secret",
	})
	if err != nil {
		t.Fatal(err)
	}
	for r := 0; r < rounds; r++ {
		var wg sync.WaitGroup
		for i := 0; i < parallel; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				if _, err := client.HeadObject(context.Background(), "choir-cold/x"); err != nil {
					t.Error(err)
				}
			}()
		}
		wg.Wait()
		// Let the connections return to the pool before the next round.
		time.Sleep(20 * time.Millisecond)
	}
	if n := dialed.Load(); n > parallel+4 {
		t.Fatalf("%d connections dialed for %d rounds of %d requests", n, rounds, parallel)
	}
}
