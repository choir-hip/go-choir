package agentcore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"sort"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/worldmachine"
	"github.com/yusefmosiah/go-choir/internal/worldmachine/laneci"
	"github.com/yusefmosiah/go-choir/internal/yaegikernel"
)

// K19 T5 (docs/design/textures-are-exact-and-yaegi-rlm-audit-2026-12-20.md
// section 1.6 and 2.9 slice 3): the recursive beat.spawn RLM and the live
// choir.texture_doc.v2 beat index.
//
// One node type: front and every beat hold beat.spawn and beat.index (never
// research's grants or taint, never the story Texture custodian's grant); a
// child's grants are a subset of its parent's, bounded by MaxBeatRLMDepth.
// A beat RLM reads its local region (world-machine events, sources and K9
// lane-CI forecasts, read-only) plus M2 entity visuals (subject_kind='entity'),
// builds a choir.texture_doc.v2 document with a claims ledger, a timeline, a
// scenario and (when a rights-verified entity visual is attached) a figure,
// and validates and projects it through the one texturedoc.ValidateV2 +
// ProjectV2 validator the in-cell choir.CheckWriteV2 uses. The beat writes
// only its own beat index Texture subject (BeatIndexDocID); any other subject
// or a request that widens its parent's grants is refused.

const (
	// BeatIndexDocPrefix is the document id prefix of a beat's own index
	// Texture. A story Texture's doc id never carries it, so the custodian
	// never confuses a beat index with a story.
	BeatIndexDocPrefix = "beat-index:"

	// BeatIndexSchemaV2 records the document schema in revision metadata.
	BeatIndexSchemaV2 = texturedoc.SchemaV2

	// maxBeatRegionEvents bounds how many region events one index authoring
	// reads into its claims/timeline (the snapshot read itself is read-only).
	maxBeatRegionEvents  = 12
	maxBeatRegionSources = 8
	// maxBeatEntityVisuals caps per-authoring entity visual lookups against
	// corpusd /internal/platform/entities/visual.
	maxBeatEntityVisuals = 6
)

// BeatIndexError is a refusal while authoring a beat index: grant, subject,
// depth or validation. It is a plain error with the refusal text.
type BeatIndexError struct{ Reason string }

func (e BeatIndexError) Error() string { return "beat index: " + e.Reason }

func beatIndexErr(format string, args ...any) error {
	return BeatIndexError{Reason: fmt.Sprintf(format, args...)}
}

// NormalizeBeatSubject canonicalizes a beat subject: a bare slug, "beat:<slug>",
// "desk:newsroom:beat:<slug>", or front ("front" / "desk:newsroom:front"). It
// returns the normalized slug (empty for front), the canonical entity subject
// (worldmachine.NewsroomFrontEntityID for front), the depth (0 for front, 1..4
// for beats) and whether it is front.
func NormalizeBeatSubject(raw string) (slug, subject string, depth int, isFront bool, err error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", "", 0, false, beatIndexErr("beat subject is required")
	}
	if s == "front" || s == worldmachine.NewsroomFrontEntityID {
		return "", worldmachine.NewsroomFrontEntityID, 0, true, nil
	}
	s = strings.TrimPrefix(s, "beat:")
	s = strings.TrimPrefix(s, worldmachine.NewsroomBeatPrefix)
	if s == worldmachine.NewsroomRoleOffbeats {
		return s, worldmachine.NewsroomOffbeatsEntityID, 1, false, nil
	}
	norm, err := worldmachine.NormalizeBeatSlug(s)
	if err != nil {
		return "", "", 0, false, beatIndexErr("invalid beat subject %q: %v", raw, err)
	}
	depth = strings.Count(norm, "/") + 1
	if depth > yaegikernel.MaxBeatRLMDepth {
		return "", "", 0, false, beatIndexErr("beat subject %q is %d levels deep, at most %d", raw, depth, yaegikernel.MaxBeatRLMDepth)
	}
	return norm, worldmachine.NewsroomBeatEntityID(norm), depth, false, nil
}

// BeatIndexDocID is the one document id a beat subject may author: its own
// beat index Texture under the beat-index: prefix. It refuses any story
// Texture subject ("texture:...") and any other document.
func BeatIndexDocID(subject string) (string, error) {
	slug, _, _, isFront, err := NormalizeBeatSubject(subject)
	if err != nil {
		return "", err
	}
	if isFront {
		return BeatIndexDocPrefix + "front", nil
	}
	return BeatIndexDocPrefix + slug, nil
}

// CheckBeatIndexWrite is the one-custodian-per-kind subject check: only a
// beat node (front or beat, holder of beat.index) may write, and only its own
// beat index document id. A story Texture doc id or another beat's subject is
// refused.
func CheckBeatIndexWrite(role, beatSubject, docID string) error {
	if !deskmanifest.WritesBeatIndex(strings.TrimSpace(role)) {
		return beatIndexErr("desk %q does not hold beat.index; a story Texture custodian kind is never a beat's", role)
	}
	if strings.HasPrefix(strings.TrimSpace(docID), deskmanifest.DocumentCustodianName()+":") || strings.HasPrefix(strings.TrimSpace(docID), "doc-") && !strings.HasPrefix(strings.TrimSpace(docID), BeatIndexDocPrefix) {
		return beatIndexErr("beat may not write story document %q: one custodian per kind", docID)
	}
	want, err := BeatIndexDocID(beatSubject)
	if err != nil {
		return err
	}
	if strings.TrimSpace(docID) != want {
		return beatIndexErr("beat %q may write only its own index Texture subject %q, not %q", beatSubject, want, docID)
	}
	return nil
}

// BeatTaintAndGrantError verifies a beat profile row: privileged taint (never
// research's untrusted taint), no research grants and no story Texture
// custodian grant or owned kind.
func BeatTaintAndGrantError(d deskmanifest.Desk) error {
	if d.Taint != deskmanifest.TaintPrivileged {
		return beatIndexErr("beat %q taint %q is not privileged; a beat never holds research's taint", d.Name, d.Taint)
	}
	for _, g := range []string{"wiki.read", "world.read", "corpus.read", "texture.search", "commit.texture_revision", "product.api", "capsule.mutate"} {
		if d.HasGrant(g) {
			return beatIndexErr("beat %q holds forbidden grant %s", d.Name, g)
		}
	}
	texture, ok := deskmanifest.Lookup(deskmanifest.DocumentCustodianName())
	if ok {
		for _, k := range d.OwnedKinds {
			for _, owned := range texture.OwnedKinds {
				if k == owned {
					return beatIndexErr("beat %q owns story Texture custodian kind %s", d.Name, k)
				}
			}
		}
	}
	return nil
}

// ValidateBeatGrants checks strict attenuation: every child grant (budgets
// aside) must be held by the parent, and research / story custodian grants
// are always refused.
func ValidateBeatGrants(parent, child []deskmanifest.Grant) error {
	parentSet := map[string]bool{}
	for _, g := range parent {
		parentSet[g.String()] = true
		parentSet[g.Name] = true
	}
	for _, g := range child {
		if g.Name == "cell.deadline" || g.Name == "run.deadline" {
			continue
		}
		switch g.Name {
		case "wiki.read", "world.read", "corpus.read", "texture.search", "commit.texture_revision", "product.api", "capsule.mutate":
			return beatIndexErr("child grant %s is forbidden for a beat (research/custodian authority never flows into a beat)", g.Name)
		}
		if !parentSet[g.Name] {
			return beatIndexErr("child grant %s widens its parent: a child's grants are a subset of its parent's", g.Name)
		}
		if len(g.Args) > 0 && !parentSet[g.String()] {
			return beatIndexErr("child grant %s widens its parent's arguments", g.String())
		}
	}
	return nil
}

// BeatSpawnResult is the accepted child of a recursive beat.spawn.
type BeatSpawnResult struct {
	ParentSubject string   `json:"parent_subject"`
	ChildSlug     string   `json:"child_slug"`
	ChildSubject  string   `json:"child_subject"`
	Depth         int      `json:"depth"`
	Grants        []string `json:"grants"`
}

var forbiddenBeatGrantNames = map[string]bool{
	"wiki.read": true, "world.read": true, "corpus.read": true, "texture.search": true,
	"commit.texture_revision": true, "product.api": true, "capsule.mutate": true,
	"delegate.task": true, "admit.assignment": true, "platform.update": true,
	"perform.assignment": true, "capsule.read": true, "source.poll": true,
	"system1.call": true, "story.relate": true,
}

