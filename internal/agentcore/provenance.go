package agentcore

import (
	"regexp"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/outlet"
	"github.com/yusefmosiah/go-choir/internal/quotematch"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
)

// One shared Law L9 provenance resolver. Both event-layer admission (what
// counts as an independent origin on an event) and publication
// (citedOutletsInScope, the >= 2 outlet gate) call these helpers, so the two
// gates can never disagree about whether a story has two independent origins.
//
// Strict publisher key: outlet.PublisherKey, rejecting Choir-owned hosts
// (choir.news), aggregators, shorteners, reader proxies and platforms. A bare
// wire tag names no independent publisher either; the wire origin dedupes
// copies of one wire story carried by many outlets.

var wireTag = regexp.MustCompile(`(?i)\((reuters|ap|afp|bloomberg|dpa|upi|ansa|efe|xinhua|kyodo|yonhap|pti|ians|tass|anadolu)\)|^\s*(reuters|afp|ap)\s+[-—–]`)

// wireOrigin names the wire service a capture's lead carries
// ("wire:reuters"), or "" for original reporting. Two outlets carrying one
// wire story are one origin (panel B3).
func wireOrigin(texts ...string) string {
	for _, t := range texts {
		head := []rune(t)
		if len(head) > 300 {
			head = head[:300]
		}
		if m := wireTag.FindStringSubmatch(string(head)); m != nil {
			name := strings.ToLower(firstNonEmpty(m[1], m[2]))
			if name == "ap" {
				name = "associated-press"
			}
			return "wire:" + name
		}
	}
	return ""
}

// captureLeadRunes bounds a capture's lead.
const captureLeadRunes = 900

// captureLead is the one lead of a stored capture: its opening running text,
// headings skipped (the title is passed to wire detection on its own, and a
// heading before the dateline would hide an opening "AP -"). Search, the
// router's EvidencePacket and the publish gate all read it, so they agree on a
// capture's wire origin.
func captureLead[B any](blocks []B, of func(B) (kind, text string)) string {
	var parts []string
	total := 0
	appendCaptureLead(&parts, &total, blocks, of)
	return finalizeCaptureLead(parts)
}

func appendCaptureLead[B any](parts *[]string, total *int, blocks []B, of func(B) (kind, text string)) {
	for _, blk := range blocks {
		if *total >= captureLeadRunes {
			return
		}
		kind, text := of(blk)
		if strings.EqualFold(strings.TrimSpace(kind), "heading") {
			continue
		}
		t := strings.Join(strings.Fields(text), " ")
		if t == "" {
			continue
		}
		*parts = append(*parts, t)
		*total += len([]rune(t))
	}
}

func finalizeCaptureLead(parts []string) string {
	return intakeClip(strings.Join(parts, " "), captureLeadRunes)
}

// captureLeadText is captureLead over the publish gate's cited blocks.
func captureLeadText(blocks []quotematch.Block) string {
	return captureLead(blocks, func(b quotematch.Block) (string, string) { return b.Kind, b.Text })
}

// lawL9Corroborated is the one Law L9 >= 2 gate: a story or event needs at
// least two distinct independent publishers AND at least two distinct counted
// origins (publishers after wire dedupe). One publisher carrying two wire
// services is still one publisher and does not corroborate.
func lawL9Corroborated(publishers, origins map[string]bool) bool {
	return len(publishers) >= 2 && len(origins) >= 2
}

// strictPublisherKey resolves the independent external publisher key for a
// capture through outlet.PublisherKey, rejecting Choir-owned hosts,
// aggregators, shorteners, proxies/platforms and raw display strings (Law L9).
// When rawURL is non-empty it NEVER falls back to fallbackOutlet.
func strictPublisherKey(rawURL, fallbackOutlet string) string {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL != "" {
		if worldmachine.IsChoirOwnedHost(rawURL) {
			return ""
		}
		key, _ := outlet.PublisherKey(rawURL)
		if key == "" || worldmachine.IsChoirOwnedHost(key) {
			return ""
		}
		return key
	}
	fallback := strings.TrimSpace(fallbackOutlet)
	if fallback == "" {
		return ""
	}
	candidate := fallback
	if !strings.Contains(candidate, "://") {
		candidate = "https://" + candidate
	}
	if worldmachine.IsChoirOwnedHost(candidate) {
		return ""
	}
	key, _ := outlet.PublisherKey(candidate)
	if key == "" || worldmachine.IsChoirOwnedHost(key) {
		return ""
	}
	return key
}

// captureProvenance is the shared resolution of one capture's independent
// origin under Law L9.
type captureProvenance struct {
	URL        string
	Publisher  string
	WireOrigin string
	Origin     string
	ChoirOwned bool
}

