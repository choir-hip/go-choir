package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"math"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yusefmosiah/go-choir/internal/platform"
	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// Slice V4-2: Choir Desk visualizations served as validated choir.texture_doc.v4
// bundles (docs/design/texture-doc-v4-visualizations-2026-12-25.md).
//
// GET/HEAD /api/desk/choir/textures serves the coarse public tier (no auth,
// 15s singleflight cache with panic-safe cleanup across probe goroutines, zero
// owner diagnostics, commit SHAs, VM/computer IDs, or non-supported claim rows).
// GET/HEAD /api/desk/choir/owner-textures serves the owner tier behind
// authorizePlatformOperator (no-store).
//
// Every bundle is validated with texturedoc.ValidateV4 (and filtered through
// PublicViewV4 + FilterSourceEntities for the public tier) before leaving the
// handler. Unmeasured values are omitted from charts and described as "not
// measured" in claims and speech — never fabricated as healthy zeros.

const (
	choirDeskTexturesPath          = "/api/desk/choir/textures"
	choirDeskOwnerTexturesPath     = "/api/desk/choir/owner-textures"
	choirDeskTexturesSchemaVersion = "choir.desk.textures.v4"
	choirDeskFrontSampleLimit      = 30
	choirDeskMaxChartValue         = 1e9
)

// choirDeskV4CacheTTL bounds how often unauthenticated callers trigger a
// coarse public probe for Choir Desk v4 bundles. A var so tests can shrink it.
var choirDeskV4CacheTTL = 15 * time.Second

type choirDeskV4CacheEntry struct {
	body      []byte
	expiresAt time.Time
	inflight  chan struct{}
}

type choirDeskTexturesResponse struct {
	SchemaVersion string                   `json:"schemaVersion"`
	Tier          string                   `json:"tier"`
	MeasuredAt    string                   `json:"measuredAt"`
	Stale         bool                     `json:"stale"`
	Textures      []choirDeskTextureBundle `json:"textures"`
}

type choirDeskTextureBundle struct {
	ID             string                    `json:"id"`
	Title          string                    `json:"title"`
	Tier           string                    `json:"tier"`
	Origin         string                    `json:"origin"`
	RevisionID     string                    `json:"revisionId"`
	RoutePath      string                    `json:"routePath,omitempty"`
	MeasuredAt     string                    `json:"measuredAt"`
	Stale          bool                      `json:"stale"`
	SpokenText     string                    `json:"spokenText"`
	BodyDoc        json.RawMessage           `json:"bodyDoc"`
	SourceEntities []texturedoc.SourceEntity `json:"sourceEntities"`
}

// choirDeskFiniteNonNeg accepts only finite non-negative readings, clamping
// huge finite values safely inside texturedoc.MaxExprMagnitude.
func choirDeskFiniteNonNeg(v float64) (float64, bool) {
	if math.IsNaN(v) || math.IsInf(v, 0) || v < 0 {
		return 0, false
	}
	if v > choirDeskMaxChartValue {
		v = choirDeskMaxChartValue
	}
	return math.Round(v*10) / 10, true
}

func choirDeskFloatPtr(v float64) *float64 {
	rounded := math.Round(v*10) / 10
	return &rounded
}

func choirDeskSourceEntity(id, uri, title string) texturedoc.SourceEntity {
	return texturedoc.SourceEntity{
		SourceEntityID: id,
		Target:         texturedoc.SourceTarget{Kind: "web_url", URI: uri},
		Selectors:      []texturedoc.SourceSelector{{Kind: "whole_resource"}},
		Display:        texturedoc.SourceDisplay{Mode: "numbered_ref", Title: title},
		Evidence:       texturedoc.SourceEvidence{State: "available", OpenSurface: "source"},
		Provenance:     texturedoc.SourceEntityProvenance{CreatedBy: "choir-desk"},
	}
}

func coarsePublicStatus(status string) string {
	switch strings.TrimSpace(status) {
	case "ok":
		return "ok"
	case "degraded", "broken":
		return "degraded"
	default:
		return "unknown"
	}
}

func graphNodeStatus(status string) string {
	switch strings.TrimSpace(status) {
	case "ok":
		return "ok"
	case "degraded":
		return "warn"
	case "broken":
		return "bad"
	default:
		return "neutral"
	}
}

var choirDeskLeadNumRe = regexp.MustCompile(`^[0-9]+[.)]$`)

// choirDeskPlainSummary strips control/format runes, markup, markdown, citation
// tokens, and scheme colons, and caps words and runes so dynamic summaries can
// never trip texturedoc checkPlain or claim-length bounds.
func choirDeskPlainSummary(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case unicode.IsControl(r), unicode.In(r, unicode.Cf, unicode.Cs, unicode.Co, unicode.Zl, unicode.Zp):
			b.WriteByte(' ')
		case unicode.IsLetter(r), unicode.IsDigit(r), r == ' ', r == ',', r == '.', r == '(', r == ')', r == '/', r == '%', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte(' ')
		}
	}
	words := strings.Fields(b.String())
	if len(words) > 0 {
		words[0] = strings.TrimLeft(words[0], "-")
		if choirDeskLeadNumRe.MatchString(words[0]) {
			words[0] = strings.TrimRight(words[0], ".)")
		}
		if words[0] == "" {
			words = words[1:]
		}
	}
	if len(words) > 16 {
		words = words[:16]
	}
	cleaned := strings.Join(words, " ")
	if utf8.RuneCountInString(cleaned) > 120 {
		runes := []rune(cleaned)
		cleaned = strings.TrimSpace(string(runes[:120]))
	}
	if cleaned == "" {
		return "status unavailable"
	}
	return cleaned
}

func dedupeRefs(refs ...texturedoc.Ref) []texturedoc.Ref {
	seen := make(map[string]bool, len(refs))
	out := make([]texturedoc.Ref, 0, len(refs))
	for _, r := range refs {
		if r.SourceEntityID == "" || seen[r.SourceEntityID] {
			continue
		}
		seen[r.SourceEntityID] = true
		out = append(out, r)
	}
	return out
}

