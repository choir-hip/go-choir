package platform

// The narrow partial index of recentPodcastTranscriptTimes (podcast_priority.go):
// live platform podcast transcripts ordered newest first. Without it, PG walks
// idx_og_objects_kind_owner or idx_og_objects_updated across a multi-million-row
// og_objects table and sorts. With it, only live platform podcast transcripts
// (~0.1% of og_objects: ~5,700 rows / ~200 KB out of ~5.4M rows / 5.8 GB on
// node-b) are indexed, so ORDER BY updated_at DESC LIMIT is served directly from
// the index with zero Sort.
//
// It is built the way idx_og_edges_to_kind_created is (edges_created_index.go):
// CONCURRENTLY, outside a transaction, under a session advisory lock (waited
// for), from a goroutine of its own at start (StartRetrievalMigrations) and
// from the periodic step (retrievalStep), never on a request, never in
// Bootstrap, and never in MigrateRetrieval, so a build that waits cannot block
// startup or keep the periodic loop from starting. A plain CREATE INDEX inside
// corpusSchemaDDL would take a table-wide SHARE lock on the 5.8 GB og_objects
// table during corpusd startup and block Paper, podcast, and capture writes.
// Until it is valid the planner uses the existing og_objects indexes and the
// read is correct, only slower. An interrupted build leaves an invalid index,
// which the next call drops and rebuilds. Rollback:
// DROP INDEX CONCURRENTLY IF EXISTS idx_og_objects_podcast_transcript_updated_live;

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"fmt"
	"log"
	"time"
)

const (
	idxPodcastTranscriptUpdatedLive = "idx_og_objects_podcast_transcript_updated_live"
	// podcastTranscriptUpdatedLockKey serializes the build between processes.
	// Distinct from 7330212470802..7330212470818 used elsewhere in platform.
	podcastTranscriptUpdatedLockKey = 7330212470819
	podcastTranscriptUpdatedDDL     = `CREATE INDEX CONCURRENTLY ` + idxPodcastTranscriptUpdatedLive + ` ON og_objects (updated_at DESC) WHERE object_kind = 'choir.podcast_transcript' AND owner_id = '` + podcastOwner + `' AND NOT tombstone`
)

// podcastTranscriptIndexBuildTimeout bounds the wait for the build lock and,
// separately, the work after it; each bound starts when its stage starts. It
// is a variable so a test can move it. CONCURRENTLY waits for every
// transaction older than the build; a stuck one would otherwise hold the
// connection, and whatever waits on this call, for good. A build that times
// out leaves an invalid index, which the next attempt (the periodic retrieval
// step) detects, drops and rebuilds.
var podcastTranscriptIndexBuildTimeout = 20 * time.Minute

// ensurePodcastTranscriptUpdatedIndex builds the index if it is missing or
// invalid. It has its own deadline and is never on the path that starts the
// periodic retrieval loop: StartRetrievalMigrations runs it in a goroutine of
// its own and retrievalStep retries it.
func (s *Store) ensurePodcastTranscriptUpdatedIndex(parent context.Context) error {
	// The wait for the lock has one deadline and the work after it has its
	// own, so a call that waited long behind a live builder does not time out
	// its own build and leave an invalid index again.
	ctx, cancel := context.WithTimeout(parent, podcastTranscriptIndexBuildTimeout)
	defer cancel()
	conn, err := s.corpus().Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// The lock is waited for, not tried: a holder is a build in another
	// process or the session of an earlier attempt that timed out and is still
	// on the server (its cancel is in flight). A try that missed the lock and
	// returned nil left the invalid index in place for a whole period. After
	// the wait the state is read again, so a holder that finished its build
	// leaves nothing to do. The wait ends at this call's own deadline.
	if _, err := conn.ExecContext(ctx, `SELECT pg_advisory_lock(?)`, podcastTranscriptUpdatedLockKey); err != nil {
		_ = conn.Raw(func(any) error { return driver.ErrBadConn })
		return err
	}
	defer func() {
		_, _ = conn.ExecContext(context.WithoutCancel(ctx), `SELECT pg_advisory_unlock(?)`, podcastTranscriptUpdatedLockKey)
	}()
	ctx, cancelWork := context.WithTimeout(parent, podcastTranscriptIndexBuildTimeout)
	defer cancelWork()
	// A conflicting lock is waited for a minute, not for good. The setting is
	// the session's, so it is reset before the connection goes back to the pool.
	if _, err := conn.ExecContext(ctx, `SET lock_timeout = '60s'`); err != nil {
		return err
	}
	defer func() { _, _ = conn.ExecContext(context.WithoutCancel(ctx), `RESET lock_timeout`) }()
	var valid sql.NullBool
	err = conn.QueryRowContext(ctx, `SELECT i.indisvalid FROM pg_index i JOIN pg_class c ON c.oid = i.indexrelid
		WHERE c.relname = ? AND i.indrelid = 'og_objects'::regclass`, idxPodcastTranscriptUpdatedLive).Scan(&valid)
	switch {
	case err == nil && valid.Bool:
		return nil
	case err == nil:
		log.Printf("corpusd retrieval migrate index=%s was left invalid by an interrupted build; rebuilding", idxPodcastTranscriptUpdatedLive)
		if _, err := conn.ExecContext(ctx, `DROP INDEX CONCURRENTLY IF EXISTS `+idxPodcastTranscriptUpdatedLive); err != nil {
			return fmt.Errorf("drop invalid %s: %w", idxPodcastTranscriptUpdatedLive, err)
		}
	case !errors.Is(err, sql.ErrNoRows):
		return err
	}
	start := time.Now()
	if _, err := conn.ExecContext(ctx, podcastTranscriptUpdatedDDL); err != nil {
		return fmt.Errorf("build %s: %w", idxPodcastTranscriptUpdatedLive, err)
	}
	log.Printf("corpusd retrieval migrate index=%s table=og_objects ms=%d concurrently", idxPodcastTranscriptUpdatedLive, time.Since(start).Milliseconds())
	return nil
}

// kickPodcastTranscriptUpdatedIndex starts a build in the background unless
// one is running; it returns at once. The start and every periodic tick call
// it, so a build that timed out is retried and nothing waits for it.
func (s *Store) kickPodcastTranscriptUpdatedIndex(ctx context.Context) {
	if s == nil || !s.retrievalState.podcastTranscriptIndexBuilding.CompareAndSwap(false, true) {
		return
	}
	go func() {
		defer s.retrievalState.podcastTranscriptIndexBuilding.Store(false)
		if err := s.ensurePodcastTranscriptUpdatedIndex(ctx); err != nil {
			log.Printf("corpusd retrieval podcast transcript index err=%v (retried by the periodic step)", err)
		}
	}()
}
