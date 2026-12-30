package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/newsroomfreeze"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

// Readiness is capture-scoped. Delivery clocks and order remain independently
// supplied by the guest tape, including repeats after first eligibility.
type readinessComparison struct {
	Owner      string `json:"owner_sha256"`
	Computer   string `json:"computer_sha256"`
	Manifest   string `json:"manifest_sha256"`
	Pages      string `json:"pages_sha256"`
	Captures   int    `json:"captures"`
	Deliveries int    `json:"deliveries"`
}

func runVerifyReadiness(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("verify-readiness", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	var intake, manifest, pages, owner, computer string
	for key, dst := range map[string]*string{"intake": &intake, "manifest": &manifest, "pages": &pages, "owner": &owner, "computer": &computer} {
		fs.Func(key, "", func(v string) error {
			if *dst != "" || strings.TrimSpace(v) == "" || v != strings.TrimSpace(v) {
				return fmt.Errorf("invalid selector")
			}
			*dst = v
			return nil
		})
	}
	if fs.Parse(args) != nil || fs.NArg() != 0 || fs.NFlag() != 5 {
		fmt.Fprintln(stderr, "verify-readiness requires --intake --manifest --pages --owner --computer")
		return 2
	}
	report, ok := compareReadiness(intake, manifest, pages, owner, computer)
	if !ok {
		fmt.Fprintln(stderr, "readiness evidence incomplete or inconsistent")
		return 1
	}
	if json.NewEncoder(stdout).Encode(report) != nil {
		return 1
	}
	return 0
}

func compareReadiness(intake, manifest, pages, owner, computer string) (readinessComparison, bool) {
	var invalid readinessComparison
	m, err := readManifest(manifest)
	ownerDigest := objectgraph.SHA256([]byte("choir.readiness.owner.v1\x00" + owner))
	if err != nil || m.Scope.ComputerID != computer || m.Scope.OwnerScope != ownerDigest {
		return invalid, false
	}
	raw, err := os.ReadFile(intake)
	if err != nil || newsroomfreeze.CertifyHoldoutManifest(m, raw) != nil {
		return invalid, false
	}
	in, err := newsroomfreeze.ParseIntakeJSON(raw)
	if err != nil || in.Scope != m.Scope || len(in.Arrivals) == 0 {
		return invalid, false
	}
	want := make(map[string]time.Time)
	for _, a := range in.Arrivals {
		kind, who, suffix, err := objectgraph.ParseCanonicalID(a.CaptureID)
		if err != nil || kind != objectgraph.WebCaptureObjectKind || who != owner {
			return invalid, false
		}
		canonical, err := objectgraph.BuildCanonicalID(kind, who, suffix)
		if err != nil || canonical != a.CaptureID {
			return invalid, false
		}
		t, err := time.Parse(time.RFC3339Nano, a.AvailableAt)
		if err != nil || t.IsZero() {
			return invalid, false
		}
		if prev, ok := want[a.CaptureID]; ok && !prev.Equal(t) {
			return invalid, false
		}
		want[a.CaptureID] = t
	}
	result := readinessComparison{Owner: ownerDigest, Computer: objectgraph.SHA256([]byte("choir.readiness.computer.v1\x00" + computer)), Manifest: m.ManifestSHA256, Captures: len(want), Deliveries: len(in.Arrivals)}
	f, err := os.Open(pages)
	if err != nil {
		return invalid, false
	}
	defer f.Close()
	hash := sha256.New()
	dec := json.NewDecoder(io.TeeReader(f, hash))
	last := ""
	more := true
	for {
		var data json.RawMessage
		err := dec.Decode(&data)
		if err == io.EOF {
			break
		}
		// A new sorted capture_ids batch may follow a terminal page.
		// Exact set equality and global ordering hold across batches.
		if err != nil {
			return invalid, false
		}
		// Require the compact page representation. Re-encoding also
		// catches duplicate keys and omitted zero-valued counters.
		var p platform.CaptureReadinessPage
		if json.Unmarshal(data, &p) != nil {
			return invalid, false
		}
		encoded, err := json.Marshal(p)
		if err != nil || !bytes.Equal(data, encoded) || len(p.Records) == 0 || p.ObservedCount != len(p.Records) ||
			p.WriteErrors != 0 || p.WaitingCount != 0 || p.MissingObservationCount != 0 || p.MissingIngestedCount != 0 || p.ExcludedPrivateCount != 0 {
			return invalid, false
		}
		for _, r := range p.Records {
			t, ok := want[r.CaptureID]
			if !ok || r.CaptureID <= last || r.OwnerID != owner || r.ComputerID != computer || !matchesReadyClock(r, t) {
				return invalid, false
			}
			last = r.CaptureID
			delete(want, last)
		}
		more = p.NextCursor != ""
		if more && p.NextCursor != last {
			return invalid, false
		}
	}
	if more || len(want) != 0 {
		return invalid, false
	}
	result.Pages = hex.EncodeToString(hash.Sum(nil))
	return result, true
}

func matchesReadyClock(r platform.CaptureReadinessRecord, want time.Time) bool {
	if r.OwnerPrivate || r.ObjectState != platform.CaptureObjectStateLive || r.AvailabilityStatus != platform.CaptureAvailabilityReady ||
		r.IngestedStatus != platform.ObservationStatusObserved || r.ReadyStatus != platform.ObservationStatusObserved ||
		r.IngestedAt == nil || r.IngestedAt.IsZero() || r.ReadyAt == nil || !r.ReadyAt.Equal(want) || want.Before(*r.IngestedAt) ||
		r.LastSeenAt == nil || r.LastSeenAt.Before(*r.IngestedAt) || r.RedeliveryCount < 0 {
		return false
	}
	for _, clock := range []*time.Time{r.IngestedAt, r.LastSeenAt, r.ReadyAt} {
		if clock.Location() != time.UTC || clock.Nanosecond()%1000 != 0 {
			return false
		}
	}
	if r.ReadyModel != embedder.ModelHash {
		return false
	}
	if r.IngestedSource != platform.CaptureIngestSourceWrite && r.IngestedSource != platform.CaptureIngestSourcePut {
		return false
	}
	switch r.ReadySource {
	case platform.CaptureReadySourceWorkerFast, platform.CaptureReadySourceWorkerBackfill, platform.CaptureReadySourceVectorImport:
		if r.ReadyReason == platform.CaptureReadyReasonVectorStored {
			return r.ReadyErrorClass == ""
		}
		return r.ReadyReason == platform.CaptureReadyReasonVectorRefused && (r.ReadyErrorClass == platform.CaptureRefusalClassInputTooLarge || r.ReadyErrorClass == platform.CaptureRefusalClassEmptyInput || r.ReadyErrorClass == platform.CaptureRefusalClassOther)
	default:
		return false
	}
}
