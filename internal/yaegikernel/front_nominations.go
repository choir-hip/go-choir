package yaegikernel

import (
	"context"
	"errors"
)

type deliveredRecordsKey struct{}
type deliveredRecords struct {
	run   string
	seq   int64
	round int
}

// WithDeliveredRecords binds the final fitted prefix to host calls of this
// cell only. Never retain the frame or take a cutoff from worker input.
func WithDeliveredRecords(ctx context.Context, sent SessionFrame) context.Context {
	d := deliveredRecords{run: sent.RunID}
	if n := len(sent.Records); n > 0 {
		last := sent.Records[n-1]
		d.seq, d.round = last.Seq, last.Round
	}
	return context.WithValue(ctx, deliveredRecordsKey{}, d)
}

func DeliveredRecords(ctx context.Context, run string) (int64, int) {
	d, _ := ctx.Value(deliveredRecordsKey{}).(deliveredRecords)
	if run == "" || run != d.run {
		return 0, 0
	}
	return d.seq, d.round
}

func (s *ChoirScope) FrontNominations(cursor string) (JSON, error) {
	if !s.deskModule("FrontNominations") {
		return nil, errors.New("choir.FrontNominations requires Front")
	}
	var out JSON
	err := s.call(ActionReadDeskCast, ReadDeskCastPayload{Factor: "FrontNominations", RevisionRef: cursor}, &out)
	return out, err
}
