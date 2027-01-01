package agentcore

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/notebook"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// PersonalizationSurface records how one per-person personalization or learning
// kind on a user's computer is exposed to the owner as readable text and edited
// or cleared by the owner.
type PersonalizationSurface struct {
	Kind            string
	Scope           string // "object_kind", "edge_kind", or "commitment_record_kind"
	ReadableSurface string
	EditableVia     string
	LocalOnly       bool
}

// PersonalizationSurfaces returns the canonical inventory of every per-person
// personalization and learning kind stored on a user's computer.
func PersonalizationSurfaces() []PersonalizationSurface {
	return []PersonalizationSurface{
		// --- VM object kinds carrying user personalization / local text ---
		{
			Kind:            "choir.texture_document",
			Scope:           "object_kind",
			ReadableSurface: "GET /api/texture/documents and GET /api/autoradio/learning (notebook.readable_text)",
			EditableVia:     "PUT/POST /api/texture/documents and /api/texture/revisions (OwnerEdits: true; My notebook plain Markdown)",
			LocalOnly:       true,
		},
		{
			Kind:            "choir.texture_revision",
			Scope:           "object_kind",
			ReadableSurface: "GET /api/texture/revisions and GET /api/autoradio/learning (notebook.readable_text)",
			EditableVia:     "POST /api/texture/revisions (OwnerEdits: true; direct owner edits strike DJ lines)",
			LocalOnly:       true,
		},
		{
			Kind:            "choir.commitment_record",
			Scope:           "object_kind",
			ReadableSurface: "GET /api/autoradio/learning (scorecard, rows, notebook.readable_text), GET /api/autoradio/sheet, GET /api/worldmachine/anon-aggregate-consent",
			EditableVia:     "Owner edits to My notebook (strikes lessons), POST /api/autoradio/steer, POST /api/autoradio/sheet/ops, POST/DELETE /api/worldmachine/anon-aggregate-consent",
			LocalOnly:       true,
		},
		{
			Kind:            "choir.computer_setting",
			Scope:           "object_kind",
			ReadableSurface: "GET /api/computer-settings",
			EditableVia:     "PUT /api/computer-settings",
			LocalOnly:       true,
		},
		{
			Kind:            "choir.podcast_subscription",
			Scope:           "object_kind",
			ReadableSurface: "GET /api/podcast/subscriptions",
			EditableVia:     "POST/DELETE /api/podcast/subscriptions",
			LocalOnly:       true,
		},
		{
			Kind:            "choir.source_schedule",
			Scope:           "object_kind",
			ReadableSurface: "GET /api/autopaper/sources/schedules",
			EditableVia:     "POST/PUT/DELETE /api/autopaper/sources/schedules (OwnerEdits: true)",
			LocalOnly:       true,
		},

		// --- VM edge kinds carrying per-person preferences / UI state ---
		{
			Kind:            "user_preference",
			Scope:           "edge_kind",
			ReadableSurface: "GET /api/preferences/{key} and GET /api/preferences/theme",
			EditableVia:     "PUT /api/preferences/{key} and PUT /api/preferences/theme",
			LocalOnly:       true,
		},
		{
			Kind:            "media_progress",
			Scope:           "edge_kind",
			ReadableSurface: "GET /api/media/progress",
			EditableVia:     "PUT /api/media/progress",
			LocalOnly:       true,
		},
		{
			Kind:            "media_recent",
			Scope:           "edge_kind",
			ReadableSurface: "GET /api/media/recents",
			EditableVia:     "POST/DELETE /api/media/recents",
			LocalOnly:       true,
		},
		{
			Kind:            "desktop_state",
			Scope:           "edge_kind",
			ReadableSurface: "GET /api/desktop/state",
			EditableVia:     "PUT /api/desktop/state",
			LocalOnly:       true,
		},
		{
			Kind:            "desktop_workspace",
			Scope:           "edge_kind",
			ReadableSurface: "GET /api/desktop/state",
			EditableVia:     "PUT /api/desktop/state",
			LocalOnly:       true,
		},
		{
			Kind:            "window_placement",
			Scope:           "edge_kind",
			ReadableSurface: "GET /api/desktop/state",
			EditableVia:     "PUT /api/desktop/state",
			LocalOnly:       true,
		},

		// --- All 18 autoradio.* per-listener learning/personalization record kinds ---
		{
			Kind:            "autoradio.turn",
			Scope:           "commitment_record_kind",
			ReadableSurface: "POST /api/autoradio/turns transcript and My notebook spoken steering quotes (GET /api/autoradio/learning)",
			EditableVia:     "Owner edits to My notebook (## What you asked for)",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.request",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (notebook.inputs stretch receipts)",
			EditableVia:     "Owner controls via My notebook archive/edit and run sheet ops",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.forecast",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (scorecard and rows)",
			EditableVia:     "Owner edits/strikes on My notebook lines that caused forecasts",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.settlement",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (scorecard and rows[].outcome/brier)",
			EditableVia:     "Derived mechanically from owner's own run sheet ops; striking a lesson retires its cites",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.stretch_start",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (notebook.inputs)",
			EditableVia:     "Owner edits/archives My notebook to control future stretch inputs",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.segment",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (rows[].title) and GET /api/autoradio/sheet",
			EditableVia:     "POST /api/autoradio/sheet/ops (skip/move/remove)",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.stretch",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (rows[].stretch_id and notebook.inputs)",
			EditableVia:     "Owner controls via run sheet ops and My notebook",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.air",
			Scope:           "commitment_record_kind",
			ReadableSurface: "Reserved (design 12.2, superseded by autoradio.sheet_op; surfaced in GET /api/autoradio/learning rows[].op)",
			EditableVia:     "POST /api/autoradio/sheet/ops",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.conflict",
			Scope:           "commitment_record_kind",
			ReadableSurface: "Reserved (design 12.2, surfaced via My notebook and GET /api/autoradio/learning)",
			EditableVia:     "Owner edits directly in My notebook (plain Markdown)",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.lesson",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (notebook.lines, notebook.retired, notebook.readable_text) and My notebook Markdown",
			EditableVia:     "Owner edits or deletes any [L#]/[T#] line in My notebook to strike or reword it",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.strike",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (notebook.struck, notebook.readable_text)",
			EditableVia:     "Owner edits in My notebook",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.clear",
			Scope:           "commitment_record_kind",
			ReadableSurface: "Reserved (design 12.2; owner-clear event for listener learning state)",
			EditableVia:     "Owner archive/edit of My notebook",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.note",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (notebook.steering, notebook.readable_text) and My notebook (## Recent steering / ## What you asked for)",
			EditableVia:     "POST /api/autoradio/steer and owner edits in My notebook",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.sheet_op",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/sheet and GET /api/autoradio/learning (rows[].op)",
			EditableVia:     "POST /api/autoradio/sheet/ops",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.sheet_snapshot",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/sheet",
			EditableVia:     "POST /api/autoradio/sheet/ops",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.no_verdict",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (scorecard.no_verdict_reasons and rows[].no_verdict_reason)",
			EditableVia:     "Owner controls via run sheet ops and My notebook",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.notebook_patch",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (notebook.patches)",
			EditableVia:     "Owner edits/archives My notebook (every patch is transparent and reversible via revisions)",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.listener_feedback",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (notebook.readable_text \"How you listen\" and listen_summary)",
			EditableVia:     "Owner edits or strikes the notebook lines the desk writes from it; POST /api/autoradio/steer for taps",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.reprompt_forecast",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (reprompt.recent, scorecard and rows) and GET /api/autoradio/reprompt",
			EditableVia:     "Owner edits My notebook (## How I ask); POST /api/autoradio/reprompt/exposure after a shown candidate",
			LocalOnly:       true,
		},
		{
			Kind:            "autoradio.reprompt_outcome",
			Scope:           "commitment_record_kind",
			ReadableSurface: "GET /api/autoradio/learning (reprompt.lines, reprompt.recent, reprompt.accepted/brier)",
			EditableVia:     "Owner's observed act settled by POST /api/autoradio/reprompt/outcome; owner edits My notebook (## How I ask)",
			LocalOnly:       true,
		},
	}
}

