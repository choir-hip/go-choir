package types

import "sort"

// EventRetention is the decision made for every runtime event kind about
// what retirement may do to its stored lines (docs/design/
// retention-as-tape-operations-2026-12-08.md). The retire groups of the store
// (internal/store/telemetry_retire.go) may name only kinds this table marks
// RetentionRetired, and a test fails when an EventKind constant has no entry,
// so a new kind, above all a new learning kind, cannot ship without someone
// deciding whether anything may ever delete it.
//
// Retention is a tape operation: the retire op names a recorded time slice,
// and replay applies it at the same position. The rows stay on the sealed
// tape; only the working-store copy goes. A rule that has run cannot put the
// rows back into the store.
type EventRetention string

const (
	// RetentionRetired: a retire group removes the kind's lines after the
	// window the group names. Only per-step trace lines are in this class.
	RetentionRetired EventRetention = "retired"
	// RetentionLearning: the line is, or could become, evidence for a do-say
	// score or for the trust state (an act, an authority record, a
	// provenance record, a judgment). Never retired.
	RetentionLearning EventRetention = "learning"
	// RetentionProduct: an owner act or product state a reader or a replay
	// still follows. Never retired by this table's rules.
	RetentionProduct EventRetention = "product"
	// RetentionDeferred: no rule yet because a reader of the kind cannot be
	// bounded in age, or the volume is unmeasured. A later decision, made
	// with a reader audit and a composition reading, moves it.
	RetentionDeferred EventRetention = "deferred"
)

// EventRetentionDecision is one kind's class and the reason, in words.
type EventRetentionDecision struct {
	Class  EventRetention
	Reason string
}

const (
	reasonTraceLine  = "a per-step trace line the owner ruled loss-tolerant (durability batched); no reader after the window but the on-demand trace tools and a run acceptance, which keep_cited protects"
	reasonLifecycle  = "run lifecycle line: read by the trace tools, the search run summary and the run events API at any age; no bound on the reader"
	reasonCanonical  = "Texture canonical-revision or decision event: the outcome of a revision attempt, evidence for a revision's score"
	reasonOwnerAct   = "an owner act or product state followed by a reader or a replay"
	reasonAuthority  = "an authority or receipt record: recorded before the effect it names"
	reasonJudgment   = "a judged or paid fact the tape must hold and the learning engine may read"
	reasonProvenance = "provenance of a served model or search: read for as long as the document lives"
	reasonUnmeasured = "an operational signal read by the monitor windows; rare, so its bytes are unmeasured and no rule is earned"
)