func filterUsedEntities(doc texturedoc.DocV4, entities []texturedoc.SourceEntity) []texturedoc.SourceEntity {
	used := map[string]bool{}
	mark := func(refs []texturedoc.Ref) {
		for _, r := range refs {
			if r.SourceEntityID != "" {
				used[r.SourceEntityID] = true
			}
		}
	}
	markPtr := func(r *texturedoc.Ref) {
		if r != nil && r.SourceEntityID != "" {
			used[r.SourceEntityID] = true
		}
	}
	for _, b := range doc.Doc.Content {
		switch {
		case b.Claims != nil:
			mark(b.Claims.DerivedFrom)
			for _, r := range b.Claims.Rows {
				mark(r.Refs)
			}
		case b.Chart != nil:
			mark(b.Chart.DerivedFrom)
			for _, s := range b.Chart.Series {
				markPtr(s.Ref)
				for _, pt := range s.Points {
					markPtr(pt.Ref)
				}
			}
			for _, a := range b.Chart.Annotations {
				markPtr(a.Ref)
			}
		case b.Graph != nil:
			mark(b.Graph.DerivedFrom)
			for _, n := range b.Graph.Nodes {
				markPtr(n.Ref)
			}
		case b.Scene != nil:
			mark(b.Scene.DerivedFrom)
			for _, c := range b.Scene.Cues {
				mark(c.Refs)
			}
		}
	}
	out := make([]texturedoc.SourceEntity, 0, len(entities))
	seen := map[string]bool{}
	for _, e := range entities {
		if used[e.SourceEntityID] && !seen[e.SourceEntityID] {
			seen[e.SourceEntityID] = true
			out = append(out, e)
		}
	}
	return out
}

func finalizeChoirDeskV4Bundle(
	id, title, tier, revID, measuredAt string,
	stale bool,
	doc texturedoc.DocV4,
	entities []texturedoc.SourceEntity,
) (choirDeskTextureBundle, error) {
	audience := texturedoc.AudienceOwner
	entities = filterUsedEntities(doc, entities)
	if tier != choirTelemetryTierOwner {
		tier = "public"
		audience = texturedoc.AudiencePublic
		doc = texturedoc.PublicViewV4(doc)
		entities = texturedoc.FilterSourceEntities(doc, entities)
	}
	if err := texturedoc.ValidateV4(doc, entities); err != nil {
		return choirDeskTextureBundle{}, fmt.Errorf("choir desk v4 bundle %s invalid: %w", id, err)
	}
	proj, err := texturedoc.ProjectV4(doc, entities, texturedoc.ProjectOptions{Audience: audience})
	if err != nil {
		return choirDeskTextureBundle{}, fmt.Errorf("choir desk v4 bundle %s projection failed: %w", id, err)
	}
	rawDoc, err := json.Marshal(doc)
	if err != nil {
		return choirDeskTextureBundle{}, fmt.Errorf("choir desk v4 bundle %s marshal failed: %w", id, err)
	}
	return choirDeskTextureBundle{
		ID:             id,
		Title:          title,
		Tier:           tier,
		Origin:         "server",
		RevisionID:     revID,
		MeasuredAt:     measuredAt,
		Stale:          stale,
		SpokenText:     proj.Text,
		BodyDoc:        rawDoc,
		SourceEntities: entities,
	}, nil
}

