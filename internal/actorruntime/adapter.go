// Package actorruntime adapts the durable actor runtime (internal/actor) to
// the surface that cmd/autoputer/main.go expects from the old runtime
// (internal/runtime).

// The Adapter retains a named runtime core for business logic (tool loops,
// coagent spawning, state transitions, wire synthesis) and replaces the
// runtime's concurrency substrate (startRunAsync, channels, agentWaiters,
// 15 mutexes) with the actor runtime's single-mutex mailbox model.
//
// The actor handler (handler.go) is the execution boundary: HandleUpdate calls
// runtime.ExecuteActivationSync synchronously. The actor goroutine IS the run
// goroutine. Park-resume is via the actor's memory snapshot (a compact resume
// pointer; the store holds the full conversation history).
package actorruntime

import (
	"context"
	"database/sql"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	_ "modernc.org/sqlite"

	"github.com/yusefmosiah/go-choir/internal/actor"
	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/agentprofile"
	"github.com/yusefmosiah/go-choir/internal/dbx"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/textureowner"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// RuntimeOption configures optional adapter components.
type RuntimeOption func(*Adapter)

// WithKernelMode is retained for source compatibility but is a no-op: the
// dispatcher is always the sole delivery authority (ontology kernel). The
// legacy channel-mailbox runtime was removed at the cutover.

// sourcePollLane is how many source polls run at once in their dispatcher
// lane.
const sourcePollLane = 12

// textureLane is how many stories are written at once. A writer's turn is
// model time (22 s at the median, 2.4 s of it ours), and sixteen of them
// used 0.3 of a core on the live Paper while 129 stories waited
// (docs/problems/paper-corroboration-reads-the-wrong-page-2026-12-24.md).
// What would bound it: the store's one tape, about 6 writes a second, and
// the desks' memory, where an idle writer's session is ended to admit another
// (undefined_name cell errors rise; 2.9% of cells at sixteen).
const textureLane = 32

func WithKernelMode() RuntimeOption {
	return func(a *Adapter) {}
}

// Adapter owns actor dispatch and lifecycle around an explicitly named runtime
// business-logic core. Naming the field keeps the runtime method set from being
// promoted onto the adapter.
//
// The Adapter sets a dispatch function on the runtime core: when the business
// logic activates a run or wakes a coagent, the dispatch function sends actor
// messages through actor.Send.
type Adapter struct {
	Runtime *agentcore.Runtime

	cfg          provideriface.Config
	store        *store.Store
	bus          *events.EventBus
	provider     provideriface.Provider
	actorRT      *actor.Runtime
	log          *actor.SQLiteLog
	handler      *actorHandler
	textureOwner *textureowner.Handler
	logDB        *sql.DB
	logReadDB    *sql.DB
	logPath      string

	// Actor runtime options (applied before actorRT construction).
	onActorFailure actor.FailureFunc // supervisor callback for actor deaths
	startOnce      sync.Once
	started        bool

	dispatchMu     sync.Mutex
	dispatchReady  bool
	bootDispatches []actor.Update
}

// New constructs the adapter. The runtime core's ActorBridge is set to the
// adapter, so run activations and coagent wakes go through actor.Send.
func New(cfg provideriface.Config, s *store.Store, bus *events.EventBus, provider provideriface.Provider, coreOpts []agentcore.RuntimeOption, opts ...RuntimeOption) *Adapter {
	rt := agentcore.New(cfg, s, bus, provider, coreOpts...)

	a := &Adapter{
		Runtime:  rt,
		cfg:      cfg,
		store:    s,
		bus:      bus,
		provider: provider,
	}

	for _, opt := range opts {
		opt(a)
	}

	// Open a separate SQLite database for the actor durable log. The store
	// uses Dolt (MySQL-compatible); the actor log uses SQLite. The file
	// lives alongside the store so it survives restarts.
	logPath := actorLogPath(s.Path())
	logDB, err := sql.Open("sqlite", logPath+"?_pragma=busy_timeout(60000)&_pragma=journal_mode(WAL)")
	if err != nil {
		log.Fatalf("actorruntime: open actor log db: %v", err)
	}
	logDB.SetMaxOpenConns(1)
	logDB.SetMaxIdleConns(1)
	actorLog, err := actor.NewSQLiteLog(logDB)
	if err != nil {
		_ = logDB.Close()
		log.Fatalf("actorruntime: init actor log schema: %v", err)
	}
	// Read-only actor log polls (PendingAgents, NextDue, Unprocessed, ...) run
	// on a WAL read pool, same read-only DSN shape as the store's read pool,
	// so they never queue behind the single write connection.
	logReadDB, err := sql.Open("sqlite", dbx.SQLiteDSN(logPath, dbx.SQLiteOptions{BusyTimeout: time.Minute}, true))
	if err != nil {
		_ = logDB.Close()
		log.Fatalf("actorruntime: open actor log read pool: %v", err)
	}
	logReadDB.SetMaxOpenConns(4)
	logReadDB.SetMaxIdleConns(4)
	if err := logReadDB.Ping(); err != nil {
		_ = logReadDB.Close()
		_ = logDB.Close()
		log.Fatalf("actorruntime: ping actor log read pool: %v", err)
	}
	actorLog.SetReadDB(logReadDB)
	a.log = actorLog
	a.logDB = logDB
	a.logReadDB = logReadDB
	a.logPath = logPath

	// Create the handler and actor runtime. Texture ownership is bound by the
	// composition root before Start.
	handler := newActorHandler(a.Runtime, nil)
	a.handler = handler
	actorOpts := actor.Options{}
	if a.onActorFailure != nil {
		actorOpts.OnActorFailure = a.onActorFailure
	}
	// The dispatcher is the sole delivery authority (ontology kernel). The
	// legacy channel-mailbox runtime and its boot Sweep are removed - pending
	// delivery is a tape projection, not a scan.
	// Bound delivery: a wake that fails (or crashes the process) MaxAttempts
	// times is routed to the dead-letter sink mailbox instead of looping
	// forever. The sink is a scoped mailbox whose handler dead-letters once with a
	// log line (delivery_failed / delivery_invalid in actorruntime/handler.go).
	sinkMailbox := scopedActorMailboxID(cfg.ComputerID, cfg.ComputerID, "delivery-poison")
	a.actorRT = actor.NewKernelRuntime(actorLog, actorLog, handler, actorOpts, kernelDispatcherOptions(sinkMailbox))
	rt.SetKernelMode()

	// Wire the dispatch function. From this point, rt.activate(rec)
	// sends an actor message and rt.wakeUpdatedCoagent(...) sends an
	// actor message. No fallback path exists.
	rt.SetCheckedDispatchActor(a.dispatch)
	rt.SetScheduleActor(a.schedule)
	rt.SetDisarmActor(a.disarm)
	rt.SetDispatchActorRedrive(a.dispatchRedrive)
	rt.SetScheduleActorRedrive(a.scheduleRedrive)
	rt.SetActorObligationsReader(a.actorObligations)
	rt.SetActorMailboxPendingReader(a.actorMailboxPending)

	return a
}

// kernelDispatcherOptions bounds the dispatcher the adapter runs: delivery
// attempts, deferrals, the dead-letter sink and the lanes.
func kernelDispatcherOptions(sinkMailbox string) actor.DispatcherOptions {
	return actor.DispatcherOptions{
		MaxAttempts:  8,
		MaxDeferrals: 64,
		ErrorSink:    sinkMailbox,
		// Source polls are network I/O up to the poll timeout; their own
		// lane keeps them out of the slots desks wait for
		// (docs/problems/research-more-slow-and-hidden-2026-10-21.md, E6).
		// Engineering admission has its own lane too, so a nudge never
		// waits for a desk's slot (docs/problems/fp4-nudge-waits-behind-management-activation-2026-10-22.md).
		// A management task's run has its own lane as well, twice as wide as
		// the most task slots a computer may have: a task holds a task slot
		// from its claim, so its run must never wait behind other desks for
		// a shared slot (the paper, 2026-11-19: tasks waited two to six
		// minutes each, turnover fell below arrivals and 1,352 captures
		// expired; docs/problems/captures-dropped-and-stalled-2026-11-24.md).
		// The lane is the task slots (the live runs) plus the room the
		// mailboxes' other activations need (a start wake, a closed task's
		// late deadline updates): at exactly the task slots' width it was
		// full, 7.9 of 8, while about 3.8 task rows were open, and claimed
		// tasks waited 2 to 14 minutes for a slot
		// (docs/problems/management-task-queue-backlog-2026-12-20.md). The
		// task slots stay the only bound on how many tasks run.
		Lanes: []actor.Lane{
			{Prefix: "source:", MaxConcurrent: sourcePollLane},
			{Prefix: agentcore.EngineeringAdmissionMailbox, MaxConcurrent: 1},
			{Prefix: types.TaskInboxDesk + ":", MaxConcurrent: 2 * provideriface.MaxManagementTaskSlots},
			// Texture wakes have their own lane so a story's draft/feed never
			// starves behind slow research: runs in the shared slots.
			{Prefix: deskmanifest.DocumentCustodianName() + ":", MaxConcurrent: textureLane},
		},
	}
}

// actorObligations is the actor tape's share of the "what is owed" surface:
// unprocessed updates (bounded read) and in-flight activations.
func (a *Adapter) actorObligations(ctx context.Context) (agentcore.ActorObligations, error) {
	summary, err := a.log.UnprocessedSummary(ctx, time.Now(), 1000)
	if err != nil {
		return agentcore.ActorObligations{}, err
	}
	out := agentcore.ActorObligations{
		Due: summary.Due, Deferred: summary.Deferred, MaxDeferCount: summary.MaxDeferCount,
		OldestCreated: summary.OldestCreated, NextNotBefore: summary.NextNotBefore,
		ByKind: summary.ByKind, Truncated: summary.Truncated,
		InFlight: a.actorRT.InFlightActivations(),
	}
	for _, s := range summary.Samples {
		out.Samples = append(out.Samples, agentcore.ActorObligationSample{
			UpdateID: s.UpdateID, ToAgentID: s.ToAgentID, Kind: s.Kind, CreatedAt: s.CreatedAt,
			NotBefore: s.NotBefore, DeferCount: s.DeferCount, Attempts: s.Attempts,
		})
	}
	return out, nil
}

// actorMailboxPending reports whether an actor's durable mailbox still holds
// at least one unprocessed non-inbox_record update (such as an
// initial_dispatch queued for a planned-restart resume).
func (a *Adapter) actorMailboxPending(ctx context.Context, ownerID, computerID, agentID string) (bool, error) {
	if a == nil || a.log == nil {
		return false, nil
	}
	updates, err := a.log.Unprocessed(ctx, scopedActorMailboxID(ownerID, computerID, agentID))
	if err != nil {
		return false, err
	}
	for _, u := range updates {
		if strings.TrimSpace(u.Kind) != "inbox_record" {
			return true, nil
		}
	}
	return false, nil
}

func actorDispatchUpdateID(ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string) string {
	canonicalKind := strings.TrimSpace(kind)
	if canonicalKind == "coagent_result" {
		return types.ActorWakeUpdateID(ownerID, computerID, toAgentID, canonicalKind, content, trajectoryID, fromAgentID)
	}
	canonicalContent := strings.TrimSpace(content)
	if canonicalContent == "" {
		return uuid.New().String()
	}
	// Deterministic content-derived identity for every kind: the logical wake
	// {to,kind,content,trajectory,from} maps to one update_id, so a recovery
	// sweep re-minting the same wake after a restart hits the same durable
	// row (and attempt budget) instead of escaping the poison bound. Two
	// distinct occurrences with identical content are the same logical wake.

	// Length prefixes make the occurrence identity injective even when an
	// authored identifier contains a delimiter used by an older encoding.
	identity := make([]byte, 0, 256)
	for _, field := range []string{
		"choir:actor-dispatch:v2",
		strings.TrimSpace(ownerID),
		strings.TrimSpace(computerID),
		strings.TrimSpace(toAgentID),
		canonicalKind,
		canonicalContent,
		strings.TrimSpace(trajectoryID),
		strings.TrimSpace(fromAgentID),
	} {
		identity = binary.AppendUvarint(identity, uint64(len(field)))
		identity = append(identity, field...)
	}
	return uuid.NewSHA1(uuid.NameSpaceOID, identity).String()
}

var errTextureRecoveryBaseNotProcessed = errors.New("actorruntime: Texture recovery base is not processed")

// canonicalTextureDispatch upgrades every Texture wake to a complete
// Store-derived occurrence. Compatibility with the pre-repair producer digest
// exists only at this boundary: the durable actor row always receives the new
// exact identity and authenticated envelope.
func (a *Adapter) canonicalTextureDispatch(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string) (string, string, string, error) {
	if strings.TrimSpace(kind) != "coagent_result" || !deskmanifest.IsDocumentInbox(strings.TrimSpace(toAgentID)) {
		return content, trajectoryID, fromAgentID, nil
	}
	if occurrence, err := agentcore.DecodeTextureActorOccurrence(content); err == nil {
		if occurrence.OwnerID != ownerID || occurrence.ComputerID != computerID || occurrence.TargetAgentID != toAgentID {
			return "", "", "", fmt.Errorf("actorruntime: Texture occurrence envelope scope mismatch")
		}
		if strings.TrimSpace(trajectoryID) != "" && occurrence.TrajectoryID != strings.TrimSpace(trajectoryID) {
			return "", "", "", fmt.Errorf("actorruntime: Texture occurrence trajectory mismatch")
		}
		source := occurrence.ProducerAgentID
		if occurrence.Kind == agentcore.TextureActorOccurrenceDocumentRevision {
			source = "owner:" + occurrence.OwnerID
		}
		if strings.TrimSpace(fromAgentID) != "" && strings.TrimSpace(fromAgentID) != source {
			return "", "", "", fmt.Errorf("actorruntime: Texture occurrence source mismatch")
		}
		if occurrence.RecoveryRunID != "" || occurrence.RecoveryTailID != "" || occurrence.RecoveryHeadID != "" || occurrence.RecoveryMutation != "" {
			base := occurrence
			base.RecoveryRunID, base.RecoveryTailID, base.RecoveryHeadID, base.RecoveryMutation = "", "", "", ""
			baseContent, encodeErr := agentcore.EncodeTextureActorOccurrence(base)
			if encodeErr != nil {
				return "", "", "", encodeErr
			}
			baseID := actorDispatchUpdateID(ownerID, computerID, toAgentID, kind, baseContent, occurrence.TrajectoryID, source)
			exists, processed, statusErr := a.log.UpdateStatus(ctx, scopedActorMailboxID(ownerID, computerID, toAgentID), baseID)
			if statusErr != nil {
				return "", "", "", fmt.Errorf("actorruntime: inspect Texture recovery base: %w", statusErr)
			}
			if !exists || !processed {
				return "", "", "", errTextureRecoveryBaseNotProcessed
			}
		}
		return content, occurrence.TrajectoryID, source, nil
	}

	// Pre-repair producer wakes carried only the v2 update digest. Resolve it
	// against the exact target's pending canonical rows, refusing ambiguity.
	updates, err := a.store.ListAllPendingLifecycleUpdates(ctx, ownerID, computerID, toAgentID)
	if err != nil {
		return "", "", "", fmt.Errorf("actorruntime: resolve Texture producer occurrence: %w", err)
	}
	var matched *types.CoagentSourcePacket
	for i := range updates {
		candidate := updates[i]
		if candidate.Direction != types.LifecyclePacketDirectionProducerReport {
			continue
		}
		if strings.TrimSpace(content) == agentcore.LifecycleControlActorOccurrenceContent(candidate) ||
			strings.TrimSpace(content) == strings.TrimSpace(candidate.UpdateID) ||
			strings.TrimSpace(content) == strings.TrimSpace(candidate.Content) {
			if matched != nil {
				return "", "", "", fmt.Errorf("actorruntime: ambiguous legacy Texture producer occurrence")
			}
			copy := candidate
			matched = &copy
		}
	}
	if matched != nil {
		o, occurrenceErr := agentcore.TextureProducerReportOccurrence(*matched)
		if occurrenceErr != nil {
			return "", "", "", occurrenceErr
		}
		encoded, encodeErr := agentcore.EncodeTextureActorOccurrence(o)
		if encodeErr != nil {
			return "", "", "", encodeErr
		}
		return encoded, o.TrajectoryID, o.ProducerAgentID, nil
	}

	// Pre-repair owner wakes carried only the revision id and no authenticated
	// trajectory/source. Resolve the exact document-bound owner revision.
	// Lookup failures are transient — they retry on the next sweep; only a
	// resolved miss means the canonical occurrence is gone for good.
	docID := strings.TrimPrefix(strings.TrimSpace(toAgentID), deskmanifest.DocumentCustodianName()+":")
	// The legacy fallback resolves Texture's document and revision on the
	// dispatcher's context, which declares no reader: it reads as their
	// custodian (enforce flip section 6.7).
	doc, docErr := a.store.GetLifecycleDocument(objectgraph.WithCustodianReader(ctx, "choir.texture_document"), ownerID, computerID, docID)
	if docErr != nil && !errors.Is(docErr, store.ErrNotFound) {
		return "", "", "", fmt.Errorf("actorruntime: resolve Texture owner document %s: %w", docID, docErr)
	}
	if docErr == nil && strings.TrimSpace(doc.TrajectoryID) != "" {
		revision, revErr := a.store.GetLifecycleRevision(objectgraph.WithCustodianReader(ctx, "choir.texture_revision"), ownerID, computerID, strings.TrimSpace(content))
		if revErr != nil && !errors.Is(revErr, store.ErrNotFound) {
			return "", "", "", fmt.Errorf("actorruntime: resolve Texture owner revision: %w", revErr)
		}
		if revErr == nil && revision.AuthorKind == types.AuthorUser && revision.DocID == docID {
			o, occurrenceErr := agentcore.TextureDocumentRevisionOccurrence(revision, "", 0)
			if occurrenceErr != nil {
				return "", "", "", occurrenceErr
			}
			encoded, encodeErr := agentcore.EncodeTextureActorOccurrence(o)
			if encodeErr != nil {
				return "", "", "", encodeErr
			}
			return encoded, o.TrajectoryID, "owner:" + o.OwnerID, nil
		}
	}
	return "", "", "", fmt.Errorf("%w: %s -> %s", store.ErrNoPendingActorOccurrence, content, toAgentID)
}

// dispatch is the function hook that the runtime core calls to send actor
// messages. It is set via rt.SetCheckedDispatchActor(a.dispatch).
func (a *Adapter) dispatch(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string) error {
	return a.dispatchAt(ctx, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID, time.Time{})
}

// schedule appends a durable deferred update. Runtime calls it only in kernel
// mode, where actor.Runtime.Send hands delivery to the dispatcher due-index.
func (a *Adapter) schedule(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string, notBefore time.Time) error {
	if notBefore.IsZero() {
		return fmt.Errorf("actorruntime: schedule requires not_before")
	}
	return a.dispatchAt(ctx, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID, notBefore.UTC())
}

// disarm consumes a scheduled occurrence that is no longer owed, named by the
// same arguments schedule took (the update id is derived from them). One armed
// in the current activation is still in its emission buffer and is dropped
// there, with no write; one already durable is marked processed.
func (a *Adapter) disarm(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string) error {
	ownerID, computerID, toAgentID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(toAgentID)
	updateID := actorDispatchUpdateID(ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID)
	if buf := actor.EmissionsFromCtx(ctx); buf != nil && buf.Discard(updateID) {
		return nil
	}
	return a.log.MarkProcessed(ctx, scopedActorMailboxID(ownerID, computerID, toAgentID), updateID)
}

func (a *Adapter) dispatchAt(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string, notBefore time.Time) error {
	return a.dispatchAtMode(ctx, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID, notBefore, false)
}

// dispatchRedrive is the outbox-sweep delivery hook. A caller on this path
// asserts the wake is a re-drive of an open obligation, so a consumed tape row
// must not swallow it: when every member of the deterministic update_id family
// is already processed, mint a salted generation so the re-drive lands as a
// fresh tape row (cfa90b87/4158e48b: delivered 17:12, activation crashed,
// re-arm replayed a consumed row — a plain resend dedups into nothing and the
// pending control strands behind its dead bound run). The salt is
// family-size-derived, so concurrent re-drives collapse to the same id; a
// still-unprocessed family member suppresses a new generation. Ordinary
// dispatch/schedule callers keep pure replay dedup — channel_message replays,
// emission replays, and parked-run initial_dispatch re-dispatch rely on
// collapsing the same id.
func (a *Adapter) dispatchRedrive(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string) error {
	return a.dispatchAtMode(ctx, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID, time.Time{}, true)
}

func (a *Adapter) scheduleRedrive(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string, notBefore time.Time) error {
	if notBefore.IsZero() {
		return fmt.Errorf("actorruntime: schedule redrive requires not_before")
	}
	return a.dispatchAtMode(ctx, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID, notBefore.UTC(), true)
}

func (a *Adapter) dispatchAtMode(ctx context.Context, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID string, notBefore time.Time, redrive bool) error {
	ownerID, computerID, toAgentID = strings.TrimSpace(ownerID), strings.TrimSpace(computerID), strings.TrimSpace(toAgentID)
	if ownerID == "" || computerID == "" || toAgentID == "" {
		return fmt.Errorf("actorruntime: dispatch: owner_id, computer_id, and to_agent_id are required")
	}
	var canonicalErr error
	content, trajectoryID, fromAgentID, canonicalErr = a.canonicalTextureDispatch(ctx, ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID)
	if canonicalErr != nil {
		if errors.Is(canonicalErr, errTextureRecoveryBaseNotProcessed) {
			return nil
		}
		return canonicalErr
	}
	mailbox := scopedActorMailboxID(ownerID, computerID, toAgentID)
	updateID := actorDispatchUpdateID(ownerID, computerID, toAgentID, kind, content, trajectoryID, fromAgentID)
	if redrive && a.log != nil {
		familySize, familyPending, statusErr := a.log.RedriveFamilyStatus(ctx, mailbox, updateID)
		if statusErr == nil && familySize > 0 && !familyPending {
			updateID = fmt.Sprintf("%s#redrive-%d", updateID, familySize)
		}
	}
	u := actor.Update{
		UpdateID:     updateID,
		ToAgentID:    mailbox,
		FromAgentID:  fromAgentID,
		Kind:         kind,
		Content:      content,
		TrajectoryID: trajectoryID,
		CreatedAt:    time.Now().UTC(),
		NotBefore:    notBefore,
	}
	a.dispatchMu.Lock()
	if !a.dispatchReady {
		// Before actor delivery is released, dispatch success means the exact
		// occurrence is already durable in SQLite. A crash cannot lose a cold
		// activation or canonical lifecycle trigger in a process-local queue.
		_, err := a.log.Append(ctx, u)
		a.dispatchMu.Unlock()
		if err != nil {
			return fmt.Errorf("actorruntime: boot dispatch append: %w", err)
		}
		return nil
	}
	a.dispatchMu.Unlock()
	// Inside a dispatcher activation, emissions buffer into the fenced
	// commit: they become durable only when the activation's {emitted + head}
	// commit succeeds. Outside an activation (boot/API-initiated), send
	// immediately.
	if buf := actor.EmissionsFromCtx(ctx); buf != nil {
		buf.Add(u)
		return nil
	}
	return a.actorRT.Send(ctx, u)
}

func (a *Adapter) flushBootDispatches(ctx context.Context) error {
	for {
		a.dispatchMu.Lock()
		if len(a.bootDispatches) == 0 {
			a.dispatchReady = true
			a.dispatchMu.Unlock()
			return nil
		}
		pending := a.bootDispatches
		a.bootDispatches = nil
		a.dispatchMu.Unlock()

		for index, update := range pending {
			attempt := 0
			for {
				err := a.actorRT.Send(ctx, update)
				if err == nil {
					break
				}
				attempt++
				if attempt == 1 || attempt%20 == 0 {
					log.Printf("actorruntime: retry boot dispatch to %s: %v", update.ToAgentID, err)
				}
				timer := time.NewTimer(50 * time.Millisecond)
				select {
				case <-ctx.Done():
					if !timer.Stop() {
						<-timer.C
					}
					a.dispatchMu.Lock()
					a.bootDispatches = append(pending[index:], a.bootDispatches...)
					a.dispatchMu.Unlock()
					return ctx.Err()
				case <-timer.C:
				}
			}
		}
	}
}

// BindTextureOwner installs the concrete Texture lifecycle owner before actor
// processing begins. It is a direct owner composition, not a callback seam.
func (a *Adapter) BindTextureOwner(owner *textureowner.Handler) error {
	if owner == nil {
		return fmt.Errorf("actorruntime: bind Texture owner: nil owner")
	}
	if a.started {
		return fmt.Errorf("actorruntime: bind Texture owner after start")
	}
	a.textureOwner = owner
	a.handler.textureOwner = owner
	return nil
}

func (a *Adapter) migrateLegacyActorMailboxes(ctx context.Context) error {
	mailboxIDs, err := a.log.MailboxIdentities(ctx)
	if err != nil {
		return fmt.Errorf("inspect durable mailbox identities: %w", err)
	}
	plan := make([]actor.MailboxRebind, 0)
	var orphans []string
	for _, mailboxID := range mailboxIDs {
		if _, _, _, parseErr := parseScopedActorMailboxID(mailboxID); parseErr == nil {
			continue
		}
		agent, resolveErr := a.store.ResolveLegacyAgentScope(ctx, a.cfg.ComputerID, mailboxID)
		if resolveErr != nil {
			if errors.Is(resolveErr, store.ErrNotFound) {
				orphans = append(orphans, mailboxID)
				continue
			}
			return fmt.Errorf("resolve legacy durable mailbox %q: %w", mailboxID, resolveErr)
		}
		plan = append(plan, actor.MailboxRebind{
			LegacyID: mailboxID,
			ScopedID: scopedActorMailboxID(agent.OwnerID, agent.ComputerID, agent.AgentID),
		})
	}
	if len(orphans) > 0 {
		pruned, pruneErr := a.log.PruneMailboxes(ctx, orphans)
		if pruneErr != nil {
			return fmt.Errorf("prune orphaned legacy durable mailboxes: %w", pruneErr)
		}
		if pruned {
			log.Printf("actorruntime: pruned %d orphaned legacy durable mailboxes", len(orphans))
		}
	}
	migrated, err := a.log.RebindMailboxes(ctx, plan)
	if err != nil {
		return fmt.Errorf("rebind legacy durable mailboxes: %w", err)
	}
	if migrated {
		log.Printf("actorruntime: rebound %d legacy durable mailbox identities to owner/computer scope", len(plan))
	}
	mailboxIDs, err = a.log.MailboxIdentities(ctx)
	if err != nil {
		return fmt.Errorf("verify durable mailbox identities: %w", err)
	}
	for _, mailboxID := range mailboxIDs {
		if _, _, _, err := parseScopedActorMailboxID(mailboxID); err != nil {
			return fmt.Errorf("unsupported legacy durable mailbox %q: %w", mailboxID, err)
		}
	}
	return nil
}

// recoverParkedLifecycleMailboxSnapshots re-appends the exact canonical
// lifecycle-control occurrence only when a parked snapshot and a durable
// pending control agree. ReconcileParkedLifecycleCoagentWake derives the same
// content, and actorDispatchUpdateID is content-deterministic, so this boot
// convergence can only hit the existing SQLite tape row; it cannot mint a
// process-local wake or a second delivery identity.
func (a *Adapter) recoverParkedLifecycleMailboxSnapshots(ctx context.Context) error {
	mailboxIDs, err := a.log.MailboxIdentities(ctx)
	if err != nil {
		return fmt.Errorf("inspect lifecycle actor snapshots: %w", err)
	}
	for _, mailboxID := range mailboxIDs {
		ownerID, computerID, agentID, scopeErr := parseScopedActorMailboxID(mailboxID)
		if scopeErr != nil {
			return scopeErr
		}
		memory, loadErr := a.log.LoadSnapshot(ctx, mailboxID)
		if loadErr != nil {
			return fmt.Errorf("load lifecycle actor snapshot %q: %w", mailboxID, loadErr)
		}
		resume, decodeErr := decodeResumeState(memory)
		if decodeErr != nil {
			return fmt.Errorf("decode lifecycle actor snapshot %q: %w", mailboxID, decodeErr)
		}
		if strings.TrimSpace(resume.RunID) == "" {
			continue
		}
		rec, runErr := a.store.GetLifecycleRun(ctx, ownerID, computerID, resume.RunID)
		if runErr != nil {
			if errors.Is(runErr, store.ErrNotFound) {
				continue
			}
			return fmt.Errorf("load lifecycle actor snapshot run %s: %w", resume.RunID, runErr)
		}
		snapProfile, _ := agentprofile.Canonical(rec.AgentProfile)
		snapRole, _ := agentprofile.Canonical(rec.AgentRole)
		if rec.OwnerID != ownerID || rec.ComputerID != computerID || rec.AgentID != agentID ||
			!deskmanifest.SpawnsResearch(snapProfile) ||
			!deskmanifest.SpawnsResearch(snapRole) ||
			strings.TrimSpace(metadataString(rec.Metadata, "request_source")) != "lifecycle_texture_control" ||
			(rec.State != types.RunPassivated && rec.State != types.RunBlocked) {
			continue
		}
		pending, pendingErr := a.store.ListAllPendingLifecycleUpdates(ctx, ownerID, computerID, agentID)
		if pendingErr != nil {
			return fmt.Errorf("list lifecycle actor snapshot pending controls for run %s: %w", resume.RunID, pendingErr)
		}
		if len(pending) == 0 {
			continue
		}
		recovered, recoverErr := a.Runtime.ReconcileParkedLifecycleCoagentWake(ctx, ownerID, agentID, resume.RunID)
		if recoverErr != nil {
			return fmt.Errorf("recover lifecycle actor snapshot run %s: %w", resume.RunID, recoverErr)
		}
		if recovered == nil || strings.TrimSpace(recovered.RunID) != strings.TrimSpace(resume.RunID) ||
			strings.TrimSpace(metadataString(recovered.Metadata, "request_source")) != "lifecycle_texture_control" {
			return fmt.Errorf("recover lifecycle actor snapshot run %s returned noncanonical run", resume.RunID)
		}
	}
	return nil
}

// Start keeps actor delivery paused while the generic core and concrete Texture
// owner reconcile durable state. Only after both scans finish are boot
// dispatches released and the actor log swept.
func (a *Adapter) Start(ctx context.Context) error {
	if err := a.migrateLegacyActorMailboxes(ctx); err != nil {
		return fmt.Errorf("actorruntime: %w", err)
	}
	if a.textureOwner == nil {
		subjects, err := a.Runtime.Store().ListLifecycleSubjects(ctx, a.Runtime.TextureComputerID())
		if err != nil {
			return fmt.Errorf("actorruntime: inspect durable Texture subjects: %w", err)
		}
		for _, subject := range subjects {
			subjectProfile, _ := agentprofile.Canonical(subject.Profile)
			subjectRole, _ := agentprofile.Canonical(subject.Role)
			if subjectProfile == deskmanifest.DocumentCustodianName() ||
				subjectRole == deskmanifest.DocumentCustodianName() ||
				deskmanifest.IsDocumentInbox(strings.TrimSpace(subject.AgentID)) {
				return fmt.Errorf("actorruntime: Texture owner is not bound for durable subject %s", subject.AgentID)
			}
		}
	}
	if err := a.recoverParkedLifecycleMailboxSnapshots(ctx); err != nil {
		return fmt.Errorf("actorruntime: recover lifecycle actor snapshots: %w", err)
	}
	// Refresh-runtime may intentionally remove the persistent updater current
	// pointer. Rejoin the immutable baseline before the service is considered
	// started; failures remain observable as a fail-closed 503 at the surface.
	if err := ensureSurfaceWithRetry(ctx, 10, 250*time.Millisecond, a.Runtime.EnsureComputerSurface); err != nil {
		log.Printf("actorruntime: computer surface baseline bootstrap deferred: %v", err)
	}
	a.Runtime.Start(ctx)
	if a.textureOwner != nil {
		if err := a.textureOwner.Start(ctx); err != nil {
			return fmt.Errorf("actorruntime: reconcile Texture owner: %w", err)
		}
	}
	if err := a.flushBootDispatches(ctx); err != nil {
		return fmt.Errorf("actorruntime: boot dispatch flush: %w", err)
	}
	// Kernel mode: the dispatcher's pending projection is the recovery rule -
	// no boot sweep. Start the dispatcher loop.
	a.actorRT.StartKernel(ctx)
	a.startOnce.Do(func() { a.started = true })
	return nil
}

// Stop gracefully shuts down the actor runtime and the runtime core.
func (a *Adapter) Stop() {
	a.actorRT.Stop()
	a.Runtime.Stop()
	if a.logReadDB != nil {
		_ = a.logReadDB.Close()
	}
	if a.logDB != nil {
		_ = a.logDB.Close()
	}
}

// processedActorContentAge is how long a processed update keeps its content;
// processedActorContentBatch and processedActorContentPause pace the writes.
const (
	processedActorContentAge   = 7 * 24 * time.Hour
	processedActorContentBatch = 500
	processedActorContentPause = 250 * time.Millisecond
)

// PruneProcessedActorContent blanks the content of actor updates processed
// more than 7 days ago, in small batches, keeping every row
// (actor.SQLiteLog.PruneProcessedContent). The store's retirement wake runs it.
func (a *Adapter) PruneProcessedActorContent(ctx context.Context) (int64, error) {
	return a.log.DrainProcessedContent(ctx, time.Now().UTC().Add(-processedActorContentAge), processedActorContentBatch, processedActorContentPause)
}

// actorLogPath derives the actor log SQLite file path from the store path.
func actorLogPath(storePath string) string {
	dir := filepath.Dir(storePath)
	base := filepath.Base(storePath)
	return filepath.Join(dir, base+"-actor.db")
}

// Cleanup removes the actor log file (for tests).
func (a *Adapter) cleanupLog() {
	if a.logReadDB != nil {
		_ = a.logReadDB.Close()
		a.logReadDB = nil
	}
	if a.logDB != nil {
		_ = a.logDB.Close()
		a.logDB = nil
	}
	if a.logPath != "" {
		_ = os.Remove(a.logPath)
		_ = os.Remove(a.logPath + "-wal")
		_ = os.Remove(a.logPath + "-shm")
	}
}

// ensureSurfaceWithRetry retries the boot-time computer surface bootstrap
// while its error changes (the updater may still be settling). The same
// error twice in a row is a verdict about disk state, not a race, so it
// stops there instead of spending the whole budget on every boot.
func ensureSurfaceWithRetry(ctx context.Context, attempts int, delay time.Duration, ensure func(context.Context) error) error {
	var last error
	for attempt := range attempts {
		err := ensure(ctx)
		if err == nil {
			return nil
		}
		if last != nil && err.Error() == last.Error() {
			return err
		}
		last = err
		if attempt == attempts-1 {
			break
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(delay):
		}
	}
	return last
}