var eventRetention = map[EventKind]EventRetentionDecision{
	// Retired: the trace lines retired before 2026-12-08 (tool.invoked,
	// tool.result, desk.cell, desk.egress, loop.progress and the Texture
	// progress copy). K7 R1 added none: loop.delta, loop.retry and the two
	// compaction lines are deferred below, each with its reader named.
	EventRunProgress:                  {RetentionRetired, "phaseless lines have no reader; phased lines feed the cost page's newest-10,000 window"},
	EventToolInvoked:                  {RetentionRetired, "never appended since journal cut R3; old lines have no reader"},
	EventToolResult:                   {RetentionRetired, "an owner-decided exception (2026-10-31: keep the cited ones past seven days): read as evidence by run acceptance and the Texture workflow verifier within the session; keep_cited keeps every line an acceptance cites"},
	EventDeskCell:                     {RetentionRetired, reasonTraceLine},
	EventDeskEgress:                   {RetentionRetired, reasonTraceLine},
	EventTextureAgentRevisionProgress: {RetentionRetired, "never appended since the journal cut; the live Texture stream reads the bus"},

	// Deferred: no reader bound, or no volume measured.
	EventRunDelta:               {RetentionDeferred, "counted in a re-warmed run's compaction summary (agentcore/run_memory.go:1317) with no age bound; its volume on the paper is unmeasured, so there is no measured gain to weigh"},
	EventRunRetry:               {RetentionDeferred, "read by a re-warmed passivated run's compaction summary (agentcore/run_memory.go) at any age"},
	EventRunCompactionStarted:   {RetentionDeferred, "read by a re-warmed passivated run's compaction summary at any age"},
	EventRunCompactionCompleted: {RetentionDeferred, "cited by a stored run acceptance, which is re-synthesised from the trajectory's events (agentcore/run_acceptance.go): a retired line would drop out of the next synthesis"},
	EventRunSubmitted:           {RetentionDeferred, reasonLifecycle},
	EventRunStarted:             {RetentionDeferred, reasonLifecycle},
	EventRunCompleted:           {RetentionDeferred, reasonLifecycle},
	EventRunFailed:              {RetentionDeferred, reasonLifecycle},
	EventRunBlocked:             {RetentionDeferred, reasonLifecycle},
	EventRunCancelled:           {RetentionDeferred, reasonLifecycle},
	EventRunPassivated:          {RetentionDeferred, reasonLifecycle},
	EventRuntimeHealth:          {RetentionDeferred, reasonUnmeasured},
	EventRuntimeDegraded:        {RetentionDeferred, reasonUnmeasured},

	// Learning: evidence for a do-say score, or trust state.
	EventModelServed:                    {RetentionLearning, reasonProvenance},
	EventDeskCellSummary:                {RetentionLearning, "a run's cell failure-class counts, evidence for desk learning; counts only, one small line per run"},
	EventSearchServed:                   {RetentionLearning, reasonProvenance},
	EventSystem1Judgment:                {RetentionLearning, reasonJudgment},
	EventDisclosure:                     {RetentionLearning, reasonAuthority},
	EventTrustBreaker:                   {RetentionLearning, "the authority a class stays gated on across a restart: trust state"},
	EventStoryRelation:                  {RetentionLearning, "the authority for a public graph edge"},
	EventStoryEntities:                  {RetentionLearning, "the authority for public graph entity rows"},
	EventCalibrationRead:                {RetentionLearning, "a read mark of the calibration experiment"},
	EventTextureSearchQueried:           {RetentionLearning, "the custody audit of a lease-bound read of a private document"},
	EventTextureAgentRevisionStarted:    {RetentionLearning, reasonCanonical},
	EventTextureAgentRevisionCompleted:  {RetentionLearning, reasonCanonical},
	EventTextureAgentRevisionFailed:     {RetentionLearning, reasonCanonical},
	EventTextureDocumentRevisionCreated: {RetentionLearning, reasonCanonical},
	EventTextureDecisionRecorded:        {RetentionLearning, reasonCanonical},
	EventEmailDraftApprovalRecorded:     {RetentionLearning, reasonAuthority},
	EventEmailDraftBlocked:              {RetentionLearning, reasonAuthority},
	EventEmailDraftSent:                 {RetentionLearning, reasonAuthority},
	EventPlatformComputerModelPolicy:    {RetentionLearning, reasonAuthority},
	EventPlatformComputerSchedule:       {RetentionLearning, reasonAuthority},
	EventPlatformComputerRestart:        {RetentionLearning, reasonAuthority},

	// Product: owner acts and product state.
	EventChannelMessage:                {RetentionProduct, "inter-agent coordination record; the channel readers list it"},
	EventBrowserSessionCreated:         {RetentionProduct, reasonOwnerAct},
	EventBrowserSessionClosed:          {RetentionProduct, reasonOwnerAct},
	EventBrowserNavigationCompleted:    {RetentionProduct, reasonOwnerAct},
	EventBrowserNavigationFailed:       {RetentionProduct, reasonOwnerAct},
	EventBrowserControlCompleted:       {RetentionProduct, reasonOwnerAct},
	EventBrowserControlFailed:          {RetentionProduct, reasonOwnerAct},
	EventDesktopDriverLeaseUpdated:     {RetentionProduct, reasonOwnerAct},
	EventDesktopAppInstancesUpdated:    {RetentionProduct, reasonOwnerAct},
	EventDesktopWindowPlacementUpdated: {RetentionProduct, reasonOwnerAct},
	EventContentItemCreated:            {RetentionProduct, reasonOwnerAct},
	EventMediaProgressUpdated:          {RetentionProduct, reasonOwnerAct},
	EventMediaRecentUpdated:            {RetentionProduct, reasonOwnerAct},
	EventThemeUpdated:                  {RetentionProduct, reasonOwnerAct},
	EventSettingUpdated:                {RetentionProduct, reasonOwnerAct},
	EventFileChanged:                   {RetentionProduct, reasonOwnerAct},
}

// RetentionOf returns the kind's decision. A kind the table does not name is
// RetentionDeferred, so an unknown or mistyped kind can never be retired.
func RetentionOf(k EventKind) EventRetentionDecision {
	if d, ok := eventRetention[k]; ok {
		return d
	}
	return EventRetentionDecision{Class: RetentionDeferred, Reason: "no decision recorded"}
}

// EventKindsRetainedAs returns every kind the table puts in the class, sorted.
func EventKindsRetainedAs(class EventRetention) []EventKind {
	var kinds []EventKind
	for k, d := range eventRetention {
		if d.Class == class {
			kinds = append(kinds, k)
		}
	}
	sort.Slice(kinds, func(i, j int) bool { return kinds[i] < kinds[j] })
	return kinds
}