// buildChoirDeskV4Textures constructs the three validated choir.texture_doc.v4
// Choir Desk bundles (briefing, health, architecture) for either the coarse
// public tier or the authenticated owner tier.
func buildChoirDeskV4Textures(
	tier string,
	telem choirTelemetryResponse,
	front choirDeskFrontStats,
	now time.Time,
) (choirDeskTexturesResponse, error) {
	frontCount, frontSourceTotal := front.count, front.sourceTotal
	frontSourceOK, frontOK := front.sourceOK, front.ok
	if now.IsZero() {
		now = time.Now().UTC()
	}
	now = now.UTC()
	measuredAt := strings.TrimSpace(telem.MeasuredAt)
	if measuredAt == "" {
		measuredAt = now.Format(time.RFC3339)
	}
	asOf := now.Format("2006-01-02")
	isOwner := tier == choirTelemetryTierOwner
	if isOwner {
		tier = choirTelemetryTierOwner
	} else {
		tier = "public"
	}
	stale := telem.Stale || choirTelemetryMeasuredAtStale(measuredAt, now)
	revID := fmt.Sprintf("chd-v4-%s-%d", tier, now.Unix())

	srcStatus := choirDeskSourceEntity("src_paper", "https://choir.news/paper", "Autopaper live status")
	srcFront := choirDeskSourceEntity("src_front", "https://choir.news/api/platform/publications/front", "Autopaper front-page sample")
	srcArch := choirDeskSourceEntity("src_arch", "https://choir.news/docs/current-architecture", "Choir pipeline architecture")
	refStatus := texturedoc.Ref{SourceEntityID: "src_paper"}
	refFront := texturedoc.Ref{SourceEntityID: "src_front"}
	refArch := texturedoc.Ref{SourceEntityID: "src_arch"}

	healthStatus := telem.Health.Status
	if !isOwner {
		healthStatus = coarsePublicStatus(healthStatus)
	}
	newestVal, newestOK := choirDeskFiniteNonNeg(telem.Health.NewestStoryMin)
	newestLabel := "not measured"
	if newestOK {
		if isOwner {
			newestLabel = fmt.Sprintf("%.1f min ago", newestVal)
		} else {
			newestVal = math.Round(newestVal)
			newestLabel = fmt.Sprintf("%.0f min ago", newestVal)
		}
	}
	if frontOK {
		fc, ok := choirDeskFiniteNonNeg(float64(frontCount))
		if ok {
			frontCount = int(fc)
		} else {
			frontOK = false
		}
		fs, ok := choirDeskFiniteNonNeg(float64(frontSourceTotal))
		if ok {
			frontSourceTotal = int(fs)
		} else {
			frontSourceTotal = 0
		}
	}

	// ---- Briefing bundle ----
	paperClaimText := fmt.Sprintf("Autopaper public status is %s (newest story %s).", healthStatus, newestLabel)
	if healthStatus == "unknown" && !newestOK {
		paperClaimText = "Autopaper public status is not measured."
	}
	frontClaim := texturedoc.ClaimRow{
		ID:      "r_front_count",
		Claim:   "Public front-page sample was not measured during this probe.",
		Refs:    []texturedoc.Ref{refStatus},
		Verdict: texturedoc.VerdictSupported,
		AsOf:    asOf,
	}
	if frontOK {
		if frontSourceOK {
			frontClaim.Claim = fmt.Sprintf("The %d sampled front-page stories cite %d source links.", frontCount, frontSourceTotal)
		} else {
			frontClaim.Claim = fmt.Sprintf("The %d sampled front-page stories are published; source counts are not measured.", frontCount)
		}
		frontClaim.Refs = []texturedoc.Ref{refFront}
	}
	editionClaim := texturedoc.ClaimRow{
		ID: "r_editions", Claim: "Front and Beat edition data unavailable.", Refs: []texturedoc.Ref{refFront}, Verdict: texturedoc.VerdictSupported, AsOf: asOf,
	}
	if frontOK {
		edition := "No Front edition returned."
		// ValidFrontEditionID admits schemes and Markdown emphasis. Hide
		// the whole ID in those cases to avoid inventing a different one.
		if id := front.editionID; id != "" {
			edition = "Front edition committed."
			if types.ValidFrontEditionID(id) && !strings.ContainsAny(id, ":_") {
				edition = "Front edition " + id + "."
			}
		}
		beats := "Beat editions unavailable."
		if front.beatSectionsOK {
			beats = fmt.Sprintf("Beat editions reported %d.", front.beatSectionCount)
		}
		editionClaim.Claim = fmt.Sprintf("%s Ranked stories %d of %d. %s", edition, front.rankedStoryCount, frontCount, beats)
	}
	briefClaimRows := []texturedoc.ClaimRow{
		{
			ID:      "r_paper_status",
			Claim:   paperClaimText,
			Refs:    []texturedoc.Ref{refStatus},
			Verdict: texturedoc.VerdictSupported,
			AsOf:    asOf,
		},
		frontClaim, editionClaim,
	}
	briefClaimsDerived := []texturedoc.Ref{refStatus, refFront}
	briefEntities := []texturedoc.SourceEntity{srcStatus, srcFront, srcArch}

	var briefChartPoints []texturedoc.ChartPoint
	var briefChartDerived []texturedoc.Ref
	briefChartCaption := fmt.Sprintf("Front-page stories (up to %d) and freshness", choirDeskFrontSampleLimit)
	briefHealthCueSpoken := ""

	if !isOwner {
		if frontOK {
			briefChartPoints = append(briefChartPoints,
				texturedoc.ChartPoint{X: "Sampled", Y: choirDeskFloatPtr(float64(frontCount)), Label: fmt.Sprintf("%d sampled", frontCount), Ref: &refFront},
			)
			if frontSourceOK {
				briefChartPoints = append(briefChartPoints,
					texturedoc.ChartPoint{X: "Sources", Y: choirDeskFloatPtr(float64(frontSourceTotal)), Label: fmt.Sprintf("%d citations", frontSourceTotal), Ref: &refFront},
				)
			}
			briefChartDerived = append(briefChartDerived, refFront)
		}
		if newestOK {
			briefChartPoints = append(briefChartPoints,
				texturedoc.ChartPoint{X: "FreshMin", Y: choirDeskFloatPtr(newestVal), Label: newestLabel, Ref: &refStatus},
			)
			briefChartDerived = append(briefChartDerived, refStatus)
		}
		briefChartDerived = dedupeRefs(briefChartDerived...)
		if frontOK {
			briefHealthCueSpoken = fmt.Sprintf("The %d sampled front-page stories have newest update %s.", frontCount, newestLabel)
		} else if newestOK {
			briefHealthCueSpoken = fmt.Sprintf("Newest published story update is %s.", newestLabel)
		}
	} else {
		srcOwnerDiag := choirDeskSourceEntity("src_owner_diag", "https://choir.news/api/desk/choir/telemetry", "Owner telemetry diagnostics")
		refOwnerDiag := texturedoc.Ref{SourceEntityID: "src_owner_diag"}
		briefEntities = append(briefEntities, srcOwnerDiag)
		diagVerdict := texturedoc.VerdictSupported
		if telem.Health.Status != "ok" || stale {
			diagVerdict = texturedoc.VerdictPartial
		}
		rssVal, rssOK := 0.0, false
		for _, c := range telem.Computers {
			if rv, ok := choirDeskFiniteNonNeg(c.RSSGiB); ok && (!rssOK || rv > rssVal) {
				rssVal = rv
				rssOK = true
			}
		}
		diskVal, diskOK := choirDeskFiniteNonNeg(telem.Health.DiskUsedPct)
		walVal, walOK := choirDeskFiniteNonNeg(telem.Health.WALMiB)
		pendingVal, pendingOK := choirDeskFiniteNonNeg(float64(telem.Health.PendingRoutes))

		diskText, walText, pendingText := "not measured", "not measured", "not measured"
		diskCue, pendingCue := "not measured", "pending routes not measured"
		if diskOK {
			diskText = fmt.Sprintf("%.1f%%", diskVal)
			diskCue = fmt.Sprintf("%.1f percent", diskVal)
			briefChartPoints = append(briefChartPoints, texturedoc.ChartPoint{X: "DiskPct", Y: choirDeskFloatPtr(diskVal), Label: diskText, Ref: &refOwnerDiag})
		}
		if walOK {
			walText = fmt.Sprintf("%.2f MiB", walVal)
			briefChartPoints = append(briefChartPoints, texturedoc.ChartPoint{X: "WALMiB", Y: choirDeskFloatPtr(walVal), Label: walText, Ref: &refOwnerDiag})
		}
		if pendingOK {
			pendingText = fmt.Sprintf("%.0f", pendingVal)
			pendingCue = fmt.Sprintf("%.0f pending routes", pendingVal)
			briefChartPoints = append(briefChartPoints, texturedoc.ChartPoint{X: "Pending", Y: choirDeskFloatPtr(pendingVal), Label: fmt.Sprintf("%.0f routes", pendingVal), Ref: &refOwnerDiag})
		}
		if rssOK {
			briefChartPoints = append([]texturedoc.ChartPoint{{X: "RSSGiB", Y: choirDeskFloatPtr(rssVal), Label: fmt.Sprintf("%.2f GiB", rssVal), Ref: &refOwnerDiag}}, briefChartPoints...)
		}
		briefClaimRows = append(briefClaimRows, texturedoc.ClaimRow{
			ID:      "r_owner_diag",
			Claim:   fmt.Sprintf("Owner diagnostics: %s (disk %s, WAL %s, pending routes %s).", choirDeskPlainSummary(telem.Health.Summary), diskText, walText, pendingText),
			Refs:    []texturedoc.Ref{refOwnerDiag},
			Verdict: diagVerdict,
			AsOf:    asOf,
		})
		briefClaimsDerived = append(briefClaimsDerived, refOwnerDiag)
		briefChartCaption = "Owner runtime health metrics"
		if len(briefChartPoints) > 0 {
			briefChartDerived = []texturedoc.Ref{refOwnerDiag}
		}
		briefHealthCueSpoken = fmt.Sprintf("Owner telemetry reports %s with disk %s and %s.", telem.Health.Status, diskCue, pendingCue)
	}

	briefContent := []texturedoc.BlockV4{
		{Claims: &texturedoc.Claims{
			Type:        "claims",
			ID:          "cl_brief",
			Rows:        briefClaimRows,
			DerivedFrom: dedupeRefs(briefClaimsDerived...),
		}},
	}
	if len(briefChartPoints) > 0 {
		briefContent = append(briefContent, texturedoc.BlockV4{Chart: &texturedoc.Chart{
			Type:        "chart",
			ID:          "ch_brief",
			Kind:        "bar",
			XMode:       "category",
			Caption:     briefChartCaption,
			Series:      []texturedoc.ChartSeries{{ID: "s_brief", Label: "Readings", Tone: "primary", Points: briefChartPoints}},
			DerivedFrom: briefChartDerived,
		}})
	}
	briefContent = append(briefContent, texturedoc.BlockV4{Graph: &texturedoc.Graph{
		Type:    "graph",
		ID:      "g_brief",
		Layout:  "flow",
		Caption: "Autopaper consolidated pipeline",
		Nodes: []texturedoc.GraphNode{
			{ID: "capture", Label: "Capture", Status: "neutral", Detail: "Shared capture ingest"},
			{ID: "corpus", Label: "Corpus", Status: "neutral", Detail: "Deduplicated object graph"},
			{ID: "n_research", Label: "Research", Status: "neutral", Detail: "Read-only evidence desk"},
			{ID: "n_texture", Label: "Texture", Status: "neutral", Detail: "Canonical revision custodian"},
			{ID: "publish", Label: "Publish", Status: graphNodeStatus(healthStatus), Detail: "Public Autopaper front"},
		},
		Edges: []texturedoc.GraphEdge{
			{From: "capture", To: "corpus", Kind: "flows", Label: "stores"},
			{From: "corpus", To: "n_research", Kind: "flows", Label: "feeds"},
			{From: "n_research", To: "n_texture", Kind: "cites", Label: "reports"},
			{From: "n_texture", To: "publish", Kind: "flows", Label: "publishes"},
		},
		DerivedFrom: []texturedoc.Ref{refArch},
	}})

	var briefCues []texturedoc.SceneCue
	briefSceneDerived := []texturedoc.Ref{refArch, refStatus}
	if len(briefChartPoints) > 0 {
		briefCues = []texturedoc.SceneCue{
			{ID: "q_pipeline", StartFrame: 0, EndFrame: 30, TargetBlockID: "g_brief", FocusIDs: []string{"n_texture"}, SpokenText: "Choir runs one pipeline from capture through corpus, research, Texture custody, and publication.", Refs: []texturedoc.Ref{refArch}},
			{ID: "q_metrics", StartFrame: 30, EndFrame: 60, TargetBlockID: "ch_brief", SpokenText: briefHealthCueSpoken, Refs: briefChartDerived},
			{ID: "q_status", StartFrame: 60, EndFrame: 90, TargetBlockID: "cl_brief", FocusIDs: []string{"r_paper_status"}, SpokenText: fmt.Sprintf("Paper status is %s, newest story %s.", healthStatus, newestLabel), Refs: []texturedoc.Ref{refStatus}},
		}
		briefSceneDerived = dedupeRefs(append(briefSceneDerived, briefChartDerived...)...)
	} else {
		briefCues = []texturedoc.SceneCue{
			{ID: "q_pipeline", StartFrame: 0, EndFrame: 45, TargetBlockID: "g_brief", FocusIDs: []string{"n_texture"}, SpokenText: "Choir runs one pipeline from capture through corpus, research, Texture custody, and publication.", Refs: []texturedoc.Ref{refArch}},
			{ID: "q_status", StartFrame: 45, EndFrame: 90, TargetBlockID: "cl_brief", FocusIDs: []string{"r_paper_status"}, SpokenText: fmt.Sprintf("Paper status is %s, newest story %s.", healthStatus, newestLabel), Refs: []texturedoc.Ref{refStatus}},
		}
	}
	briefContent = append(briefContent, texturedoc.BlockV4{Scene: &texturedoc.Scene{
		Type:           "scene",
		ID:             "sc_brief",
		Caption:        "Choir Desk Briefing",
		FPS:            10,
		DurationFrames: 90,
		Cues:           briefCues,
		DerivedFrom:    briefSceneDerived,
	}})

	briefDoc := texturedoc.DocV4{
		Schema: texturedoc.SchemaV4,
		Doc: texturedoc.RootV4{
			Type:    "doc",
			Attrs:   texturedoc.RootAttrs{ID: "choir-desk-briefing"},
			Content: briefContent,
		},
	}
	briefBundle, err := finalizeChoirDeskV4Bundle("briefing", "Choir Desk Briefing", tier, revID, measuredAt, stale, briefDoc, briefEntities)
	if err != nil {
		return choirDeskTexturesResponse{}, err
	}

	// ---- Health bundle ----
	healthTone := "neutral"
	if healthStatus == "ok" && !stale {
		healthTone = "ok"
	} else if healthStatus == "degraded" || healthStatus == "broken" {
		healthTone = "warn"
	}
	var healthPoints []texturedoc.ChartPoint
	var healthDerived []texturedoc.Ref
	healthCaption := fmt.Sprintf("Paper freshness and front-page sample (up to %d)", choirDeskFrontSampleLimit)
	healthEntities := []texturedoc.SourceEntity{srcStatus, srcFront}
	healthClaims := []texturedoc.ClaimRow{
		{ID: "r_health_state", Claim: fmt.Sprintf("Paper status is %s (stale=%t).", healthStatus, stale), Refs: []texturedoc.Ref{refStatus}, Verdict: texturedoc.VerdictSupported, AsOf: asOf},
		{ID: "r_health_fresh", Claim: fmt.Sprintf("Newest sampled update: %s.", newestLabel), Refs: []texturedoc.Ref{refStatus}, Verdict: texturedoc.VerdictSupported, AsOf: asOf},
	}
	healthClaimsDerived := []texturedoc.Ref{refStatus}

	if !isOwner {
		if newestOK {
			healthPoints = append(healthPoints, texturedoc.ChartPoint{X: "FreshMin", Y: choirDeskFloatPtr(newestVal), Label: newestLabel, Ref: &refStatus})
			healthDerived = append(healthDerived, refStatus)
		}
		if frontOK {
			healthPoints = append(healthPoints, texturedoc.ChartPoint{X: "Sampled", Y: choirDeskFloatPtr(float64(frontCount)), Label: fmt.Sprintf("%d sampled", frontCount), Ref: &refFront})
			healthDerived = append(healthDerived, refFront)
		}
		healthDerived = dedupeRefs(healthDerived...)
	} else {
		srcOwnerDiag := choirDeskSourceEntity("src_owner_diag", "https://choir.news/api/desk/choir/telemetry", "Owner telemetry diagnostics")
		refOwnerDiag := texturedoc.Ref{SourceEntityID: "src_owner_diag"}
		healthEntities = append(healthEntities, srcOwnerDiag)
		if newestOK {
			healthPoints = append(healthPoints, texturedoc.ChartPoint{X: "FreshMin", Y: choirDeskFloatPtr(newestVal), Label: newestLabel, Ref: &refStatus})
			healthDerived = append(healthDerived, refStatus)
		}
		if diskVal, ok := choirDeskFiniteNonNeg(telem.Health.DiskUsedPct); ok {
			healthPoints = append(healthPoints, texturedoc.ChartPoint{X: "DiskPct", Y: choirDeskFloatPtr(diskVal), Label: fmt.Sprintf("%.1f%%", diskVal), Ref: &refOwnerDiag})
			healthDerived = append(healthDerived, refOwnerDiag)
		}
		if walVal, ok := choirDeskFiniteNonNeg(telem.Health.WALMiB); ok {
			healthPoints = append(healthPoints, texturedoc.ChartPoint{X: "WALMiB", Y: choirDeskFloatPtr(walVal), Label: fmt.Sprintf("%.2f MiB", walVal), Ref: &refOwnerDiag})
			healthDerived = append(healthDerived, refOwnerDiag)
		}
		if pendingVal, ok := choirDeskFiniteNonNeg(float64(telem.Health.PendingRoutes)); ok {
			healthPoints = append(healthPoints, texturedoc.ChartPoint{X: "Pending", Y: choirDeskFloatPtr(pendingVal), Label: fmt.Sprintf("%.0f routes", pendingVal), Ref: &refOwnerDiag})
			healthDerived = append(healthDerived, refOwnerDiag)
		}
		healthDerived = dedupeRefs(healthDerived...)
		healthCaption = "Live Paper telemetry (owner tier)"
		healthClaimsDerived = []texturedoc.Ref{refStatus, refOwnerDiag}
		ownerVerdict := texturedoc.VerdictSupported
		if telem.Health.Status != "ok" || stale {
			ownerVerdict = texturedoc.VerdictPartial
		}
		healthClaims = append(healthClaims, texturedoc.ClaimRow{
			ID:      "r_health_owner_summary",
			Claim:   fmt.Sprintf("Owner guest summary: %s (computers=%d).", choirDeskPlainSummary(telem.Health.Summary), len(telem.Computers)),
			Refs:    []texturedoc.Ref{refOwnerDiag},
			Verdict: ownerVerdict,
			AsOf:    asOf,
		})
	}

	healthClaims = append(healthClaims, editionClaim)
	healthClaimsDerived = append(healthClaimsDerived, refFront)
	var healthContent []texturedoc.BlockV4
	var healthCues []texturedoc.SceneCue
	if len(healthPoints) > 0 {
		healthContent = append(healthContent, texturedoc.BlockV4{Chart: &texturedoc.Chart{
			Type:        "chart",
			ID:          "ch_health",
			Kind:        "bar",
			XMode:       "category",
			Caption:     healthCaption,
			Series:      []texturedoc.ChartSeries{{ID: "s_health", Label: "Health", Tone: healthTone, Points: healthPoints}},
			DerivedFrom: healthDerived,
		}})
		healthCues = []texturedoc.SceneCue{
			{ID: "qh_chart", StartFrame: 0, EndFrame: 30, TargetBlockID: "ch_health", SpokenText: fmt.Sprintf("Live paper health is %s. Newest story %s.", healthStatus, newestLabel), Refs: []texturedoc.Ref{refStatus}},
			{ID: "qh_claims", StartFrame: 30, EndFrame: 60, TargetBlockID: "cl_health", FocusIDs: []string{"r_health_state"}, SpokenText: fmt.Sprintf("Measurement freshness: stale is %t.", stale), Refs: []texturedoc.Ref{refStatus}},
		}
	} else {
		healthCues = []texturedoc.SceneCue{
			{ID: "qh_claims", StartFrame: 0, EndFrame: 60, TargetBlockID: "cl_health", FocusIDs: []string{"r_health_state"}, SpokenText: fmt.Sprintf("Live paper health is %s. Newest story %s. Measurement freshness: stale is %t.", healthStatus, newestLabel, stale), Refs: []texturedoc.Ref{refStatus}},
		}
	}
	healthContent = append(healthContent,
		texturedoc.BlockV4{Claims: &texturedoc.Claims{
			Type:        "claims",
			ID:          "cl_health",
			Rows:        healthClaims,
			DerivedFrom: dedupeRefs(healthClaimsDerived...),
		}},
		texturedoc.BlockV4{Scene: &texturedoc.Scene{
			Type:           "scene",
			ID:             "sc_health",
			Caption:        "Health Walkthrough",
			FPS:            10,
			DurationFrames: 60,
			Cues:           healthCues,
			DerivedFrom:    []texturedoc.Ref{refStatus},
		}},
	)
	healthDoc := texturedoc.DocV4{
		Schema: texturedoc.SchemaV4,
		Doc: texturedoc.RootV4{
			Type:    "doc",
			Attrs:   texturedoc.RootAttrs{ID: "choir-desk-health"},
			Content: healthContent,
		},
	}
	healthBundle, err := finalizeChoirDeskV4Bundle("health", "Paper Health", tier, revID, measuredAt, stale, healthDoc, healthEntities)
	if err != nil {
		return choirDeskTexturesResponse{}, err
	}

	// ---- Architecture bundle ----
	archDoc := texturedoc.DocV4{
		Schema: texturedoc.SchemaV4,
		Doc: texturedoc.RootV4{
			Type:  "doc",
			Attrs: texturedoc.RootAttrs{ID: "choir-desk-architecture"},
			Content: []texturedoc.BlockV4{
				{Graph: &texturedoc.Graph{
					Type:    "graph",
					ID:      "g_arch",
					Layout:  "flow",
					Caption: "The persistent 3-cast desk network",
					Nodes: []texturedoc.GraphNode{
						{ID: "capture", Label: "Capture & System 1 (Jev)", Group: "desk", Status: "neutral", Detail: "Scheduled sources feed EmbeddingGemma and FTS5. One Jev call clusters a batch of captures into events. The deterministic Capture Router can request corroboration."},
						{ID: "corpus", Label: "Corpus (Store B)", Group: "store", Status: "neutral", Detail: "The deduplicated Autopaper object graph holds public captures, published story revisions and committed editions."},
						{ID: "n_research", Label: "N Subbeat Research Desks", Group: "desk", Status: "neutral", Detail: "Persistent research:subbeat:{slug} desks start with corpus evidence, update their 3-cast and return sourced recommendations to the admitter for verification."},
						{ID: "n_texture", Label: "N Texture Desks", Group: "desk", Status: "neutral", Detail: "Texture alone writes story revisions. Cited V2 stories can carry a 3-cast and prominence forecasts."},
						{ID: "n_beat", Label: "N Beat Desks", Group: "desk", Status: "neutral", Detail: "Each persistent beat:{slug} desk updates its 3-cast and orders up to 30 entries in a living V2 desk Texture that transcludes ranked stories and child desks."},
						{ID: "n_front", Label: "Front Desk", Group: "desk", Status: "neutral", Detail: "The persistent front:front desk weighs Beat nominations, updates its 3-cast and orders up to 30 entries for the global Front."},
						{ID: "front_edition", Label: "Store B Front & Beat Editions", Group: "store", Status: "neutral", Detail: "Store B checks the predecessor before advancing each choir.front_edition head. Global and section editions pin story versions and order independently."},
						{ID: "clients", Label: "Autopaper / Autoradio (Web, iOS, Android)", Group: "surface", Status: "neutral", Detail: "The Front API supplies committed Front and Beat order to readers. Autoradio provides spoken reading."},
					},
					Edges: []texturedoc.GraphEdge{
						{From: "capture", To: "corpus", Kind: "flows", Label: "captures"},
						{From: "corpus", To: "n_research", Kind: "flows", Label: "evidence briefs"},
						{From: "n_research", To: "n_texture", Kind: "flows", Label: "host-verified recommendations"},
						{From: "n_texture", To: "n_beat", Kind: "flows", Label: "published revisions"},
						{From: "n_beat", To: "n_front", Kind: "flows", Label: "nominations"},
						{From: "n_beat", To: "front_edition", Kind: "flows", Label: "section editions"},
						{From: "n_front", To: "front_edition", Kind: "flows", Label: "global edition"},
						{From: "front_edition", To: "clients", Kind: "flows", Label: "pinned stories in desk order"},
					},
					DerivedFrom: []texturedoc.Ref{refArch},
				}},
				{Claims: &texturedoc.Claims{
					Type: "claims",
					ID:   "cl_arch",
					Rows: []texturedoc.ClaimRow{
						{ID: "r_arch_custody", Claim: "Each data kind has one custodian desk. Research recommends changes and Texture alone writes story revisions.", Refs: []texturedoc.Ref{refArch}, Verdict: texturedoc.VerdictSupported, AsOf: asOf},
						{ID: "r_arch_cast", Claim: "Research, Texture, Beat and Front share a 3-cast format. Authorized desks can retrieve one recorded factor at a time with choir.ReadDeskCast (pastcast, nowcast or forecast).", Refs: []texturedoc.Ref{refArch}, Verdict: texturedoc.VerdictSupported, AsOf: asOf},
						{ID: "r_arch_v4", Claim: "Store B uses predecessor CAS for global Front and section Beat editions. Each choir.front_edition pins story versions and their order.", Refs: []texturedoc.Ref{refArch}, Verdict: texturedoc.VerdictSupported, AsOf: asOf},
					},
					DerivedFrom: []texturedoc.Ref{refArch},
				}},
				{Scene: &texturedoc.Scene{
					Type:           "scene",
					ID:             "sc_arch",
					Caption:        "Architecture Walkthrough",
					FPS:            10,
					DurationFrames: 280,
					Cues: []texturedoc.SceneCue{
						{ID: "qa_capture", StartFrame: 0, EndFrame: 70, TargetBlockID: "g_arch", FocusIDs: []string{"capture", "corpus"}, SpokenText: "Jev groups captures into events. The router checks for corroboration, and Corpus holds the evidence.", Refs: []texturedoc.Ref{refArch}},
						{ID: "qa_custody", StartFrame: 70, EndFrame: 140, TargetBlockID: "g_arch", FocusIDs: []string{"n_research", "n_texture"}, SpokenText: "Subbeat researchers send recommendations for host verification. Texture publishes cited story revisions.", Refs: []texturedoc.Ref{refArch}},
						{ID: "qa_desks", StartFrame: 140, EndFrame: 210, TargetBlockID: "g_arch", FocusIDs: []string{"n_beat", "n_front"}, SpokenText: "Beat desks order their sections and nominate stories for Front. All four desks share a three-cast format.", Refs: []texturedoc.Ref{refArch}},
						{ID: "qa_exact", StartFrame: 210, EndFrame: 280, TargetBlockID: "g_arch", FocusIDs: []string{"front_edition", "clients"}, SpokenText: "Store B pins each edition in desk order for Autopaper and Autoradio.", Refs: []texturedoc.Ref{refArch}},
					},
					DerivedFrom: []texturedoc.Ref{refArch},
				}},
			},
		},
	}
	archBundle, err := finalizeChoirDeskV4Bundle("architecture", "Choir Architecture", tier, revID, measuredAt, stale, archDoc, []texturedoc.SourceEntity{srcArch})
	if err != nil {
		return choirDeskTexturesResponse{}, err
	}

	return choirDeskTexturesResponse{
		SchemaVersion: choirDeskTexturesSchemaVersion,
		Tier:          tier,
		MeasuredAt:    measuredAt,
		Stale:         stale,
		Textures:      []choirDeskTextureBundle{briefBundle, healthBundle, archBundle},
	}, nil
}

