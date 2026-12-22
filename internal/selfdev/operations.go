package selfdev

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
)

const (
	StateRequested        = "requested"
	StateExecuting        = "executing"
	StateFrozen           = "frozen"
	StateVerified         = "verified"
	StateAwaitingApproval = "awaiting_approval"
	StateAccepted         = "accepted"
	StateMaterializing    = "materializing"
	StateApplied          = "applied"
	StateRejected         = "rejected"
	StateRollbackPending  = "rollback_pending"
	StateRolledBack       = "rolled_back"
	StateFailed           = "failed"
	StateDegraded         = "degraded"
)

var (
	ErrConflict          = errors.New("self-development operation conflict")
	ErrInvalidTransition = errors.New("invalid self-development operation transition")
	ErrOperationNotFound = errors.New("self-development operation not found")
	// ErrOperationOpen refuses a new operation while another on the same
	// computer is unsettled: one open operation per computer until one has
	// been shown to work end to end
	// (docs/problems/selfdev-zombie-operations-pin-owner-computer-2026-10-10.md).
	ErrOperationOpen = errors.New("another self-development operation is open on this computer")
)

// OpenStates are the unsettled states. Applied is settled: its rollback opens
// a new rollback_pending operation.
// AllStates lists every operation state, open and settled.
var AllStates = []string{StateRequested, StateExecuting, StateFrozen, StateVerified, StateAwaitingApproval, StateAccepted, StateMaterializing, StateApplied, StateRejected, StateRollbackPending, StateRolledBack, StateFailed, StateDegraded}

var OpenStates = []string{StateRequested, StateExecuting, StateFrozen, StateVerified, StateAwaitingApproval, StateAccepted, StateMaterializing, StateRollbackPending, StateDegraded}

// StackChangingStates are the open states in which an operation is changing,
// or about to change, the applied stack or the served `current` release: the
// owner has decided (accepted), the updater is installing (materializing), a
// rollback is installing (rollback_pending), or an apply landed with its tail
// unsettled (degraded). An open operation in any other state (a candidate
// being built, or awaiting_approval) is parked: it waits on a decision and
// changes neither.
var StackChangingStates = []string{StateAccepted, StateMaterializing, StateRollbackPending, StateDegraded}

// PreDecisionStates are the states a desk run drives forward with its tools.
// When that run is gone, nothing else advances them.
var PreDecisionStates = []string{StateRequested, StateExecuting, StateFrozen, StateVerified}

type DBProvider interface {
	DB() *sql.DB
}

type HeadReader interface {
	Head(context.Context, string) (*computerevent.Head, error)
}

// ProjectionSink is the trusted event-tape seam for self-development state.
// Production binds it to the VM Store; unbound stores remain a direct-SQL test
// seam only.
type ProjectionSink interface {
	AppendProjectionOps(context.Context, []computerevent.ProjectionOp) error
}

type Operation struct {
	IdempotencyKey         string   `json:"-"`
	OperationID            string   `json:"operation_id"`
	RequestCommitment      string   `json:"request_commitment"`
	ComputerID             string   `json:"computer_id"`
	TrajectoryID           string   `json:"trajectory_id"`
	CapsuleID              string   `json:"capsule_id,omitempty"`
	BaseHead               string   `json:"base_head"`
	PromptArtifactRef      string   `json:"prompt_artifact_ref"`
	BundleDigest           string   `json:"bundle_digest,omitempty"`
	ReleaseDigest          string   `json:"release_digest,omitempty"`
	CodeRef                string   `json:"code_ref,omitempty"`
	ArtifactProgramRef     string   `json:"artifact_program_ref,omitempty"`
	VerifierRefs           []string `json:"verifier_refs"`
	DecisionActor          string   `json:"decision_actor,omitempty"`
	DecisionEvent          string   `json:"decision_event,omitempty"`
	DecisionReceipt        string   `json:"decision_receipt,omitempty"`
	DesiredHead            string   `json:"desired_head"`
	EffectiveHead          string   `json:"effective_head"`
	MaterializationReceipt string   `json:"materialization_receipt,omitempty"`
	CheckpointRef          string   `json:"checkpoint_ref,omitempty"`
	RouteCertificate       string   `json:"route_certificate,omitempty"`
	RouteGeneration        *uint64  `json:"route_generation,omitempty"`
	RouteReceipt           string   `json:"route_receipt,omitempty"`
	ModeReceipt            string   `json:"mode_receipt,omitempty"`
	LifecycleReceipt       string   `json:"lifecycle_receipt,omitempty"`
	State                  string   `json:"state"`
	TerminalError          string   `json:"error,omitempty"`
	// LastIntentError is the most recent non-terminal authority refusal
	// recorded by a bound cell (freeze/verify rejected in reduce). It is
	// informational, never a state: a later successful intent does not
	// imply the field is stale, and terminal failure lands in
	// TerminalError instead.
	LastIntentError string `json:"last_intent_error,omitempty"`
	CreatedAt       string `json:"created_at"`
	UpdatedAt       string `json:"updated_at"`
	// Kind is the layer the operation changes, set at freeze from the
	// classification of its source patch (docs/design/
	// package-operation-decision-2026-11-06.md 2.3): KindPackage for a
	// package-only patch, otherwise empty (a platform operation; rows from
	// before the field read empty too).
	Kind string `json:"kind,omitempty"`
	// PackageReleaseID and PackageInstallID are the Library release a
	// package operation published and the install it made on this computer.
	// They are never ReleaseDigest, which stays empty for a package
	// operation so the platform release readers never match it.
	PackageReleaseID string `json:"package_release_id,omitempty"`
	PackageInstallID string `json:"package_install_id,omitempty"`
}

// KindPackage marks a package operation (Operation.Kind).
const KindPackage = "package"

