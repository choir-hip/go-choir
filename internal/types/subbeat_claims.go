package types

import (
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type SubbeatAttributedClaim struct {
	SpeakerEntityID  string    `json:"speaker_entity_id"`
	SubjectEntityIDs []string  `json:"subject_entity_ids"`
	SourceCaptureIDs []string  `json:"source_capture_ids"`
	Statement        string    `json:"statement"`
	DomainTag        string    `json:"domain_tag"`
	StatedAt         time.Time `json:"stated_at"`
	Horizon          time.Time `json:"horizon,omitzero"`
}

type SubbeatClaimSettlement struct {
	ClaimID            string    `json:"claim_id"`
	Outcome            string    `json:"outcome"`
	ObservedAt         time.Time `json:"observed_at"`
	EvidenceCaptureIDs []string  `json:"evidence_capture_ids"`
	Rationale          string    `json:"rationale"`
}

func (p SubbeatResearchReport) WithinBounds() bool {
	return len(p.AttributedClaims) <= 16 && len(p.ClaimSettlements) <= 16
}

func publicProposalText(s string, max int) bool {
	return len(s) <= max && strings.TrimSpace(s) != "" && utf8.ValidString(s) && strings.IndexFunc(s, unicode.IsControl) < 0 && !strings.Contains(strings.ToLower(s), "owner_private:")
}

func ValidSubbeatClaimID(id string) bool {
	return publicProposalText(id, 256) && strings.TrimSpace(id) == id
}

func validProposalIDs(ids []string) bool {
	if len(ids) == 0 || len(ids) > 16 {
		return false
	}
	for _, id := range ids {
		if !ValidSubbeatClaimID(id) {
			return false
		}
	}
	return true
}

func (a SubbeatAttributedClaim) Valid() bool {
	return ValidSubbeatClaimID(a.SpeakerEntityID) && validProposalIDs(a.SubjectEntityIDs) && validProposalIDs(a.SourceCaptureIDs) && publicProposalText(a.Statement, 2048) && publicProposalText(a.DomainTag, 128) && !a.StatedAt.IsZero() && (a.Horizon.IsZero() || a.Horizon.After(a.StatedAt))
}

func (s SubbeatClaimSettlement) Valid() bool {
	switch s.Outcome {
	case "confirmed", "contradicted", "unresolved":
	default:
		return false
	}
	return ValidSubbeatClaimID(s.ClaimID) && !s.ObservedAt.IsZero() && validProposalIDs(s.EvidenceCaptureIDs) && publicProposalText(s.Rationale, 2048)
}

// ValidProposals removes invalid optional data before the inbox stores it.
// Oversized lists are refused in full, so ordering cannot select a verdict.
func (p SubbeatResearchReport) ValidProposals() SubbeatResearchReport {
	var out SubbeatResearchReport
	if len(p.AttributedClaims) <= 16 {
		for _, a := range p.AttributedClaims {
			if a.Valid() {
				out.AttributedClaims = append(out.AttributedClaims, a)
			}
		}
	}
	if len(p.ClaimSettlements) <= 16 {
		for _, s := range p.ClaimSettlements {
			if s.Valid() {
				out.ClaimSettlements = append(out.ClaimSettlements, s)
			}
		}
	}
	return out
}
