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
		"version":       func(q *ColdPackRetireProjection) { q.Items[0].VersionID = "" },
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
