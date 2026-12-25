package texturedoc

import "reflect"

// V2Spec is the vocabulary of a v2 document as plain data: the types, closed lists, bounds and rules the validator checks against. The lock
// (internal/texturedoc/v2lock) is extracted from it; it lives apart from the lock so that this package, a guest floor package, imports nothing of the desk protocol.
type V2Spec struct {
	// Structs are the wire types, by Go name (the lock reads their fields and json tags by reflection).
	Structs []reflect.Type
	// Enums are the closed vocabularies; each is the very list the validator reads.
	Enums map[string][]string
	// Quotas are the bounds: raising one is minor, lowering one major.
	Quotas map[string]float64
	// Rules are constants a change to which changes what is accepted, without being a bound: any change is major.
	Rules map[string]string
}

// v2Structs are the types of the surface, by the name the lock gives them.
var v2Structs = []any{
	DocV2{}, RootV2{}, RootAttrs{}, Para{}, Span{}, Ref{}, Claims{}, ClaimRow{}, Matrix{}, MatrixColumn{}, MatrixRow{}, MatrixCell{}, Timeline{},
	TimelineEvent{}, Scenario{}, ScenarioParam{}, ScenarioOutput{}, ExprNode{}, Clip{}, Figure{}, Changed{}, Frame{}, Transclusion{}, QuoteSpan{}, QuoteRange{},
	Chart{}, ChartSeries{}, ChartPoint{}, ChartAnnotation{}, Graph{}, GraphNode{}, GraphEdge{}, Scene{}, SceneParamOverride{}, SceneCue{},
}

// v2Enums are the closed vocabularies. Each is the list the validator reads.
var v2Enums = map[string][]string{
	"BlockKinds":     V2BlockKinds,
	"ProseKinds":     V2ProseKinds,
	"SpanKinds":      V2SpanKinds,
	"Verdicts":       V2Verdicts,
	"EventStatuses":  V2EventStatuses,
	"ExprOps":        V2ExprOps,
	"Comparators":    V2Comparators,
	"QuoteTiers":     V2QuoteTiers,
	"ChartKinds":     V4ChartKinds,
	"ChartXModes":    V4ChartXModes,
	"Tones":          V4Tones,
	"GraphLayouts":   V4GraphLayouts,
	"GraphStatuses":  V4GraphStatuses,
	"GraphEdgeKinds": V4GraphEdgeKinds,
}

// v2Quotas are the bounds: raising one is minor, lowering one major.
var v2Quotas = map[string]float64{
	"MaxDocBytes": MaxDocBytes, "MaxJSONDepth": MaxJSONDepth, "MaxFrames": MaxFrames, "MaxChanged": MaxChanged, "MaxTimelines": MaxTimelines,
	"MaxMatrices": MaxMatrices, "MaxScenarios": MaxScenarios, "MaxClaimsList": MaxClaimsList, "MaxMatrixColumns": MaxMatrixColumns,
	"MaxMatrixRows": MaxMatrixRows, "MaxClaimRows": MaxClaimRows, "MaxClaimWords": MaxClaimWords, "MaxClaimRunes": MaxClaimRunes,
	"MaxClaimRefs": MaxClaimRefs, "MaxTimelineEvents": MaxTimelineEvents, "MaxScenarioParams": MaxScenarioParams,
	"MaxScenarioOutputs": MaxScenarioOutputs, "MaxExprDepth": MaxExprDepth, "MaxExprNodes": MaxExprNodes, "MaxExprPow": MaxExprPow,
	"MaxFrameWords": MaxFrameWords, "MaxFrameRunes": MaxFrameRunes, "MaxSpans": MaxSpans, "MaxSpanRunes": MaxSpanRunes, "MaxParaRunes": MaxParaRunes,
	"MaxCaptionRunes": MaxCaptionRunes, "MaxAltRunes": MaxAltRunes, "MaxCellRunes": MaxCellRunes, "MaxLabelRunes": MaxLabelRunes,
	"MaxUnitRunes": MaxUnitRunes, "MaxNameRunes": MaxNameRunes, "MaxIDRunes": MaxIDRunes, "MaxDerivedFrom": MaxDerivedFrom,
	"MaxChangedIDs": MaxChangedIDs, "MaxClipMillis": MaxClipMillis, "MaxFingerprint": MaxFingerprint, "MaxPathRunes": MaxPathRunes,
	"MaxEventRunes": MaxEventRunes, "MaxExprMagnitude": MaxExprMagnitude,
	"MaxQuoteSegments": MaxQuoteSegments, "MaxQuoteOffset": MaxQuoteOffset,
	"MaxTransclusions": MaxTransclusions, "MaxTransclusionRunes": MaxTransclusionRunes,
	"MaxCharts": MaxCharts, "MaxGraphs": MaxGraphs, "MaxScenes": MaxScenes,
	"MaxChartSeries": MaxChartSeries, "MaxChartPoints": MaxChartPoints, "MaxChartAnnotations": MaxChartAnnotations,
	"MaxGraphNodes": MaxGraphNodes, "MaxGraphEdges": MaxGraphEdges,
	"MaxSceneFPS": MaxSceneFPS, "MaxSceneDurationFrames": MaxSceneDurationFrames, "MaxSceneCues": MaxSceneCues,
	"MaxSceneFocusIDs": MaxSceneFocusIDs, "MaxSceneSpokenRunes": MaxSceneSpokenRunes, "MaxSceneParamOverrides": MaxSceneParamOverrides,
	"MaxV4CaptionRunes": MaxV4CaptionRunes, "MaxV4LabelRunes": MaxV4LabelRunes, "MaxV4UnitRunes": MaxV4UnitRunes,
	"MaxV4AnnotationRunes": MaxV4AnnotationRunes, "MaxV4GroupRunes": MaxV4GroupRunes, "MaxV4DetailRunes": MaxV4DetailRunes, "MaxV4EdgeLabelRunes": MaxV4EdgeLabelRunes,
}

// v2Rules are the constants a change to which changes what is accepted, without being a bound: any change is major.
var v2Rules = map[string]string{
	"SchemaV2":        SchemaV2,
	"SchemaV4":        SchemaV4,
	"IDPattern":       idPattern.String(),
	"NamePattern":     namePattern.String(),
	"NumberPattern":   numberPattern.String(),
	"DigestPattern":   digestPattern.String(),
	"FingerprintRe":   fingerprintRe.String(),
	"FilesPathRe":     filesPathRe.String(),
	"NumberRounding":  "four decimals, half away from zero, shortest form",
	"ExprPow":         "repeated multiplication",
	"ExprClamp":       "min(max(x, lo), hi)",
	"ExprDivision":    "refused when the divisor's range includes zero",
	"ExprConstants":   "each carries a ref or assumption, never both",
	"ClaimsPublicRow": VerdictSupported,
}

// SpecV2 returns the vocabulary the validator checks against.
func SpecV2() V2Spec {
	spec := V2Spec{Enums: map[string][]string{}, Quotas: map[string]float64{}, Rules: map[string]string{}}
	for _, v := range v2Structs {
		spec.Structs = append(spec.Structs, reflect.TypeOf(v))
	}
	for k, v := range v2Enums {
		spec.Enums[k] = append([]string(nil), v...)
	}
	for k, v := range v2Quotas {
		spec.Quotas[k] = v
	}
	for k, v := range v2Rules {
		spec.Rules[k] = v
	}
	return spec
}