type choirDeskFrontStats struct {
	count, sourceTotal                 int
	sourceOK, ok                       bool
	newestStoryMin                     float64
	editionID                          string
	beatSectionCount, rankedStoryCount int
	beatSectionsOK                     bool
}

func (h *Handler) probeChoirDeskFrontStats(ctx context.Context, now time.Time) (stats choirDeskFrontStats) {
	stats.newestStoryMin = -1
	if h == nil || h.cfg == nil || strings.TrimSpace(h.cfg.CorpusdURL) == "" {
		return
	}
	status, raw, err := h.corpusdCall(ctx, http.MethodGet, fmt.Sprintf("/internal/platform/publications/front?limit=%d", choirDeskFrontSampleLimit), "", nil)
	if err != nil || status != http.StatusOK {
		return
	}
	// FrontSectionInfo currently carries only switcher labels. Decode optional
	// edition IDs locally so scorer-only sections never imply committed heads.
	var page *struct {
		EditionID string                `json:"edition_id"`
		Stories   []platform.FrontStory `json:"stories"`
		Sections  []struct {
			ID        string  `json:"id"`
			EditionID *string `json:"edition_id"`
		} `json:"sections"`
	}
	if err := json.Unmarshal(raw, &page); err != nil || page == nil || page.EditionID != "" && !types.ValidFrontEditionID(page.EditionID) {
		return
	}
	stats.ok = true
	stats.editionID = page.EditionID
	beats := make(map[string]bool)
	for _, section := range page.Sections {
		if section.EditionID == nil || !types.ValidFrontEditionSection(section.ID) {
			continue
		}
		stats.beatSectionsOK = true
		if types.ValidFrontEditionID(*section.EditionID) {
			beats[section.ID] = true
		}
	}
	stats.beatSectionCount = len(beats)
	stats.count = len(page.Stories)
	allSources := stats.count > 0
	var newest time.Time
	for _, st := range page.Stories {
		if st.Rank > 0 {
			stats.rankedStoryCount++
		}
		if st.UpdatedAt.After(newest) {
			newest = st.UpdatedAt
		}
		if st.SourceCount != nil {
			stats.sourceTotal += *st.SourceCount
		} else {
			allSources = false
		}
	}
	stats.sourceOK = allSources
	if !newest.IsZero() {
		minutes := now.Sub(newest).Minutes()
		if minutes < 0 {
			minutes = 0
		}
		stats.newestStoryMin = minutes
	}
	return
}

