package messagekinds

// The table of message kinds. One row is one message path: a (carrier,
// forecast field) pair, because the four checks differ per path (a Cast's
// p_success and its hypotheses are one message with two settlers). Rows that
// carry no number (N*) are compliant by carrying none.
//
// Every Go symbol in a row is "<repo dir>.<Name>" or "<repo dir>.<Type>.<Member>"
// (a method or a struct field), checked against the source by symbolExists.
// The four checks of a row are DERIVED from what it names, not typed:
//
//	forecast       Forecast names an existing field or const
//	other_settles  SettlerClass is host_rule, judge_service, third_party or
//	               owner_act, and Settler names an existing symbol
//	returns        Return names an existing symbol
//	trust          TrustReader names an existing symbol
//
// "Partly" in the investigation counts as no here (strict reading); the Note
// says what is partial. A row names its settler when sent (names_settler) if
// Named is a field of the carrier that holds it.

type class string

const (
	hostRule     class = "host_rule"
	judgeService class = "judge_service"
	thirdParty   class = "third_party"
	ownerAct     class = "owner_act"
	senderClass  class = "sender"
	recipient    class = "recipient"
	caller       class = "caller"
	noneClass    class = "none"
)

// settles is the set of classes that pass the second check.
var settles = map[class]bool{hostRule: true, judgeService: true, thirdParty: true, ownerAct: true}

type probe struct {
	// What names the claim of the row the probe guards.
	What string
	// Needle must occur in exactly Files, among the non-test .go files under
	// Under (a directory or one file). Empty Files: nowhere.
	Needle string
	Under  string
	Files  []string
}

type row struct {
	ID      string
	Name    string
	Covers  []string // code keys this row accounts for: intent:, request:, directive:, recordkind:, body:
	Carrier []string // symbols that define or emit the message
	// Forecast is the field or const that holds the number; empty: no number.
	Forecast string
	// Named is the carrier field in which the message names its settler when
	// sent; empty: it names none.
	Named string
	// SettlerClass is who settles the forecast today; Settler the symbol that
	// does it (or the nearest symbol, for a class that does not pass).
	SettlerClass class
	Settler      string
	// NoPossibleSettler: no party could settle it (the sender and recipient
	// are the host, or it is a classification, not a forecast of an outcome).
	// Such a row must carry no number.
	NoPossibleSettler bool
	Return            string
	TrustReader       string
	Probes            []probe
	Note              string
}

const (
	pSuccess  = "internal/types.CommitmentRecord.PSuccess"
	settleFld = "internal/types.CommitmentRecord.Settlement"
	precDist  = "internal/types.CommitmentPrecommit.Distribution"
	precRes   = "internal/types.CommitmentPrecommit.Resolver"
	rulesFn   = "internal/agentcore.Runtime.settleRulePrecommits"
)

