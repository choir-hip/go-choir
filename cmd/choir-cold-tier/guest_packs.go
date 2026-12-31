package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/coldpack"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
	"github.com/yusefmosiah/go-choir/internal/store"
)

func runGuestPacksPlan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("guest-packs-plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	computer := fs.String("computer", "", "one computer ID")
	kind := fs.String("kind", "", "one cold-eligible guest object kind")
	pack := fs.String("pack", "", "pack SHA-256")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "disjoint S3 prefix")
	secrets := fs.String("secrets-dir", "", "override S3 secrets directory")
	out := fs.String("out", "", "atomically replace this file instead of writing stdout")
	if fs.Parse(args) != nil {
		return 2
	}
	if fs.NArg() != 0 || coldpack.ValidateScope(*computer, *kind) != nil || *pack == "" || s3cold.ValidateDisjointPrefix(*prefix, "") != nil {
		fmt.Fprintln(stderr, "guest-packs-plan requires --computer, eligible --kind, --pack and a valid prefix")
		return 2
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	client, err := openCaptureColdStore(*secrets, *prefix, false)
	if err == nil {
		var plan coldpack.RetirePlan
		plan, err = coldpack.BuildRetirePlan(ctx, client, *computer, *kind, *pack)
		if err == nil {
			err = writeGuestPlan(stdout, *out, plan)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier guest-packs-plan: %v\n", err)
		return 1
	}
	return 0
}

func writeGuestPlan(stdout io.Writer, path string, plan coldpack.RetirePlan) error {
	if path == "" {
		return json.NewEncoder(stdout).Encode(plan)
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".guest-packs-plan-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	err = json.NewEncoder(f).Encode(plan)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return os.Rename(f.Name(), path)
}

type applyGuestSummary struct {
	Requests int `json:"requests"`
	store.RetireColdPackReport
	DryRun bool `json:"dry_run"`
}

func runApplyGuestPackPlan(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("apply-guest-pack-plan", flag.ContinueOnError)
	fs.SetOutput(stderr)
	guest := fs.String("guest-url", "", "HTTP origin with a literal private or loopback guest IP")
	path := fs.String("plan", "", "trusted guest-packs-plan output (no S3 read-back)")
	computer := fs.String("computer", "", "one computer ID")
	kind := fs.String("kind", "", "one cold-eligible guest object kind")
	pack := fs.String("pack", "", "pack SHA-256")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "disjoint S3 prefix")
	secrets := fs.String("secrets-dir", "", "override S3 secrets directory")
	limit := fs.Int("max-batches-per-request", 16, "maximum batches per POST (1..64)")
	timeout := fs.Duration("timeout", 15*time.Minute, "overall deadline")
	dry := fs.Bool("dry-run", false, "validate and count without contacting the guest")
	if fs.Parse(args) != nil {
		return 2
	}
	var fileFlag, s3Flags bool
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "plan":
			fileFlag = true
		case "computer", "kind", "pack", "prefix", "secrets-dir":
			s3Flags = true
		}
	})
	if fs.NArg() != 0 || *limit < 1 || *limit > 64 || *timeout <= 0 {
		fmt.Fprintln(stderr, "expected no positional arguments, 1..64 batches per request and a positive timeout")
		return 2
	}
	if fileFlag == s3Flags || fileFlag && *path == "" ||
		s3Flags && (coldpack.ValidateScope(*computer, *kind) != nil || *pack == "" || s3cold.ValidateDisjointPrefix(*prefix, "") != nil) {
		fmt.Fprintln(stderr, "supply either --plan or --computer, --kind and --pack")
		return 2
	}
	if *guest != "" || !*dry {
		endpoint, err := guestEndpoint(*guest, "/internal/runtime/storage/retire-cold-pack")
		if err != nil {
			fmt.Fprintln(stderr, err)
			return 2
		}
		*guest = endpoint
	}
	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()
	var plan coldpack.RetirePlan
	var err error
	if *path != "" {
		f, e := os.Open(*path)
		if e != nil {
			fmt.Fprintln(stderr, e)
			return 1
		}
		err = decodeGuestJSON(f, &plan)
		f.Close()
	} else {
		client, e := openCaptureColdStore(*secrets, *prefix, false)
		if e != nil {
			fmt.Fprintln(stderr, e)
			return 1
		}
		plan, err = coldpack.BuildRetirePlan(ctx, client, *computer, *kind, *pack)
	}
	if err == nil {
		err = validateGuestPlan(plan)
	}
	if err == nil {
		var summary applyGuestSummary
		summary, err = applyGuestPlan(ctx, *guest, plan, *limit, *dry)
		if err == nil {
			err = json.NewEncoder(stdout).Encode(summary)
		}
	}
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier apply-guest-pack-plan: %v\n", err)
		return 1
	}
	return 0
}