// IsPackage reports whether the operation changes a package, not the
// platform.
func (o Operation) IsPackage() bool { return o.Kind == KindPackage }

type StartRequest struct {
	ComputerID        string `json:"computer_id"`
	IdempotencyKey    string `json:"idempotency_key"`
	PromptArtifactRef string `json:"prompt_artifact_ref"`
	OperationID       string `json:"-"`
	TrajectoryID      string `json:"-"`
	BaseHead          string `json:"-"`
	RequestCommitment string `json:"-"`
}

type RollbackStartRequest struct {
	ComputerID        string
	IdempotencyKey    string
	RequestCommitment string
	RollbackEvent     string
	DecisionActor     string
	CurrentDesired    string
	CurrentEffective  string
	Target            Operation
	RouteGeneration   uint64
}

type BaselineRequest struct {
	ComputerID             string
	IdempotencyKey         string
	EventHead              string
	StateCommitment        string
	ReleaseDigest          string
	CodeRef                string
	ArtifactProgramRef     string
	VerifierRefs           []string
	MaterializationReceipt string
	CheckpointRef          string
	RouteReceipt           string
	RouteGeneration        uint64
}

type Store struct {
	db         *sql.DB
	readDB     *sql.DB
	heads      HeadReader
	now        func() time.Time
	projection ProjectionSink
	writeMu    sync.Mutex
}

func NewStore(db DBProvider, heads HeadReader) (*Store, error) {
	if db == nil || db.DB() == nil || heads == nil {
		return nil, fmt.Errorf("self-development operations: embedded store and event projection are required")
	}
	store := &Store{db: db.DB(), heads: heads, now: func() time.Time { return time.Now().UTC() }}
	// The runtime store offers a read pool on the same file. Taking it here
	// covers every construction site, including the one after a restore.
	if pooled, ok := db.(interface{ ReadDB() *sql.DB }); ok {
		store.SetReadDB(pooled.ReadDB())
	}
	return store, nil
}

// SetReadDB routes read-only queries to db, a WAL read pool on the same file,
// so they never queue on the one write connection.
func (s *Store) SetReadDB(db *sql.DB) {
	if s != nil {
		s.readDB = db
	}
}

func (s *Store) reader() *sql.DB {
	if s.readDB != nil {
		return s.readDB
	}
	return s.db
}

// BindProjectionSink routes all production operation/start-intent mutations to
// event projection. It is intentionally separate from NewStore so tests can
// exercise the store without constructing a computer event authority.
func (s *Store) BindProjectionSink(sink ProjectionSink) {
	if s != nil {
		s.projection = sink
	}
}