// K9 Station WM8: "No Hidden Dossiers on Humans" registry invariant test.
//
// Verifies that:
//  1. Every per-person personalization/learning record kind in
//     PersonalizationSurfaces() exists in objectgraph.DefaultRegistry() or
//     types.AutoradioRecordKinds, is local-only, and documents both an
//     owner-readable text surface and an owner edit/clear path.
//  2. Every autoradio.* kind in types.AutoradioRecordKinds is accounted for in
//     PersonalizationSurfaces() (no undocumented listener-tracking kind).
//  3. Every object kind and edge kind registered in objectgraph.DefaultRegistry()
//     is explicitly accounted for either in PersonalizationSurfaces() OR in the
//     closed audited set of non-personalization system/corpus kinds — so no new
//     hidden human-tracking dossier kind can be added to the registry silently.
//  4. On a live runtime, GET /api/autoradio/learning projects the owner's local
//     notebook and steering notes into readable, intelligible plain text
//     (notebook.readable_text) that reflects owner edits immediately.
func TestPersonalizationRegistryNoHiddenDossiers(t *testing.T) {
	reg := objectgraph.DefaultRegistry()

	allObjKinds := make(map[string]objectgraph.KindRegistration)
	for _, k := range reg.AllKinds() {
		allObjKinds[string(k.Kind)] = k
	}
	allEdgeKinds := make(map[string]objectgraph.EdgeRegistration)
	for _, e := range reg.AllEdges() {
		allEdgeKinds[string(e.Kind)] = e
	}
	allAutoradioKinds := make(map[string]types.AutoradioRecordKind)
	for _, ak := range types.AutoradioRecordKinds {
		allAutoradioKinds[ak.Kind] = ak
	}

	persObj := make(map[string]PersonalizationSurface)
	persEdge := make(map[string]PersonalizationSurface)
	persAutoradio := make(map[string]PersonalizationSurface)

	for _, s := range PersonalizationSurfaces() {
		if strings.TrimSpace(s.Kind) == "" {
			t.Fatalf("empty personalization surface kind: %+v", s)
		}
		if strings.TrimSpace(s.ReadableSurface) == "" {
			t.Errorf("personalization kind %q missing ReadableSurface", s.Kind)
		}
		if strings.TrimSpace(s.EditableVia) == "" {
			t.Errorf("personalization kind %q missing EditableVia", s.Kind)
		}
		if !s.LocalOnly {
			t.Errorf("personalization kind %q must stay LocalOnly (no remote human dossiers)", s.Kind)
		}
		switch s.Scope {
		case "object_kind":
			if _, ok := allObjKinds[s.Kind]; !ok {
				t.Errorf("PersonalizationSurfaces lists unknown object kind %q", s.Kind)
			}
			persObj[s.Kind] = s
		case "edge_kind":
			if _, ok := allEdgeKinds[s.Kind]; !ok {
				t.Errorf("PersonalizationSurfaces lists unknown edge kind %q", s.Kind)
			}
			persEdge[s.Kind] = s
		case "commitment_record_kind":
			if _, ok := allAutoradioKinds[s.Kind]; !ok {
				t.Errorf("PersonalizationSurfaces lists unknown commitment_record_kind %q", s.Kind)
			}
			persAutoradio[s.Kind] = s
		default:
			t.Errorf("personalization kind %q has unknown scope %q", s.Kind, s.Scope)
		}
	}

	// Every autoradio.* record kind MUST be accounted for in PersonalizationSurfaces.
	for kind := range allAutoradioKinds {
		if _, ok := persAutoradio[kind]; !ok {
			t.Errorf("autoradio record kind %q is not accounted for in PersonalizationSurfaces (possible hidden listener dossier)", kind)
		}
	}

	// Closed audited set of non-personalization object kinds (system/runtime,
	// engineering, world-machine commons, and public Autopaper corpus).
	nonPersonalizationObjectKinds := map[string]bool{
		// Source graph, captures, media
		"choir.source_entity":    true,
		"choir.source_ref":       true,
		"choir.web_capture":      true,
		"choir.attribution":      true,
		"choir.attribution_node": true,
		"choir.media_item":       true,
		"choir.audio_recording":  true,
		"choir.transcript":       true,
		// VM runtime / audited computer infrastructure
		"choir.agent":                        true,
		"choir.run":                          true,
		"choir.event":                        true,
		"choir.channel_message":              true,
		"choir.inbox_delivery":               true,
		"choir.run_memory_entry":             true,
		"choir.trajectory":                   true,
		"choir.work_item":                    true,
		"choir.run_acceptance":               true,
		"choir.run_continuation":             true,
		"choir.texture_decision":             true,
		"choir.agent_evidence":               true,
		"choir.content_item":                 true,
		"choir.browser_session":              true,
		"choir.desktop_session":              true,
		"choir.desktop_app_instance":         true,
		"choir.worker_update":                true,
		"choir.coagent_mailbox":              true,
		"choir.platform_poll":                true,
		"choir.engineering_lineage":          true,
		"choir.texture_root":                 true,
		"choir.rebase_notice_claim":          true,
		"choir.capture_label":                true,
		"choir.capture_label_override":       true,
		"choir.world_event":                  true,
		"choir.event_membership":             true,
		"choir.desk_package_event":           true,
		"choir.lease":                        true,
		"choir.decision_record":              true,
		"choir.system_prompt":                true,
		"choir.package_install":              true,
		"choir.package_install_pending":      true,
		"choir.release_" + "adoption":        true, // legacy pre-MA2.4 kind kept in registry.go until tapes convert
		"choir.file":                         true,
		"choir.file_path":                    true,
		string(objectgraph.KindStreamSeqLease): true,
		"choir.actor_wake_outbox":            true,
		"choir.capture_disposition":          true,
		"choir.citation_check":               true,
		"choir.wm_entity":                    true,
		"choir.wm_source":                    true,
		"choir.wm_event":                     true,
		"choir.wm_backing":                   true,
		"choir.wm_citation":                  true,
		"choir.wm_settlement":                true,
		"choir.wm_ci_schedule":               true,
		"choir.conversation_head":            true,
		"choir.invocation_head":              true,
		"choir.inbox_command":                true,
		"choir.inbox_cursor":                 true,
		"choir.inbox_head":                   true,
		"choir.lifecycle_cancel_intent":      true,
		"choir.lifecycle_command":            true,
		"choir.lifecycle_event":              true,
		"choir.lifecycle_sequence":           true,
		"choir.management_task":              true,
		"choir.migration_marker":             true,
		"choir.scheduler_sequence":           true,
		"choir.story_library_head":           true,
		"choir.story_index":                  true,
		"choir.support_verdict":              true,
		"choir.co_super_assignment":          true,
		"choir.co_super_assignment_report":   true,
		"choir.co_super_subject_candidate":   true,
		"choir.co_super_capability_claim":    true,
		"choir.co_super_capsule_claim":       true,
		"choir.co_super_slot":                true,
		"choir.co_super_run_claim":           true,
		// Corpusd publication & public corpus layer
		"choir.subject":                     true,
		"choir.publication":                 true,
		"choir.publication_version":         true,
		"choir.publication_proposal":        true,
		"choir.oped_verdict":                true,
		"choir.changelog_notice":            true,
		"choir.page_render_record":          true,
		"choir.wm_anon_aggregate":           true,
		"choir.public_route":                true,
		"choir.artifact_manifest":           true,
		"choir.artifact_blob":               true,
		"choir.provenance_entity":           true,
		"choir.provenance_activity":         true,
		"choir.provenance_agent":            true,
		"choir.consent_record":              true,
		"choir.review_record":               true,
		"choir.retrieval_source":            true,
		"choir.retrieval_span":              true,
		"choir.retrieval_manifest":          true,
		"choir.publication_source_entity":   true,
		"choir.publication_transclusion":    true,
		"choir.publication_policy":          true,
		"choir.verifier_attestation":        true,
		"choir.publication_resolved_blocks": true,
		"choir.publication_check":           true,
		"choir.support_judgement":           true,
		"choir.entity":                      true,
		"choir.entity_review":               true,
		"choir.entity_stopword":             true,
		"choir.podcast_episode":             true,
		"choir.podcast_transcript":          true,
		"choir.podcast_feed":                true,
		"choir.podcast_index":               true,
		"choir.podcast_clip":                true,
		"choir.take":                        true,
		"choir.take_audio":                  true,
		"choir.take_outcome":                true,
		"choir.take_report":                 true,
		"choir.take_block":                  true,
		"choir.event_projection":            true,
		"choir.event_claim":                 true,
		"choir.software_release":            true,
		"choir.package_release":             true,
		"choir.release_listing":             true,
		"choir.package_force_request":       true,
		// Automated Media Team distribution desk: operational Store B records
		// (drafts, owner-act approval receipts, externally ingested metric
		// readings, settled forecast lessons). They model editorial operations,
		// not anyone's person or preferences.
		"choir.distribution_draft":    true,
		"choir.distribution_approval": true,
		"choir.image_forecast":        true,
		"choir.distribution_metric":   true,
		"choir.distribution_lesson":   true,
		// Public global Autopaper Front edition committed by Paper in Store B
		// (strictly reader-isolated; zero user preferences or dossiers).
		"choir.front_edition": true,
		// Scoped immutable desk method source revisions and CAS heads (R1b).
		// System/desk code artifacts, not user personalization dossiers.
		"choir.desk_method":      true,
		"choir.desk_method_head": true,
	}

	nonPersonalizationEdgeKinds := map[string]bool{
		"cites":                           true,
		"captured_from":                   true,
		"derived_from":                    true,
		"has_media":                       true,
		"has_transcript":                  true,
		"contains":                        true,
		"references":                      true,
		"has_version":                     true,
		"supersedes":                      true,
		"derived_from_proposal":           true,
		"routes_to":                       true,
		"has_manifest":                    true,
		"contains_blob":                   true,
		"owns":                            true,
		"has_agent":                       true,
		"document_revision":               true,
		"revision_parent":                 true,
		"run_agent":                       true,
		"run_trajectory":                  true,
		"run_parent":                      true,
		"event_run":                       true,
		"message_from_run":                true,
		"message_to_run":                  true,
		"work_item_trajectory":            true,
		"work_item_assigned_agent":        true,
		"acceptance_run":                  true,
		"acceptance_trajectory":           true,
		"continuation_from_run":           true,
		"continuation_to_run":             true,
		"decision_document":               true,
		"decision_run":                    true,
		"evidence_agent":                  true,
		"subscription_content":            true,
		"browser_session_run":             true,
		"package_source_computer":         true,
		"adoption_package":                true,
		"adoption_target_computer":        true,
		"session_desktop":                 true,
		"app_instance_desktop":            true,
		"was_derived_from":                true,
		"was_generated_by":                true,
		"was_associated_with":             true,
		"generated":                       true,
		"attested":                        true,
		"attests_to":                      true,
		"granted_consent":                 true,
		"consent_for":                     true,
		"authored_review":                 true,
		"reviews":                         true,
		"contains_span":                   true,
		"has_retrieval_manifest":          true,
		"has_retrieval_source":            true,
		"references_entity":               true,
		"transcludes":                     true,
		"transcludes_from":                true,
		"has_policy":                      true,
		"has_resolved_blocks":             true,
		"is_version_of":                   true,
		"cites_capture":                   true,
		"relayed_by":                      true,
		"published_by":                    true,
		"related_story":                   true,
		string(objectgraph.EdgeReliesOn):  true,
		"mentions_entity":                 true,
		"in_event":                        true,
		"co_super_assignment_trajectory":  true,
		"co_super_assignment_parent":      true,
		"co_super_assignment_parent_run":  true,
		"co_super_assignment_parent_work": true,
		"co_super_assignment_agent":       true,
		"co_super_assignment_work":        true,
		"co_super_assignment_run":         true,
		"co_super_report_assignment":      true,
		"co_super_report_candidate":       true,
		"commitment_record_packet":        true,
		"wm_mentions":                     true,
		"wm_joins":                        true,
		"wm_backs":                        true,
		"wm_cites":                        true,
		"document_alias":                  true,
		"document_mutation":               true,
		"document_checkpoint":             true,
		"coagent_mailbox":                 true,
		"super_slot":                      true,
		"computer_lineage":                true,
		"worker_update":                   true,
	}

	forbiddenDossierFragments := []string{
		"dossier", "profile", "taste", "habit", "affinity", "preference",
		"persona", "behavior", "listener", "personaliz", "user_model",
	}

	for kind := range allObjKinds {
		_, isPers := persObj[kind]
		isSys := nonPersonalizationObjectKinds[kind]
		if !isPers && !isSys {
			t.Errorf("registered object kind %q is unaccounted for in WM8 personalization audit: classify it in PersonalizationSurfaces (with readable/editable text view) or nonPersonalizationObjectKinds", kind)
		}
		if isSys && !isPers {
			lower := strings.ToLower(kind)
			for _, frag := range forbiddenDossierFragments {
				if strings.Contains(lower, frag) {
					t.Errorf("object kind %q looks like per-person tracking (%q) but is not in PersonalizationSurfaces", kind, frag)
				}
			}
		}
	}
	for kind := range allEdgeKinds {
		_, isPers := persEdge[kind]
		isSys := nonPersonalizationEdgeKinds[kind]
		if !isPers && !isSys {
			t.Errorf("registered edge kind %q is unaccounted for in WM8 personalization audit: classify it in PersonalizationSurfaces (with readable/editable view) or nonPersonalizationEdgeKinds", kind)
		}
		if isSys && !isPers {
			lower := strings.ToLower(kind)
			for _, frag := range forbiddenDossierFragments {
				if strings.Contains(lower, frag) {
					t.Errorf("edge kind %q looks like per-person tracking (%q) but is not in PersonalizationSurfaces", kind, frag)
				}
			}
		}
	}
}