// resolveCaptureProvenance resolves a capture's strict publisher key, wire
// origin and counted origin. texts are lead/title candidates for the wire tag
// (never trusted as publisher identity by themselves). A Choir-owned host is
// marked ChoirOwned and contributes no publisher or origin itself; publication
// may resolve its underlying external outlets separately through
// choirUnderlyingOutlets.
func resolveCaptureProvenance(rawURL, fallbackOutlet string, texts ...string) captureProvenance {
	rawURL = strings.TrimSpace(rawURL)
	fallback := strings.TrimSpace(fallbackOutlet)
	choir := worldmachine.IsChoirOwnedHost(rawURL)
	if !choir && fallback != "" {
		candidate := fallback
		if !strings.Contains(candidate, "://") {
			candidate = "https://" + candidate
		}
		choir = worldmachine.IsChoirOwnedHost(candidate)
	}
	pub := strictPublisherKey(rawURL, fallback)
	if pub != "" {
		if worldmachine.IsChoirOwnedHost(pub) {
			choir = true
			pub = ""
		}
	}
	// A reader proxy or archive wrapping a Choir-owned story resolves through
	// outlet.PublisherKey to the Choir host: mark it ChoirOwned so it never
	// counts as an external outlet itself.
	if !choir {
		checkURL := rawURL
		if checkURL == "" && fallback != "" {
			checkURL = fallback
			if !strings.Contains(checkURL, "://") {
				checkURL = "https://" + checkURL
			}
		}
		if key, _ := outlet.PublisherKey(checkURL); key != "" && worldmachine.IsChoirOwnedHost(key) {
			choir = true
			pub = ""
		}
	}
	wire := wireOrigin(texts...)
	origin := pub
	if wire != "" {
		origin = wire
	}
	if pub == "" && wire != "" && !choir {
		// A wire dateline still identifies one origin even when the carrying
		// host is not an independent publisher? Law L9 says Choir-owned,
		// aggregator, shortener and proxy hosts never count as an independent
		// origin. So only a strict publisher can carry a counted wire origin.
		origin = ""
	}
	if choir {
		origin = ""
	}
	return captureProvenance{URL: rawURL, Publisher: pub, WireOrigin: wire, Origin: origin, ChoirOwned: choir}
}

// captureProvenanceForRecord resolves a capture's provenance through the same
// lead/title/wire helper everywhere: admission, publication and router pages.
func captureProvenanceForRecord(rawURL, fallbackOutlet, title, lead string) captureProvenance {
	return resolveCaptureProvenance(rawURL, fallbackOutlet, lead, title)
}

// countedOrigin is the one key a capture contributes to an origin set: its
// wire origin when it carries a wire dateline, else its strict publisher key.
func (p captureProvenance) countedOrigin() string {
	if p.Publisher == "" || p.ChoirOwned {
		return ""
	}
	if p.WireOrigin != "" {
		return p.WireOrigin
	}
	return p.Publisher
}

// underlyingOutlet is one external publisher beneath a cited Choir story,
// carrying its counted origin too (a wire dateline makes two carriers one
// origin, exactly as for direct citations).
type underlyingOutlet struct {
	Publisher string
	Origin    string
}

// choirUnderlyingOutlets resolves the external outlets underlying a cited
// Choir-owned story capture through the world machine's Law L9
// UnderlyingOutlets view, carrying each source's wire origin metadata so a
// wire story republished by many outlets still counts once. It returns only
// strict external publisher keys (never Choir hosts, aggregators, shorteners
// or proxies).
func choirUnderlyingOutlets(snap *worldmachine.Snapshot, revEventID string) []underlyingOutlet {
	if snap == nil || strings.TrimSpace(revEventID) == "" {
		return nil
	}
	oc := worldmachine.UnderlyingOutlets(snap, revEventID)
	visited := map[string]bool{}
	for _, id := range oc.VisitedEvents {
		visited[id] = true
	}
	var out []underlyingOutlet
	seen := map[string]bool{}
	add := func(u underlyingOutlet) {
		if u.Publisher == "" || u.Origin == "" || seen[u.Publisher+"\x00"+u.Origin] {
			return
		}
		seen[u.Publisher+"\x00"+u.Origin] = true
		out = append(out, u)
	}
	// Prefer the source wire metadata (written at WM capture ingest) so wire
	// identity survives the Choir citation; fall back to the publisher key.
	for srcID, backing := range snap.Backings {
		if !visited[backing.EventID] {
			continue
		}
		src, ok := snap.Sources[srcID]
		if !ok || worldmachine.IsOwnerPrivateSource(src) || strings.TrimSpace(src.SourceDeskID) != "" {
			continue
		}
		key := strictPublisherKey("", src.OriginPublisher)
		if key == "" {
			key = strictPublisherKey("https://"+strings.TrimSpace(src.OriginPublisher), "")
		}
		if key == "" {
			continue
		}
		origin := strings.TrimSpace(src.Metadata["wire_origin"])
		if origin == "" {
			origin = key
		}
		add(underlyingOutlet{Publisher: key, Origin: origin})
	}
	if len(out) == 0 {
		for _, u := range oc.Outlets {
			key := strictPublisherKey("", u)
			if key == "" {
				key = strictPublisherKey("https://"+strings.TrimSpace(u), "")
			}
			if key == "" {
				continue
			}
			add(underlyingOutlet{Publisher: key, Origin: key})
		}
	}
	return out
}
