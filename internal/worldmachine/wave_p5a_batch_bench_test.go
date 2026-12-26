package worldmachine

import (
	"context"
	"testing"
)

func BenchmarkWaveP5aSweepBatched(b *testing.B) {
	wm, ids := newP5aBenchStore(b)
	ctx := context.Background()
	b.ReportAllocs()
	b.ResetTimer()
	for n := 0; n < b.N; n++ {
		inputs := p5aBenchInputs(ids, n)
		p5aReader(b, wm, inputs[0].ParentDeskID)
		if _, err := RecordParentGroundForecasts(ctx, wm, inputs); err != nil {
			b.Fatal(err)
		}
	}
}
