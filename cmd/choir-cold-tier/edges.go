package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/store"
)

type edgeSummary struct {
	Requests int `json:"requests"`
	store.RetireColdEdgeReport
	DryRun bool `json:"dry_run"`
}

type edgeScan struct {
	path, computer, mode, endpoint string
	age                            time.Duration
	limit, perRequest              int
	dry                            bool
}

func runRetireGuestEdges(args []string, stdout, stderr io.Writer) int {
	var opt edgeScan
	fs := flag.NewFlagSet("retire-guest-edges", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opt.path, "db", "", "read-only reflink of guest state.db")
	fs.StringVar(&opt.computer, "computer", "", "guest computer ID")
	fs.StringVar(&opt.mode, "mode", "", "orphan or wm_unused")
	guest := fs.String("guest-url", "", "HTTP origin with a private or loopback guest IP")
	fs.DurationVar(&opt.age, "min-age", 168*time.Hour, "minimum edge age (at least 168h for wm_unused)")
	fs.IntVar(&opt.limit, "max-batches", 0, "total batch limit (0 for unlimited)")
	fs.IntVar(&opt.perRequest, "max-batches-per-request", 8, "maximum batches per POST (1..64)")
	fs.BoolVar(&opt.dry, "dry-run", false, "validate at the guest without appending")
	timeout := fs.Duration("timeout", 15*time.Minute, "overall deadline")
	if fs.Parse(args) != nil {
		return 2
	}
	predicate, err := store.ColdEdgePredicate(opt.mode)
	if err != nil || fs.NArg() != 0 || opt.path == "" || strings.TrimSpace(opt.computer) == "" || opt.limit < 0 || opt.perRequest < 1 || opt.perRequest > 64 || *timeout <= 0 || opt.age < 0 || opt.mode == "wm_unused" && opt.age < 168*time.Hour {
		fs.Usage()
		return 2
	}
	opt.endpoint, err = guestEndpoint(*guest, "/internal/runtime/storage/retire-cold-edges")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	summary, err := opt.scan(ctx, predicate)
	if err == nil {
		err = json.NewEncoder(stdout).Encode(summary)
	}
	if err != nil {
		fmt.Fprintf(stderr, "retire-guest-edges after %d confirmed batches: %v\n", summary.Batches, err)
		return 1
	}
	return 0
}

func (o edgeScan) scan(ctx context.Context, predicate string) (edgeSummary, error) {
	summary := edgeSummary{DryRun: o.dry}
	abs, err := filepath.Abs(o.path)
	if err != nil {
		return summary, err
	}
	u := url.URL{Scheme: "file", Path: abs, RawQuery: "mode=ro&_time_format=sqlite"}
	db, err := sql.Open("sqlite", u.String())
	if err != nil {
		return summary, err
	}
	defer db.Close()
	var owner string
	if err := db.QueryRowContext(ctx, `SELECT owner_id FROM og_objects WHERE computer_id=? AND owner_id<>'' LIMIT 1`, o.computer).Scan(&owner); err != nil {
		return summary, fmt.Errorf("resolve computer owner: %w", err)
	}
	rows, err := db.QueryContext(ctx, `SELECT edge_id FROM og_edges WHERE created_at < ? AND `+predicate+` ORDER BY edge_id`, time.Now().UTC().Add(-o.age))
	if err != nil {
		return summary, err
	}
	defer rows.Close()
	// Never forward internal headers through a proxy or follow a redirect.
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for o.limit == 0 || summary.Batches < o.limit {
		var chunk []computerevent.ColdEdgeRetireProjection
		for len(chunk) < o.perRequest && (o.limit == 0 || summary.Batches+len(chunk) < o.limit) {
			b := computerevent.ColdEdgeRetireProjection{OwnerID: owner, ComputerID: o.computer, Mode: o.mode}
			for len(b.EdgeIDs) < computerevent.ColdEdgeRetireMaxItems && rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					return summary, err
				}
				b.EdgeIDs = append(b.EdgeIDs, id)
			}
			if err := rows.Err(); err != nil {
				return summary, err
			}
			if len(b.EdgeIDs) == 0 {
				break
			}
			if err := b.Validate(); err != nil {
				return summary, err
			}
			chunk = append(chunk, b)
		}
		if len(chunk) == 0 {
			break
		}
		if err := o.send(ctx, client, chunk, &summary); err != nil {
			return summary, err
		}
	}
	return summary, ctx.Err()
}

func (o edgeScan) send(ctx context.Context, client *http.Client, batches []computerevent.ColdEdgeRetireProjection, summary *edgeSummary) error {
	body, err := json.Marshal(struct {
		ComputerID string                                   `json:"computer_id"`
		Batches    []computerevent.ColdEdgeRetireProjection `json:"batches"`
		DryRun     bool                                     `json:"dry_run"`
	}{o.computer, batches, o.dry})
	if err != nil {
		return err
	}
	if len(body) > 4<<20 {
		mid := len(batches) / 2
		if mid == 0 {
			return errors.New("single batch exceeds guest request size")
		}
		if err := o.send(ctx, client, batches[:mid], summary); err != nil {
			return err
		}
		return o.send(ctx, client, batches[mid:], summary)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Caller", "true")
	req.Header.Set("X-Authenticated-User", batches[0].OwnerID)
	req.Header.Set("X-Authenticated-Computer", o.computer)
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("guest returned HTTP %d", resp.StatusCode)
	}
	n := 0
	for _, b := range batches {
		n += len(b.EdgeIDs)
	}
	report := store.RetireColdEdgeReport{ReclaimedPages: -1}
	r := &io.LimitedReader{R: resp.Body, N: 64 << 10}
	if decodeGuestJSON(r, &report) != nil || r.N == 0 || report.Batches != len(batches) || report.CandidateEdges != n || report.ReclaimedPages < 0 || o.dry && report.ReclaimedPages != 0 {
		return errors.New("invalid guest retirement report")
	}
	summary.Requests++
	summary.Batches += report.Batches
	summary.CandidateEdges += n
	summary.ReclaimedPages += report.ReclaimedPages
	return nil
}
