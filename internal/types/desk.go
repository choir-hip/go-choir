package types

import (
	"regexp"
	"strings"
)

func CanonicalSections() []string {
	return []string{"world", "us", "politics", "business", "technology", "science", "health", "climate", "culture", "sports"}
}

var deskSegment = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// CanonicalBeat accepts public desk paths only. WorldMachine entity clusters
// have their own, deliberately broader vocabulary.
func CanonicalBeat(slug string) string {
	parts := strings.Split(slug, "/")
	if len(parts) > 3 {
		return ""
	}
	if parts[0] == "tech_ai" || parts[0] == "tech-ai" {
		parts[0] = "technology"
	}
	for _, root := range CanonicalSections() {
		if root != parts[0] {
			continue
		}
		for _, part := range parts[1:] {
			if part == "front" || part == "offbeats" || !deskSegment.MatchString(part) {
				return ""
			}
		}
		if out := strings.Join(parts, "/"); len(out) <= 96 {
			return out
		}
	}
	return ""
}

func ParentDesk(slug string) string {
	if slug == "front" {
		return ""
	}
	if i := strings.LastIndexByte(slug, '/'); i >= 0 {
		return slug[:i]
	}
	return "front"
}

// Public summaries exclude internal dependencies, evidence and run identifiers.
type DeskCastSummary struct {
	Pastcast string `json:"pastcast"`
	Nowcast  string `json:"nowcast"`
	Forecast string `json:"forecast"`
}