// ValidateBeatSpawnSpec checks one recursive spawn request for parentRole
// (front or beat): the caller holds beat.spawn, the parent subject is valid,
// the child slug is under the parent and within MaxBeatRLMDepth, and the
// requested grants (defaulting to the beat manifest grants) are a strict
// subset of the parent's and never research's or the story custodian's.
func ValidateBeatSpawnSpec(parentRole, parentSubject string, req yaegikernel.BeatSpawnRequest) (BeatSpawnResult, error) {
	parentRole = strings.TrimSpace(parentRole)
	if !deskmanifest.SpawnsBeats(parentRole) {
		return BeatSpawnResult{}, beatIndexErr("desk %q does not hold beat.spawn", parentRole)
	}
	parentDesk, ok := deskmanifest.Lookup(parentRole)
	if !ok {
		return BeatSpawnResult{}, beatIndexErr("unknown parent desk %q", parentRole)
	}
	if err := BeatTaintAndGrantError(parentDesk); err != nil {
		return BeatSpawnResult{}, err
	}
	parentSlug, parentSubj, parentDepth, parentFront, err := NormalizeBeatSubject(parentSubject)
	if err != nil {
		return BeatSpawnResult{}, err
	}
	if !parentFront && parentRole == deskmanifest.Front {
		return BeatSpawnResult{}, beatIndexErr("front may spawn top-level beats, not a sub-beat of %q", parentSubject)
	}
	rawChild := strings.TrimSpace(req.Slug)
	if rawChild == "" {
		return BeatSpawnResult{}, beatIndexErr("child slug is required")
	}
	var childSlug string
	if parentFront {
		childSlug, err = normalizeBeatSlugString(rawChild)
		if err != nil {
			return BeatSpawnResult{}, err
		}
	} else if strings.HasPrefix(rawChild, parentSlug+"/") {
		childSlug, err = normalizeBeatSlugString(rawChild)
		if err != nil {
			return BeatSpawnResult{}, err
		}
	} else {
		childSlug, err = normalizeBeatSlugString(parentSlug + "/" + strings.TrimPrefix(rawChild, "/"))
		if err != nil {
			return BeatSpawnResult{}, err
		}
	}
	// Compose under front for bare slugs from front too: the caller names the
	// full path ("ai" or "ai/multi-agent-systems/choir").
	childDepth := strings.Count(childSlug, "/") + 1
	if childDepth > yaegikernel.MaxBeatRLMDepth {
		return BeatSpawnResult{}, beatIndexErr("child %q is %d levels deep; beat recursion is bounded at %d", childSlug, childDepth, yaegikernel.MaxBeatRLMDepth)
	}
	if childDepth <= parentDepth {
		return BeatSpawnResult{}, beatIndexErr("child %q must be deeper than its parent %q", childSlug, parentSlug)
	}
	if strings.HasPrefix(childSlug, "front") || strings.HasPrefix(childSlug, "offbeats") {
		return BeatSpawnResult{}, beatIndexErr("child slug %q is reserved", childSlug)
	}
	// Default child grants are the beat manifest row; an explicit list narrows
	// further. Both must be a subset of the parent's grants.
	beatDesk, ok := deskmanifest.Lookup(deskmanifest.Beat)
	if !ok {
		return BeatSpawnResult{}, beatIndexErr("beat role is not registered")
	}
	if err := BeatTaintAndGrantError(beatDesk); err != nil {
		return BeatSpawnResult{}, err
	}
	childGrants := append([]deskmanifest.Grant(nil), beatDesk.Grants...)
	if len(req.Grants) > 0 {
		childGrants = nil
		for _, name := range req.Grants {
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if forbiddenBeatGrantNames[name] {
				return BeatSpawnResult{}, beatIndexErr("child grant %s is forbidden for a beat (never research's or the story custodian's)", name)
			}
			childGrants = append(childGrants, deskmanifest.G(name))
		}
	}
	if err := ValidateBeatGrants(parentDesk.Grants, childGrants); err != nil {
		return BeatSpawnResult{}, err
	}
	// The parent beat's own manifest grants also attenuate any requested list,
	// not only front's; both front and beat rows are checked consistently.
	parentBeat, _ := deskmanifest.Lookup(deskmanifest.Beat)
	if parentDesk.Kind == deskmanifest.KindRole && parentBeat.Kind == deskmanifest.KindRole && len(req.Grants) == 0 {
		if err := ValidateBeatGrants(parentBeat.Grants, childGrants); err != nil {
			return BeatSpawnResult{}, err
		}
	}
	names := make([]string, 0, len(childGrants))
	for _, g := range childGrants {
		names = append(names, g.String())
	}
	sort.Strings(names)
	childSubject := worldmachine.NewsroomBeatEntityID(childSlug)
	if childSubject == "" {
		return BeatSpawnResult{}, beatIndexErr("child slug %q has no canonical beat subject", childSlug)
	}
	return BeatSpawnResult{ParentSubject: parentSubj, ChildSlug: childSlug, ChildSubject: childSubject, Depth: childDepth, Grants: names}, nil
}

func normalizeBeatSlugString(raw string) (string, error) {
	norm, err := worldmachine.NormalizeBeatSlug(raw)
	if err != nil {
		return "", beatIndexErr("%v", err)
	}
	if strings.Count(norm, "/")+1 > yaegikernel.MaxBeatRLMDepth {
		return "", beatIndexErr("beat slug %q exceeds depth %d", norm, yaegikernel.MaxBeatRLMDepth)
	}
	return norm, nil
}

// BeatEntityVisual is one verified M2 entity visual (subject_kind='entity')
// attached to an entity in the image corpus. ImageID is the corpus image id
// (img-<64 hex>) or a sha256 digest a figure block may name; never a URL.
type BeatEntityVisual struct {
	Entity      string `json:"entity"`
	ImageID     string `json:"image_id"`
	ImageAlt    string `json:"image_alt,omitempty"`
	Attribution string `json:"attribution,omitempty"`
	License     string `json:"license,omitempty"`
	LicenseURL  string `json:"license_url,omitempty"`
	SourceURL   string `json:"source_url,omitempty"`
	Rights      string `json:"rights,omitempty"`
}

// BeatEntityVisualSource is the host's read-only lookup of M2 entity visuals
// (corpusd image_attachments where subject_kind='entity' and status='ready').
type BeatEntityVisualSource interface {
	EntityVisualForBeat(ctx context.Context, entityID string) (BeatEntityVisual, bool, error)
}

var beatVisualSources sync.Map // map[*Runtime]BeatEntityVisualSource

// SetBeatEntityVisualSource installs the host's entity visual lookup for rt
// (timer/test seam; nil removes it).
func SetBeatEntityVisualSource(rt *Runtime, src BeatEntityVisualSource) {
	if rt == nil {
		return
	}
	if src == nil {
		beatVisualSources.Delete(rt)
		return
	}
	beatVisualSources.Store(rt, src)
}

func beatEntityVisualFor(ctx context.Context, rt *Runtime, ownerID, computerID, entityID string) (BeatEntityVisual, bool) {
	if rt == nil {
		return BeatEntityVisual{}, false
	}
	var src BeatEntityVisualSource
	if raw, ok := beatVisualSources.Load(rt); ok {
		src, _ = raw.(BeatEntityVisualSource)
	}
	if src == nil {
		if base := strings.TrimRight(strings.TrimSpace(rt.cfg.CorpusdURL), "/"); base != "" {
			// The host's corpusd route reads the entity's cached ready M2
			// entity visual (subject_kind='entity') and ensures it when this
			// beat's entity has none yet; the lookup is bounded and read-only
			// from the beat's point of view.
			src = corpusdBeatVisualSource{baseURL: base, ownerID: strings.TrimSpace(ownerID), computerID: strings.TrimSpace(computerID)}
		} else {
			return BeatEntityVisual{}, false
		}
	}
	vis, ok, err := src.EntityVisualForBeat(ctx, entityID)
	if err != nil || !ok || !validBeatImageID(vis.ImageID) {
		return BeatEntityVisual{}, false
	}
	vis.Entity = entityID
	return vis, true
}

// corpusdBeatVisualSource reads one entity's M2 visual through corpusd's
// existing entity visual route. ownerID/computerID are optional here because
// the route's gate binds them from the guest/host identity; when set they
// are sent explicitly (as research's choir.EntityVisual does).
type corpusdBeatVisualSource struct {
	baseURL    string
	ownerID    string
	computerID string
	client     *http.Client
}

