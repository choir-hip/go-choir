package computerevent

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func textureRetireTestRevisionID(i int) string {
	return fmt.Sprintf("obj:choir.texture_revision:b3duZXI:key-%064x", i)
}

func TestTextureSourceSetRetireProjectionValidation(t *testing.T) {
	validEntry := func(i int, run string) TextureSourceSetRetireEntry {
		return TextureSourceSetRetireEntry{RevisionCanonicalID: textureRetireTestRevisionID(i), RunID: run}
	}
	valid := TextureSourceSetRetireProjection{
		Revisions: []TextureSourceSetRetireEntry{validEntry(0, "run-a"), validEntry(1, "")},
		Reason:    "valid",
	}
	body, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := DecodeTextureSourceSetRetire(body); err != nil {
		t.Fatalf("valid body refused: %v", err)
	}
	if err := (&ProjectionBatch{
		Version: ProjectionBatchV2, ProjectorVersion: ProjectorVersionV2,
		ComputerID: "computer-1", EventID: "event-1",
		Ops: []ProjectionOp{{Kind: ProjectionOpTextureSourceSetRetire, Body: body}},
	}).Validate(); err != nil {
		t.Fatalf("v2 batch with valid op refused: %v", err)
	}
	if err := (&ProjectionBatch{
		Version: ProjectionBatchV1, ProjectorVersion: ProjectorVersionV1,
		ComputerID: "computer-1", EventID: "event-1",
		Ops: []ProjectionOp{{Kind: ProjectionOpTextureSourceSetRetire, Body: body}},
	}).Validate(); err == nil {
		t.Fatal("v1 batch carrying a source-set retire op validated")
	}

	tooMany := make([]TextureSourceSetRetireEntry, 0, TextureSourceSetRetireMaxRevisions+1)
	for i := 0; i <= TextureSourceSetRetireMaxRevisions; i++ {
		tooMany = append(tooMany, validEntry(i, "run"))
	}
	cases := map[string]TextureSourceSetRetireProjection{
		"empty":             {Reason: "bad"},
		"too many":          {Revisions: tooMany},
		"duplicate":         {Revisions: []TextureSourceSetRetireEntry{validEntry(0, "run"), validEntry(0, "run")}},
		"unsorted":          {Revisions: []TextureSourceSetRetireEntry{validEntry(1, "run"), validEntry(0, "run")}},
		"non-revision kind": {Revisions: []TextureSourceSetRetireEntry{{RevisionCanonicalID: "obj:choir.source_ref:b3duZXI:key-0001"}}},
		"malformed id":      {Revisions: []TextureSourceSetRetireEntry{{RevisionCanonicalID: "not-an-id"}}},
		"padded id":         {Revisions: []TextureSourceSetRetireEntry{{RevisionCanonicalID: " " + textureRetireTestRevisionID(0)}}},
		"padded run id":     {Revisions: []TextureSourceSetRetireEntry{validEntry(0, " run")}},
		"blank run id":      {Revisions: []TextureSourceSetRetireEntry{validEntry(0, " ")}},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			raw, err := json.Marshal(p)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := DecodeTextureSourceSetRetire(raw); err == nil {
				t.Fatalf("%s: DecodeTextureSourceSetRetire accepted", name)
			}
			batch := &ProjectionBatch{
				Version: ProjectionBatchV2, ProjectorVersion: ProjectorVersionV2,
				ComputerID: "computer-1", EventID: "event-1",
				Ops: []ProjectionOp{{Kind: ProjectionOpTextureSourceSetRetire, Body: raw}},
			}
			if err := batch.Validate(); err == nil {
				t.Fatalf("%s: ProjectionBatch.Validate accepted", name)
			} else if !strings.Contains(err.Error(), "texture source set retire") {
				t.Fatalf("%s: error %v does not name texture source set retire", name, err)
			}
		})
	}
	if _, err := DecodeTextureSourceSetRetire(json.RawMessage(`{"revisions":`)); err == nil {
		t.Fatal("malformed JSON accepted")
	}
	// Exactly the cap is accepted.
	atCap := make([]TextureSourceSetRetireEntry, 0, TextureSourceSetRetireMaxRevisions)
	for i := 0; i < TextureSourceSetRetireMaxRevisions; i++ {
		atCap = append(atCap, validEntry(i, "run"))
	}
	if err := (TextureSourceSetRetireProjection{Revisions: atCap}).Validate(); err != nil {
		t.Fatalf("at cap refused: %v", err)
	}
}
