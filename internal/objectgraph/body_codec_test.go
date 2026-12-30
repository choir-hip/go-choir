package objectgraph

// Failures: plain bytes copied or changed, SQL predicates blinded, a write
// compressed too early, batch reads leaking frames, corrupt or oversized frames
// accepted, or equivalent databases producing different restore witnesses.

import (
	"bytes"
	"math/rand/v2"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"github.com/yusefmosiah/go-choir/internal/computerversion"
)

func TestBodyWitnessParity(t *testing.T) {
	ctx := WithReader(t.Context(), WriterTexture)
	raw := []byte("{ \"value\": \"" + strings.Repeat("abc", 512) + "\" }\n")
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	frame := enc.EncodeAll(raw, nil)
	var want computerversion.StateDigests
	for _, compressed := range []bool{false, true} {
		db, s := openSplitStore(t)
		obj := splitObj("obj:test", "choir.texture_revision", "owner", string(raw), "{}", time.Unix(123, 0).UTC())
		id := writeObj(t, db, obj)
		var stored []byte
		if err := db.QueryRow("SELECT body FROM og_bodies WHERE obj_id=?", id).Scan(&stored); err != nil || !bytes.Equal(raw, stored) {
			t.Fatalf("plain write: %v", err)
		}
		inject := func(b []byte) {
			t.Helper()
			if _, err := db.Exec("UPDATE og_bodies SET body=? WHERE obj_id=?", b, id); err != nil {
				t.Fatal(err)
			}
		}
		if compressed {
			inject(frame)
		}
		e := computerversion.SQLiteStateExtractor{DB: db, Database: "texture", LogicalTables: WitnessLogicalTables()}
		got, err := e.Digests(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.Tables["og_objects"] == "" {
			t.Fatal("missing object digest")
		}
		if !compressed {
			want = got
			continue
		}
		if !reflect.DeepEqual(got, want) {
			t.Error("storage encoding changed witness")
		}
		one, err := s.GetObject(ctx, obj.CanonicalID)
		if err != nil || !bytes.Equal(one.Body, raw) {
			t.Errorf("get: %v", err)
		}
		check := func(rows []Object, err error) {
			t.Helper()
			if err != nil || len(rows) != 1 || !bytes.Equal(rows[0].Body, raw) {
				t.Errorf("list/batch: %v", err)
			}
		}
		check(s.ListObjects(ctx, ListFilter{Kind: obj.ObjectKind}))
		check(s.ReadObjectSnapshot(ctx, obj.OwnerID, obj.ComputerID))
		check(s.ReadObjectSnapshotFiltered(ctx, obj.OwnerID, obj.ComputerID, nil, nil))
		inject(frame[:6])
		if _, err := s.ReadObjectSnapshotFiltered(ctx, obj.OwnerID, obj.ComputerID, nil, nil); err == nil {
			t.Error("corrupt batch accepted")
		}
		if _, err := s.GetObject(ctx, obj.CanonicalID); err == nil || !strings.Contains(err.Error(), "zstd") {
			t.Errorf("corrupt get: %v", err)
		}
		if _, err := s.ReadObjectSnapshot(ctx, obj.OwnerID, obj.ComputerID); err == nil {
			t.Error("corrupt snapshot accepted")
		}
		if _, err := e.Digests(ctx); err == nil {
			t.Error("corrupt witness accepted")
		}
	}
}

func TestBodyCodec(t *testing.T) {
	for _, raw := range [][]byte{nil, {}, []byte(" { } "), {0x28, 0xb5, 0x2f}, {0x28, 0xb5, 0x2f, 0}} {
		got, err := DecodeBody(raw)
		if err != nil || IsZstdBody(raw) || !reflect.DeepEqual(raw, got) || (len(raw) > 0 && &raw[0] != &got[0]) {
			t.Fatalf("plain %x: %v", raw, err)
		}
	}
	raw := bytes.Repeat([]byte(" "), 512)
	if n := testing.AllocsPerRun(100, func() { _, _ = DecodeBody(raw) }); n != 0 {
		t.Fatalf("plain allocs %v", n)
	}
	skip := func(kind ObjectKind, b []byte) {
		t.Helper()
		got, z, err := EncodeBodyForKind(kind, b)
		if err != nil || z || !bytes.Equal(got, b) {
			t.Fatalf("expected plain %s len %d: %v", kind, len(b), err)
		}
	}
	for _, kind := range []ObjectKind{
		"choir.commitment_record",
		"choir.event",
		"choir.run",
		"choir.run_acceptance",
		"choir.worker_update",
		"choir.lease",
		"choir.decision_record",
		"choir.package_install",
		legacyPackageInstallKind,
	} {
		skip(kind, raw)
	}
	for _, f := range derivedFamilies {
		if f.needsBody {
			skip(f.Kind, raw)
		}
	}
	skip("choir.texture_revision", raw[:511])
	noise := make([]byte, 512)
	r := rand.New(rand.NewPCG(1, 2))
	for i := range noise {
		noise[i] = byte(r.Uint32())
	}
	skip("choir.texture_revision", noise)
	frame, z, err := EncodeBodyForKind("choir.texture_revision", raw)
	if err != nil || !z || !IsZstdBody(frame) {
		t.Fatalf("encode: %v", err)
	}
	got, err := DecodeBody(frame)
	if err != nil || !bytes.Equal(got, raw) {
		t.Fatalf("decode: %v", err)
	}
	for _, bad := range [][]byte{frame[:4], frame[:len(frame)-1], append(append([]byte{}, frame...), frame[:5]...)} {
		if out, err := DecodeBody(bad); err == nil || out != nil {
			t.Fatal("bad frame returned data")
		}
	}
}

func TestBodyDecoderCap(t *testing.T) {
	raw := make([]byte, (64<<20)+1)
	if _, z, err := EncodeBodyForKind("choir.texture_revision", raw); err != nil || z {
		t.Fatal("encoder created unreadable frame")
	}
	enc, err := zstd.NewWriter(nil, zstd.WithEncoderConcurrency(1), zstd.WithEncoderLevel(zstd.SpeedFastest))
	if err != nil {
		t.Fatal(err)
	}
	defer enc.Close()
	if got, err := DecodeBody(enc.EncodeAll(raw, nil)); err == nil || got != nil {
		t.Fatal("oversized frame accepted")
	}
}