// HandleChoirDeskPublicTextures serves GET/HEAD /api/desk/choir/textures with a
// 15s panic-safe singleflight cache and strictly public-tier v4 bundles.
func (h *Handler) HandleChoirDeskPublicTextures(w http.ResponseWriter, r *http.Request) {
	stripClientSuppliedHeaders(r)
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	body, err := h.cachedChoirDeskPublicTextures(r.Context())
	if err != nil {
		log.Printf("choir desk public v4 textures failed: %v", err)
		w.Header().Set("Cache-Control", "no-store")
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "choir desk textures unavailable"})
		return
	}
	w.Header().Set("Cache-Control", "public, max-age=15")
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_, _ = w.Write(body)
}

func (h *Handler) cachedChoirDeskPublicTextures(ctx context.Context) ([]byte, error) {
	now := choirTelemetryNow().UTC()
	for {
		h.choirDeskV4Mu.Lock()
		if len(h.choirDeskV4Cache.body) > 0 && now.Before(h.choirDeskV4Cache.expiresAt) {
			body := h.choirDeskV4Cache.body
			h.choirDeskV4Mu.Unlock()
			return body, nil
		}
		if ch := h.choirDeskV4Cache.inflight; ch != nil {
			h.choirDeskV4Mu.Unlock()
			select {
			case <-ch:
				now = choirTelemetryNow().UTC()
				continue
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		ch := make(chan struct{})
		h.choirDeskV4Cache.inflight = ch
		h.choirDeskV4Mu.Unlock()

		var body []byte
		var probeErr error
		func() {
			defer func() {
				h.choirDeskV4Mu.Lock()
				if probeErr == nil && len(body) > 0 {
					h.choirDeskV4Cache.body = body
					h.choirDeskV4Cache.expiresAt = choirTelemetryNow().UTC().Add(choirDeskV4CacheTTL)
				}
				h.choirDeskV4Cache.inflight = nil
				close(ch)
				h.choirDeskV4Mu.Unlock()
			}()
			probeCtx, cancel := context.WithTimeout(context.Background(), choirTelemetrySourceTimeout)
			defer cancel()
			nowProbe := choirTelemetryNow().UTC()
			var (
				paperRes choirTelemetryPaperResult
				front    = choirDeskFrontStats{newestStoryMin: -1}
			)
			var wg sync.WaitGroup
			wg.Add(2)
			go func() {
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						log.Printf("choir desk public v4 paper probe panic: %v", r)
					}
				}()
				srcCtx, c := context.WithTimeout(probeCtx, choirTelemetrySourceTimeout)
				defer c()
				paperRes = h.probeChoirTelemetryPaper(srcCtx, nil, nowProbe)
			}()
			go func() {
				defer wg.Done()
				defer func() {
					if r := recover(); r != nil {
						log.Printf("choir desk public v4 front probe panic: %v", r)
					}
				}()
				srcCtx, c := context.WithTimeout(probeCtx, choirTelemetrySourceTimeout)
				defer c()
				front = h.probeChoirDeskFrontStats(srcCtx, nowProbe)
			}()
			wg.Wait()
			// Parity with collectChoirPublicTelemetry: an unreachable or stale
			// Paper is "degraded"; "unknown" is left for a Paper never asked
			// or a status Paper answered that is not recognized.
			status := "unknown"
			switch {
			case paperRes.source.Status == "unavailable" || paperRes.source.Status == "stale":
				status = "degraded"
			case paperRes.source.Status == "ok" && paperRes.reading != nil:
				if choirTelemetryMeasuredAtStale(paperRes.source.MeasuredAt, nowProbe) {
					status = "degraded"
				} else {
					status = coarsePublicStatus(paperRes.reading.Status)
				}
			}
			telem := choirTelemetryResponse{
				SchemaVersion: choirTelemetrySchemaVersion,
				Tier:          "public",
				MeasuredAt:    nowProbe.Format(time.RFC3339),
				Stale:         paperRes.source.Status != "ok" || choirTelemetryMeasuredAtStale(paperRes.source.MeasuredAt, nowProbe),
				Health: choirTelemetryHealth{
					Status:         status,
					NewestStoryMin: front.newestStoryMin,
					DiskUsedPct:    -1,
					WALMiB:         -1,
					PendingRoutes:  -1,
				},
				Computers: []choirTelemetryComputer{},
				Activity:  []choirTelemetryActivity{},
			}
			resp, err := buildChoirDeskV4Textures("public", telem, front, nowProbe)
			if err != nil {
				probeErr = err
				return
			}
			body, probeErr = json.Marshal(resp)
		}()
		return body, probeErr
	}
}

