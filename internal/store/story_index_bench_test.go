package store

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// BenchmarkCommitInboxOpenStoryWithExistingStories measures opening one story
// when the computer already holds many story-index rows. Opening a story
// indexes that story; it must not list and decode every other story row.
func BenchmarkCommitInboxOpenStoryWithExistingStories(b *testing.B) {
	for _, existing := range []int{0, 200, 1000} {
		b.Run(fmt.Sprintf("existing=%d", existing), func(b *testing.B) {
			dir := b.TempDir()
			s, err := Open(filepath.Join(dir, "bench.db"))
			if err != nil {
				b.Fatalf("open store: %v", err)
			}
			defer s.Close()
			ctx := context.Background()
			if existing > 0 {
				now := time.Now().UTC()
				rows := make([]objectgraph.Object, 0, existing)
				for i := 0; i < existing; i++ {
					docID := fmt.Sprintf("seed-doc-%d", i)
					obj, _, err := storyIndexObject(storyOwner, storyComputer, storyIndexRowKey(docID), types.StoryIndexEntry{
						DocID: docID, TrajectoryID: "seed-traj", RevisionID: "seed-rev",
						Headline: fmt.Sprintf("Seed story %d", i),
						Lede:     strings.Repeat("A seeded story lede about the harbor and the storm. ", 6),
						Version:  1, UpdatedAt: now,
					}, nil, now)
					if err != nil {
						b.Fatalf("seed story index row %d: %v", i, err)
					}
					rows = append(rows, obj)
				}
				if err := s.ogStore.PutBatch(textureCustodianCtx(ctx), objectgraph.Batch{Objects: rows}); err != nil {
					b.Fatalf("seed story index rows: %v", err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				cast := openingCast(fmt.Sprintf("bench-%d:cast:c1", i))
				req := types.CommitInboxRecordsRequest{
					OwnerID: storyOwner, ComputerID: storyComputer,
					CommandID: fmt.Sprintf("cell-records:bench-%d", i), Records: []types.CommitmentRecord{cast},
				}
				req.CommandDigest, _ = ComputeCommitInboxRecordsDigest(req)
				if _, err := s.CommitInboxRecords(ctx, req); err != nil {
					b.Fatalf("open %d: %v", i, err)
				}
			}
		})
	}
}