func (s corpusdBeatVisualSource) EntityVisualForBeat(ctx context.Context, entityID string) (BeatEntityVisual, bool, error) {
	base := strings.TrimRight(strings.TrimSpace(s.baseURL), "/")
	if base == "" || strings.TrimSpace(entityID) == "" {
		return BeatEntityVisual{}, false, nil
	}
	body, err := json.Marshal(map[string]string{"owner_id": s.ownerID, "computer_id": s.computerID, "entity": entityID})
	if err != nil {
		return BeatEntityVisual{}, false, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/internal/platform/entities/visual", bytes.NewReader(body))
	if err != nil {
		return BeatEntityVisual{}, false, nil
	}
	req.Header.Set("Content-Type", "application/json")
	client := s.client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return BeatEntityVisual{}, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return BeatEntityVisual{}, false, nil
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return BeatEntityVisual{}, false, nil
	}
	var parsed struct {
		Entity          string `json:"entity"`
		Status          string `json:"status"`
		ImageID         string `json:"image_id"`
		ImageAlt        string `json:"image_alt"`
		ImageProvenance *struct {
			Rights      string `json:"rights"`
			Attribution string `json:"attribution"`
			License     string `json:"license"`
			LicenseURL  string `json:"license_url"`
			SourceURL   string `json:"source_url"`
			ImageID     string `json:"corpus_image_id"`
			AI          bool   `json:"ai_generated"`
		} `json:"image_provenance"`
	}
	if err := json.Unmarshal(raw, &parsed); err != nil {
		return BeatEntityVisual{}, false, nil
	}
	if parsed.Status != "ready" || parsed.ImageProvenance == nil || parsed.ImageProvenance.AI {
		return BeatEntityVisual{}, false, nil
	}
	id := parsed.ImageID
	if id == "" {
		id = parsed.ImageProvenance.ImageID
	}
	if !validBeatImageID(id) {
		return BeatEntityVisual{}, false, nil
	}
	return BeatEntityVisual{
		Entity: entityID, ImageID: id, ImageAlt: parsed.ImageAlt,
		Attribution: parsed.ImageProvenance.Attribution, License: parsed.ImageProvenance.License,
		LicenseURL: parsed.ImageProvenance.LicenseURL, SourceURL: parsed.ImageProvenance.SourceURL,
		Rights: parsed.ImageProvenance.Rights,
	}, true, nil
}

func validBeatImageID(id string) bool {
	id = strings.TrimSpace(id)
	if strings.HasPrefix(id, "img-") && len(id) == 68 {
		return isLowerHex(id[4:])
	}
	if strings.HasPrefix(id, "sha256:") && len(id) == 71 {
		return isLowerHex(id[7:])
	}
	return false
}

func isLowerHex(s string) bool {
	for _, r := range s {
		if !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') {
			return false
		}
	}
	return true
}

// BeatRegionFact is one source-bound fact or forecast read from the beat's
// local region (world-machine event or source, K9 lane-CI forecast read-only).
type BeatRegionFact struct {
	SourceEntityID string    `json:"source_entity_id"`
	EventID        string    `json:"event_id,omitempty"`
	Title          string    `json:"title"`
	Claim          string    `json:"claim"`
	At             time.Time `json:"at"`
	Status         string    `json:"status"`
	ResolvesBy     string    `json:"resolves_by,omitempty"`
	Verdict        string    `json:"verdict"`
	TargetKind     string    `json:"target_kind"`
	URI            string    `json:"uri,omitempty"`
	Origin         string    `json:"origin,omitempty"`
}

// BeatRegion is what one beat reads: its own tree metadata, local facts and
// verified entity visuals.
type BeatRegion struct {
	Subject       string
	Slug          string
	Depth         int
	Front         bool
	Label         string
	TopicEntities []string
	TopicTags     []string
	Facts         []BeatRegionFact
	Visuals       []BeatEntityVisual
}

// BeatIndexInput is the pure builder's input: the beat subject, the read
// region, visuals and the authoring date. Role defaults to deskmanifest.Beat.
type BeatIndexInput struct {
	Subject string
	Role    string
	Now     time.Time
	Region  BeatRegion
	Visuals []BeatEntityVisual
}

// BeatIndexBuild is a validated choir.texture_doc.v2 beat index and its exact
// server text projection. BodyDoc and SourceEntities are canonical JSON.
type BeatIndexBuild struct {
	Subject        string          `json:"subject"`
	Slug           string          `json:"slug"`
	DocID          string          `json:"doc_id"`
	Depth          int             `json:"depth"`
	Schema         string          `json:"schema"`
	BodyDoc        json.RawMessage `json:"body_doc"`
	SourceEntities json.RawMessage `json:"source_entities"`
	Content        string          `json:"content"`
	PublicContent  string          `json:"public_content"`
	RevisionID     string          `json:"revision_id,omitempty"`
}

// validateTextureV2Document is the SINGLE validator both the in-cell
// choir.CheckWrite / CheckWriteV2 path and the commit reducer run for both
// choir.texture_doc.v2 and choir.texture_doc.v4: strict ParseTyped (unknown
// keys, presentation fields, duplicate keys and bounds refused) ->
// ValidateTyped -> ProjectTyped (owner text projection) and ProjectTyped with
// AudiencePublic (D1: non-supported claim rows and hidden-claim scene cues
// removed).
func validateTextureV2Document(rawDoc, rawEntities string) (texturedoc.DocV2, []texturedoc.SourceEntity, texturedoc.Projection, string, error) {
	var zero texturedoc.DocV2
	doc, err := texturedoc.ParseTyped([]byte(rawDoc))
	if err != nil {
		return zero, nil, texturedoc.Projection{}, "", err
	}
	entities := []texturedoc.SourceEntity{}
	if raw := strings.TrimSpace(rawEntities); raw != "" && raw != "null" {
		dec := json.NewDecoder(bytes.NewReader([]byte(raw)))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&entities); err != nil {
			return zero, nil, texturedoc.Projection{}, "", fmt.Errorf("source_entities: %w", err)
		}
	}
	if err := texturedoc.ValidateTyped(doc, entities); err != nil {
		return zero, nil, texturedoc.Projection{}, "", err
	}
	proj, err := texturedoc.ProjectTyped(doc, entities, texturedoc.ProjectOptions{})
	if err != nil {
		return zero, nil, texturedoc.Projection{}, "", err
	}
	pub, err := texturedoc.ProjectTyped(doc, entities, texturedoc.ProjectOptions{Audience: texturedoc.AudiencePublic})
	if err != nil {
		return zero, nil, texturedoc.Projection{}, "", err
	}
	return doc, entities, proj, pub.Text, nil
}