var rows = []row{
	{
		ID: "F01", Name: "desk-to-desk Cast p_success",
		Covers:   []string{"intent:cast", "intent:delegate", "request:cast", "directive:cast", "recordkind:directive"},
		Carrier:  []string{"internal/types.RequestCast", "internal/yaegikernel.Tray.Cast", "internal/agentcore.Runtime.stateRoundPredictions"},
		Forecast: pSuccess, Named: settleFld,
		SettlerClass: judgeService, Settler: "internal/agentcore.Runtime.judgeDeskCastBatch",
		TrustReader: "internal/agentcore.Runtime.trustDeskCasts",
		Note:        "blind judge, refused for any non-system scorer or party (checkDeskCastSettler); the delegate intent's Cast rides here; the acting pack is score-free and the digest does not reach the sender desks",
	},
	{
		ID: "F02", Name: "Cast hypotheses",
		Covers:       []string{"body:Cast"},
		Carrier:      []string{"internal/types.CastHypothesis"},
		Forecast:     "internal/types.CastHypothesis.Probability",
		SettlerClass: recipient, Settler: "internal/agentcore.collectCalibration",
		Note: "settled by the recipient's own Report (Report.Settled); an independent scorer only through POST /api/calibration/settlements; no named settler field",
		Probes: []probe{{What: "nothing in Go calls the settlements endpoint but its route", Needle: "/api/calibration/settlements", Under: "internal",
			Files: []string{"internal/agentcore/calibration_api.go", "internal/apihandler/routes.go", "internal/types/calibration_digest.go"}}},
	},
	{
		ID: "F03", Name: "sub-call Cast (delegate and research child calls)",
		Covers:   []string{"body:SubCall"},
		Carrier:  []string{"internal/agentcore.buildSubCallCast"},
		Forecast: pSuccess, Named: settleFld,
		SettlerClass: judgeService, Settler: "internal/agentcore.Runtime.judgeSubCallBatch",
		TrustReader: "internal/agentcore.Runtime.trustInputs",
		Note:        "rule scorers or the blind judge; a self-score is excluded; no number when the parent states none; score never returned",
	},
	{
		ID: "F04a", Name: "management's round predictions settled by host events and rules",
		Carrier:  []string{"internal/agentcore.roundPredictionRecords"},
		Forecast: precDist, Named: precRes,
		SettlerClass: hostRule, Settler: rulesFn,
		Note: "owner_approves and approval_minutes by the owner's act, freeze_minutes and approved_within_rounds by host events; the stater is not a digest desk",
	},
	{
		ID: "F04b", Name: "management's round predictions verify_pass and judge_accepts",
		Carrier:  []string{"internal/agentcore.roundPredictionRecords"},
		Forecast: precDist, Named: precRes,
		SettlerClass: senderClass, Settler: "internal/types.SettleRuleOnVerify",
		Note: "settled by management's own Verify and by where the operation stands after management's verdict (rlm_reduce.go); the host stamps outcome_emitter on both records (roundPredictionRecords), so the trust view drops them as self_fulfilling; they are not yet read by the view at all",
		Probes: []probe{{What: "the self-settlement guard's field is named once (types.OutcomeEmitterRef) and a doc comment in internal/trust", Needle: "outcome_emitter", Under: "internal",
			Files: []string{"internal/trust/evidence.go", "internal/types/commitment_rules.go"}}},
	},
	{
		ID: "F05", Name: "Ask",
		Covers:   []string{"intent:ask", "request:ask"},
		Carrier:  []string{"internal/types.RequestAsk", "internal/yaegikernel.Tray.Ask"},
		Forecast: pSuccess, Named: settleFld,
		SettlerClass: recipient, Settler: "internal/store.Store.mechanicalResolveForReport",
		Note: "a Report or Reply from the recipient writes a mechanical resolve whose verdict is answered, which is not a score of p_success",
	},
	{
		ID: "F06", Name: "Escalate",
		Covers:   []string{"intent:escalate", "request:escalate", "directive:escalate"},
		Carrier:  []string{"internal/types.RequestEscalate", "internal/yaegikernel.Tray.Escalate"},
		Forecast: pSuccess, Named: settleFld,
		SettlerClass: noneClass,
		Note:         "the catalogue names a procedure, request.escalate.v1, that no code runs; a directive never gets a resolve",
		Probes: []probe{{What: "request.escalate.v1 is named in the catalogue and has no executor", Needle: "request.escalate.v1", Under: "internal",
			Files: []string{"internal/types/materiality_catalogue.go"}}},
	},
	{
		ID: "F07", Name: "Feed",
		Covers:   []string{"intent:feed", "request:feed", "directive:feed", "body:Disposition"},
		Carrier:  []string{"internal/types.RequestFeed", "internal/yaegikernel.Tray.Dispose"},
		Forecast: pSuccess, Named: settleFld,
		SettlerClass: noneClass,
		Note:         "no procedure in the catalogue; a directive never gets a resolve",
	},
	{
		ID: "F08", Name: "Decline",
		Covers:   []string{"intent:decline", "request:decline", "directive:decline"},
		Carrier:  []string{"internal/types.RequestDecline", "internal/yaegikernel.Tray.Dispose"},
		Forecast: pSuccess, Named: settleFld,
		SettlerClass: noneClass,
		Note:         "as Feed; management's own examples state weight 0, so a zero-weight message carries a number scored at nothing",
	},
	{
		ID: "F09a", Name: "lease request from a desk",
		Covers:   []string{"request:lease_request"},
		Carrier:  []string{"internal/types.RequestLease", "internal/lease.Service.Request"},
		Forecast: precDist, Named: precRes,
		SettlerClass: noneClass, Settler: "internal/lease.Service.end",
		Note:   "the lease package writes no resolve; Record.Uses exists but is not scored",
		Probes: []probe{{What: "the lease package writes no commitment resolve", Needle: "CommitmentResolve", Under: "internal/lease"}},
	},
	{
		ID: "F09b", Name: "host-issued lease grants (texture.search, texture.brief)",
		Carrier:  []string{"internal/lease.Service.IssueTextureSearch", "internal/lease.Service.IssueTextureBrief"},
		Forecast: "internal/types.RequestFields.PSuccess", Named: settleFld,
		SettlerClass: noneClass, NoPossibleSettler: true,
		Note: "the host states a constant p=0.9 w=0.2 to itself; sender and recipient are both the host, nobody learns from it",
	},
	{
		ID: "F10", Name: "engineering's own rule claims",
		Covers:   []string{"intent:precommit", "recordkind:precommit"},
		Carrier:  []string{"internal/agentcore.rlmCallReduction.commitEngineeringPrecommit", "internal/types.PrecommitRuleKinds"},
		Forecast: precDist, Named: precRes,
		SettlerClass: hostRule, Settler: rulesFn,
		Note: "the outcome is the sender's own act (its tests, its Freeze); the digest returns an aggregate to engineering in the digest arm only; the rule claims never reach the trust view",
	},
	{
		ID: "F11", Name: "restatement of a prediction",
		Covers:   []string{"intent:restate"},
		Carrier:  []string{"internal/agentcore.restatementRecord", "internal/agentcore.rlmCallReduction.commitRestateIntent"},
		Forecast: precDist, Named: precRes,
		SettlerClass: hostRule, Settler: rulesFn,
		Note: "as F10; off by default (SettingCalibrationE1Restate)",
	},
	{
		ID: "F12", Name: "a desk's own choir.Precommit",
		Covers:   []string{"intent:precommit", "request:precommit", "body:Precommit"},
		Carrier:  []string{"internal/yaegikernel.Tray.Precommit"},
		Forecast: precDist, Named: precRes,
		SettlerClass: recipient, Settler: "internal/agentcore.rlmCallReduction.commitActIntent",
		Note: "settled by whichever resolver desk it names, if that desk writes a resolve; how often one does was not read",
	},
	{
		ID: "F13", Name: "install review seat prediction",
		Covers:   []string{"intent:install_verdict"},
		Carrier:  []string{"internal/installreview.SeatRecord", "internal/agentcore.Runtime.reviewOutcomes"},
		Forecast: precDist, Named: precRes,
		SettlerClass: noneClass,
		TrustReader:  "internal/agentcore.Runtime.reviewOutcomes",
		Note:         "reviewOutcomes reads a seat prediction that has a resolve; no code writes that resolve (package_reputation.go says so); resolves by 30 days",
		Probes: []probe{{What: "only the trust package calls ReviewerOf", Needle: "ReviewerOf(", Under: "internal",
			Files: []string{"internal/trust/extract.go"}}},
	},
	{
		ID: "F14", Name: "final Report p_complete",
		Covers:       []string{"intent:report"},
		Carrier:      []string{"internal/agentcore.reportSelfScore"},
		Forecast:     "internal/types.SelfScoreComplete",
		SettlerClass: noneClass, Settler: "internal/agentcore.APIHandler.HandleCalibrationSettlements",
		Note: "a self-score by construction; only the unscheduled settlements endpoint can settle it",
	},
	{
		ID: "F15", Name: "Texture write pSupported",
		Carrier:      []string{"internal/types.CitationCheck"},
		Forecast:     "internal/types.CitationCheck.SelfP",
		SettlerClass: judgeService, Settler: "internal/agentcore.Runtime.askJevForSupport",
		Note: "the support judge is a model and a third party; no named settler field; Texture is not a digest desk",
	},
	{
		ID: "F16", Name: "claim posted to /api/precommit",
		Covers:   []string{"body:Calibration"},
		Carrier:  []string{"internal/calibration.NewClaimRecord"},
		Forecast: "internal/calibration.ClaimRequest.P", Named: precRes,
		SettlerClass: senderClass, Settler: "internal/calibration.NewSettlementRecord",
		Note: "the claimant settles unless the caller types another scorer name; the claimant reads its own calibration (partly)",
	},
	{
		ID: "F17", Name: "radio p_heard",
		Carrier:  []string{"internal/calibration.NewAutoradioForecast"},
		Forecast: "internal/calibration.AutoradioForecastInput.P", Named: precRes,
		SettlerClass: ownerAct, Settler: "internal/agentcore.liveSheet.settleEnded",
		Return: "internal/agentcore.programmeInput.countsRows",
		Note:   "settled by the listener's act only; a desk-caused ending is a no-verdict record; trust does not read it",
	},
	{
		ID: "F18", Name: "prompt-bar route",
		Covers:   []string{"body:Action"},
		Carrier:  []string{"internal/agentcore.Runtime.freezeRoute"},
		Forecast: precDist, Named: precRes,
		SettlerClass: noneClass,
		Note:         "a host model's judgment of what the owner wants; no code writes its resolve",
		Probes: []probe{{What: "the route and disclosure records write no resolve", Needle: "CommitmentResolve", Under: "internal/agentcore/prompt_router.go"},
			{What: "the route and disclosure records write no resolve", Needle: "CommitmentResolve", Under: "internal/agentcore/disclosure_gate.go"}},
	},
	{
		ID: "F19", Name: "disclosure gate distribution",
		Carrier:  []string{"internal/agentcore.Runtime.recordDisclosurePrecommit"},
		Forecast: precDist, Named: precRes,
		SettlerClass: noneClass,
		Note:         "Resolver is system:disclosure; no code writes its resolve",
	},
	{
		ID: "F20", Name: "op-ed gate per-question distribution",
		Covers:       []string{"body:Oped"},
		Carrier:      []string{"internal/agentcore.Runtime.gateOne", "internal/types.OpedQuestionDistribution"},
		Forecast:     "internal/types.OpedQuestionDistribution.Distribution",
		SettlerClass: noneClass, NoPossibleSettler: true,
		Note: "a classification of a text used in the gate decision, not a forecast of an outcome the sender's next decision depends on; not on the page's list of 19",
	},

	// Messages that carry no number: compliant by carrying none.
	{ID: "N1", Name: "Report (progress, final)", Covers: []string{"recordkind:report", "body:Report"}, Carrier: []string{"internal/yaegikernel.Tray.Report"},
		Note: "settles hypotheses through Report.Settled; its only number is F14"},
	{ID: "N2", Name: "Reply", Covers: []string{"intent:reply"}, Carrier: []string{"internal/yaegikernel.Tray.Reply"},
		Note: "a report that triggers F05's mechanical resolve"},
	{ID: "N3", Name: "Resolve", Covers: []string{"intent:resolve", "recordkind:resolve", "body:Resolve"}, Carrier: []string{"internal/yaegikernel.Tray.Resolve"},
		Note: "the settlement record itself"},
	{ID: "N4", Name: "Disagreement", Covers: []string{"intent:disagreement", "recordkind:disagreement", "body:Disagreement"}, Carrier: []string{"internal/yaegikernel.Tray.Disagreement"}},
	{ID: "N5", Name: "Retract", Covers: []string{"intent:cancel", "directive:retract"}, Carrier: []string{"internal/yaegikernel.Tray.Cancel"}},
	{ID: "N6", Name: "platform notices", Covers: []string{"directive:notice", "body:Directive"}, Carrier: []string{"internal/types.NewCastAfterCloseNotice"},
		Note: "host only; no cell can stage one"},
	{ID: "N7", Name: "capture arrival", Covers: []string{"body:Captures"}, Carrier: []string{"internal/types.CommitmentCaptures"}},
	{ID: "N8", Name: "management task records", Covers: []string{"intent:cancel_task", "intent:task_done", "body:TaskOutcome"}, Carrier: []string{"internal/types.CommitmentTaskOutcome"},
		Note: "host-minted from the task inbox; carries no number"},
	{ID: "N9", Name: "job start, stop and end", Covers: []string{"intent:job", "body:Job"}, Carrier: []string{"internal/types.CommitmentJob"}},
	{ID: "N10", Name: "support records", Covers: []string{"body:Support"}, Carrier: []string{"internal/types.CommitmentSupport"},
		Note: "carry a copy of F15's SelfP; not a separate forecast"},
	{ID: "N11", Name: "op-ed arrival, wake and gate_unavailable records", Covers: []string{"body:Oped"}, Carrier: []string{"internal/types.CommitmentOped"},
		Note: "the verdict's distribution is F20"},
	{ID: "N12", Name: "changelog event", Covers: []string{"body:Changelog"}, Carrier: []string{"internal/types.CommitmentChangelog"}},
	{ID: "N0", Name: "operational intents that are not messages",
		Covers:  []string{"intent:complete", "intent:freeze", "intent:verify", "intent:shot_verdict", "intent:cancel_assignment", "intent:texture_turn", "intent:object_put", "intent:object_retract"},
		Carrier: []string{"internal/yaegikernel.IntentComplete"},
		Note:    "they change a lifecycle or an object and address no one; staged by the same tray"},
}

