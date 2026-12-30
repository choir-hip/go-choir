package computerevent

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestTextureSourceEntityRetireEnvelope(t *testing.T) {
	a := "obj:choir.source_entity:bw:key-" + strings.Repeat("0", 64)
	b := "obj:choir.source_entity:bw:key-" + strings.Repeat("1", 64)
	p := TextureSourceEntityRetireProjection{OwnerID: "o", ComputerID: "c", ProofVersion: 1, CanonicalIDs: []string{a, b}}
	batch := ProjectionBatch{Version: ProjectionBatchV2, ProjectorVersion: ProjectorVersionV2, ComputerID: "c", EventID: "e", Ops: []ProjectionOp{{Kind: ProjectionOpTextureSourceEntityRetire}}}
	validate := func() error { batch.Ops[0].Body, _ = json.Marshal(p); return batch.Validate() }
	if err := validate(); err != nil {
		t.Fatal(err)
	}
	for _, ids := range [][]string{nil, {a, a}, {b, a}, {a + " "}, {strings.Replace(a, "entity", "ref", 1)}, make([]string, 257)} {
		p.CanonicalIDs = ids
		if validate() == nil {
			t.Fatal("accepted invalid entity ids")
		}
	}
	p.CanonicalIDs = []string{a}
	p.ComputerID = "other"
	if validate() == nil {
		t.Fatal("accepted another computer")
	}
	p.ComputerID = "c"
	p.ProofVersion = 2
	if validate() == nil {
		t.Fatal("accepted unknown proof")
	}
	p.ProofVersion = 1
	batch.Version = ProjectionBatchV1
	batch.ProjectorVersion = ProjectorVersionV1
	if validate() == nil {
		t.Fatal("accepted V1")
	}
}
