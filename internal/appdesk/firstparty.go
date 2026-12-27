package appdesk

import (
	"bytes"
	"embed"
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/promptroute"
)

// First-party package desks (plan MA4.7, doctrine I26).
//
// There are no special desks: an in-tree first-party package carries its desk
// like any package, registered by the one path (an install event folded by
// Derive). What is first-party is only who publishes it. A few such desks take
// a slug the registry reserves (deskmanifest.FirstPartyAppSlug): the Mail desk
// is app:mail, the desk of the in-tree Mail package. The reservation holds for
// everyone else: a package desk under a reserved slug registers only when its
// manifest is exactly the one this image ships for that package (same digest),
// so a third-party package named mail, or any other manifest under that name,
// is refused.

//go:embed firstparty.json
var firstPartyJSON []byte

var firstPartyDesks = mustFirstParty(firstPartyJSON)

func mustFirstParty(raw []byte) map[string]Required {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var f requiredFile
	if err := dec.Decode(&f); err != nil {
		panic(fmt.Sprintf("appdesk: first-party desks: %v", err))
	}
	out := map[string]Required{}
	for _, r := range f.Packages {
		if r.Manifest.Package != r.Package {
			panic(fmt.Sprintf("appdesk: first-party package %q carries the manifest of %q", r.Package, r.Manifest.Package))
		}
		if !deskmanifest.FirstPartyAppSlug(r.Package) {
			panic(fmt.Sprintf("appdesk: first-party package %q is not a reserved first-party slug", r.Package))
		}
		out[r.Package] = r
	}
	return out
}

// FirstPartyDesk returns the desk manifest the image ships for an in-tree
// first-party package under a reserved slug, and its version.
func FirstPartyDesk(pkg string) (Required, bool) {
	r, ok := firstPartyDesks[pkg]
	return r, ok
}

// firstParty reports whether m is exactly the image's first-party desk
// manifest for its package: the only manifest a reserved slug admits.
// FirstPartyDesks lists the first-party desk manifests the image ships,
// sorted by package. It returns copies; callers cannot change the cache.
func FirstPartyDesks() []Required {
	out := make([]Required, 0, len(firstPartyDesks))
	for _, r := range firstPartyDesks {
		r.Manifest.OwnedKinds = append([]string(nil), r.Manifest.OwnedKinds...)
		r.Manifest.Accepts = append([]promptroute.Accept(nil), r.Manifest.Accepts...)
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Package < out[j].Package })
	return out
}

func firstParty(m Manifest) bool {
	r, ok := firstPartyDesks[m.Package]
	return ok && Digest(r.Manifest) == Digest(m)
}

//go:embed firstparty_prompts/*.md
var firstPartyPrompts embed.FS

// FirstPartyPrompt is the prompt of an in-tree first-party package's desk,
// shipped with the image beside its manifest. A desk's prompt is behaviour, so
// a first-party desk runs on this text and never on a release's own prompt
// file (the package's prompt.md is a copy for the Library, not the source).
func FirstPartyPrompt(pkg string) (string, bool) {
	if _, ok := firstPartyDesks[pkg]; !ok {
		return "", false
	}
	raw, err := firstPartyPrompts.ReadFile("firstparty_prompts/" + pkg + ".md")
	if err != nil {
		return "", false
	}
	return string(raw), true
}

// ProgrammeClipsPrompt is the section appended to the programme prompt only
// when the request lists podcast clips, so a request with none sends the
// prompt it always did (docs/design/podcast-clips-2026-11-15.md 4.2).
func ProgrammeClipsPrompt() (string, bool) {
	raw, err := firstPartyPrompts.ReadFile("firstparty_prompts/autoradio_programme_clips.md")
	if err != nil {
		return "", false
	}
	return string(raw), true
}

// ProgrammeTakesPrompt is the section appended to the programme prompt only
// when the call lists a take, so a request with none sends the prompt it
// always did (docs/reference/AUTORADIO-TAKES.md).
func ProgrammeTakesPrompt() (string, bool) {
	raw, err := firstPartyPrompts.ReadFile("firstparty_prompts/autoradio_programme_takes.md")
	if err != nil {
		return "", false
	}
	return string(raw), true
}

// ProgrammePrompt is the prompt of the Autoradio programme call (role
// autoradio_programme, design docs/design/autoradio-learning-engine-2026-11-14.md
// section 3), shipped with the image beside the desk's own prompt. It is the
// desk's behaviour, so the call runs on this text and no other.
func ProgrammePrompt() (string, bool) {
	raw, err := firstPartyPrompts.ReadFile("firstparty_prompts/autoradio_programme.md")
	if err != nil {
		return "", false
	}
	return string(raw), true
}
