package yaegikernel

import (
	"errors"

	"github.com/yusefmosiah/go-choir/internal/types"
)

// SpeakerDependability uses the same read-only handle as ReadDeskCast.
func (s *ChoirScope) SpeakerDependability(entityID string) (JSON, error) {
	if !s.deskModule("SpeakerDependability") || !types.ValidSubbeatClaimID(entityID) {
		return nil, errors.New("choir.SpeakerDependability requires desk.cast.read and a public entity ID")
	}
	var out JSON
	if err := s.call(ActionReadDeskCast, ReadDeskCastPayload{EntityID: entityID}, &out); err != nil {
		return nil, err
	}
	return out, nil
}
