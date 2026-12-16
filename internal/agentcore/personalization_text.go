package agentcore

import (
	"fmt"
	"strings"
)

// K9 Station WM8: Readable, editable local-text personalization invariant
// ("No Hidden Dossiers on Humans", docs/design/world-machine-spec-2026-12-10.md
// §7 ruling #1, docs/learning-engine.md Rule 2).
//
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