func decodeGuestJSON(r io.Reader, v any) error {
	d := json.NewDecoder(r)
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(json.RawMessage)) != io.EOF {
		return errors.New("trailing JSON data")
	}
	return nil
}

// A file must come from a trusted operator. These checks detect mixed or
// incomplete batches, but only BuildRetirePlan reads the archived bytes.
func validateGuestPlan(p coldpack.RetirePlan) error {
	m := p.Manifest
	raw, err := json.Marshal(m)
	if err != nil || p.SchemaVersion != "choir.guest_cold_retire_plan.v1" || m.SchemaVersion != "choir.guest_cold_pack.v1" ||
		len(p.Batches) == 0 || coldpack.ValidateScope(m.ComputerID, string(m.ObjectKind)) != nil || fmt.Sprintf("%x", sha256.Sum256(raw)) != p.ManifestSHA256 {
		return errors.New("invalid retirement plan or manifest")
	}
	ids := sha256.New()
	enc := json.NewEncoder(ids)
	prev := ""
	count := 0
	for i, b := range p.Batches {
		if err := b.Validate(); err != nil {
			return fmt.Errorf("batch %d: %w", i, err)
		}
		if b.ComputerID != m.ComputerID || b.OwnerID != m.OwnerID || b.ObjectKind != string(m.ObjectKind) ||
			b.PackID != m.PackID || b.ManifestSHA256 != p.ManifestSHA256 || b.UncompressedSHA256 != m.UncompressedSHA256 ||
			b.CanonicalIDsSHA256 != m.CanonicalIDsSHA256 || b.Items[0].CanonicalID <= prev {
			return fmt.Errorf("batch %d does not match ordered manifest", i)
		}
		for _, item := range b.Items {
			if err := enc.Encode(item.CanonicalID); err != nil {
				return err
			}
			prev = item.CanonicalID
			count++
		}
	}
	if count != m.ObjectCount || fmt.Sprintf("%x", ids.Sum(nil)) != m.CanonicalIDsSHA256 {
		return errors.New("retirement plan object list mismatch")
	}
	return nil
}

func applyGuestPlan(ctx context.Context, endpoint string, p coldpack.RetirePlan, limit int, dry bool) (applyGuestSummary, error) {
	summary := applyGuestSummary{DryRun: dry}
	// A direct transport avoids forwarding internal requests through HTTP_PROXY.
	transport := &http.Transport{}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for remaining := p.Batches; len(remaining) > 0; {
		if err := ctx.Err(); err != nil {
			return summary, err
		}
		chunk := remaining[:min(limit, len(remaining))]
		var body []byte
		for {
			var err error
			body, err = json.Marshal(struct {
				ComputerID string                                   `json:"computer_id"`
				Batches    []computerevent.ColdPackRetireProjection `json:"batches"`
			}{p.Manifest.ComputerID, chunk})
			if err != nil {
				return summary, err
			}
			if len(body) <= 4<<20 {
				break
			}
			if len(chunk) == 1 {
				return summary, errors.New("single batch exceeds guest request size")
			}
			chunk = chunk[:len(chunk)/2]
		}
		items := 0
		for _, b := range chunk {
			items += len(b.Items)
		}
		if !dry {
			pages, err := postGuestBatches(ctx, client, endpoint, body, len(chunk), items)
			if err != nil {
				return summary, fmt.Errorf("after %d confirmed batches: %w", summary.Batches, err)
			}
			summary.Requests++
			summary.ReclaimedPages += pages
		}
		summary.Batches += len(chunk)
		summary.CandidateItems += items
		remaining = remaining[len(chunk):]
	}
	return summary, nil
}

func postGuestBatches(ctx context.Context, client *http.Client, endpoint string, body []byte, batches, items int) (int64, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return 0, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Internal-Caller", "true")
	resp, err := client.Do(req)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("guest returned HTTP %d", resp.StatusCode)
	}
	var report store.RetireColdPackReport
	report.ReclaimedPages = -1
	r := &io.LimitedReader{R: resp.Body, N: 64 << 10}
	if decodeGuestJSON(r, &report) != nil || r.N == 0 || report.Batches != batches || report.CandidateItems != items || report.ReclaimedPages < 0 {
		return 0, errors.New("invalid guest retirement report")
	}
	return report.ReclaimedPages, nil
}

func guestEndpoint(origin, path string) (string, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Scheme != "http" || u.User != nil || u.RawQuery != "" || u.ForceQuery ||
		u.Fragment != "" || u.Path != "" && u.Path != "/" || strings.HasSuffix(u.Host, ":") {
		return "", errors.New("expected --guest-url http://<private or loopback IP>[:port]")
	}
	ip, err := netip.ParseAddr(u.Hostname())
	if err != nil || ip.Zone() != "" || !(ip.IsLoopback() || ip.IsPrivate()) {
		return "", errors.New("guest must be a private or loopback IP")
	}
	u.Path = path
	return u.String(), nil
}
