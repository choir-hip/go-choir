package agentcore

import (
	"encoding/json"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// The host section scorer runs asynchronously after publication. When the
// revision lacks a classification, use its public subject terms and text.
// Never choose a desk from reader data or from an unrooted entity name.
func publicationBeat(parent string, rev types.Revision) string {
	if slug := types.CanonicalBeat(parent); slug != "" {
		return slug
	}
	var m struct {
		Section  string   `json:"section"`
		Sections []string `json:"sections"`
		Entities []string `json:"topical_entities"`
	}
	_ = json.Unmarshal(rev.Metadata, &m)
	for _, section := range append([]string{m.Section}, m.Sections...) {
		if slug := types.CanonicalBeat(section); slug != "" {
			return slug
		}
	}
	words := strings.FieldsFunc(strings.ToLower(strings.Join(m.Entities, " ")+" "+rev.Content), func(r rune) bool { return r < 'a' || r > 'z' })
	best, score := "offbeats", 0
	for _, row := range []struct{ slug, terms string }{
		{"technology", " ai technology software cybersecurity semiconductor chips chatbot gemini openai microsoft google "},
		{"sports", " sports football soccer basketball baseball tennis tournament league olympics "},
		{"health", " health hospital hospitals vaccine medicine disease cancer patients outbreak "},
		{"climate", " climate emissions warming wildfire floods drought hurricane carbon "},
		{"science", " science nasa space physics scientists astronomy researchers telescope "},
		{"culture", " culture music film movie arts museum concert actor festival "},
		{"business", " business economy markets stock shares inflation earnings finance banking "},
		{"politics", " politics congress senate election elections lawmakers parliament campaign "},
		{"us", " american america california texas washington federal florida chicago "},
		{"world", " world international europe ukraine russia china israel gaza nato france india "},
	} {
		n := 0
		for _, word := range words {
			if strings.Contains(row.terms, " "+word+" ") {
				n++
			}
		}
		if n > score {
			best, score = row.slug, n
		}
	}
	return best
}