func (s *Store) BindStartIntent(ctx context.Context, computerID, idempotencyKey, requestCommitment string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	computerID = strings.TrimSpace(computerID)
	idempotencyKey = strings.TrimSpace(idempotencyKey)
	requestCommitment = strings.TrimSpace(requestCommitment)
	if computerID == "" || idempotencyKey == "" || !computerevent.IsSHA256(requestCommitment) {
		return fmt.Errorf("self-development start intent: complete canonical binding is required")
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	var stored string
	err := s.reader().QueryRowContext(ctx, `SELECT request_commitment FROM self_development_start_intents WHERE computer_id=? AND idempotency_key=?`, computerID, idempotencyKey).Scan(&stored)
	if err == nil {
		if stored != requestCommitment {
			return fmt.Errorf("%w: start request commitment changed", ErrConflict)
		}
		return nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("self-development start intent: read: %w", err)
	}
	if s.projection != nil {
		return s.appendStartIntentProjection(ctx, computerevent.SelfDevelopmentStartIntentProjection{
			ComputerID: computerID, IdempotencyKey: idempotencyKey,
			RequestCommitment: requestCommitment, CreatedAt: now.Format(time.RFC3339Nano),
		})
	}
	if _, err := s.db.ExecContext(ctx, `INSERT INTO self_development_start_intents (computer_id, idempotency_key, request_commitment, created_at) VALUES (?, ?, ?, ?)`, computerID, idempotencyKey, requestCommitment, now); err != nil {
		return fmt.Errorf("self-development start intent: persist: %w", err)
	}
	return nil
}

func (s *Store) Start(ctx context.Context, request StartRequest) (Operation, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	request.ComputerID = strings.TrimSpace(request.ComputerID)
	request.IdempotencyKey = strings.TrimSpace(request.IdempotencyKey)
	request.PromptArtifactRef = strings.TrimSpace(request.PromptArtifactRef)
	if request.ComputerID == "" || request.IdempotencyKey == "" || !isArtifactRef(request.PromptArtifactRef) {
		return Operation{}, fmt.Errorf("self-development operation: complete target, idempotency key, and prompt artifact are required")
	}
	commitment := strings.TrimSpace(request.RequestCommitment)
	if commitment == "" {
		var err error
		commitment, err = startRequestCommitment(request)
		if err != nil {
			return Operation{}, err
		}
	}
	if existing, found, err := s.byIdempotency(ctx, request.ComputerID, request.IdempotencyKey); err != nil || found {
		if found && existing.RequestCommitment != commitment {
			return Operation{}, fmt.Errorf("%w: idempotency commitment changed", ErrConflict)
		}
		return existing, err
	}
	if open, found, err := s.OpenOperation(ctx, request.ComputerID); err != nil {
		return Operation{}, err
	} else if found {
		return Operation{}, fmt.Errorf("%w: %s is %s", ErrOperationOpen, open.OperationID, open.State)
	}
	head, err := s.heads.Head(ctx, request.ComputerID)
	if err != nil {
		return Operation{}, err
	}
	if head == nil {
		return Operation{}, fmt.Errorf("self-development operation: GenesisImported is required")
	}
	operationID := strings.TrimSpace(request.OperationID)
	if operationID == "" {
		operationID = "selfdev-" + uuid.NewString()
	}
	trajectoryID := strings.TrimSpace(request.TrajectoryID)
	if trajectoryID == "" {
		trajectoryID = "trajectory-" + uuid.NewString()
	}
	baseHead := strings.TrimSpace(request.BaseHead)
	if baseHead == "" {
		baseHead = head.CanonicalEventHead
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	operation := Operation{
		IdempotencyKey: request.IdempotencyKey,
		OperationID:    operationID, RequestCommitment: commitment, ComputerID: request.ComputerID,
		TrajectoryID: trajectoryID, BaseHead: baseHead, PromptArtifactRef: request.PromptArtifactRef,
		VerifierRefs: []string{}, DesiredHead: head.DesiredEventHead, EffectiveHead: head.EffectiveEventHead,
		State: StateRequested, CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
	}
	if s.projection != nil {
		if err := s.appendOperationProjection(ctx, operation, ""); err != nil {
			return Operation{}, fmt.Errorf("self-development operation: project: %w", err)
		}
		return operation, nil
	}
	_, err = s.db.ExecContext(ctx, `INSERT INTO self_development_operations (operation_id, computer_id, idempotency_key, request_commitment, trajectory_id, base_head, prompt_artifact_ref, verifier_refs_json, desired_head, effective_head, state, created_at, updated_at) VALUES (?, ?, ?, ?, ?, ?, ?, '[]', ?, ?, ?, ?, ?)`, operation.OperationID, operation.ComputerID, request.IdempotencyKey, operation.RequestCommitment, operation.TrajectoryID, operation.BaseHead, operation.PromptArtifactRef, operation.DesiredHead, operation.EffectiveHead, operation.State, now, now)
	if err != nil {
		if retry, found, readErr := s.byIdempotency(ctx, request.ComputerID, request.IdempotencyKey); readErr == nil && found {
			if retry.RequestCommitment != commitment {
				return Operation{}, fmt.Errorf("%w: idempotency commitment changed", ErrConflict)
			}
			return retry, nil
		}
		return Operation{}, fmt.Errorf("self-development operation: persist: %w", err)
	}
	return operation, nil
}

func (s *Store) GetByIdempotency(ctx context.Context, computerID, idempotencyKey string) (Operation, bool, error) {
	return s.byIdempotency(ctx, strings.TrimSpace(computerID), strings.TrimSpace(idempotencyKey))
}

func (s *Store) Get(ctx context.Context, computerID, operationID string) (Operation, error) {
	return scanOperation(s.reader().QueryRowContext(ctx, operationSelect+` WHERE computer_id=? AND operation_id=?`, strings.TrimSpace(computerID), strings.TrimSpace(operationID)))
}

// ListByTrajectory returns every operation on one trajectory, oldest first.
// A trajectory can carry several (one per assignment that froze, C1e D2), so
// a trajectory-wide caller lists them and picks explicitly.
func (s *Store) ListByTrajectory(ctx context.Context, computerID, trajectoryID string) ([]Operation, error) {
	rows, err := s.reader().QueryContext(ctx, operationSelect+` WHERE computer_id=? AND trajectory_id=? ORDER BY created_at, operation_id`, strings.TrimSpace(computerID), strings.TrimSpace(trajectoryID))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	operations := make([]Operation, 0)
	for rows.Next() {
		operation, err := scanOperation(rows)
		if err != nil {
			return nil, err
		}
		operations = append(operations, operation)
	}
	return operations, rows.Err()
}

func (s *Store) GetByEffectiveHead(ctx context.Context, computerID, effectiveHead string) (Operation, error) {
	return scanOperation(s.reader().QueryRowContext(ctx, operationSelect+` WHERE computer_id=? AND effective_head=? AND state IN (?,?) ORDER BY updated_at DESC LIMIT 1`, strings.TrimSpace(computerID), strings.TrimSpace(effectiveHead), StateApplied, StateRolledBack))
}

func (s *Store) ListByStates(ctx context.Context, computerID string, states ...string) ([]Operation, error) {
	if len(states) == 0 {
		return []Operation{}, nil
	}
	placeholders := make([]string, len(states))
	args := make([]any, 0, len(states)+1)
	args = append(args, strings.TrimSpace(computerID))
	for index, state := range states {
		placeholders[index] = "?"
		args = append(args, strings.TrimSpace(state))
	}
	rows, err := s.reader().QueryContext(ctx, operationSelect+` WHERE computer_id=? AND state IN (`+strings.Join(placeholders, ",")+`) ORDER BY created_at`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	operations := make([]Operation, 0)
	for rows.Next() {
		operation, err := scanOperation(rows)
		if err != nil {
			return nil, err
		}
		operations = append(operations, operation)
	}
	return operations, rows.Err()
}

// OpenOperation returns the computer's oldest unsettled operation, if any.
func (s *Store) OpenOperation(ctx context.Context, computerID string) (Operation, bool, error) {
	open, err := s.ListByStates(ctx, computerID, OpenStates...)
	if err != nil || len(open) == 0 {
		return Operation{}, false, err
	}
	return open[0], true, nil
}

// StackChangingOperation returns the computer's oldest operation that is
// changing the stack or `current` (StackChangingStates), if any. A parked
// operation does not count.
func (s *Store) StackChangingOperation(ctx context.Context, computerID string) (Operation, bool, error) {
	open, err := s.ListByStates(ctx, computerID, StackChangingStates...)
	if err != nil || len(open) == 0 {
		return Operation{}, false, err
	}
	return open[0], true, nil
}

func (s *Store) RecordAppliedBaseline(ctx context.Context, request BaselineRequest) (Operation, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if request.ComputerID == "" || request.IdempotencyKey == "" || !computerevent.IsSHA256(request.EventHead) ||
		!computerevent.IsSHA256(request.StateCommitment) || !computerevent.IsSHA256(request.ReleaseDigest) ||
		request.CodeRef == "" || request.ArtifactProgramRef == "" || len(request.VerifierRefs) == 0 ||
		!computerevent.IsSHA256(request.VerifierRefs[0]) || !computerevent.IsSHA256(request.MaterializationReceipt) ||
		request.CheckpointRef == "" || request.RouteReceipt == "" || request.RouteGeneration == 0 {
		return Operation{}, fmt.Errorf("self-development baseline: complete immutable bindings are required")
	}
	if existing, found, err := s.byIdempotency(ctx, request.ComputerID, request.IdempotencyKey); err != nil {
		return Operation{}, err
	} else if found {
		if existing.EffectiveHead != request.EventHead || existing.ReleaseDigest != request.ReleaseDigest ||
			existing.CodeRef != request.CodeRef || existing.ArtifactProgramRef != request.ArtifactProgramRef ||
			existing.MaterializationReceipt != request.MaterializationReceipt || existing.CheckpointRef != request.CheckpointRef ||
			len(existing.VerifierRefs) != len(request.VerifierRefs) || existing.VerifierRefs[0] != request.VerifierRefs[0] ||
			existing.RouteReceipt != request.RouteReceipt || existing.RouteGeneration == nil || *existing.RouteGeneration != request.RouteGeneration {
			return Operation{}, fmt.Errorf("%w: genesis baseline binding changed", ErrConflict)
		}
		return existing, nil
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	operation := Operation{
		IdempotencyKey: request.IdempotencyKey,
		OperationID:    "genesis-" + uuid.NewString(), RequestCommitment: request.StateCommitment, ComputerID: request.ComputerID,
		TrajectoryID: "trajectory-genesis-" + uuid.NewString(), BaseHead: request.EventHead,
		PromptArtifactRef: request.CheckpointRef, BundleDigest: request.ReleaseDigest, ReleaseDigest: request.ReleaseDigest,
		CodeRef: request.CodeRef, ArtifactProgramRef: request.ArtifactProgramRef, VerifierRefs: append([]string(nil), request.VerifierRefs...),
		DecisionActor: "external-owner-genesis", DecisionEvent: request.EventHead,
		DesiredHead: request.EventHead, EffectiveHead: request.EventHead, MaterializationReceipt: request.MaterializationReceipt,
		CheckpointRef: request.CheckpointRef, RouteReceipt: request.RouteReceipt, RouteGeneration: &request.RouteGeneration,
		State: StateApplied, CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
	}
	verifiers, _ := json.Marshal(operation.VerifierRefs)
	if s.projection != nil {
		if err := s.appendOperationProjection(ctx, operation, ""); err != nil {
			return Operation{}, err
		}
		return operation, nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO self_development_operations (operation_id, computer_id, idempotency_key, request_commitment, trajectory_id, base_head, prompt_artifact_ref, bundle_digest, release_digest, code_ref, artifact_program_ref, verifier_refs_json, decision_actor, decision_event, desired_head, effective_head, materialization_receipt, checkpoint_ref, route_receipt, route_generation, state, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		operation.OperationID, operation.ComputerID, request.IdempotencyKey, operation.RequestCommitment, operation.TrajectoryID, operation.BaseHead, operation.PromptArtifactRef, operation.BundleDigest, operation.ReleaseDigest, operation.CodeRef, operation.ArtifactProgramRef, string(verifiers), operation.DecisionActor, operation.DecisionEvent, operation.DesiredHead, operation.EffectiveHead, operation.MaterializationReceipt, operation.CheckpointRef, operation.RouteReceipt, request.RouteGeneration, operation.State, now, now)
	if err != nil {
		return Operation{}, err
	}
	return operation, nil
}

func (s *Store) StartRollback(ctx context.Context, request RollbackStartRequest) (Operation, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	request.ComputerID, request.IdempotencyKey = strings.TrimSpace(request.ComputerID), strings.TrimSpace(request.IdempotencyKey)
	if request.ComputerID == "" || request.IdempotencyKey == "" || !computerevent.IsSHA256(request.RequestCommitment) || !computerevent.IsSHA256(request.RollbackEvent) ||
		!computerevent.IsSHA256(request.CurrentDesired) || !computerevent.IsSHA256(request.CurrentEffective) || request.RouteGeneration == 0 ||
		request.Target.ComputerID != request.ComputerID || (request.Target.State != StateApplied && request.Target.State != StateRolledBack) || !computerevent.IsSHA256(request.Target.EffectiveHead) ||
		!computerevent.IsSHA256(request.Target.BundleDigest) || !computerevent.IsSHA256(request.Target.ReleaseDigest) || request.Target.CodeRef == "" || request.Target.ArtifactProgramRef == "" ||
		len(request.Target.VerifierRefs) == 0 || !computerevent.IsSHA256(request.Target.VerifierRefs[0]) ||
		request.Target.MaterializationReceipt == "" || request.Target.CheckpointRef == "" || request.Target.RouteReceipt == "" {
		return Operation{}, fmt.Errorf("self-development rollback: complete current and prior applied bindings are required")
	}
	if existing, found, err := s.byIdempotency(ctx, request.ComputerID, request.IdempotencyKey); err != nil || found {
		if found && existing.RequestCommitment != request.RequestCommitment {
			return Operation{}, fmt.Errorf("%w: rollback idempotency commitment changed", ErrConflict)
		}
		return existing, err
	}
	// One operation changes the stack at a time, checked inside the write lock.
	if open, found, err := s.StackChangingOperation(ctx, request.ComputerID); err != nil {
		return Operation{}, err
	} else if found {
		return Operation{}, fmt.Errorf("%w: %s is %s", ErrOperationOpen, open.OperationID, open.State)
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	operation := Operation{
		IdempotencyKey: request.IdempotencyKey,
		OperationID:    "rollback-" + uuid.NewString(), RequestCommitment: request.RequestCommitment, ComputerID: request.ComputerID,
		TrajectoryID: "trajectory-rollback-" + uuid.NewString(), BaseHead: request.Target.EffectiveHead, PromptArtifactRef: request.Target.CheckpointRef,
		BundleDigest: request.Target.BundleDigest, ReleaseDigest: request.Target.ReleaseDigest,
		CodeRef: request.Target.CodeRef, ArtifactProgramRef: request.Target.ArtifactProgramRef,
		VerifierRefs:  append([]string(nil), request.Target.VerifierRefs...),
		DecisionActor: request.DecisionActor, DecisionEvent: request.RollbackEvent,
		DesiredHead: request.CurrentDesired, EffectiveHead: request.CurrentEffective,
		MaterializationReceipt: request.Target.MaterializationReceipt, CheckpointRef: request.Target.CheckpointRef,
		RouteReceipt: request.Target.RouteReceipt, RouteGeneration: &request.RouteGeneration, State: StateRollbackPending,
		CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
	}
	verifiers, _ := json.Marshal(operation.VerifierRefs)
	if s.projection != nil {
		if err := s.appendOperationProjection(ctx, operation, ""); err != nil {
			return Operation{}, err
		}
		return operation, nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO self_development_operations (operation_id, computer_id, idempotency_key, request_commitment, trajectory_id, base_head, prompt_artifact_ref, bundle_digest, release_digest, code_ref, artifact_program_ref, verifier_refs_json, decision_actor, decision_event, desired_head, effective_head, materialization_receipt, checkpoint_ref, route_receipt, route_generation, state, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		operation.OperationID, operation.ComputerID, request.IdempotencyKey, operation.RequestCommitment, operation.TrajectoryID, operation.BaseHead, operation.PromptArtifactRef, operation.BundleDigest, operation.ReleaseDigest, operation.CodeRef, operation.ArtifactProgramRef, string(verifiers), operation.DecisionActor, operation.DecisionEvent, operation.DesiredHead, operation.EffectiveHead, operation.MaterializationReceipt, operation.CheckpointRef, operation.RouteReceipt, request.RouteGeneration, operation.State, now, now)
	if err != nil {
		if replay, found, readErr := s.byIdempotency(ctx, request.ComputerID, request.IdempotencyKey); readErr == nil && found && replay.RequestCommitment == request.RequestCommitment {
			return replay, nil
		}
		return Operation{}, err
	}
	return operation, nil
}

// BaseRestoreStartRequest opens a revert whose target is the booted base
// release, not an earlier applied operation (design selfdev-apply-and-revert
// 3.5, R3 build note). The target has no verification evidence, so the row
// carries no verifier refs; its target is the base manifest digest and its
// subject is the reverted operation.
type BaseRestoreStartRequest struct {
	ComputerID         string
	IdempotencyKey     string
	RequestCommitment  string
	RollbackEvent      string
	DecisionActor      string
	CurrentDesired     string
	CurrentEffective   string
	PriorEffectiveHead string
	RevertedOperation  string
	TrajectoryID       string
	BaseReleaseDigest  string
	CodeRef            string
	ArtifactProgramRef string
	RouteGeneration    uint64
}

// BaseRestorePrefix marks a rollback row whose target is the booted base. The
// reverted operation id follows it in prompt_artifact_ref.
const BaseRestorePrefix = "base-restore:"

// IsBaseRestore reports whether the operation is a base-restore revert.
func IsBaseRestore(operation Operation) bool {
	return strings.HasPrefix(operation.OperationID, "rollback-") && strings.HasPrefix(operation.PromptArtifactRef, BaseRestorePrefix)
}

// BaseRestoreSubject is the operation a base-restore revert reverted.
func BaseRestoreSubject(operation Operation) string {
	return strings.TrimPrefix(operation.PromptArtifactRef, BaseRestorePrefix)
}

func (s *Store) StartBaseRestore(ctx context.Context, request BaseRestoreStartRequest) (Operation, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	request.ComputerID, request.IdempotencyKey = strings.TrimSpace(request.ComputerID), strings.TrimSpace(request.IdempotencyKey)
	if request.ComputerID == "" || request.IdempotencyKey == "" || strings.TrimSpace(request.RevertedOperation) == "" ||
		!computerevent.IsSHA256(request.RequestCommitment) || !computerevent.IsSHA256(request.RollbackEvent) ||
		!computerevent.IsSHA256(request.CurrentDesired) || !computerevent.IsSHA256(request.CurrentEffective) ||
		!computerevent.IsSHA256(request.PriorEffectiveHead) || !computerevent.IsSHA256(request.BaseReleaseDigest) ||
		request.CodeRef == "" || request.ArtifactProgramRef == "" {
		return Operation{}, fmt.Errorf("self-development base restore: complete current bindings and the base release are required")
	}
	if existing, found, err := s.byIdempotency(ctx, request.ComputerID, request.IdempotencyKey); err != nil || found {
		if found && existing.RequestCommitment != request.RequestCommitment {
			return Operation{}, fmt.Errorf("%w: base restore idempotency commitment changed", ErrConflict)
		}
		return existing, err
	}
	// One operation changes the stack at a time, checked inside the write lock.
	if open, found, err := s.StackChangingOperation(ctx, request.ComputerID); err != nil {
		return Operation{}, err
	} else if found {
		return Operation{}, fmt.Errorf("%w: %s is %s", ErrOperationOpen, open.OperationID, open.State)
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	trajectoryID := strings.TrimSpace(request.TrajectoryID)
	if trajectoryID == "" {
		trajectoryID = "trajectory-rollback-" + uuid.NewString()
	}
	operation := Operation{
		IdempotencyKey: request.IdempotencyKey,
		OperationID:    "rollback-" + uuid.NewString(), RequestCommitment: request.RequestCommitment, ComputerID: request.ComputerID,
		TrajectoryID: trajectoryID, BaseHead: request.PriorEffectiveHead, PromptArtifactRef: BaseRestorePrefix + request.RevertedOperation,
		BundleDigest: request.BaseReleaseDigest, ReleaseDigest: request.BaseReleaseDigest,
		CodeRef: request.CodeRef, ArtifactProgramRef: request.ArtifactProgramRef, VerifierRefs: []string{},
		DecisionActor: request.DecisionActor, DecisionEvent: request.RollbackEvent,
		DesiredHead: request.CurrentDesired, EffectiveHead: request.CurrentEffective,
		State: StateRollbackPending, CreatedAt: now.Format(time.RFC3339Nano), UpdatedAt: now.Format(time.RFC3339Nano),
	}
	if request.RouteGeneration > 0 {
		generation := request.RouteGeneration
		operation.RouteGeneration = &generation
	}
	if s.projection != nil {
		if err := s.appendOperationProjection(ctx, operation, ""); err != nil {
			return Operation{}, err
		}
		return operation, nil
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO self_development_operations (operation_id, computer_id, idempotency_key, request_commitment, trajectory_id, base_head, prompt_artifact_ref, bundle_digest, release_digest, code_ref, artifact_program_ref, verifier_refs_json, decision_actor, decision_event, desired_head, effective_head, materialization_receipt, checkpoint_ref, route_receipt, route_generation, state, created_at, updated_at) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		operation.OperationID, operation.ComputerID, request.IdempotencyKey, operation.RequestCommitment, operation.TrajectoryID, operation.BaseHead, operation.PromptArtifactRef, operation.BundleDigest, operation.ReleaseDigest, operation.CodeRef, operation.ArtifactProgramRef, "[]", operation.DecisionActor, operation.DecisionEvent, operation.DesiredHead, operation.EffectiveHead, "", "", "", operation.RouteGeneration, operation.State, now, now)
	if err != nil {
		if replay, found, readErr := s.byIdempotency(ctx, request.ComputerID, request.IdempotencyKey); readErr == nil && found && replay.RequestCommitment == request.RequestCommitment {
			return replay, nil
		}
		return Operation{}, err
	}
	return operation, nil
}

func (s *Store) Transition(ctx context.Context, computerID, operationID, expectedState, nextState string, mutate func(*Operation) error) (Operation, error) {
	return s.transition(ctx, computerID, operationID, expectedState, nextState, mutate, false)
}

// RevertPackage records a reverted package operation: applied -> rolled_back,
// the one edge only a package row takes (a platform operation is rolled back
// by a rollback row of its own, never by itself). The row keeps its heads: they
// name where the package landed, and a later platform revert reads them.
func (s *Store) RevertPackage(ctx context.Context, computerID, operationID, note string) (Operation, error) {
	return s.transition(ctx, computerID, operationID, StateApplied, StateRolledBack, func(operation *Operation) error {
		if !operation.IsPackage() {
			return fmt.Errorf("%w: %s is not a package operation", ErrInvalidTransition, operation.OperationID)
		}
		if note != "" {
			operation.TerminalError = note
		}
		return nil
	}, true)
}

func (s *Store) transition(ctx context.Context, computerID, operationID, expectedState, nextState string, mutate func(*Operation) error, packageRevert bool) (Operation, error) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if !allowedTransition(expectedState, nextState) && !(packageRevert && expectedState == StateApplied && nextState == StateRolledBack) {
		return Operation{}, fmt.Errorf("%w: %s -> %s", ErrInvalidTransition, expectedState, nextState)
	}

	if s.projection != nil {
		operation, err := s.Get(ctx, strings.TrimSpace(computerID), strings.TrimSpace(operationID))
		if err != nil {
			return Operation{}, err
		}
		if operation.State != expectedState {
			return Operation{}, fmt.Errorf("%w: state is %s, expected %s", ErrConflict, operation.State, expectedState)
		}
		if mutate != nil {
			if err := mutate(&operation); err != nil {
				return Operation{}, err
			}
		}
		operation.State = nextState
		if nextState == StateApplied {
			operation.LastIntentError = ""
		}
		operation.UpdatedAt = s.now().UTC().Truncate(time.Microsecond).Format(time.RFC3339Nano)
		if err := s.appendOperationProjection(ctx, operation, expectedState); err != nil {
			return Operation{}, err
		}
		return operation, nil
	}

	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return Operation{}, err
	}
	defer tx.Rollback()
	operation, err := scanOperation(tx.QueryRowContext(ctx, operationSelect+` WHERE computer_id=? AND operation_id=?`, computerID, operationID))
	if err != nil {
		return Operation{}, err
	}
	if operation.State != expectedState {
		return Operation{}, fmt.Errorf("%w: state is %s, expected %s", ErrConflict, operation.State, expectedState)
	}
	if mutate != nil {
		if err := mutate(&operation); err != nil {
			return Operation{}, err
		}
	}
	operation.State = nextState
	if nextState == StateApplied {
		operation.LastIntentError = ""
	}
	now := s.now().UTC().Truncate(time.Microsecond)
	operation.UpdatedAt = now.Format(time.RFC3339Nano)
	verifiers, err := json.Marshal(operation.VerifierRefs)
	if err != nil {
		return Operation{}, err
	}
	result, err := tx.ExecContext(ctx, `UPDATE self_development_operations SET capsule_id=?, bundle_digest=?, release_digest=?, code_ref=?, artifact_program_ref=?, verifier_refs_json=?, decision_actor=?, decision_event=?, decision_receipt=?, desired_head=?, effective_head=?, materialization_receipt=?, checkpoint_ref=?, route_certificate=?, route_generation=?, route_receipt=?, mode_receipt=?, lifecycle_receipt=?, state=?, terminal_error=?, last_intent_error=?, kind=?, package_release_id=?, package_install_id=?, updated_at=? WHERE computer_id=? AND operation_id=? AND state=?`, operation.CapsuleID, operation.BundleDigest, operation.ReleaseDigest, operation.CodeRef, operation.ArtifactProgramRef, string(verifiers), operation.DecisionActor, operation.DecisionEvent, operation.DecisionReceipt, operation.DesiredHead, operation.EffectiveHead, operation.MaterializationReceipt, operation.CheckpointRef, operation.RouteCertificate, operation.RouteGeneration, operation.RouteReceipt, operation.ModeReceipt, operation.LifecycleReceipt, operation.State, operation.TerminalError, operation.LastIntentError, operation.Kind, operation.PackageReleaseID, operation.PackageInstallID, now, strings.TrimSpace(computerID), strings.TrimSpace(operationID), expectedState)
	if err != nil {
		return Operation{}, err
	}
	if rows, rowsErr := result.RowsAffected(); rowsErr != nil || rows != 1 {
		return Operation{}, ErrConflict
	}
	if err := tx.Commit(); err != nil {
		return Operation{}, err
	}
	return operation, nil
}

// RecordIntentError stamps the most recent non-terminal intent refusal on a
// bound operation without touching its state: a freeze or verify that was
// rejected inside a cell (missing receipts, wrong bundle digest, wrong slot)
// leaves the operation executing while the cell retries or is re-attempted.
// The op record is the owner-visible surface; a refused authority is the
// op's real blocker and must be visible there, not only inside the cell
// transcript. Empty reason clears the stamp (a successful freeze clears a
// prior refusal). The update tolerates any live state; a terminal
// operation may still collect a late-arriving refusal from a parallel
// attempt. With the projection tape bound the stamp is a state-preserving
// projection event (an unchanged reason appends nothing); unbound stores keep
// the direct update.
func (s *Store) RecordIntentError(ctx context.Context, computerID, operationID, reason string) error {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	reason = strings.TrimSpace(reason)
	if len(reason) > 512 {
		reason = reason[:512]
	}
	// The cut can land inside a multi-byte rune, and a model-written reason
	// can carry invalid bytes. Normalise after the cut and before the
	// unchanged-reason comparison: the stored value must equal what a repeat
	// of the same text produces, or a retry would append every time.
	reason = strings.ToValidUTF8(reason, "")
	computerID, operationID = strings.TrimSpace(computerID), strings.TrimSpace(operationID)
	now := s.now().UTC().Truncate(time.Microsecond)
	if s.projection != nil {
		// The stamp is operation state, so it travels on the tape like every
		// other column: a state-preserving update, guarded by the state the
		// row is in. An unchanged reason is no event.
		operation, err := s.Get(ctx, computerID, operationID)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrOperationNotFound
		}
		if err != nil {
			return err
		}
		if operation.LastIntentError == reason {
			return nil
		}
		expectedState := operation.State
		operation.LastIntentError = reason
		operation.UpdatedAt = now.Format(time.RFC3339Nano)
		return s.appendOperationProjection(ctx, operation, expectedState)
	}
	result, err := s.db.ExecContext(ctx, `UPDATE self_development_operations SET last_intent_error=?, updated_at=? WHERE computer_id=? AND operation_id=?`, reason, now, computerID, operationID)
	if err != nil {
		return err
	}
	if rows, rowsErr := result.RowsAffected(); rowsErr != nil || rows != 1 {
		return ErrOperationNotFound
	}
	return nil
}

func (s *Store) byIdempotency(ctx context.Context, computerID, idempotencyKey string) (Operation, bool, error) {
	operation, err := scanOperation(s.reader().QueryRowContext(ctx, operationSelect+` WHERE computer_id=? AND idempotency_key=?`, computerID, idempotencyKey))
	if errors.Is(err, sql.ErrNoRows) {
		return Operation{}, false, nil
	}
	return operation, err == nil, err
}

func (s *Store) appendStartIntentProjection(ctx context.Context, intent computerevent.SelfDevelopmentStartIntentProjection) error {
	body, err := json.Marshal(intent)
	if err != nil {
		return fmt.Errorf("marshal start intent projection: %w", err)
	}
	if err := s.projection.AppendProjectionOps(ctx, []computerevent.ProjectionOp{{
		Kind:        computerevent.ProjectionOpSelfDevelopmentStartIntent,
		CanonicalID: intent.ComputerID + "\x00" + intent.IdempotencyKey,
		Body:        body,
	}}); err != nil {
		return fmt.Errorf("append start intent projection: %w", err)
	}
	return nil
}

func (s *Store) appendOperationProjection(ctx context.Context, operation Operation, expectedState string) error {
	op, err := operationProjectionOp(operation, expectedState)
	if err != nil {
		return err
	}
	if err := s.projection.AppendProjectionOps(ctx, []computerevent.ProjectionOp{op}); err != nil {
		return fmt.Errorf("append operation projection: %w", err)
	}
	return nil
}

// operationProjectionOp builds the projection op the projector reads for one
// operation row. expectedState is empty for a create and the row's current
// state for a state-preserving or state-moving update.
func operationProjectionOp(operation Operation, expectedState string) (computerevent.ProjectionOp, error) {
	verifiers := operation.VerifierRefs
	if verifiers == nil {
		verifiers = []string{}
	}
	verifiersJSON, err := json.Marshal(verifiers)
	if err != nil {
		return computerevent.ProjectionOp{}, fmt.Errorf("marshal operation verifier refs: %w", err)
	}
	body, err := json.Marshal(computerevent.SelfDevelopmentOperationProjection{
		OperationID: operation.OperationID, IdempotencyKey: operation.IdempotencyKey,
		RequestCommitment: operation.RequestCommitment, ComputerID: operation.ComputerID,
		TrajectoryID: operation.TrajectoryID, CapsuleID: operation.CapsuleID, BaseHead: operation.BaseHead,
		PromptArtifactRef: operation.PromptArtifactRef, BundleDigest: operation.BundleDigest,
		ReleaseDigest: operation.ReleaseDigest, CodeRef: operation.CodeRef,
		ArtifactProgramRef: operation.ArtifactProgramRef, VerifierRefsJSON: string(verifiersJSON),
		DecisionActor: operation.DecisionActor, DecisionEvent: operation.DecisionEvent,
		DecisionReceipt: operation.DecisionReceipt, DesiredHead: operation.DesiredHead,
		EffectiveHead: operation.EffectiveHead, MaterializationReceipt: operation.MaterializationReceipt,
		CheckpointRef: operation.CheckpointRef, RouteCertificate: operation.RouteCertificate,
		RouteGeneration: operation.RouteGeneration, RouteReceipt: operation.RouteReceipt,
		ModeReceipt: operation.ModeReceipt, LifecycleReceipt: operation.LifecycleReceipt,
		State: operation.State, TerminalError: operation.TerminalError, LastIntentError: operation.LastIntentError,
		CreatedAt: operation.CreatedAt, UpdatedAt: operation.UpdatedAt, ExpectedState: expectedState,
		Kind: operation.Kind, PackageReleaseID: operation.PackageReleaseID, PackageInstallID: operation.PackageInstallID,
	})
	if err != nil {
		return computerevent.ProjectionOp{}, fmt.Errorf("marshal operation projection: %w", err)
	}
	return computerevent.ProjectionOp{
		Kind:        computerevent.ProjectionOpSelfDevelopmentOperation,
		CanonicalID: operation.OperationID,
		Body:        body,
	}, nil
}

const operationSelect = `SELECT operation_id, idempotency_key, request_commitment, computer_id, trajectory_id, capsule_id, base_head, prompt_artifact_ref, bundle_digest, release_digest, code_ref, artifact_program_ref, verifier_refs_json, decision_actor, decision_event, decision_receipt, desired_head, effective_head, materialization_receipt, checkpoint_ref, route_certificate, route_generation, route_receipt, mode_receipt, lifecycle_receipt, state, terminal_error, last_intent_error, created_at, updated_at, kind, package_release_id, package_install_id FROM self_development_operations`

type rowScanner interface{ Scan(...any) error }

func scanOperation(row rowScanner) (Operation, error) {
	var operation Operation
	var verifiers string
	var routeGeneration sql.NullInt64
	var createdAt, updatedAt time.Time
	err := row.Scan(&operation.OperationID, &operation.IdempotencyKey, &operation.RequestCommitment, &operation.ComputerID, &operation.TrajectoryID, &operation.CapsuleID, &operation.BaseHead, &operation.PromptArtifactRef, &operation.BundleDigest, &operation.ReleaseDigest, &operation.CodeRef, &operation.ArtifactProgramRef, &verifiers, &operation.DecisionActor, &operation.DecisionEvent, &operation.DecisionReceipt, &operation.DesiredHead, &operation.EffectiveHead, &operation.MaterializationReceipt, &operation.CheckpointRef, &operation.RouteCertificate, &routeGeneration, &operation.RouteReceipt, &operation.ModeReceipt, &operation.LifecycleReceipt, &operation.State, &operation.TerminalError, &operation.LastIntentError, &createdAt, &updatedAt, &operation.Kind, &operation.PackageReleaseID, &operation.PackageInstallID)
	if err != nil {
		return Operation{}, err
	}
	if err := json.Unmarshal([]byte(verifiers), &operation.VerifierRefs); err != nil {
		return Operation{}, err
	}
	if operation.VerifierRefs == nil {
		operation.VerifierRefs = []string{}
	}
	if routeGeneration.Valid {
		value := uint64(routeGeneration.Int64)
		operation.RouteGeneration = &value
	}
	operation.CreatedAt = createdAt.UTC().Format(time.RFC3339Nano)
	operation.UpdatedAt = updatedAt.UTC().Format(time.RFC3339Nano)
	return operation, nil
}

func startRequestCommitment(request StartRequest) (string, error) {
	canonical, err := computerevent.CanonicalJSON(request)
	if err != nil {
		return "", err
	}
	return computerevent.DigestBytes(canonical), nil
}

func isArtifactRef(ref string) bool {
	_, err := computerevent.ParseArtifactRef(ref)
	return err == nil
}

func allowedTransition(from, to string) bool {
	switch from {
	case StateRequested:
		return to == StateExecuting || to == StateFailed
	case StateExecuting:
		return to == StateFrozen || to == StateFailed
	case StateFrozen:
		return to == StateVerified || to == StateFailed
	case StateVerified:
		return to == StateAwaitingApproval || to == StateFailed
	case StateAwaitingApproval:
		return to == StateAccepted || to == StateRejected || to == StateFailed
	case StateAccepted:
		return to == StateMaterializing || to == StateFailed
	case StateMaterializing:
		return to == StateApplied || to == StateFailed || to == StateDegraded
	case StateApplied:
		return to == StateRollbackPending || to == StateDegraded
	case StateRollbackPending:
		return to == StateRolledBack || to == StateFailed || to == StateDegraded
	case StateDegraded:
		// Not terminal: a journaled terminal outcome repairs it forward to
		// applied/rolled_back, or to failed when the updater journal recorded
		// a recovery-verified failure, when the pinned release a rollback
		// would re-drive from is gone, or when the owner abandons it. The
		// materializer re-drives degraded operations; the two settling
		// writers of the failed edge are that materializer and the owner's
		// abandon act (agentcore settleSelfDevelopmentOperation).
		return to == StateApplied || to == StateRolledBack || to == StateFailed
	default:
		return false
	}
}
