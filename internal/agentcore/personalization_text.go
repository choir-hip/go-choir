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
//
// listening is the "How you listen" section: the plain counts the desk reads
// about what the listener played, skipped and reported (listenSummary.rows).
// It is always shown, with a line saying so when nothing has been counted, so
// the listener never has to wonder whether a tally is being kept out of sight.
func RenderPersonalizationNotebookText(headText string, archived bool, retired, struck, steering []map[string]any, listening []string) string {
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
	b.WriteString("\n## How you listen\n")
	if len(listening) == 0 {
		b.WriteString("(Nothing counted yet: no forecast of yours has been settled by your own plays.)\n")
	} else {
		b.WriteString("Counted on this computer from what you played and skipped, and from what your player reported. These are plain counts, not a profile, and they stay on this computer. The most settled 24 topics and 12 shows are listed; the desk reads the same lines. Your own notebook lines outrank them.\n")
		for _, row := range listening {
			if line := strings.TrimSpace(row); line != "" {
				fmt.Fprintf(&b, "- %s\n", line)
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
