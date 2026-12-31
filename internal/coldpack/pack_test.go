package coldpack

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	og "github.com/yusefmosiah/go-choir/internal/objectgraph"
)

func fixture(t *testing.T, suffix string) og.Object {
	t.Helper()
	now := time.Unix(123, 456).UTC()
	o := og.Object{OwnerID: "owner", ComputerID: "computer", ObjectKind: "choir.source_ref", VersionID: "v1", CreatedAt: now, UpdatedAt: now.Add(time.Hour), Metadata: []byte(" { \"doc_id\": \"doc\" } "), Body: []byte("{\n \"text\": \"" + strings.Repeat("example ", 256) + "\" }\n"), Tombstone: true, SupersededBy: "next"}
	var err error
	o.CanonicalID, err = og.BuildCanonicalID(o.ObjectKind, o.OwnerID, suffix)
	if err != nil {
		t.Fatal(err)
	}
	o.ContentHash = og.ContentHash(o.ObjectKind, o.Body, o.Metadata)
	return o
}

func TestPack(t *testing.T) {
	a, b := fixture(t, "a"), fixture(t, "b")
	p, m, err := BuildPack([]og.Object{a, b}, "head")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("logical %d compressed %d ratio %.2f:1", m.LogicalBytes, len(p), float64(m.LogicalBytes)/float64(len(p)))
	objs, err := VerifyPack(bytes.NewReader(p), m)
	if err != nil || len(objs) != 2 || !bytes.Equal(objs[0].Body, a.Body) || !bytes.Equal(objs[0].Metadata, a.Metadata) || !objs[0].Tombstone || objs[0].SupersededBy != "next" {
		t.Fatal(err)
	}
	p2, m2, err := BuildPack(objs, "head")
	if err != nil || m != m2 || !bytes.Equal(p, p2) {
		t.Fatal("unstable pack", err)
	}
	for _, change := range []func(*Manifest){
		func(x *Manifest) { x.ObjectCount++ },
		func(x *Manifest) { x.CanonicalIDsSHA256 = "" },
		func(x *Manifest) { x.UncompressedSHA256 = "" },
		func(x *Manifest) { x.OwnerID = "other" },
		func(x *Manifest) { x.SourceStoreHead = "bad" },
		func(x *Manifest) { x.MaxUpdatedAt = time.Time{} },
		func(x *Manifest) { x.LogicalBytes-- },
		func(x *Manifest) { x.SchemaVersion = "v2" },
	} {
		x := m
		change(&x)
		if _, err := VerifyPack(bytes.NewReader(p), x); err == nil {
			t.Fatal("accepted manifest", x)
		}
	}
	if _, err := VerifyPack(bytes.NewReader(p[1:]), m); err == nil {
		t.Fatal("truncated")
	}
	for _, change := range []func(*og.Object){
		func(x *og.Object) { x.CanonicalID = a.CanonicalID },
		func(x *og.Object) { x.CanonicalID = "wrong" },
		func(x *og.Object) { x.ContentHash = "wrong" },
		func(x *og.Object) { x.ComputerID = "other" },
		func(x *og.Object) { x.OwnerID = "other" },
		func(x *og.Object) { x.Body = []byte("bad") },
	} {
		x := b
		change(&x)
		if _, _, err := BuildPack([]og.Object{a, x}, ""); err == nil {
			t.Fatal("invalid record")
		}
	}
	// Even recomputing both outer digests cannot hide a bad per-object hash.
	dec, _ := zstd.NewReader(nil)
	defer dec.Close()
	raw, err := dec.DecodeAll(p, nil)
	if err != nil {
		t.Fatal(err)
	}
	raw = bytes.Replace(raw, []byte("example"), []byte("changed"), 1)
	enc, _ := zstd.NewWriter(nil)
	defer enc.Close()
	bad := enc.EncodeAll(raw, nil)
	m.PackID = digest(bad)
	m.CompressedBytes = len(bad)
	m.UncompressedSHA256 = digest(raw)
	if _, err := VerifyPack(bytes.NewReader(bad), m); err == nil {
		t.Fatal("accepted bad inner hash")
	}
}

func TestOversizedFrame(t *testing.T) {
	// Single-segment frame declares 2 GiB even though the manifest claims one byte.
	p := []byte{0x28, 0xb5, 0x2f, 0xfd, 0xa0, 0, 0, 0, 0x80, 1, 0, 0}
	_, m, err := BuildPack([]og.Object{fixture(t, "a")}, "")
	if err != nil {
		t.Fatal(err)
	}
	m.PackID = digest(p)
	m.CompressedBytes = len(p)
	m.LogicalBytes = 1
	if _, err := VerifyPack(bytes.NewReader(p), m); err == nil {
		t.Fatal("oversize accepted")
	}
}
func TestPolicy(t *testing.T) {
	for _, k := range []string{"trajectory", "commitment_record", "lifecycle_event", "capture_disposition", "agent", "inbox_cursor", "story_library_head", "story_index", "lease", "texture_document", "event", "unknown"} {
		if ValidateScope("computer", "choir."+k) == nil {
			t.Fatal(k)
		}
	}
	for _, k := range []string{"source_ref", "source_entity", "wm_backing", "wm_citation", "web_capture", "run", "management_task", "lifecycle_command", "texture_revision"} {
		if ValidateScope("computer", "choir."+k) != nil || ValidateScope("../bad", "choir."+k) == nil {
			t.Fatal(k)
		}
	}
}
