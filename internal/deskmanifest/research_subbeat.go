package deskmanifest

import "strings"

// K27 pre-story subbeat Research identities. A legacy story research desk is
// research:<doc> (ResearchInbox). A persistent subbeat research desk lives in
// a distinct namespace, research:subbeat:<slug>, and returns its typed final
// recommendation through a scoped host inbox research-host:<slug>.
const (
	// ResearchSubbeatNamespace separates subbeat desk subjects from document ids.
	ResearchSubbeatNamespace = "subbeat:"
	// ResearchHostInboxDesk is the non-desk inbox class for subbeat host replies.
	ResearchHostInboxDesk = "research-host"
)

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

// ResearchSubbeatHostInbox is the scoped host inbox for one subbeat. It is not
// a desk and no guest may address another subbeat's host inbox.
func ResearchSubbeatHostInbox(subbeat string) string {
	return ResearchHostInboxDesk + ":" + strings.TrimSpace(subbeat)
}

// ResearchSubbeatOfHostInbox returns the subbeat slug of a scoped host inbox.
func ResearchSubbeatOfHostInbox(inbox string) (string, bool) {
	inbox = strings.TrimSpace(inbox)
	slug, ok := strings.CutPrefix(inbox, ResearchHostInboxDesk+":")
	slug = strings.TrimSpace(slug)
	if !ok || slug == "" {
		return "", false
	}
	return slug, true
}

// IsResearchHostInbox reports whether inbox is a scoped subbeat host inbox.
func IsResearchHostInbox(inbox string) bool {
	_, ok := ResearchSubbeatOfHostInbox(inbox)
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
