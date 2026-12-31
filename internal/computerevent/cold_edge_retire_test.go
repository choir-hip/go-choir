package computerevent

import (
	"encoding/json"
	"fmt"
	"reflect"
	"testing"
)

func TestColdEdgeRetire(t *testing.T) {
	p := ColdEdgeRetireProjection{"o", "pc", "orphan", []string{"a", "b"}}
	for _, mode := range []string{"orphan", "wm_unused"} {
		p.Mode = mode
		raw, _ := json.Marshal(p)
		if q, err := DecodeColdEdgeRetire(raw); err != nil || !reflect.DeepEqual(q, p) {
			t.Fatal(q, err)
		}
		b := ProjectionBatch{Version: ProjectionBatchV2, ProjectorVersion: ProjectorVersionV2, ComputerID: "pc", EventID: "e", Ops: []ProjectionOp{{Kind: ProjectionOpColdEdgeRetire, Body: raw}}}
		if err := b.Validate(); err != nil {
			t.Fatal(err)
		}
		b.ComputerID = "x"
		if b.Validate() == nil {
			t.Fatal("computer")
		}
		b.ComputerID = "pc"
		b.Version = ProjectionBatchV1
		b.ProjectorVersion = ProjectorVersionV1
		if b.Validate() == nil {
			t.Fatal("v1")
		}
		for _, bad := range []string{string(raw) + "{}", string(raw) + "!", string(raw[:len(raw)-1]) + `,"extra":1}`} {
			if _, err := DecodeColdEdgeRetire([]byte(bad)); err == nil {
				t.Fatal(bad)
			}
		}
	}
	for _, field := range []*string{&p.OwnerID, &p.ComputerID, &p.Mode} {
		old := *field
		*field = " "
		if p.Validate() == nil {
			t.Fatal("blank")
		}
		*field = old
	}
	p.Mode = "all"
	if p.Validate() == nil {
		t.Fatal("mode")
	}
	p.Mode = "orphan"
	var ids []string
	for i := 0; i < 1025; i++ {
		ids = append(ids, fmt.Sprintf("%04d", i))
	}
	p.EdgeIDs = ids[:1024]
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
	for _, bad := range [][]string{nil, ids, {""}, {" a"}, {"a "}, {"\xff"}, {"a", "a"}, {"b", "a"}} {
		p.EdgeIDs = bad
		if p.Validate() == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}
