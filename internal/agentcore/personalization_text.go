package agentcore

import (
	"fmt"
	"strings"
)

// K9 Station WM8: Readable, editable local-text personalization invariant
// ("No Hidden Dossiers on Humans", docs/design/world-machine-spec-2026-12-10.md
// §7 ruling #1, docs/learning-engine.md Rule 2).
//
// Every per-person personalization or learning kind stored on a user's computer
// is documented in PersonalizationSurfaces with both its owner-readable text
// projection and its owner edit/strike/clear control. TestPersonalizationRegistryNoHiddenDossiers
// enforces that no unregistered or hidden human-tracking kind can be added to
// objectgraph.DefaultRegistry or types.AutoradioRecordKinds silently.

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

		// --- All 17 autoradio.* per-listener learning/personalization record kinds ---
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
	}
}

// RenderPersonalizationNotebookText projects the listener's local
// personalization state (their editable Markdown notebook plus any retired,
// struck, or steering ledger rows) into one intelligible plain-text Markdown
// view for GET /api/autoradio/learning (K9 WM8: zero hidden dossiers).
// When archived is true, an explicit archived notice is rendered instead of
// claiming no notebook has been written yet.
func RenderPersonalizationNotebookText(headText string, archived bool, retired, struck, steering []map[string]any) string {
	var b strings.Builder
	head := strings.TrimSpace(headText)
	switch {
	case archived:
		b.WriteString("# My notebook (archived)\n\n(Your notebook is archived; Autoradio reads and writes nothing until you restore it in Texture.)\n")
	case head != "":
		b.WriteString(head)
		b.WriteString("\n")
	default:
		b.WriteString("# My notebook\n\n(No notebook written yet; edit or create My notebook in Texture at any time.)\n")
	}
	if len(steering) > 0 && head == "" && !archived {
		b.WriteString("\n## Recent steering\n")
		for _, s := range steering {
			if line, _ := s["line"].(string); strings.TrimSpace(line) != "" {
				fmt.Fprintf(&b, "- %s\n", strings.TrimSpace(line))
			}
		}
	}
	if len(retired) > 0 {
		b.WriteString("\n## Retired lessons\n")
		for _, r := range retired {
			id, _ := r["id"].(string)
			text, _ := r["text"].(string)
			why, _ := r["why"].(string)
			if strings.TrimSpace(text) == "" {
				continue
			}
			if why != "" {
				fmt.Fprintf(&b, "- [%s] %s (%s)\n", id, strings.TrimSpace(text), strings.TrimSpace(why))
			} else {
				fmt.Fprintf(&b, "- [%s] %s\n", id, strings.TrimSpace(text))
			}
		}
	}
	if len(struck) > 0 {
		b.WriteString("\n## Struck by you\n")
		for _, s := range struck {
			id, _ := s["line_id"].(string)
			text, _ := s["text"].(string)
			kind, _ := s["kind"].(string)
			if strings.TrimSpace(text) == "" {
				continue
			}
			fmt.Fprintf(&b, "- [%s] %s (%s)\n", id, strings.TrimSpace(text), strings.TrimSpace(kind))
		}
	}
	return b.String()
}