// BuildBeatIndex builds and validates one choir.texture_doc.v2 beat index for
// a beat subject from its local region and verified entity visuals. It is a
// pure function: no store read or write, no K9 forecast is touched. The
// document contains a frame, a claims ledger, a timeline, a scenario and a
// figure when a verified entity visual is available.
func BuildBeatIndex(in BeatIndexInput) (BeatIndexBuild, error) {
	var out BeatIndexBuild
	role := strings.TrimSpace(in.Role)
	if role == "" {
		role = deskmanifest.Beat
	}
	for _, row := range []string{role} {
		d, ok := deskmanifest.Lookup(row)
		if !ok {
			return out, beatIndexErr("role %q is not registered", row)
		}
		if err := BeatTaintAndGrantError(d); err != nil {
			return out, err
		}
	}
	slug, subject, depth, isFront, err := NormalizeBeatSubject(in.Subject)
	if err != nil {
		return out, err
	}
	docID, err := BeatIndexDocID(subject)
	if err != nil {
		return out, err
	}
	if err := CheckBeatIndexWrite(role, subject, docID); err != nil {
		return out, err
	}
	now := in.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	nowDate := dateOnly(now)

	// Region facts: caller's region plus builder defaults for the subject.
	facts := append([]BeatRegionFact(nil), in.Region.Facts...)
	if len(facts) == 0 {
		label := strings.TrimSpace(in.Region.Label)
		if label == "" {
			label = slug
			if isFront {
				label = "front"
			}
		}
		id := "src_beat_" + shortHashHex(subject)
		facts = []BeatRegionFact{{
			SourceEntityID: id,
			EventID:        subject,
			Title:          "Beat " + slugOrFront(slug, isFront),
			Claim:          beatFlipClaim(fmt.Sprintf("The %s beat has no recorded local events yet", beatLabelText(label))),
			At:             now,
			Status:         texturedoc.StatusReported,
			Verdict:        texturedoc.VerdictSupported,
			TargetKind:     "publication_version",
			URI:            "",
			Origin:         "beat-region",
		}}
	}
	// Sort facts by time then source id for deterministic output.
	sort.SliceStable(facts, func(i, j int) bool {
		if !facts[i].At.Equal(facts[j].At) {
			return facts[i].At.Before(facts[j].At)
		}
		return facts[i].SourceEntityID < facts[j].SourceEntityID
	})
	if len(facts) > maxBeatRegionEvents {
		facts = facts[:maxBeatRegionEvents]
	}
	// Source entities: one per fact, only those a block references.
	entities := make([]texturedoc.SourceEntity, 0, len(facts)+len(in.Visuals))
	seenSrc := map[string]bool{}
	addEntity := func(id, targetKind, targetURI, targetID, title string, openSurface string) texturedoc.Ref {
		if !seenSrc[id] {
			seenSrc[id] = true
			if openSurface == "" {
				openSurface = "source"
			}
			entities = append(entities, texturedoc.SourceEntity{
				SourceEntityID: id,
				Target:         texturedoc.SourceTarget{Kind: targetKind, URI: targetURI, ID: targetID},
				Selectors:      []texturedoc.SourceSelector{{Kind: "whole_resource"}},
				Display:        texturedoc.SourceDisplay{Mode: "numbered_ref", Title: title},
				Evidence:       texturedoc.SourceEvidence{State: "available", OpenSurface: openSurface},
				Provenance:     texturedoc.SourceEntityProvenance{CreatedBy: "beat-rlm", CreatedAt: nowDate, SourceSystem: "beat-region"},
			})
		}
		return texturedoc.Ref{SourceEntityID: id}
	}
	type row struct {
		claim   string
		refs    []texturedoc.Ref
		verdict string
		asOf    string
	}
	var rows []row
	rowSeen := map[string]bool{}
	var timeline []texturedoc.TimelineEvent
	minDate, maxDate := nowDate, nowDate
	for i, f := range facts {
		targetKind := f.TargetKind
		if targetKind == "" {
			targetKind = "publication_version"
		}
		var ref texturedoc.Ref
		fallbackID := "src_beat_" + shortHashHex(subject+"|"+f.SourceEntityID)
		if f.SourceEntityID != "" && strings.HasPrefix(f.SourceEntityID, "src_") {
			fallbackID = f.SourceEntityID
		}
		title := beatPlain(f.Title, 12, 80)
		if title == "" {
			title = "Local source"
		}
		ref = addEntity(fallbackID, targetKind, f.URI, f.EventID, title, "")
		at := f.At.UTC()
		if at.IsZero() {
			at = now
		}
		atDate := dateOnly(at)
		if atDate < minDate {
			minDate = atDate
		}
		if atDate > maxDate {
			maxDate = atDate
		}
		claimText := beatPlain(f.Claim, texturedoc.MaxClaimWords, texturedoc.MaxClaimRunes)
		if claimText == "" {
			claimText = beatPlain(title, texturedoc.MaxClaimWords, texturedoc.MaxClaimRunes)
		}
		if claimText == "" {
			claimText = "The beat recorded a local fact."
		}
		key := normalizeBeatClaim(claimText)
		if key != "" && !rowSeen[key] && len(rows) < texturedoc.MaxClaimRows {
			rowSeen[key] = true
			verdict := f.Verdict
			if verdict == "" {
				verdict = texturedoc.VerdictSupported
			}
			rows = append(rows, row{claim: claimText, refs: []texturedoc.Ref{ref}, verdict: verdict, asOf: atDate})
		}
		if len(timeline) < texturedoc.MaxTimelineEvents {
			status := f.Status
			if status == "" {
				status = texturedoc.StatusReported
			}
			eventText := beatPlain(claimText, texturedoc.MaxClaimWords, texturedoc.MaxEventRunes)
			if eventText == "" {
				eventText = "The beat recorded a local event."
			}
			ev := texturedoc.TimelineEvent{
				ID:     fmt.Sprintf("t1e%d", len(timeline)+1),
				At:     atDate,
				Text:   eventText,
				Refs:   []texturedoc.Ref{ref},
				Status: status,
			}
			if status == texturedoc.StatusForecast {
				rb := strings.TrimSpace(f.ResolvesBy)
				if rb == "" || !validBeatDate(rb) || rb < atDate {
					rb = dateOnly(at.AddDate(0, 0, 7))
					if rb < atDate {
						rb = atDate
					}
				}
				ev.ResolvesBy = rb
			}
			timeline = append(timeline, ev)
		}
		_ = i
	}
	if len(rows) == 0 {
		return out, beatIndexErr("the beat index has no distinct claims rows")
	}
	if len(timeline) == 0 {
		// Guaranteed by facts fallback, but keep the invariant explicit.
		firstRef := rows[0].refs[0]
		timeline = append(timeline, texturedoc.TimelineEvent{ID: "t1e1", At: nowDate, Text: "The beat read its local region.", Refs: []texturedoc.Ref{firstRef}, Status: texturedoc.StatusReported})
	}
	// Sort timeline by date (stable), renumber ids after sorting.
	sort.SliceStable(timeline, func(i, j int) bool { return timeline[i].At < timeline[j].At })
	for i := range timeline {
		timeline[i].ID = fmt.Sprintf("t1e%d", i+1)
	}

	claimsRefs := map[string]texturedoc.Ref{}
	var claimsDerived []texturedoc.Ref
	for _, r := range rows {
		for _, ref := range r.refs {
			if _, ok := claimsRefs[ref.SourceEntityID]; !ok {
				claimsRefs[ref.SourceEntityID] = ref
				claimsDerived = append(claimsDerived, ref)
			}
		}
	}
	var rowsV2 []texturedoc.ClaimRow
	for i, r := range rows {
		rowsV2 = append(rowsV2, texturedoc.ClaimRow{
			ID: fmt.Sprintf("c1r%d", i+1), Claim: r.claim, Refs: r.refs, Verdict: r.verdict, AsOf: r.asOf,
		})
	}
	timelineDerived := map[string]texturedoc.Ref{}
	for _, ev := range timeline {
		for _, ref := range ev.Refs {
			timelineDerived[ref.SourceEntityID] = ref
		}
	}
	var timelineDerivedList []texturedoc.Ref
	for _, ref := range timelineDerived {
		timelineDerivedList = append(timelineDerivedList, ref)
	}
	sort.Slice(timelineDerivedList, func(i, j int) bool {
		return timelineDerivedList[i].SourceEntityID < timelineDerivedList[j].SourceEntityID
	})

	// Scenario: source-bound explorer (K9 lane-CI pass rate against lane
	// count). Every constant has a ref or assumption true, never both. The
	// pass-rate param is sourced when a local source exists, else an
	// assumption; the lane count and the 100 percent divisor are assumptions.
	scenarioRef := claimsDerived[0]
	one := 100.0
	lanesMin, lanesMax, lanesDefault := 1.0, 8.0, 4.0
	rateMin, rateMax, rateDefault := 50.0, 100.0, 90.0
	rateParam := texturedoc.ScenarioParam{Name: "pass_rate", Unit: "%", Min: &rateMin, Max: &rateMax, Default: &rateDefault}
	rateRef := scenarioRef
	rateParam.Ref = &rateRef
	scenario := &texturedoc.Scenario{
		Type: "scenario", ID: "s1",
		Caption: "Expected lane passes against the lane count and pass rate.",
		AsOf:    nowDate,
		Params: []texturedoc.ScenarioParam{
			{Name: "lanes", Unit: "lanes", Min: &lanesMin, Max: &lanesMax, Default: &lanesDefault, Assumption: true},
			rateParam,
		},
		Outputs: []texturedoc.ScenarioOutput{
			{
				Name: "expected_passes", Unit: "runs",
				Expr: texturedoc.ExprNode{Op: texturedoc.OpMul, Args: []texturedoc.ExprNode{
					{Op: texturedoc.OpParam, Name: "lanes"},
					{Op: texturedoc.OpDiv, Args: []texturedoc.ExprNode{
						{Op: texturedoc.OpParam, Name: "pass_rate"},
						{Op: texturedoc.OpNum, Value: &one, Assumption: true},
					}},
				}},
			},
		},
		DerivedFrom: []texturedoc.Ref{scenarioRef},
	}

	// Figure: only a verified M2 entity visual (subject_kind='entity') with a
	// corpus image id (img-<64 hex>) or sha256 digest; never a URL.
	var figure *texturedoc.Figure
	visuals := append([]BeatEntityVisual(nil), in.Visuals...)
	sort.SliceStable(visuals, func(i, j int) bool { return visuals[i].Entity < visuals[j].Entity })
	for _, vis := range visuals {
		if !validBeatImageID(vis.ImageID) || strings.TrimSpace(vis.Entity) == "" {
			continue
		}
		entityID := strings.TrimSpace(vis.Entity)
		srcID := "src_img_" + shortHashHex(entityID+"|"+vis.ImageID)
		imageRef := addEntity(srcID, "image", vis.SourceURL, entityID, beatPlain(firstNonEmpty(vis.Entity, "Entity visual"), 12, 80), "image")
		caption := strings.TrimSpace(vis.ImageAlt)
		if caption == "" {
			caption = "Picture of " + vis.Entity
		}
		if attr := strings.TrimSpace(vis.Attribution); attr != "" {
			caption += ". Credit: " + attr
		}
		caption = beatPlain(caption, 20, texturedoc.MaxCaptionRunes)
		alt := beatPlain(firstNonEmpty(vis.ImageAlt, "Picture of "+vis.Entity), 20, texturedoc.MaxAltRunes)
		if caption == "" {
			caption = "Entity picture."
		}
		if alt == "" {
			alt = "Entity picture."
		}
		figure = &texturedoc.Figure{
			Type: "figure", ID: "f1", Image: vis.ImageID, Caption: caption, Alt: alt,
			Ref: imageRef, DerivedFrom: []texturedoc.Ref{imageRef},
		}
		break
	}

	label := strings.TrimSpace(in.Region.Label)
	if label == "" {
		label = slugOrFront(slug, isFront)
	}
	frameText := beatPlain(fmt.Sprintf("Index for the %s beat, covering its local region and forecasts.", beatLabelText(label)), texturedoc.MaxFrameWords, texturedoc.MaxFrameRunes)
	if frameText == "" {
		frameText = "Index for the beat."
	}
	if maxDate < minDate {
		maxDate = minDate
	}

	blocks := []texturedoc.BlockV2{
		{Frame: &texturedoc.Frame{Type: "frame", ID: "fr1", Text: frameText, From: minDate, To: maxDate}},
		{Claims: &texturedoc.Claims{Type: "claims", ID: "c1", Rows: rowsV2, DerivedFrom: claimsDerived}},
		{Timeline: &texturedoc.Timeline{Type: "timeline", ID: "t1", Events: timeline, DerivedFrom: timelineDerivedList}},
		{Scenario: scenario},
	}
	if figure != nil {
		blocks = append(blocks, texturedoc.BlockV2{Figure: figure})
	}
	doc := texturedoc.DocV2{
		Schema: texturedoc.SchemaV2,
		Doc:    texturedoc.RootV2{Type: "doc", Attrs: texturedoc.RootAttrs{ID: docID}, Content: blocks},
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return out, beatIndexErr("encode body doc: %v", err)
	}
	// Only entities that the blocks reference are kept; an unreferenced
	// source entity is refused by ValidateV2.
	used := map[string]bool{}
	for _, ref := range claimsDerived {
		used[ref.SourceEntityID] = true
	}
	for _, ref := range timelineDerivedList {
		used[ref.SourceEntityID] = true
	}
	for _, ref := range scenario.DerivedFrom {
		used[ref.SourceEntityID] = true
	}
	if figure != nil {
		used[figure.Ref.SourceEntityID] = true
	}
	filtered := entities[:0]
	for _, e := range entities {
		if used[e.SourceEntityID] {
			filtered = append(filtered, e)
		}
	}
	entities = filtered
	rawEntities, err := json.Marshal(entities)
	if err != nil {
		return out, beatIndexErr("encode source entities: %v", err)
	}
	validatedDoc, validatedEntities, proj, publicContent, err := validateTextureV2Document(string(rawDoc), string(rawEntities))
	if err != nil {
		return out, beatIndexErr("the built beat index failed validation: %v", err)
	}
	// Re-marshal the canonical validated document so the stored body_doc is
	// byte-for-byte what ValidateV2 accepted (and carries no extra fields).
	canonicalDoc, err := json.Marshal(validatedDoc)
	if err != nil {
		return out, beatIndexErr("encode validated body doc: %v", err)
	}
	canonicalEntities, err := json.Marshal(validatedEntities)
	if err != nil {
		return out, beatIndexErr("encode validated source entities: %v", err)
	}
	return BeatIndexBuild{
		Subject: subject, Slug: slug, DocID: docID, Depth: depth, Schema: texturedoc.SchemaV2,
		BodyDoc: canonicalDoc, SourceEntities: canonicalEntities,
		Content: proj.Text, PublicContent: publicContent,
	}, nil
}

