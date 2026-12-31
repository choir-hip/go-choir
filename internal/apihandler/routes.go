package apihandler

import (
	"net/http"

	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/content"
	"github.com/yusefmosiah/go-choir/internal/desktopstate"
	"github.com/yusefmosiah/go-choir/internal/mediastate"
	"github.com/yusefmosiah/go-choir/internal/routekinds"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/textureowner"
)

// RegisterRoutes registers the canonical autoputer API route table.
// The health handler overrides the default server health handler to report
// runtime readiness.
func RegisterRoutes(s *server.Server, h *agentcore.APIHandler, texture *textureowner.Handler, api *Handler, desktop *desktopstate.Handler, contentOwner *content.Service, mediaOwner *mediastate.Handler, enableTestAPIs bool) {
	h.SetNotebook(texture)  // Texture's two notebook grants, in process
	h.SetPromptBar(texture) // the document desk's prompt-bar submit, for a chat turn addressed to it
	s.SetHealthHandler(h.HandleHealth)
	s.HandleFunc("/api/prompt-bar", texture.HandlePromptBar)
	s.HandleFunc("/api/prompt-bar/classify", texture.HandlePromptBarClassify)
	s.HandleFunc("/api/prompt-bar/submissions/", texture.HandlePromptBarSubmission)
	s.HandleFunc("/api/runs", h.HandleRunList)
	s.HandleFunc("/api/runs/", h.HandleRunResource)
	s.HandleFunc("/api/inboxes/", h.HandleInboxRecords)
	s.HandleFunc("/api/changelog", h.HandleChangelog)
	s.HandleFunc("/api/changelog/seen", h.HandleChangelog)
	s.HandleFunc("/api/precommit/", h.HandlePrecommit)
	s.HandleFunc("/api/system1/judgments", h.HandleSystem1Judgments)
	s.HandleFunc("/api/autoradio/turns", h.HandleAutoradioTurns)
	// K18 G3: one chat surface over the registered desks. All four are the
	// owner's own acts (host-sourced identity, no in-process caller); a room is
	// never carried here.
	s.HandleFunc("/api/chat/targets", h.HandleChatTargets)
	s.HandleFunc("/api/chat/turns", h.HandleChatTurns)
	s.HandleFunc("/api/chat/threads", h.HandleChatThreads)
	s.HandleFunc("/api/chat/threads/", h.HandleChatThreadRouter)
	s.HandleFunc("/api/skills", h.HandleSkills)
	s.HandleFunc("/api/skills/import", h.HandleSkillsImport)
	s.HandleFunc("/api/autoradio/programme", h.HandleAutoradioProgramme)
	s.HandleFunc("/api/autoradio/sheet", h.HandleAutoradioSheet)
	s.HandleFunc("/api/autoradio/sheet/ops", h.HandleAutoradioSheetOps)
	s.HandleFunc("/api/autoradio/sheet/stream", h.HandleAutoradioSheetStream)
	// The thin-client views of the same run sheet, and the server-side speech
	// cache (K17 S2, docs/reference/autoradio-thin-client.md).
	s.HandleFunc("/api/autoradio/thin/programme", h.HandleAutoradioThinProgramme)
	s.HandleFunc("/api/autoradio/thin/queue", h.HandleAutoradioThinQueue)
	s.HandleFunc("/api/autoradio/thin/speech/", h.HandleAutoradioThinSpeech)
	s.HandleFunc("/api/autoradio/learning", h.HandleAutoradioLearning)
	s.HandleFunc("/api/autoradio/steer", h.HandleAutoradioSteer)
	s.HandleFunc("/api/autoradio/feedback", h.HandleAutoradioFeedback)
	s.HandleFunc("/api/autoradio/reprompt", h.HandleAutoradioReprompt)
	s.HandleFunc("/api/autoradio/reprompt/exposure", h.HandleAutoradioRepromptExposure)
	s.HandleFunc("/api/autoradio/reprompt/outcome", h.HandleAutoradioRepromptOutcome)
	s.HandleFunc("/api/subcalls", h.HandleSubCalls)
	s.HandleFunc("/api/trust", h.HandleTrust)
	s.HandleFunc("/api/worldmachine/replay", h.HandleWorldMachineReplay)
	s.HandleFunc("/api/worldmachine/ci-schedule", h.HandleWorldMachineCISchedule)
	s.HandleFunc("/api/worldmachine/tree", h.HandleWorldMachineTree)
	s.HandleFunc("/api/worldmachine/beats", h.HandleWorldMachineBeats)
	s.HandleFunc("/api/worldmachine/supersede-intake", h.HandleWorldMachineSupersedeIntake)
	s.HandleFunc("/api/worldmachine/anon-aggregate-consent", h.HandleWorldMachineAnonAggregateConsent)
	s.HandleFunc("/api/captures", h.HandleCaptures)
	s.HandleFunc("/api/decisions", h.HandleDecisions)
	s.HandleFunc("/api/model-policy/", h.HandleModelPolicyRouter)
	s.HandleFunc("/api/costs", api.HandleCosts)
	api.SetSlotSource(h.InstalledSlots)
	s.HandleFunc("/api/plugins/state", api.HandlePluginsState)
	s.HandleFunc("/api/desks/state", api.HandleDesksState)
	s.HandleFunc("/api/podcast/subscriptions/refresh", routekinds.Gate("/api/podcast/subscriptions/refresh", h.HandlePodcastSubscriptionsRefresh))
	s.HandleFunc("/api/podcast/subscriptions", routekinds.Gate("/api/podcast/subscriptions", h.HandlePodcastSubscriptions))
	s.HandleFunc("/api/podcast/search", routekinds.Gate("/api/podcast/search", h.HandlePodcastSearch))
	s.HandleFunc("/api/autopaper/sources/schedules", routekinds.Gate("/api/autopaper/sources/schedules", h.HandleSourceSchedules))
	s.HandleFunc("/api/autopaper/sources/schedules/", routekinds.Gate("/api/autopaper/sources/schedules/", h.HandleSourceSchedules))
	s.HandleFunc(agentcore.OperatorRestartReceiptRoute, h.HandleOperatorRestartReceipt)
	s.HandleFunc("/api/autopaper/events", routekinds.Gate("/api/autopaper/events", h.HandleWorldEvents))
	s.HandleFunc("/api/computer-settings", h.HandleComputerSettings)
	s.HandleFunc("/api/calibration", h.HandleCalibration)
	s.HandleFunc("/api/calibration/settlements", h.HandleCalibrationSettlements)
	s.HandleFunc("/api/calibration/claims", h.HandleCalibrationClaims)
	s.HandleFunc("/api/content/items", contentOwner.HandleContentItemsRoot)
	s.HandleFunc("/api/content/", contentOwner.HandleContentRouter)
	s.HandleFunc("/api/ws", h.HandleLiveWS)
	s.HandleFunc("/api/desktop/state", desktop.HandleDesktopState)
	s.HandleFunc("/api/media/progress", mediaOwner.HandleMediaProgress)
	s.HandleFunc("/api/media/recents", mediaOwner.HandleMediaRecents)
	s.HandleFunc("/api/preferences/theme", mediaOwner.HandleThemePreference)
	s.HandleFunc("/api/preferences/", mediaOwner.HandlePreference)
	s.HandleFunc("/api/assets/", h.HandleAssets)
	s.HandleFunc("/api/packages/", h.HandlePackages)
	s.HandleFunc("/api/computers/", h.HandleComputersRouter)
	s.HandleFunc("/api/trajectories", routekinds.Gate("/api/trajectories", h.HandleTrajectoriesRoot))
	s.HandleFunc("/api/trajectories/", routekinds.Gate("/api/trajectories/", h.HandleTrajectoryDetail))
	s.HandleFunc("/api/acceptance/execution-identity", h.HandleExecutionIdentity)
	s.HandleFunc("/api/runtime/observability", h.HandleGuestObservability)
	s.HandleFunc("/api/runtime/telemetry", h.HandleGuestTelemetry)
	s.HandleFunc("/api/leases", h.HandleLeases)
	s.HandleFunc("/api/leases/", h.HandleLeaseRouter)
	s.HandleFunc("/api/disclosures", h.HandleDisclosures)
	s.HandleFunc("/api/disclosures/", h.HandleDisclosureRouter)
	s.HandleFunc("/api/runtime/obligations", h.HandleObligations)
	s.HandleFunc("/api/runtime/census", h.HandleCensus)
	s.HandleFunc("/api/runtime/isolation-selftest", h.HandleIsolationSelfTest)
	s.HandleFunc("/api/run-acceptances", h.HandleRunAcceptancesRoot)
	s.HandleFunc("/api/run-acceptances/synthesize", h.HandleRunAcceptanceSynthesize)
	s.HandleFunc("/api/run-acceptances/", h.HandleRunAcceptanceDetail)
	s.HandleFunc("/api/evals/texture-prompt", texture.HandleTexturePromptEval)
	s.HandleFunc("/internal/runtime/runs/", h.HandleInternalRuntimeRunRouter)
	s.HandleFunc("/internal/runtime/platform-update", h.HandleInternalPlatformUpdate)
	s.HandleFunc("/internal/runtime/planned-restart", h.HandleInternalPlannedRestart)
	s.HandleFunc("/internal/runtime/isolation-selftest", h.HandleInternalIsolationSelfTest)
	s.HandleFunc("/internal/runtime/hibernate/prepare", h.HandleInternalHibernatePrepare)
	s.HandleFunc("/internal/runtime/hibernate/resumed", h.HandleInternalHibernateResumed)
	s.HandleFunc("/internal/runtime/memory/cache-return", h.HandleInternalMemoryCacheReturn)
	s.HandleFunc("/internal/runtime/storage/retire-cold-pack", h.HandleInternalStorageRetireColdPack)
	s.HandleFunc("/internal/runtime/storage/retire-cold-edges", h.HandleInternalStorageRetireColdEdges)
	s.HandleFunc("/internal/self-development/restart-handoff", h.HandleSelfDevelopmentRestartHandoff)
	s.HandleFunc("/internal/texture/documents/", texture.HandleInternalTextureDocument)
	s.HandleFunc("/internal/texture/revisions/", texture.HandleInternalTextureRevision)
	// R3d: /internal/texture/proposals removed - the desk-originated
	// worker_updates channel is deleted; children report through the ledger.
	// Deployed desk-surface introspection (SR acceptance): GET-only read of
	// the composed prompt + per-role tool registry. Writes stay test-gated.
	s.HandleFunc("/api/prompts", h.HandlePromptList)
	s.HandleFunc("/api/prompts/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet || enableTestAPIs {
			h.HandlePromptRole(w, r)
			return
		}
		http.NotFound(w, r)
	})

	// Texture document/revision/history APIs.
	// All routes are dispatched from a single prefix handler that inspects
	// the URL path and method to route to the correct handler. This avoids
	// ambiguity with Go's ServeMux prefix matching.
	s.HandleFunc("/api/texture/documents", routekinds.Gate("/api/texture/documents", texture.HandleTextureDocumentsRoot))
	s.HandleFunc("/api/texture/", routekinds.Gate("/api/texture/", texture.HandleTextureRouter))
}
