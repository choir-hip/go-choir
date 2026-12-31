package main

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/coldpack"
	"github.com/yusefmosiah/go-choir/internal/s3cold"
)

func runGuest(sub string, args []string, stdout, stderr io.Writer) int {
	restore := sub == "rehydrate-guest-packs"
	fs := flag.NewFlagSet(sub, flag.ContinueOnError)
	fs.SetOutput(stderr)
	path := fs.String("db", "", "sealed source or initialized offline restore target")
	computer := fs.String("computer", "", "one computer ID")
	kind := fs.String("kind", "", "one cold-eligible guest object kind")
	prefix := fs.String("prefix", s3cold.DefaultColdPrefix, "disjoint S3 prefix")
	secrets := fs.String("secrets-dir", "", "override S3 secrets directory")
	dry := fs.Bool("dry-run", false, "verify without uploading or modifying SQLite (restore reads S3)")
	var age time.Duration
	var maxObjects, maxPacks int
	var id string
	if restore {
		fs.StringVar(&id, "pack", "", "pack SHA-256 (default all manifests for computer and kind)")
	} else {
		fs.DurationVar(&age, "min-age", 720*time.Hour, "minimum time since last update")
		fs.IntVar(&maxObjects, "max-objects-per-pack", 5000, "maximum objects per pack")
		fs.IntVar(&maxPacks, "max-packs", 0, "maximum packs to examine (0 = unlimited)")
	}
	if fs.Parse(args) != nil {
		return 2
	}
	if fs.NArg() != 0 || strings.TrimSpace(*path) == "" || coldpack.ValidateScope(*computer, *kind) != nil || age < 0 || maxPacks < 0 || (!restore && maxObjects < 1) || s3cold.ValidateDisjointPrefix(*prefix, "") != nil {
		fmt.Fprintf(stderr, "choir-cold-tier %s: require --db, --computer, eligible --kind and valid limits and prefix\n", sub)
		return 2
	}
	if !restore {
		var floor int
		switch *kind {
		case "choir.capture_label", "choir.inbox_command", "choir.citation_check", "choir.support_verdict", "choir.decision_record":
			floor = 168
		case "choir.management_task", "choir.texture_revision":
			floor = 336
		case "choir.lifecycle_command", "choir.run":
			floor = 720
		}
		if age < time.Duration(floor)*time.Hour {
			fmt.Fprintf(stderr, "choir-cold-tier %s: --min-age must be at least %dh for %s\n", sub, floor, *kind)
			return 2
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 55*time.Minute)
	defer cancel()
	rep := coldpack.Report{DryRun: *dry}
	var err error
	if !restore {
		var s coldpack.Store
		s, err = openCaptureColdStore(*secrets, *prefix, *dry)
		if err == nil {
			rep, err = coldpack.ExportAgedGuestKindPacks(ctx, *path, s, coldpack.ExportOptions{Computer: *computer, Kind: *kind, Before: time.Now().Add(-age), MaxObjects: maxObjects, MaxPacks: maxPacks, DryRun: *dry})
		}
	} else {
		err = restoreGuest(ctx, &rep, *secrets, *prefix, *path, *computer, *kind, id)
	}
	if e := json.NewEncoder(stdout).Encode(rep); err == nil {
		err = e
	}
	if err != nil {
		fmt.Fprintf(stderr, "choir-cold-tier %s: %v\n", sub, err)
		return 1
	}
	return 0
}

func restoreGuest(ctx context.Context, rep *coldpack.Report, secrets, prefix, path, computer, kind, id string) error {
	cfg, err := loadS3Config(secrets)
	if err != nil {
		return err
	}
	client, err := s3cold.NewClient(cfg, s3cold.WithColdPrefix(prefix))
	if err != nil {
		return err
	}
	apply := func(pack string) error {
		m, err := coldpack.RehydratePack(ctx, path, client, computer, kind, pack, rep.DryRun)
		if err == nil {
			rep.Add(m)
		}
		return err
	}
	if id != "" {
		return apply(id)
	}
	return listGuestPacks(ctx, cfg, coldpack.Prefix(client, computer, kind), apply)
}

// s3cold exposes the signer but no ListObjectsV2. Match its endpoint style,
// proxy and redirect policy. Never include a URL, token or body in errors.
func listGuestPacks(ctx context.Context, cfg *s3cold.Config, prefix string, visit func(string) error) error {
	u := url.URL{Scheme: cfg.Scheme, Host: cfg.Endpoint, Path: "/"}
	if cfg.PathStyle {
		u.Path += cfg.Bucket + "/"
	} else {
		u.Host = cfg.Bucket + "." + u.Host
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	q := url.Values{"list-type": {"2"}, "prefix": {prefix}}
	var previous string
	for {
		u.RawQuery = q.Encode()
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
		if err != nil {
			return errors.New("invalid S3 listing request")
		}
		if err := s3cold.SignRequest(req, cfg, s3cold.EmptyPayloadSHA256, time.Now()); err != nil {
			return err
		}
		resp, err := client.Do(req)
		if err != nil {
			return errors.New("S3 listing failed")
		}
		var page struct {
			XMLName   xml.Name `xml:"ListBucketResult"`
			Truncated *bool    `xml:"IsTruncated"`
			Next      string   `xml:"NextContinuationToken"`
			Keys      []string `xml:"Contents>Key"`
		}
		err = xml.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&page)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || err != nil || page.Truncated == nil {
			return fmt.Errorf("invalid S3 listing (HTTP %d)", resp.StatusCode)
		}
		for _, key := range page.Keys {
			if !strings.HasPrefix(key, prefix) || key <= previous {
				return errors.New("unexpected S3 listing key or order")
			}
			previous = key
			if id, ok := strings.CutSuffix(strings.TrimPrefix(key, prefix), ".manifest.json"); ok {
				if err := visit(id); err != nil {
					return err
				}
			}
		}
		if !*page.Truncated {
			return nil
		}
		if page.Next == "" || page.Next == q.Get("continuation-token") || len(page.Keys) == 0 {
			return errors.New("invalid S3 pagination")
		}
		q.Set("continuation-token", page.Next)
	}
}