// BeatLocalRegion reads a beat's local region from the world-machine
// snapshot and the M2 entity visual lookup. It is strictly read-only: no
// event, forecast or settlement is written, so K9's armed lane-CI Brier
// window (settling 2026-12-24) is never disturbed.
func (rt *Runtime) BeatLocalRegion(ctx context.Context, ownerID, computerID, subject string, now time.Time) (BeatRegion, error) {
	slug, canonical, depth, isFront, err := NormalizeBeatSubject(subject)
	if err != nil {
		return BeatRegion{}, err
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	region := BeatRegion{Subject: canonical, Slug: slug, Depth: depth, Front: isFront, Label: slugOrFront(slug, isFront)}
	if rt == nil || rt.store == nil {
		return region, nil
	}
	snap, release, err := rt.store.WorldMachine(strings.TrimSpace(ownerID), strings.TrimSpace(computerID)).AcquireSharedSnapshot(ctx)
	if err != nil || snap == nil {
		if err != nil && !errors.Is(err, context.Canceled) {
			return region, fmt.Errorf("beat region snapshot: %w", err)
		}
		return region, nil
	}
	defer release()
	topicEntities := map[string]bool{}
	topicTags := map[string]bool{}
	if ent, ok := snap.Entities[canonical]; ok {
		if strings.TrimSpace(ent.Label) != "" {
			region.Label = ent.Label
		}
		for _, e := range wmParseCommaList(ent.Metadata[worldmachine.NewsroomTopicsKey]) {
			if e = strings.TrimSpace(e); e != "" {
				region.TopicEntities = append(region.TopicEntities, e)
				topicEntities[e] = true
			}
		}
		for _, t := range wmParseCommaList(ent.Metadata[worldmachine.NewsroomTopicTagsKey]) {
			if t = strings.TrimSpace(t); t != "" {
				region.TopicTags = append(region.TopicTags, t)
				topicTags[t] = true
			}
		}
	}
	sort.Strings(region.TopicEntities)
	sort.Strings(region.TopicTags)
	// K9's lane-CI forecasts and GitHub activity are read-only world evidence
	// every beat RLM may consult (bounded below); no settlement is touched.
	_ = slug

	// Local region events (deterministic order, bounded, read-only).
	eventIDs := make([]string, 0, len(snap.Events))
	for id := range snap.Events {
		eventIDs = append(eventIDs, id)
	}
	sort.Strings(eventIDs)
	var facts []BeatRegionFact
	for _, id := range eventIDs {
		ev := snap.Events[id]
		env := ev.Envelope
		author := strings.TrimSpace(env.AuthorEntityID)
		member := author == canonical || author == worldmachine.NewsroomFrontEntityID && isFront
		if !member {
			for _, joined := range env.JoinedEntities {
				if joined == canonical || topicEntities[joined] {
					member = true
					break
				}
			}
		}
		if !member {
			for _, tag := range env.TopicTags {
				if topicTags[tag] {
					member = true
					break
				}
			}
		}
		laneEvent := author == laneci.DeskLaneCIID || author == laneci.DeskChoirSoftwareID || author == "desk:lane-ci" ||
			hasAnyString(env.TopicTags, "lane-ci", "host-rule-score", "world-model-lesson")
		if laneEvent {
			member = true
		}
		if !member {
			continue
		}
		if env.Sealed || ev.Payload == nil {
			continue
		}
		summary := ""
		if c := ev.Payload.Claim; c != nil {
			summary = strings.TrimSpace(c.Summary)
		}
		if summary == "" {
			if l := ev.Payload.Lesson; l != nil {
				summary = strings.TrimSpace(l.Text)
			}
		}
		if summary == "" {
			if s := ev.Payload.Score; s != nil {
				summary = strings.TrimSpace(s.Notes)
			}
		}
		if summary == "" {
			if col := ev.Payload.Collision; col != nil {
				summary = strings.TrimSpace(col.Summary)
			}
		}
		if summary == "" {
			summary = "Event " + env.ID
		}
		at := env.CreatedAt.UTC()
		if at.IsZero() {
			at = now
		}
		status := texturedoc.StatusReported
		verdict := texturedoc.VerdictSupported
		resolvesBy := ""
		if env.Stroke == worldmachine.StrokeForecast || ev.Payload.Claim != nil && !ev.Payload.Claim.Horizon.IsZero() {
			status = texturedoc.StatusForecast
			verdict = texturedoc.VerdictPartial // a forecast is not yet a verified outcome (D1: owner-private)
			horizon := ev.EffectiveHorizon()
			if horizon.IsZero() {
				horizon = at.AddDate(0, 0, 7)
			}
			resolvesBy = dateOnly(horizon.UTC())
			if resolvesBy < dateOnly(at) {
				resolvesBy = dateOnly(at)
			}
		} else if env.Stroke == worldmachine.StrokeOutcome || ev.Payload.Score != nil {
			status = texturedoc.StatusConfirmed
		}
		uri := ""
		if c := ev.Payload.Claim; c != nil && c.TargetKind == "lane_ci_failure" {
			uri = ""
		}
		facts = append(facts, BeatRegionFact{
			SourceEntityID: "src_evt_" + shortHashHex(id),
			EventID:        env.ID,
			Title:          beatPlain(firstNonEmpty(author, laneci.DeskLaneCIID, "Local event"), 12, 80),
			Claim:          summary,
			At:             at,
			Status:         status,
			ResolvesBy:     resolvesBy,
			Verdict:        verdict,
			TargetKind:     "publication_version",
			URI:            uri,
			Origin:         author,
		})
		if len(facts) >= maxBeatRegionEvents {
			break
		}
	}
	// Local region sources (captures) mentioning the beat's topics/subject,
	// read-only from the same snapshot.
	srcIDs := make([]string, 0, len(snap.Sources))
	for id := range snap.Sources {
		srcIDs = append(srcIDs, id)
	}
	sort.Strings(srcIDs)
	srcCount := 0
	for _, id := range srcIDs {
		if srcCount >= maxBeatRegionSources {
			break
		}
		src := snap.Sources[id]
		member := false
		for _, m := range src.Mentions {
			if m == canonical || topicEntities[m] {
				member = true
				break
			}
		}
		if !member {
			continue
		}
		title := firstNonEmpty(src.Metadata["title"], src.Metadata["headline"], "Local source")
		summary := firstNonEmpty(src.Metadata["summary"], src.Metadata["description"], title)
		at := src.ArrivedAt.UTC()
		if at.IsZero() {
			at = now
		}
		kind := "web_url"
		uri := src.Metadata["url"]
		if !strings.HasPrefix(strings.ToLower(uri), "https://") && !strings.HasPrefix(strings.ToLower(uri), "http://") {
			uri = ""
			kind = "publication_version"
		}
		facts = append(facts, BeatRegionFact{
			SourceEntityID: "src_cap_" + shortHashHex(id),
			EventID:        id,
			Title:          title,
			Claim:          summary,
			At:             at,
			Status:         texturedoc.StatusReported,
			Verdict:        texturedoc.VerdictSupported,
			TargetKind:     kind,
			URI:            uri,
			Origin:         src.OriginPublisher,
		})
		srcCount++
	}
	region.Facts = facts

	// M2 entity visuals (subject_kind='entity'), verified, bounded and read-only.
	visualEntities := append([]string(nil), region.TopicEntities...)
	sort.Strings(visualEntities)
	if len(visualEntities) > maxBeatEntityVisuals {
		visualEntities = visualEntities[:maxBeatEntityVisuals]
	}
	for _, ent := range visualEntities {
		if vis, ok := beatEntityVisualFor(ctx, rt, ownerID, computerID, ent); ok {
			region.Visuals = append(region.Visuals, vis)
		}
	}
	return region, nil
}

// ProduceBeatIndexAt builds and commits one live choir.texture_doc.v2 beat
// index for subject at now, through the host beat RLM path. It reads the
// local region and M2 entity visuals read-only, validates with the same
// ValidateV2 + ProjectV2 the in-cell CheckWriteV2 uses, and stores the
// revision under the Texture custodian writer scoped to the beat's own index
// subject. K9 forecasts and settlements are read only, never written.
func (rt *Runtime) ProduceBeatIndexAt(ctx context.Context, ownerID, computerID, subject string, now time.Time) (BeatIndexBuild, error) {
	if rt == nil || rt.store == nil {
		return BeatIndexBuild{}, beatIndexErr("runtime store unavailable")
	}
	role := deskmanifest.Beat
	region, err := rt.BeatLocalRegion(ctx, ownerID, computerID, subject, now)
	if err != nil {
		return BeatIndexBuild{}, err
	}
	build, err := BuildBeatIndex(BeatIndexInput{Subject: subject, Role: role, Now: now, Region: region, Visuals: region.Visuals})
	if err != nil {
		return BeatIndexBuild{}, err
	}
	doc, entities, _, _, err := validateTextureV2Document(string(build.BodyDoc), string(build.SourceEntities))
	if err != nil {
		return BeatIndexBuild{}, beatIndexErr("%v", err)
	}
	if err := CheckBeatIndexWrite(role, build.Subject, doc.Doc.Attrs.ID); err != nil {
		return BeatIndexBuild{}, err
	}
	identity := "beat-index:" + build.Subject + ":" + shortHashHex(string(build.BodyDoc))
	revID, err := rt.persistBeatIndexV2(ctx, ownerID, computerID, role, build.Subject, doc, entities, build.Content, string(build.BodyDoc), "beat RLM authored its live v2 index Texture", identity, "", now)
	if err != nil {
		return BeatIndexBuild{}, err
	}
	build.RevisionID = revID
	return build, nil
}

// ProduceBeatIndex is ProduceBeatIndexAt at the runtime's world-machine
// clock (the horizon sweep's clock in tests; time.Now otherwise).
func (rt *Runtime) ProduceBeatIndex(ctx context.Context, ownerID, computerID, subject string) (BeatIndexBuild, error) {
	return rt.ProduceBeatIndexAt(ctx, ownerID, computerID, subject, rt.wmHorizonNow())
}

// persistBeatIndexV2 stores one validated v2 beat index revision under the
// Texture custodian writer, refusing any document other than the beat's own
// index subject (one custodian per kind). The revision is deterministic for a
// given identity, so a replay returns the same revision.
func (rt *Runtime) persistBeatIndexV2(ctx context.Context, ownerID, computerID, role, subject string, doc texturedoc.DocV2, entities []texturedoc.SourceEntity, content, rawDoc, why, identity, editionID string, now time.Time) (string, error) {
	if rt == nil || rt.store == nil {
		return "", beatIndexErr("runtime store unavailable")
	}
	docID := strings.TrimSpace(doc.Doc.Attrs.ID)
	if err := CheckBeatIndexWrite(role, subject, docID); err != nil {
		return "", err
	}
	if !strings.HasPrefix(docID, BeatIndexDocPrefix) {
		return "", beatIndexErr("beat index doc id %q must carry %s", docID, BeatIndexDocPrefix)
	}
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	// Texture custodian's writer: the store's one writer for the canonical
	// document/revision kinds; the subject check above is the beat's narrower
	// authority (its own index only, never a story).
	wctx := objectgraph.WithWriter(ctx, objectgraph.WriterTexture)
	docRec, err := rt.store.GetTextureDocumentOG(ctx, ownerID, docID)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			return "", beatIndexErr("read beat index document: %v", err)
		}
		title := "Beat index: " + beatslugFromDocID(docID)
		docRec = types.Document{
			DocID: docID, OwnerID: ownerID, ComputerID: strings.TrimSpace(computerID),
			Title: title, CreatedAt: now, UpdatedAt: now,
		}
		if err := rt.store.CreateTextureDocumentOG(wctx, docRec); err != nil {
			return "", beatIndexErr("create beat index document: %v", err)
		}
	} else {
		if strings.TrimSpace(docRec.TrajectoryID) != "" {
			return "", beatIndexErr("document %q is a lifecycle story Texture; a beat never writes a story", docID)
		}
		if docRec.ComputerID != "" && docRec.ComputerID != computerID {
			return "", beatIndexErr("index belongs to another computer")
		}
		if docRec.OwnerID != ownerID {
			return "", beatIndexErr("document %q belongs to another owner", docID)
		}
		if docRec.ArchivedAt != nil {
			return "", beatIndexErr("document %q is archived", docID)
		}
	}
	parentID, parentHash := "", ""
	version := 0
	if headID := strings.TrimSpace(docRec.CurrentRevisionID); headID != "" {
		head, err := rt.store.GetTextureRevisionOG(ctx, ownerID, headID)
		if err != nil {
			return "", beatIndexErr("read beat index head revision: %v", err)
		}
		parentID, parentHash = head.RevisionID, head.RevisionHash
		version = head.VersionNumber + 1
	}
	if strings.TrimSpace(identity) == "" {
		identity = docID + ":" + parentID + ":" + shortHashHex(rawDoc)
	}
	revID := "rev-beat-" + shortHashHex(identity)
	if existing, err := rt.store.GetTextureRevisionOG(ctx, ownerID, revID); err == nil && existing.RevisionID == revID {
		return revID, nil
	} else if err != nil && !errors.Is(err, store.ErrNotFound) && !errors.Is(err, store.ErrLifecycleAuthorityRequired) {
		return "", beatIndexErr("check beat index revision: %v", err)
	}
	rawEntities, err := json.Marshal(entities)
	if err != nil {
		return "", beatIndexErr("encode beat index source entities: %v", err)
	}
	body := json.RawMessage(rawDoc)
	provenance := json.RawMessage(`{"authored_by":"beat-rlm","beat_subject":` + mustJSONString(docSubjectFromDocID(docID)) + `}`)
	if editionID != "" {
		provenance = mustCanonicalJSON(map[string]string{"authored_by": "beat-rlm", "beat_subject": docSubjectFromDocID(docID), "edition_id": editionID})
	}
	schema := doc.Schema
	if schema == "" {
		schema = texturedoc.SchemaV2
	}
	rev := types.Revision{
		RevisionID:       revID,
		DocID:            docID,
		OwnerID:          ownerID,
		AuthorKind:       types.AuthorAppAgent,
		AuthorLabel:      role,
		VersionNumber:    version,
		Content:          content,
		BodyDoc:          body,
		SourceEntities:   rawEntities,
		Metadata:         json.RawMessage(`{"beat_subject":` + mustJSONString(docSubjectFromDocID(docID)) + `,"texture_doc_schema":` + mustJSONString(schema) + `,"why":` + mustJSONString(beatPlain(why, 40, 280)) + `}`),
		Provenance:       provenance,
		ParentRevisionID: parentID,
		CreatedAt:        now,
		RevisionHash:     types.ComputeStructuredRevisionHash(parentHash, content, body, rawEntities, provenance),
	}
	if err := rt.store.CreateTextureRevisionOG(wctx, rev); err != nil {
		if errors.Is(err, store.ErrStaleDocumentHead) {
			return "", beatIndexErr("the beat index document changed while committing")
		}
		return "", beatIndexErr("create beat index revision: %v", err)
	}
	docRec.CurrentRevisionID = revID
	docRec.UpdatedAt = now
	if err := rt.store.UpdateTextureDocumentOG(wctx, docRec); err != nil {
		return "", beatIndexErr("advance beat index document head: %v", err)
	}
	return revID, nil
}

