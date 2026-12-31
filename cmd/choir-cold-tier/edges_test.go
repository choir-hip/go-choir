package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	ce "github.com/yusefmosiah/go-choir/internal/computerevent"
)

func TestRetireGuestEdges(t *testing.T) {
	path := t.TempDir() + "/state.db"
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE og_objects(canonical_id TEXT PRIMARY KEY,owner_id TEXT,computer_id TEXT);
INSERT INTO og_objects VALUES('a','o','pc'),('b','o','pc');
CREATE TABLE og_edges(edge_id TEXT PRIMARY KEY,from_id TEXT,to_id TEXT,kind TEXT,created_at DATETIME);
INSERT INTO og_edges VALUES('z','a','b','wm_mentions','2001-01-01'),('b','a','gone','other','2001-01-01'),('a','gone','b','other','2001-01-01'),('young','a','b','wm_backs',?),('live','a','b','document_revision','2001-01-01')`, time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		var req struct {
			Computer string                        `json:"computer_id"`
			Batches  []ce.ColdEdgeRetireProjection `json:"batches"`
			Dry      bool                          `json:"dry_run"`
		}
		if r.Method != "POST" || r.URL.Path != "/internal/runtime/storage/retire-cold-edges" || r.Header.Get("X-Internal-Caller") != "true" || r.Header.Get("X-Authenticated-User") != "o" || r.Header.Get("X-Authenticated-Computer") != "pc" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Computer != "pc" || len(req.Batches) != 1 {
			t.Error("bad request")
			w.WriteHeader(400)
			return
		}
		b := req.Batches[0]
		want := "z"
		pages := 3
		if req.Dry {
			want = "a,b"
			pages = 0
		}
		if b.Validate() != nil || b.OwnerID != "o" || b.ComputerID != "pc" || strings.Join(b.EdgeIDs, ",") != want || req.Dry != (b.Mode == "orphan") {
			t.Error(b)
		}
		fmt.Fprintf(w, `{"batches":1,"candidate_edges":%d,"reclaimed_pages":%d}`, len(b.EdgeIDs), pages)
	}))
	defer srv.Close()
	for _, tc := range []struct {
		args    string
		want    int
		summary string
	}{
		{"--mode orphan --min-age 0 --dry-run", 0, `{"requests":1,"batches":1,"candidate_edges":2,"reclaimed_pages":0,"dry_run":true}`},
		{"--mode wm_unused", 0, `{"requests":1,"batches":1,"candidate_edges":1,"reclaimed_pages":3,"dry_run":false}`},
		{"--mode wm_unused --min-age 167h", 2, ""}, {"--mode orphan --guest-url http://8.8.8.8", 2, ""}, {"--mode orphan --max-batches-per-request 65", 2, ""}} {
		var out, stderr bytes.Buffer
		args := append([]string{"retire-guest-edges", "--db", path, "--computer", "pc", "--guest-url", srv.URL}, strings.Fields(tc.args)...)
		if code := run(args, &out, &stderr); code != tc.want || strings.TrimSpace(out.String()) != tc.summary {
			t.Fatal(tc.args, code, out.String(), stderr.String())
		}
	}
	if calls.Load() != 2 {
		t.Fatal(calls.Load())
	}
}

func TestRetireGuestEdgesBatchLimit(t *testing.T) {
	path := t.TempDir() + "/state.db"
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	_, err = db.Exec(`CREATE TABLE og_objects(canonical_id TEXT PRIMARY KEY,owner_id TEXT,computer_id TEXT);
INSERT INTO og_objects VALUES('a','o','pc');
CREATE TABLE og_edges(edge_id TEXT PRIMARY KEY,kind TEXT,created_at DATETIME);
WITH RECURSIVE ids(i) AS (SELECT 1 UNION ALL SELECT i+1 FROM ids WHERE i<3073)
INSERT INTO og_edges SELECT printf('%05d',i),'wm_backs','2001-01-01' FROM ids`)
	if err != nil {
		t.Fatal(err)
	}
	var n atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Batches []ce.ColdEdgeRetireProjection `json:"batches"`
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Batches) > 2 {
			t.Error("invalid chunk")
			w.WriteHeader(400)
			return
		}
		for _, b := range req.Batches {
			if err := b.Validate(); err != nil {
				t.Error(err)
			}
			for _, id := range b.EdgeIDs {
				if id != fmt.Sprintf("%05d", n.Add(1)) {
					t.Error("unexpected edge order")
					return
				}
			}
		}
		fmt.Fprintf(w, `{"batches":%d,"candidate_edges":%d,"reclaimed_pages":0}`, len(req.Batches), len(req.Batches)*1024)
	}))
	defer srv.Close()
	var out, stderr bytes.Buffer
	if code := run([]string{"retire-guest-edges", "--db", path, "--guest-url", srv.URL, "--computer", "pc", "--mode", "wm_unused", "--max-batches", "3", "--max-batches-per-request", "2"}, &out, &stderr); code != 0 || n.Load() != 3072 || !strings.Contains(out.String(), `"requests":2,"batches":3,"candidate_edges":3072`) {
		t.Fatal(code, out.String(), stderr.String())
	}
}
