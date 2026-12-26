package store

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/types"
)

const (
	benchOwner    = "owner-bench"
	benchComputer = "computer-bench"
)

func benchOpenStore(b *testing.B) *Store {
	b.Helper()
	s, err := Open(filepath.Join(b.TempDir(), "runtime.db"))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { _ = s.Close() })
	return s
}

func benchPut(b *testing.B, s *Store, objs []objectgraph.Object) {
	b.Helper()
	const batch = 500
	for lo := 0; lo < len(objs); lo += batch {
		if err := s.ogStore.PutBatch(context.Background(), objectgraph.Batch{Objects: objs[lo:min(lo+batch, len(objs))]}); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkOpenConversationHeads is the run-end check's read on a computer
// with 5,000 closed conversations and 5 open ones.
func BenchmarkOpenConversationHeads(b *testing.B) {
	s := benchOpenStore(b)
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var objs []objectgraph.Object
	for i := 0; i < 5005; i++ {
		id := types.InboxConversationID("management:"+benchOwner, fmt.Sprintf("research:d%05d", i))
		head := types.ConversationHead{ConversationID: id, Round: 1, Open: i%1001 == 0,
			CasterInbox: "management:" + benchOwner, RecipientInbox: fmt.Sprintf("research:d%05d", i)}
		at := now.Add(time.Duration(i) * time.Second)
		obj, err := lifecycleObject(ogKindConversationHead, benchOwner, benchComputer, id, head, map[string]any{"conversation_id": id}, at, at)
		if err != nil {
			b.Fatal(err)
		}
		objs = append(objs, obj)
	}
	benchPut(b, s, objs)
	// "scan" is the read as it was before the head index (the test oracle), so
	// one run compares both on one machine under one load.
	for _, v := range []struct {
		name string
		read func() ([]types.ConversationHead, error)
	}{
		{"scan", func() ([]types.ConversationHead, error) {
			return s.openConversationHeadsScan(context.Background(), benchOwner, benchComputer, nil, nil)
		}},
		{"index", func() ([]types.ConversationHead, error) {
			return s.OpenConversationHeads(context.Background(), benchOwner, benchComputer)
		}},
	} {
		b.Run(v.name, func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				open, err := v.read()
				if err != nil || len(open) != 5 {
					b.Fatalf("open = %d, %v", len(open), err)
				}
			}
		})
	}
}

func benchRuns(b *testing.B, s *Store) {
	b.Helper()
	base := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	var objs []objectgraph.Object
	for i := 0; i < 5001; i++ {
		agent := fmt.Sprintf("research:d%05d", i)
		if i == 5000 {
			agent = "management:" + benchOwner
		}
		at := base.Add(time.Duration(i) * time.Second)
		rec := types.RunRecord{RunID: fmt.Sprintf("run-%05d", i), AgentID: agent, OwnerID: benchOwner, ComputerID: benchComputer,
			State: types.RunRunning, Prompt: "a prompt of ordinary length for a desk run", CreatedAt: at, UpdatedAt: at}
		body, err := json.Marshal(rec)
		if err != nil {
			b.Fatal(err)
		}
		meta, err := json.Marshal(map[string]any{"run_id": rec.RunID, "agent_id": agent, "state": string(rec.State), "computer_id": benchComputer, "trajectory_id": "t-" + rec.RunID})
		if err != nil {
			b.Fatal(err)
		}
		id, err := objectgraph.BuildCanonicalID(ogKindRun, benchOwner, objectgraph.StableSuffixFromKey(rec.RunID))
		if err != nil {
			b.Fatal(err)
		}
		objs = append(objs, objectgraph.Object{CanonicalID: id, ObjectKind: ogKindRun, OwnerID: benchOwner, ComputerID: benchComputer,
			VersionID: rec.RunID, ContentHash: objectgraph.ContentHash(ogKindRun, body, meta), Body: body, Metadata: meta, CreatedAt: at, UpdatedAt: at})
	}
	benchPut(b, s, objs)
}

// BenchmarkLatestLifecycleRunByAgent is the resident lookup: the one matching
// run is the newest of 5,001.
func BenchmarkLatestLifecycleRunByAgent(b *testing.B) {
	s := benchOpenStore(b)
	benchRuns(b, s)
	for _, c := range []struct {
		name, agent string
		want        error
	}{{"newest-match", "management:" + benchOwner, nil}, {"no-match", "engineering:absent", ErrNotFound}} {
		b.Run(c.name+"/scan", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := latestByAgentScan(context.Background(), s, benchOwner, benchComputer, c.agent, types.RunState.Active); err != c.want {
					b.Fatal(err)
				}
			}
		})
		b.Run(c.name+"/lookup", func(b *testing.B) {
			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				if _, err := s.GetLatestActiveLifecycleRunByAgent(context.Background(), benchOwner, benchComputer, c.agent); err != c.want {
					b.Fatal(err)
				}
			}
		})
	}
}