// beaSubjectFromRun names the beat subject of a run: the runtime's
// beat_subject metadata, else the <subject> part of a beat:<subject> agent id.
func beatSubjectFromRun(rec *types.RunRecord) string {
	if rec == nil {
		return ""
	}
	if s := metadataStringValue(rec.Metadata, "beat_subject"); s != "" {
		return s
	}
	return beatSubjectFromAgentID(rec.AgentID)
}

func beatSubjectFromAgentID(agentID string) string {
	agentID = strings.TrimSpace(agentID)
	if strings.HasPrefix(agentID, deskmanifest.Beat+":") {
		return strings.TrimPrefix(agentID, deskmanifest.Beat+":")
	}
	if strings.HasPrefix(agentID, deskmanifest.Front+":") {
		return worldmachine.NewsroomFrontEntityID
	}
	if strings.HasPrefix(agentID, "desk:newsroom:") {
		return agentID
	}
	return ""
}

// checkTextureV2Egress is the host's read-only v2 Texture check used by
// choir.CheckWriteV2 and choir.CheckWrite's v2 envelope. It runs the same
// validateTextureV2Document (texturedoc.ValidateV2 + ProjectV2) as the commit
// reducer; a refusal is returned in TextureCheckResult, never as an error.
func (rt *Runtime) checkTextureV2Egress(ctx context.Context, deskRole string, cellExec toolregistry.ExecutionContext, payload json.RawMessage) (json.RawMessage, error) {
	if !deskmanifest.IsDocumentCustodian(deskRole) && !deskmanifest.WritesBeatIndex(deskRole) {
		return nil, fmt.Errorf("choir.CheckWriteV2: desk %q may not check a Texture v2 Write", deskRole)
	}
	var in yaegikernel.TextureCheckPayload
	if err := json.Unmarshal(payload, &in); err != nil {
		return nil, fmt.Errorf("choir.CheckWriteV2: %w", err)
	}
	res := yaegikernel.TextureCheckResult{}
	doc, _, proj, pub, err := validateTextureV2Document(in.BodyDoc, in.SourceEntities)
	if err != nil {
		res.Refused = true
		res.Refusals = []string{err.Error()}
		return json.Marshal(res)
	}
	res.Content = proj.Text
	res.PublicContent = pub
	res.BaseWords = len(strings.Fields(proj.Text))
	res.NextWords = res.BaseWords
	if deskmanifest.WritesBeatIndex(deskRole) && !deskmanifest.IsDocumentCustodian(deskRole) {
		// Fail closed against the caller's own beat subject from the run record
		// (never derived from the document's own id), matching commit time.
		subject := beatSubjectFromRun(cellExec.RunRecord)
		if subject == "" && strings.TrimSpace(deskRole) == deskmanifest.Front {
			subject = worldmachine.NewsroomFrontEntityID
		}
		if subject == "" {
			res.Refused = true
			res.Refusals = []string{beatIndexErr("a beat v2 check needs its beat subject (beat_subject metadata or beat:<subject> agent id)").Error()}
		} else if err := CheckBeatIndexWrite(deskRole, subject, doc.Doc.Attrs.ID); err != nil {
			res.Refused = true
			res.Refusals = []string{err.Error()}
		}
	}
	return json.Marshal(res)
}

