package yaegikernel

import (
	"errors"
	"strconv"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// ClaimLedger reads public statements by speaker, or recent verdicts across speakers.
func (s *ChoirScope) ClaimLedger(entityID string, limit int) (JSON, error) {
	return s.hypergraphRead("ClaimLedger", entityID, limit)
}

// ConceptHistory reads one lifecycle, or the latest active and candidate concepts.
func (s *ChoirScope) ConceptHistory(conceptID string, limit int) (JSON, error) {
	return s.hypergraphRead("ConceptHistory", conceptID, limit)
}

func HypergraphLimit(limit int) int {
	if limit <= 0 {
		return 10
	}
	return min(limit, 25)
}

func (s *ChoirScope) hypergraphRead(name, id string, limit int) (JSON, error) {
	if !s.deskModule(name) || id != "" && !types.ValidSubbeatClaimID(id) {
		return nil, errors.New("hypergraph read requires desk.cast.read and a public selector")
	}
	// The cast broker already bounds these strings. A non-cast factor tags
	// the operation, with the decimal result count in the revision slot.
	req := ReadDeskCastPayload{Factor: name, EntityID: id, RevisionRef: strconv.Itoa(HypergraphLimit(limit))}
	var out JSON
	if err := s.call(ActionReadDeskCast, req, &out); err != nil {
		return nil, err
	}
	return out, nil
}
