package actorruntime

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/actor"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/store"
)

// Failure list:
//   - the adapter never opens a distinct read pool for the actor log, or never
//     wires it into actor.SQLiteLog;
//   - the dispatcher's actor log reads block behind the held write connection.
func TestAdapterActorLogReadPoolServesPollsWhileWriteConnectionHeld(t *testing.T) {
	env := newAdapterTestEnv(t)
	if env.adapter.logReadDB == nil {
		t.Fatal("adapter has no actor log read pool")
	}
	if env.adapter.logReadDB == env.adapter.logDB {
		t.Fatal("actor log read pool is the write handle")
	}

	ctx := context.Background()
	now := time.Now().UTC().Truncate(time.Second)
	futureAt := now.Add(time.Hour)
	if ok, err := env.adapter.log.Append(ctx, actor.Update{
		UpdateID: "u-adapter-read-pool", ToAgentID: "agent-adapter-read-pool", Kind: "work",
		Content: "later", CreatedAt: now, NotBefore: futureAt,
	}); err != nil || !ok {
		t.Fatalf("append scheduled update = (%v, %v)", ok, err)
	}

	conn, err := env.adapter.logDB.Conn(ctx)
	if err != nil {
		t.Fatalf("take write connection: %v", err)
	}
	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		_ = conn.Close()
		t.Fatalf("begin immediate: %v", err)
	}
	defer func() {
		_, _ = conn.ExecContext(context.Background(), "ROLLBACK")
		_ = conn.Close()
	}()

	readCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	start := time.Now()
	agents, err := env.adapter.log.PendingAgents(readCtx, now)
	if err != nil {
		t.Fatalf("PendingAgents blocked or failed while write connection held: %v", err)
	}
	if len(agents) != 0 {
		t.Fatalf("PendingAgents = %v, want none (the only update is not yet due)", agents)
	}
	next, ok, err := env.adapter.log.NextDue(readCtx, now)
	if err != nil {
		t.Fatalf("NextDue blocked or failed while write connection held: %v", err)
	}
	if !ok || !next.Equal(futureAt) {
		t.Fatalf("NextDue = (%v, %v), want (%v, true)", next, ok, futureAt)
	}
	if elapsed := time.Since(start); elapsed > 1500*time.Millisecond {
		t.Fatalf("actor log reads waited %s behind the held write connection", elapsed)
	}
}

// Failure list: cleanupLog leaves the actor log read pool open or the log
// files behind.
func TestAdapterCleanupLogClosesReadPoolAndRemovesFiles(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "test.db")
	s, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { _ = s.Close() })

	cfg := provideriface.Config{
		ComputerID:      "autoputer-test",
		StorePath:       dbPath,
		PromptRoot:      filepath.Join(dir, "prompts"),
		ProviderTimeout: time.Second,
	}
	adapter := New(cfg, s, events.NewEventBus(), provider.NewStubProvider(0), nil)
	if adapter.logDB == nil || adapter.logReadDB == nil {
		t.Fatal("adapter did not open both actor log pools")
	}
	writeDB, readDB := adapter.logDB, adapter.logReadDB
	logPath := adapter.logPath

	adapter.cleanupLog()

	if adapter.logDB != nil || adapter.logReadDB != nil {
		t.Fatal("cleanupLog did not clear both actor log pools")
	}
	if err := writeDB.Ping(); err == nil {
		t.Fatal("cleanupLog left the actor log write pool open")
	}
	if err := readDB.Ping(); err == nil {
		t.Fatal("cleanupLog left the actor log read pool open")
	}
	for _, path := range []string{logPath, logPath + "-wal", logPath + "-shm"} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("cleanupLog left %s behind (stat err %v)", path, err)
		}
	}
}