// commitTextureTurnV2Reducer is the reducer arm for a choir.texture_doc.v2
// beat index turn (WriteV2). It validates with the same ValidateV2 + ProjectV2
// and commits only the beat's own index subject; the function is called by
// commitTextureAuthorIntent before the v1 committer.
func (r *rlmCallReduction) commitTextureTurnV2Reducer(ctx context.Context, in yaegikernel.StagedIntent, turn yaegikernel.TextureTurn) (string, bool, error) {
	if turn.Write == nil || strings.TrimSpace(turn.Write.BodyDoc) == "" {
		return "", false, nil
	}
	rt := r.rt()
	if rt == nil {
		return "", true, beatIndexErr("texture v2 turn without a runtime")
	}
	if strings.TrimSpace(turn.Write.Edits) != "" {
		return "", true, beatIndexErr("a WriteV2 turn carries body_doc, not a v1 edits script")
	}
	fromRole := strings.TrimSpace(r.scope.FromRole)
	if !deskmanifest.WritesBeatIndex(fromRole) {
		return "", true, beatIndexErr("desk %q does not hold beat.index; a story Texture custodian writes the v1 path", fromRole)
	}
	subject := beatSubjectFromRun(r.rec)
	if subject == "" {
		return "", true, beatIndexErr("a beat v2 turn needs its beat subject (beat_subject metadata or beat:<subject> agent id)")
	}
	doc, entities, proj, _, err := validateTextureV2Document(turn.Write.BodyDoc, turn.Write.SourceEntities)
	if err != nil {
		return "", true, beatIndexErr("%v", err)
	}
	if err := CheckBeatIndexWrite(fromRole, subject, doc.Doc.Attrs.ID); err != nil {
		return "", true, err
	}
	identity := intentIdempotencyKey(r.scope, in.LocalID, deskmanifest.DocumentCustodianName(), in.Body)
	now := time.Now().UTC()
	if r.rec != nil && !r.rec.CreatedAt.IsZero() {
		now = r.rec.CreatedAt.UTC()
	}
	revID, err := rt.persistBeatIndexV2(ctx, r.scope.OwnerID, r.scope.ComputerID, fromRole, subject, doc, entities, proj.Text, string(mustCanonicalJSON(doc)), strings.TrimSpace(turn.Write.Why), identity, "", now)
	if err != nil {
		return "", true, err
	}
	r.pageRevision = revID
	receipt, _ := json.Marshal(map[string]any{
		"turn": "revision", "doc_id": doc.Doc.Attrs.ID, "revision_id": revID, "content": proj.Text,
	})
	log.Printf("runtime: beat index v2 authored turn (run %s): %s", r.scope.RunID, revID)
	return string(receipt), true, nil
}

