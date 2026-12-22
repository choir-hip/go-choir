package platform

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Guest/security regression: malformed private-looking labels must never be
// coerced into the verified-public [] on the capture read or ready-list wire
// answers. A malformed record that still names an owner-private label serves
// the canonical owner_private:capture label so every reader (in-guest gates
// and the Capture Router) treats it as private; any other malformed record
// stays null (unverified).
func TestCaptureReadMalformedLabelsFailClosed(t *testing.T) {
	ownerPrivate := []string{"owner_private:capture"}
	cases := []struct {
		name     string
		raw      string
		want     []string
		wantNull bool
	}{
		{name: "malformed private label", raw: `["owner_private:"]`, want: ownerPrivate},
		{name: "trailing space label", raw: `["owner_private:capture "]`, want: ownerPrivate},
		{name: "bad atom beside private label", raw: `["owner_private:capture","bad atom"]`, want: ownerPrivate},
		{name: "non-array labels", raw: `"owner_private:capture"`, want: ownerPrivate},
		{name: "object labels", raw: `{"x":"owner_private:capture"}`, want: ownerPrivate},
		{name: "null labels", raw: `null`, wantNull: true},
		{name: "non-private bad atom", raw: `["bad atom"]`, wantNull: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newCaptureReadFixture(t)
			f.setLabels(t, tc.raw)
			rec := f.read(f.direct(f.id, "10.200.1.2"))
			if rec.Code != 200 {
				t.Fatalf("owner read %s = %d %s, want 200", tc.name, rec.Code, rec.Body)
			}
			var body struct {
				Labels *[]string `json:"labels"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if tc.wantNull {
				if body.Labels != nil {
					t.Fatalf("%s exposed Labels=%v, want null (unverified)", tc.name, *body.Labels)
				}
				return
			}
			if body.Labels == nil || len(*body.Labels) != len(tc.want) {
				t.Fatalf("%s labels = %v, want %v", tc.name, body.Labels, tc.want)
			}
			for i := range tc.want {
				if (*body.Labels)[i] != tc.want[i] {
					t.Fatalf("%s labels = %v, want %v", tc.name, *body.Labels, tc.want)
				}
			}
		})
	}
	t.Run("verified public empty labels remain []", func(t *testing.T) {
		f := newCaptureReadFixture(t)
		f.setLabels(t, `[]`)
		rec := f.read(f.direct(f.id, "10.200.9.9"))
		if rec.Code != 200 {
			t.Fatalf("public read = %d %s, want 200", rec.Code, rec.Body)
		}
		var body struct {
			Labels *[]string `json:"labels"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Labels == nil || len(*body.Labels) != 0 {
			t.Fatalf("verified public labels = %v, want []", body.Labels)
		}
	})
}

// Go's encoding/json matches JSON keys case-insensitively, so
// types.LabelsFromMetadata recognizes a private label under "Labels" or
// "LaBeLs" (and takes the last of duplicate case variants). The strict capture
// label parser and served wire list must agree fail-closed on both capture read
// and the ready list, never serving the verified-public [].
func TestCaptureReadCaseVariantLabelsFailClosed(t *testing.T) {
	for _, tc := range captureCaseVariantLabelCases() {
		t.Run(tc.name, func(t *testing.T) {
			f := newCaptureReadFixture(t)
			obj, err := f.svc.GetObject(t.Context(), f.id)
			if err != nil {
				t.Fatal(err)
			}
			var meta map[string]json.RawMessage
			if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
				t.Fatal(err)
			}
			setCaseVariantLabels(t, meta, tc.keys)
			obj.Metadata, _ = json.Marshal(meta)
			if err := f.mem.PutObject(t.Context(), obj); err != nil {
				t.Fatal(err)
			}
			if rec := f.read(f.direct(f.id, "10.200.9.9")); rec.Code != 404 {
				t.Fatalf("another owner's guest read %s = %d %s, want 404", tc.name, rec.Code, rec.Body)
			}
			rec := f.read(f.direct(f.id, "10.200.1.2"))
			if rec.Code != 200 {
				t.Fatalf("owner read %s = %d %s, want 200", tc.name, rec.Code, rec.Body)
			}
			var body struct {
				Labels *[]string `json:"labels"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Labels == nil {
				t.Fatalf("%s labels = null, want [owner_private:capture]", tc.name)
			}
			assertOwnerPrivateCaptureLabels(t, tc.name, *body.Labels)
		})
	}
}

func TestReadyListCaseVariantLabelsFailClosed(t *testing.T) {
	for _, tc := range captureCaseVariantLabelCases() {
		t.Run(tc.name, func(t *testing.T) {
			f := newVecFixture(t)
			now := time.Now().UTC()
			obj := f.capture(t, readyOwner, readyComputer, "case-variant-private", "Case variant private", "quorum valdoria amber treaty", now.Add(-time.Hour), false)
			var meta map[string]json.RawMessage
			if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
				t.Fatal(err)
			}
			setCaseVariantLabels(t, meta, tc.keys)
			obj.Metadata, _ = json.Marshal(meta)
			if err := f.og.PutBatch(context.Background(), objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
				t.Fatalf("rewrite case-variant label capture: %v", err)
			}
			f.pass(t)
			res := f.ready(t, readyReq(0))
			var item *ReadyCapture
			for i := range res.Ready.Captures {
				if res.Ready.Captures[i].CaptureID == obj.CanonicalID {
					item = &res.Ready.Captures[i]
				}
			}
			if item == nil {
				t.Fatalf("case-variant-label capture missing from ready list: %v", readyIDs(res.Ready))
			}
			assertOwnerPrivateCaptureLabels(t, tc.name, item.Labels)
		})
	}
}

type captureCaseVariantLabelCase struct {
	name string
	keys map[string]string
}

func captureCaseVariantLabelCases() []captureCaseVariantLabelCase {
	return []captureCaseVariantLabelCase{
		{name: "capitalized Labels", keys: map[string]string{"Labels": `["owner_private:capture"]`}},
		{name: "mixed case LaBeLs", keys: map[string]string{"LaBeLs": `["owner_private:capture"]`}},
		{name: "duplicate labels then Labels", keys: map[string]string{"labels": `[]`, "Labels": `["owner_private:capture"]`}},
		{name: "duplicate Labels then labels", keys: map[string]string{"Labels": `["owner_private:capture"]`, "labels": `[]`}},
	}
}

func setCaseVariantLabels(t *testing.T, meta map[string]json.RawMessage, keys map[string]string) {
	t.Helper()
	for k := range meta {
		if strings.EqualFold(k, "labels") {
			delete(meta, k)
		}
	}
	for k, raw := range keys {
		meta[k] = json.RawMessage(raw)
	}
}

func assertOwnerPrivateCaptureLabels(t *testing.T, name string, labels []string) {
	t.Helper()
	if len(labels) != 1 || labels[0] != "owner_private:capture" {
		t.Fatalf("%s labels = %v, want [owner_private:capture]", name, labels)
	}
}

func TestReadyListMalformedLabelsNeverVerifiedPublic(t *testing.T) {
	for name, raw := range map[string]string{
		"malformed private label":       `["owner_private:"]`,
		"trailing space label":          `["owner_private:capture "]`,
		"bad atom beside private label": `["owner_private:capture","bad atom"]`,
	} {
		t.Run(name, func(t *testing.T) {
			f := newVecFixture(t)
			now := time.Now().UTC()
			obj := f.capture(t, readyOwner, readyComputer, "malformed-private", "Malformed private", "quorum valdoria amber treaty", now.Add(-time.Hour), false)
			var meta map[string]json.RawMessage
			if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
				t.Fatal(err)
			}
			meta["labels"] = json.RawMessage(raw)
			obj.Metadata, _ = json.Marshal(meta)
			if err := f.og.PutBatch(context.Background(), objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
				t.Fatalf("rewrite malformed label capture: %v", err)
			}
			f.pass(t)
			res := f.ready(t, readyReq(0))
			var item *ReadyCapture
			for i := range res.Ready.Captures {
				if res.Ready.Captures[i].CaptureID == obj.CanonicalID {
					item = &res.Ready.Captures[i]
				}
			}
			if item == nil {
				t.Fatalf("malformed-label capture missing from ready list: %v", readyIDs(res.Ready))
			}
			if item.Labels == nil || len(item.Labels) != 1 || item.Labels[0] != "owner_private:capture" {
				t.Fatalf("ready list exposed malformed private labels as %v, want [owner_private:capture]", item.Labels)
			}
		})
	}
	t.Run("non-private malformed stays nil", func(t *testing.T) {
		f := newVecFixture(t)
		now := time.Now().UTC()
		obj := f.capture(t, readyOwner, readyComputer, "malformed-public", "Malformed public", "quorum valdoria amber treaty", now.Add(-time.Hour), false)
		var meta map[string]json.RawMessage
		if err := json.Unmarshal(obj.Metadata, &meta); err != nil {
			t.Fatal(err)
		}
		meta["labels"] = json.RawMessage(`["bad atom"]`)
		obj.Metadata, _ = json.Marshal(meta)
		if err := f.og.PutBatch(context.Background(), objectgraph.Batch{Objects: []objectgraph.Object{obj}}); err != nil {
			t.Fatalf("rewrite malformed label capture: %v", err)
		}
		f.pass(t)
		res := f.ready(t, readyReq(0))
		var item *ReadyCapture
		for i := range res.Ready.Captures {
			if res.Ready.Captures[i].CaptureID == obj.CanonicalID {
				item = &res.Ready.Captures[i]
			}
		}
		if item == nil {
			t.Fatalf("malformed-label capture missing from ready list: %v", readyIDs(res.Ready))
		}
		if item.Labels != nil {
			t.Fatalf("ready list exposed malformed public labels as %v, want nil (unverified)", item.Labels)
		}
	})
}