// pinned is the ratchet: the failures that are known today, by row. The test
// passes with exactly this list. A row that stops failing a listed check must
// have the entry removed in the same change (the test fails if it is left); a
// new failure not listed here fails the test. Failure names: forecast,
// other_settles, returns, trust, names_settler, no_settler_has_number.
var pinned = map[string][]string{
	"F01":  {"returns"},
	"F02":  {"other_settles", "returns", "trust", "names_settler"},
	"F03":  {"returns"},
	"F04a": {"returns", "trust"},
	"F04b": {"other_settles", "returns", "trust"},
	"F05":  {"other_settles", "returns", "trust"},
	"F06":  {"other_settles", "returns", "trust"},
	"F07":  {"other_settles", "returns", "trust"},
	"F08":  {"other_settles", "returns", "trust"},
	"F09a": {"other_settles", "returns", "trust"},
	"F09b": {"no_settler_has_number"},
	"F10":  {"returns", "trust"},
	"F11":  {"returns", "trust"},
	"F12":  {"other_settles", "returns", "trust"},
	"F13":  {"other_settles", "returns"},
	"F14":  {"other_settles", "returns", "trust", "names_settler"},
	"F15":  {"returns", "trust", "names_settler"},
	"F16":  {"other_settles", "returns", "trust"},
	"F17":  {"trust"},
	"F18":  {"other_settles", "returns", "trust"},
	"F19":  {"other_settles", "returns", "trust"},
	"F20":  {"no_settler_has_number"},
}