// HandleChoirDeskOwnerTextures serves GET/HEAD /api/desk/choir/owner-textures
// behind authorizePlatformOperator with no-store caching.
func (h *Handler) HandleChoirDeskOwnerTextures(w http.ResponseWriter, r *http.Request) {
	stripClientSuppliedHeaders(r)
	w.Header().Set("Cache-Control", "no-store")
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		writeJSON(w, http.StatusMethodNotAllowed, errorResponse{Error: "method not allowed"})
		return
	}
	caller, ok := h.authorizePlatformOperator(w, r)
	if !ok {
		return
	}
	now := choirTelemetryNow().UTC()
	telem := h.collectChoirTelemetry(r.Context(), caller)
	frontCtx, cancel := context.WithTimeout(r.Context(), choirTelemetrySourceTimeout)
	front := h.probeChoirDeskFrontStats(frontCtx, now)
	cancel()
	if front.ok && front.newestStoryMin >= 0 {
		telem.Health.NewestStoryMin = front.newestStoryMin
	}
	resp, err := buildChoirDeskV4Textures(choirTelemetryTierOwner, telem, front, now)
	if err != nil {
		log.Printf("choir desk owner v4 textures failed: %v", err)
		if r.Method == http.MethodHead {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		writeJSON(w, http.StatusInternalServerError, errorResponse{Error: "choir desk owner textures unavailable"})
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	if r.Method == http.MethodHead {
		return
	}
	_ = json.NewEncoder(w).Encode(resp)
}