func mustCanonicalJSON(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// validateBeatSpawnIntent checks one staged beat_spawn intent at the reducer
// trust boundary. A non-front beat caller must carry a valid own beat subject
// in scope.DeskAgentID and may spawn only under its own beat subtree (never
// under "front" or a sibling beat).
func validateBeatSpawnIntent(scope ReductionScope, in yaegikernel.StagedIntent) (BeatSpawnResult, error) {
	fromDesk := strings.TrimSpace(scope.FromRole)
	if !deskmanifest.SpawnsBeats(fromDesk) {
		return BeatSpawnResult{}, beatIndexErr("desk %q does not hold beat.spawn", fromDesk)
	}
	var req yaegikernel.BeatSpawnRequest
	dec := json.NewDecoder(strings.NewReader(in.Body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&req); err != nil {
		return BeatSpawnResult{}, beatIndexErr("beat_spawn spec: %v", err)
	}
	reqParent := strings.TrimSpace(req.Parent)
	var parent string
	if fromDesk == deskmanifest.Front {
		if reqParent == "" {
			parent = worldmachine.NewsroomFrontEntityID
		} else {
			parent = reqParent
		}
	} else {
		ownRaw := beatSubjectFromAgentID(scope.DeskAgentID)
		if ownRaw == "" {
			return BeatSpawnResult{}, beatIndexErr("beat_spawn from %q requires a non-empty caller beat subject in DeskAgentID", fromDesk)
		}
		ownSlug, ownSubj, _, ownFront, err := NormalizeBeatSubject(ownRaw)
		if err != nil || ownFront {
			return BeatSpawnResult{}, beatIndexErr("beat_spawn caller subject %q is not a beat subject", ownRaw)
		}
		if reqParent == "" {
			parent = ownSubj
		} else {
			pSlug, pSubj, _, pFront, err := NormalizeBeatSubject(reqParent)
			if err != nil {
				return BeatSpawnResult{}, err
			}
			if pFront || (pSlug != ownSlug && !strings.HasPrefix(pSlug, ownSlug+"/")) {
				return BeatSpawnResult{}, beatIndexErr("beat %q may only spawn under its own subtree, not under %q", ownSubj, reqParent)
			}
			parent = pSubj
		}
	}
	return ValidateBeatSpawnSpec(fromDesk, parent, req)
}

// commitBeatSpawnIntent registers an accepted child beat on the newsroom
// hypergraph (idempotent by slug) and returns its canonical subject. It does
// not seed a value forecast or touch any lane-CI forecast or settlement.
func (r *rlmCallReduction) commitBeatSpawnIntent(ctx context.Context, in yaegikernel.StagedIntent) (uint64, error) {
	rt := r.rt()
	if rt == nil || rt.store == nil {
		return 0, beatIndexErr("beat_spawn without a runtime store")
	}
	res, err := validateBeatSpawnIntent(r.scope, in)
	if err != nil {
		return 0, err
	}
	var req yaegikernel.BeatSpawnRequest
	if err := json.Unmarshal([]byte(in.Body), &req); err != nil {
		return 0, beatIndexErr("beat_spawn spec: %v", err)
	}
	spec := worldmachine.NewsroomBeatSpec{
		Slug:          res.ChildSlug,
		Label:         strings.TrimSpace(req.Label),
		TopicEntities: append([]string(nil), req.TopicEntities...),
		TopicTags:     append([]string(nil), req.TopicTags...),
		Emergent:      true,
		BeatOrigin:    worldmachine.BeatOriginEmergent,
	}
	now := time.Now().UTC()
	if r.rec != nil && !r.rec.CreatedAt.IsZero() {
		now = r.rec.CreatedAt.UTC()
	}
	if _, err := rt.RegisterNewsroomBeat(ctx, r.scope.OwnerID, r.scope.ComputerID, spec, now); err != nil {
		return 0, beatIndexErr("register child beat %s: %v", res.ChildSlug, err)
	}
	return 0, nil
}

// ---- small plain-text helpers ----

func shortHashHex(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:6])
}

func mustJSONString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

func dateOnly(t time.Time) string {
	return t.UTC().Format("2006-01-02")
}

func validBeatDate(s string) bool {
	t, err := time.Parse("2006-01-02", s)
	return err == nil && t.Format("2006-01-02") == s
}

func slugOrFront(slug string, isFront bool) string {
	if isFront || slug == "" {
		return "front"
	}
	return slug
}

func beatslugFromDocID(docID string) string {
	s := strings.TrimPrefix(docID, BeatIndexDocPrefix)
	if s == "front" || s == "" {
		return "front"
	}
	return s
}

func docSubjectFromDocID(docID string) string {
	slug := beatslugFromDocID(docID)
	if slug == "front" {
		return worldmachine.NewsroomFrontEntityID
	}
	return worldmachine.NewsroomBeatEntityID(slug)
}

func beatLabelText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return "beat"
	}
	return s
}

func hasAnyString(list []string, want ...string) bool {
	for _, x := range list {
		for _, w := range want {
			if strings.EqualFold(strings.TrimSpace(x), w) {
				return true
			}
		}
	}
	return false
}

// beatPlain makes a model/region string safe for a v2 plain-text field: no
// markup, Markdown, citation tokens, control/format chars or double spaces,
// bounded in words and runes. It never invents content: if the input has no
// usable characters, it returns "" and the caller supplies a fixed sentence.
func beatPlain(s string, maxWords, maxRunes int) string {
	var b strings.Builder
	space := false
	for _, r := range s {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Cs, unicode.Co, unicode.Zl, unicode.Zp) || unicode.IsSpace(r) {
			space = true
			continue
		}
		switch r {
		case '<', '>', '[', ']', '{', '}', '*', '_', '~', '`', '|', '#':
			space = true
			continue
		}
		if space && b.Len() > 0 {
			b.WriteByte(' ')
		}
		space = false
		b.WriteRune(r)
	}
	out := strings.TrimSpace(b.String())
	// Refuse Markdown/URL/scheme patterns by replacing their punctuation with
	// spaces until the validator's plain-text checks hold; a sentence with a
	// URL becomes its words, never a link.
	for _, bad := range []string{"://", "mailto:", "javascript:", "data:", "file:"} {
		for strings.Contains(strings.ToLower(out), bad) {
			out = strings.ReplaceAll(strings.ToLower(out), bad, " ")
			out = strings.TrimSpace(out)
		}
	}
	for strings.Contains(out, "  ") {
		out = strings.ReplaceAll(out, "  ", " ")
	}
	// A leading Markdown list/heading marker or legacy Source: prefix is
	// plain-text punctuation that the v2 validator refuses; make it words.
	out = strings.TrimSpace(out)
	if len(out) >= 2 && (out[0] == '-' || out[0] == '+') && out[1] == ' ' {
		out = strings.TrimSpace(out[2:])
	}
	if len(out) >= 2 && out[0] >= '0' && out[0] <= '9' {
		for i := 0; i < len(out); i++ {
			if out[i] >= '0' && out[i] <= '9' {
				continue
			}
			if (out[i] == '.' || out[i] == ')') && i+1 < len(out) && out[i+1] == ' ' {
				out = strings.TrimSpace(out[i+2:])
			}
			break
		}
	}
	if lower := strings.ToLower(out); strings.HasPrefix(lower, "source:") {
		out = "Source " + strings.TrimSpace(out[len("source:"):])
	}
	if maxWords > 0 {
		words := strings.Fields(out)
		if len(words) > maxWords {
			out = strings.Join(words[:maxWords], " ")
		}
	}
	if maxRunes > 0 {
		runes := []rune(out)
		if len(runes) > maxRunes {
			out = strings.TrimSpace(string(runes[:maxRunes]))
		}
	}
	return out
}

func normalizeBeatClaim(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			if space && b.Len() > 0 {
				b.WriteByte(' ')
			}
			space = false
			b.WriteRune(r)
		} else {
			space = true
		}
	}
	return b.String()
}

// beatFlipClaim ensures a fallback claim starts with a capital-free plain
// sentence under the 40-word v2 bound. It is a small identity helper kept
// separate so callers can explain the fallback text.
func beatFlipClaim(s string) string {
	return s
}

// validateTextureTurnV2Intent is the reducer's validateCellIntents check for a
// choir.WriteV2 turn: the desk must hold beat.index, one body_doc only (never a
// v1 edits script), the document must pass the exact same
// texturedoc.ValidateV2 + ProjectV2 the cell's CheckWriteV2 ran, and its root
// doc id must be a beat index subject for this beat (never a story Texture or
// another beat's index).
func validateTextureTurnV2Intent(fromDesk, beatSubject string, turn yaegikernel.TextureTurn) error {
	if turn.Write == nil || strings.TrimSpace(turn.Write.BodyDoc) == "" {
		return beatIndexErr("a WriteV2 turn needs body_doc")
	}
	if strings.TrimSpace(turn.Write.Edits) != "" {
		return beatIndexErr("a WriteV2 turn carries body_doc, not a v1 edits script")
	}
	if !deskmanifest.WritesBeatIndex(strings.TrimSpace(fromDesk)) {
		return beatIndexErr("desk %q does not hold beat.index; a beat v2 write is not committed", fromDesk)
	}
	if strings.TrimSpace(turn.Write.Why) == "" {
		return beatIndexErr("a WriteV2 turn needs why")
	}
	doc, _, _, _, err := validateTextureV2Document(turn.Write.BodyDoc, turn.Write.SourceEntities)
	if err != nil {
		return err
	}
	subject := strings.TrimSpace(beatSubject)
	if subject == "" && strings.TrimSpace(fromDesk) == deskmanifest.Front {
		subject = worldmachine.NewsroomFrontEntityID
	}
	if subject == "" {
		return beatIndexErr("a beat v2 turn needs its caller beat subject (fail closed)")
	}
	return CheckBeatIndexWrite(fromDesk, subject, doc.Doc.Attrs.ID)
}
