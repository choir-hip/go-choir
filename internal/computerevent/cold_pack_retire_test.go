package computerevent

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestColdPackRetireEnvelope(t *testing.T) {
	sha := strings.Repeat("a", 64)
	a := ColdPackRetireItem{"obj:choir.source_ref:bw:a", "v", "h"}
	b := ColdPackRetireItem{"obj:choir.source_ref:bw:b", "v", "h"}
	p := ColdPackRetireProjection{"o", "c", "choir.source_ref", sha, sha, sha, sha, 1, []ColdPackRetireItem{a, b}}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeColdPackRetire(raw)
	if err != nil || !reflect.DeepEqual(got, p) {
		t.Fatal(got, err)
	}
	batch := ProjectionBatch{Version: ProjectionBatchV2, ProjectorVersion: ProjectorVersionV2, ComputerID: "c", EventID: "e", Ops: []ProjectionOp{{Kind: ProjectionOpColdPackRetire, Body: raw}}}
	if err := batch.Validate(); err != nil {
		t.Fatal(err)
	}
	batch.ComputerID = "other"
	if batch.Validate() == nil {
		t.Fatal("cross computer")
	}
	batch.ComputerID = "c"
	batch.Version = ProjectionBatchV1
	batch.ProjectorVersion = ProjectorVersionV1
	if batch.Validate() == nil {
		t.Fatal("v1")
	}
	for _, bad := range []string{string(raw) + " {}", string(raw) + "!", strings.Replace(string(raw), "{", `{"extra":0,`, 1), strings.Replace(string(raw), `"content_hash"`, `"extra":0,"content_hash"`, 1)} {
		if _, err := DecodeColdPackRetire([]byte(bad)); err == nil {
			t.Fatal("accepted bad JSON envelope")
		}
	}
	for name, mutate := range map[string]func(*ColdPackRetireProjection){
		"owner":          func(q *ColdPackRetireProjection) { q.OwnerID = "" },
		"owner space":    func(q *ColdPackRetireProjection) { q.OwnerID = " o" },
		"computer":       func(q *ColdPackRetireProjection) { q.ComputerID = "" },
		"computer space": func(q *ColdPackRetireProjection) { q.ComputerID = "c " },
		"proof":          func(q *ColdPackRetireProjection) { q.ProofVersion = 2 },
		"kind": func(q *ColdPackRetireProjection) {
			q.ObjectKind = "choir.control"
			q.Items = []ColdPackRetireItem{{"obj:choir.control:bw:a", "v", "h"}}
		},
		"pack":     func(q *ColdPackRetireProjection) { q.PackID = strings.ToUpper(sha) },
		"manifest": func(q *ColdPackRetireProjection) { q.ManifestSHA256 = sha[1:] },
		"logical":  func(q *ColdPackRetireProjection) { q.UncompressedSHA256 = sha + "0" },
		"ids":      func(q *ColdPackRetireProjection) { q.CanonicalIDsSHA256 = "g" + sha[1:] },
		"empty":    func(q *ColdPackRetireProjection) { q.Items = nil },
		"overflow": func(q *ColdPackRetireProjection) {
			q.Items = make([]ColdPackRetireItem, 257)
			for i := range q.Items {
				q.Items[i] = a
				q.Items[i].CanonicalID += strings.Repeat("a", i)
			}
		},
		"duplicate":     func(q *ColdPackRetireProjection) { q.Items[1] = a },
		"order":         func(q *ColdPackRetireProjection) { q.Items = []ColdPackRetireItem{b, a} },
		"malformed":     func(q *ColdPackRetireProjection) { q.Items[0].CanonicalID = "!" },
		"empty suffix":  func(q *ColdPackRetireProjection) { q.Items[0].CanonicalID = "obj:choir.source_ref:bw:" },
		"extra colon":   func(q *ColdPackRetireProjection) { q.Items[0].CanonicalID = "obj:choir.source_ref:bw:a:b" },
		"wrong owner":   func(q *ColdPackRetireProjection) { q.OwnerID = "other" },
		"wrong kind":    func(q *ColdPackRetireProjection) { q.ObjectKind = "choir.web_capture" },
		"empty ID":      func(q *ColdPackRetireProjection) { q.Items[0].CanonicalID = "" },
		"version space": func(q *ColdPackRetireProjection) { q.Items[0].VersionID = " v" },
		"hash":          func(q *ColdPackRetireProjection) { q.Items[0].ContentHash = "" },
		"hash space":    func(q *ColdPackRetireProjection) { q.Items[0].ContentHash = "h " },
	} {
		t.Run(name, func(t *testing.T) {
			q := p
			q.Items = []ColdPackRetireItem{a, b}
			mutate(&q)
			if q.Validate() == nil {
				t.Fatal("accepted")
			}
		})
	}
}

func TestColdPackRetireEmptyVersion(t *testing.T) {
	sha := strings.Repeat("a", 64)
	p := ColdPackRetireProjection{"o", "c", "choir.source_ref", sha, sha, sha, sha, 1,
		[]ColdPackRetireItem{{"obj:choir.source_ref:bw:a", "", "h"}}}
	if err := p.Validate(); err != nil {
		t.Error(err)
	}
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := DecodeColdPackRetire(raw); err != nil || !reflect.DeepEqual(got, p) {
		t.Error(got, err)
	}
	for _, replacement := range []string{"", `"version_id":null,`} {
		bad := strings.Replace(string(raw), `"version_id":"",`, replacement, 1)
		if _, err := DecodeColdPackRetire([]byte(bad)); err == nil {
			t.Fatal("accepted absent or null version")
		}
	}
	for _, v := range []string{" ", " v", "v ", "\xff"} {
		p.Items[0].VersionID = v
		if p.Validate() == nil {
			t.Errorf("accepted version %q", v)
		}
		// Inject raw bytes because json.Marshal replaces invalid UTF-8.
		bad := strings.Replace(string(raw), `"version_id":""`, `"version_id":"`+v+`"`, 1)
		if _, err := DecodeColdPackRetire([]byte(bad)); err == nil {
			t.Errorf("decoded version %q", v)
		}
	}
	p.Items[0].VersionID = ""
	p.Items[0].ContentHash = ""
	if p.Validate() == nil {
		t.Fatal("accepted empty hash")
	}
}

func TestColdPackRetireKinds(t *testing.T) {
	sha := strings.Repeat("a", 64)
	check := func(kind string, eligible bool) {
		t.Helper()
		p := ColdPackRetireProjection{"o", "c", kind, sha, sha, sha, sha, 1, []ColdPackRetireItem{{"obj:" + kind + ":bw:a", "", "h"}}}
		if err := p.Validate(); (err == nil) != eligible {
			t.Errorf("%s: eligible=%t, validation error=%v", kind, eligible, err)
		}
	}
	for _, kind := range []string{"choir.source_ref", "choir.source_entity", "choir.wm_backing", "choir.wm_citation", "choir.web_capture", "choir.run", "choir.management_task", "choir.lifecycle_command", "choir.texture_revision", "choir.capture_label", "choir.inbox_command", "choir.citation_check", "choir.support_verdict", "choir.decision_record"} {
		check(kind, true)
	}
	for _, suffix := range []string{"trajectory", "commitment_record", "lifecycle_event", "capture_disposition", "agent", "inbox_cursor", "story_library_head", "story_index", "lease", "texture_document", "event", "unknown"} {
		check("choir."+suffix, false)
	}
}
