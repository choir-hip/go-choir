package main

import (
	"bytes"
	"encoding/json"
	"github.com/yusefmosiah/go-choir/internal/embedder"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"os"
	"path/filepath"
	"sort"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/newsroomfreeze"
	"github.com/yusefmosiah/go-choir/internal/platform"
)

func TestCLIReadinessJoin(t *testing.T) {
	for _, fault := range []string{"scope", "kind", "encoded-owner", "opaque", "bad-suffix", "valid"} {
		t.Run(fault, func(t *testing.T) { checkReadinessFixture(t, fault) })
	}
}

func checkReadinessFixture(t *testing.T, fault string) {
	in, _, _ := cliHoldoutFixture()
	const owner = "private-owner"
	if fault != "scope" {
		in.Scope.OwnerScope = newsroomfreeze.ReadinessOwnerScope(owner)
	}
	for i := range in.Arrivals {
		a := &in.Arrivals[i]
		kind, who := objectgraph.ObjectKind(objectgraph.WebCaptureObjectKind), owner
		if i == 1 {
			switch fault {
			case "kind":
				kind = "choir.event"
			case "encoded-owner":
				who = "another-owner"
			case "opaque":
				continue
			}
		}
		id, err := objectgraph.BuildCanonicalID(kind, who, objectgraph.StableSuffixFromKey(a.URL))
		if err != nil {
			t.Fatal(err)
		}
		if i == 1 && fault == "bad-suffix" {
			id += "/"
		}
		a.CaptureID = id
	}
	end, _ := time.Parse(time.RFC3339, in.WindowEnd)
	in.Arrivals[6].AvailableAt = end.Add(time.Microsecond).Format(time.RFC3339Nano)
	var rows []platform.CaptureReadinessRecord
	for _, a := range in.Arrivals {
		ing, _ := time.Parse(time.RFC3339, a.ArrivedAt)
		ing = ing.Add(time.Second)
		ready, _ := time.Parse(time.RFC3339, a.AvailableAt)
		rows = append(rows, platform.CaptureReadinessRecord{CaptureID: a.CaptureID, OwnerID: "private-owner", ComputerID: in.Scope.ComputerID, IngestedAt: &ing, IngestedStatus: "observed", IngestedSource: "capture_write", LastSeenAt: &ing, ReadyAt: &ready, ReadyStatus: "observed", ReadyReason: "vector_stored", ReadySource: "worker_fast", ReadyModel: embedder.ModelHash, ObjectState: "live", AvailabilityStatus: "ready"})
	}
	rows[1].ReadyReason = "vector_refused"
	rows[1].ReadyErrorClass = "input_too_large"
	sort.Slice(rows, func(i, j int) bool { return rows[i].CaptureID < rows[j].CaptureID })
	repeat := in.Arrivals[0]
	repeat.DeliveryID = "again"
	repeat.ArrivedAt = "2026-12-26T20:00:00Z"
	in.Arrivals = append(in.Arrivals, repeat)
	m, raw, err := newsroomfreeze.FreezeIntake(in)
	if fault != "valid" && fault != "scope" {
		if err == nil {
			t.Fatal("froze an invalid single-owner capture")
		}
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	put := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	manifest, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	args := []string{"verify-readiness", "--intake", put("intake", raw), "--manifest", put("manifest", manifest), "--owner", "private-owner", "--computer", in.Scope.ComputerID, "--pages", filepath.Join(dir, "pages")}
	check := func(t *testing.T, ok bool, edit func([]platform.CaptureReadinessPage)) {
		t.Helper()
		cp := append([]platform.CaptureReadinessRecord(nil), rows...)
		pages := []platform.CaptureReadinessPage{{Records: cp[:3], ObservedCount: 3, NextCursor: cp[2].CaptureID}, {Records: cp[3:], ObservedCount: 4}}
		if edit != nil {
			edit(pages)
		}
		var data, out, diag bytes.Buffer
		for _, page := range pages {
			if err := json.NewEncoder(&data).Encode(page); err != nil {
				t.Fatal(err)
			}
		}
		put("pages", data.Bytes())
		code := run(args, &out, &diag)
		if ok {
			var got struct {
				Captures, Deliveries int
				Owner                string `json:"owner_sha256"`
				Computer             string `json:"computer_sha256"`
				Manifest             string `json:"manifest_sha256"`
			}
			if code != 0 || json.Unmarshal(out.Bytes(), &got) != nil || got.Captures != 7 || got.Deliveries != 8 || got.Manifest != m.ManifestSHA256 || got.Owner != objectgraph.SHA256([]byte("choir.readiness.owner.v1\x00"+owner)) || got.Computer != objectgraph.SHA256([]byte("choir.readiness.computer.v1\x00"+in.Scope.ComputerID)) {
				t.Fatalf("join failed %d %s %s", code, out.String(), diag.String())
			}
		} else if code == 0 || out.Len() != 0 {
			t.Fatal("accepted invalid evidence")
		}
		for _, secret := range []string{"private-owner", "obj:", "cap-d", "computer-paper", "alpha.example"} {
			if bytes.Contains(out.Bytes(), []byte(secret)) || bytes.Contains(diag.Bytes(), []byte(secret)) {
				t.Fatal("scope leaked")
			}
		}
	}
	if fault != "valid" {
		check(t, false, nil)
		return
	}
	check(t, true, nil)
	// Two independently exhausted capture_ids batches also form an exact set.
	check(t, true, func(p []platform.CaptureReadinessPage) { p[0].NextCursor = "" })
	for name, edit := range map[string]func(*platform.CaptureReadinessRecord){
		"offset": func(r *platform.CaptureReadinessRecord) {
			v := r.ReadyAt.In(time.FixedZone("east", 3600))
			r.ReadyAt = &v
		},
		"precision": func(r *platform.CaptureReadinessRecord) { v := r.LastSeenAt.Add(time.Nanosecond); r.LastSeenAt = &v },
		"model":     func(r *platform.CaptureReadinessRecord) { r.ReadyModel = "unexpected" },
		"class": func(r *platform.CaptureReadinessRecord) {
			r.ReadyReason = "vector_refused"
			r.ReadyErrorClass = "unknown"
		},
		"import-refusal": func(r *platform.CaptureReadinessRecord) {
			r.ReadySource = "vector_import"
			r.ReadyReason = "vector_refused"
			r.ReadyErrorClass = "empty_input"
		},
		"clock":     func(r *platform.CaptureReadinessRecord) { v := r.ReadyAt.Add(time.Microsecond); r.ReadyAt = &v },
		"waiting":   func(r *platform.CaptureReadinessRecord) { r.ReadyStatus = "waiting" },
		"missing":   func(r *platform.CaptureReadinessRecord) { r.IngestedAt = nil },
		"private":   func(r *platform.CaptureReadinessRecord) { r.OwnerPrivate = true },
		"moved":     func(r *platform.CaptureReadinessRecord) { r.ComputerID = "different" },
		"owner":     func(r *platform.CaptureReadinessRecord) { r.OwnerID = "different" },
		"stale":     func(r *platform.CaptureReadinessRecord) { r.ObjectState = "superseded" },
		"duplicate": func(r *platform.CaptureReadinessRecord) { r.CaptureID = rows[2].CaptureID },
		"extra":     func(r *platform.CaptureReadinessRecord) { r.CaptureID = "cap-d41" },
	} {
		t.Run(name, func(t *testing.T) {
			check(t, false, func(p []platform.CaptureReadinessPage) { edit(&p[1].Records[0]) })
		})
	}
	check(t, false, func(p []platform.CaptureReadinessPage) { p[0].NextCursor = "bad" })
	check(t, false, func(p []platform.CaptureReadinessPage) { p[1].NextCursor = rows[6].CaptureID })
	check(t, false, func(p []platform.CaptureReadinessPage) { p[1].WriteErrors = 1 })
	check(t, false, func(p []platform.CaptureReadinessPage) { p[1].ObservedCount-- })
	check(t, false, func(p []platform.CaptureReadinessPage) { p[1].Records = p[1].Records[:3]; p[1].ObservedCount-- })
	put("intake", append(raw, ' '))
	check(t, false, nil)
}
