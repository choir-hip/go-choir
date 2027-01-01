package deskmanifest

import "strings"

// K27 pre-story subbeat Research identities. A legacy story research desk is
// research:<doc> (ResearchInbox). A persistent subbeat research desk lives in
// a distinct namespace, research:subbeat:<slug>, and replies to its requester.
// ResearchSubbeatNamespace separates subbeat desk subjects from document ids.
const ResearchSubbeatNamespace = "subbeat:"

// ResearchSubbeatInbox is the persistent research desk/inbox for one subbeat.
func ResearchSubbeatInbox(subbeat string) string {
	return ResearcherName() + ":" + ResearchSubbeatNamespace + strings.TrimSpace(subbeat)
}

// ResearchSubbeatOfInbox returns the subbeat slug of a subbeat research inbox.
func ResearchSubbeatOfInbox(inbox string) (string, bool) {
	inbox = strings.TrimSpace(inbox)
	prefix := ResearcherName() + ":" + ResearchSubbeatNamespace
	slug, ok := strings.CutPrefix(inbox, prefix)
	slug = strings.TrimSpace(slug)
	if !ok || slug == "" {
		return "", false
	}
	return slug, true
}

// IsResearchSubbeatInbox reports whether inbox is a subbeat research desk.
func IsResearchSubbeatInbox(inbox string) bool {
	_, ok := ResearchSubbeatOfInbox(inbox)
	return ok
}

// ResearchSubbeatHostInbox addresses pre-cutover history and upgrade drain only.
func ResearchSubbeatHostInbox(subbeat string) string {
	return "research-host:" + strings.TrimSpace(subbeat)
}

// LegacyResearchHostOfInbox returns the subbeat slug of a retired pre-cutover
// research-host:<slug> inbox (upgrade drain and read-only history only).
func LegacyResearchHostOfInbox(inbox string) (string, bool) {
	slug, ok := strings.CutPrefix(strings.TrimSpace(inbox), "research-host:")
	slug = strings.TrimSpace(slug)
	if !ok || slug == "" {
		return "", false
	}
	return slug, true
}

// IsLegacyResearchHostInbox reports whether inbox is a retired pre-cutover
// research-host:<slug> inbox.
func IsLegacyResearchHostInbox(inbox string) bool {
	_, ok := LegacyResearchHostOfInbox(inbox)
	return ok
}

// IsResearchStoryInbox reports whether inbox is a legacy story-specific
// research parent inbox (research:<doc>), excluding subbeat desks. Legacy
// story-specific digest, prompts, scoring and gap-learning key off this.
func IsResearchStoryInbox(inbox string) bool {
	inbox = strings.TrimSpace(inbox)
	prefix := ResearcherName() + ":"
	subject, ok := strings.CutPrefix(inbox, prefix)
	if !ok || strings.TrimSpace(subject) == "" {
		return false
	}
	return !strings.HasPrefix(subject, ResearchSubbeatNamespace)
}