// Verifies on a live runtime that GET /api/autoradio/learning surfaces the
// owner's notebook as readable, editable plain Markdown text and immediately
// reflects owner edits (no hidden dossier state).
func TestPersonalizationReadableTextReflectsOwnerEdits(t *testing.T) {
	rt, _ := radioRuntime(t, notebookScript(nil))
	fake := &fakeNotebook{found: true}
	fake.push("appagent", notebook.DeskLabel, "# My notebook\n\n## What you asked for\n- Mornings: science and shipping news.\n\n## What Autoradio has learned\n- Short explainers are heard through. [L1 · heard 3 of 4]\n\n## What Autoradio is trying\n\n## Recent steering\n")
	h := NewAPIHandler(rt)
	h.SetNotebook(fake)

	getText := func() string {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, "/api/autoradio/learning", nil)
		req.Header.Set("X-Authenticated-User", progOwner)
		rec := httptest.NewRecorder()
		h.HandleAutoradioLearning(rec, req)
		if rec.Code != http.StatusOK {
			t.Fatalf("GET /api/autoradio/learning = %d %s", rec.Code, rec.Body)
		}
		var out map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		nb, _ := out["notebook"].(map[string]any)
		txt, _ := nb["readable_text"].(string)
		return txt
	}

	before := getText()
	if !strings.Contains(before, "Mornings: science and shipping news.") ||
		!strings.Contains(before, "Short explainers are heard through.") {
		t.Fatalf("readable_text missing notebook content:\n%s", before)
	}

	// Owner edits their local notebook text directly -> reflected immediately.
	fake.userEdit("# My notebook\n\n## What you asked for\n- Evenings: maritime engineering only.\n\n## What Autoradio has learned\n\n## What Autoradio is trying\n\n## Recent steering\n")
	after := getText()
	if !strings.Contains(after, "Evenings: maritime engineering only.") {
		t.Fatalf("readable_text did not reflect owner edit:\n%s", after)
	}
	if strings.Contains(after, "Short explainers are heard through.") {
		t.Fatalf("readable_text retained line deleted by owner:\n%s", after)
	}

	// Archived notebook renders an explicit archived notice, NOT "No notebook written yet".
	fake.archived = true
	archivedText := getText()
	if !strings.Contains(strings.ToLower(archivedText), "archived") {
		t.Fatalf("archived readable_text missing archived notice:\n%s", archivedText)
	}
	if strings.Contains(archivedText, "No notebook written yet") {
		t.Fatalf("archived readable_text misleadingly claimed no notebook written yet:\n%s", archivedText)
	}
}
