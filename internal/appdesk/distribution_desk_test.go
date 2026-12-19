package appdesk

import (
	"testing"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
)

// Failure list for the first-party Distribution package desk (Track 4b):
//   - the firstparty.json manifest is missing, refused, or has no embedded
//     prompt;
//   - the desk does not derive as app:distribution with writer
//     desk:distribution and its four namespaced kinds;
//   - a third-party or widened manifest takes the reserved distribution slug.
func TestDistributionIsAFirstPartyPackageDesk(t *testing.T) {
	fp, ok := FirstPartyDesk("distribution")
	if !ok {
		t.Fatal("image ships no distribution desk manifest")
	}
	if p, ok := FirstPartyPrompt("distribution"); !ok || len(p) < 40 {
		t.Fatalf("missing distribution prompt: ok=%v len=%d", ok, len(p))
	}
	if rs := Validate(fp.Manifest); len(rs) != 0 {
		t.Fatalf("distribution manifest refused: %+v", rs)
	}
	set, rs := Derive([]Event{install(1, fp.Manifest)})
	if len(rs) != 0 || len(set.Desks) != 1 {
		t.Fatalf("deriving distribution: desks=%d refusals=%+v", len(set.Desks), rs)
	}
	d := set.Desks[0]
	if d.Name != "app:distribution" || !d.FirstParty || !d.HasVerb("Report") || !d.HasVerb("Done") {
		t.Fatalf("unexpected distribution desk: %+v", d)
	}
	if len(d.OwnedKinds) != 4 {
		t.Fatalf("distribution desk owns %v", d.OwnedKinds)
	}
	if err := Reconcile(set); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = Reconcile(Set{}) })
	if w, ok := objectgraph.DeskWriter("app:distribution"); !ok || string(w) != WriterFor("distribution") {
		t.Fatalf("distribution writer = %q (%v), want %s", w, ok, WriterFor("distribution"))
	}
	if !deskmanifest.FirstPartyAppSlug("distribution") || !deskmanifest.IsReservedAppSlug("distribution") {
		t.Fatal("distribution slug is not reserved first-party")
	}
	thief := goodManifest("distribution")
	wider := fp.Manifest
	wider.Verbs = append(append([]string{}, wider.Verbs...), "Cast")
	for name, m := range map[string]Manifest{"third party": thief, "wider verbs": wider} {
		if rs := Validate(m); !hasCode(rs, CodeReservedName) {
			t.Errorf("%s: Validate=%+v, want reserved_name", name, rs)
		}
	}
}
