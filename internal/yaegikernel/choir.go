package yaegikernel

import (
	"context"
	"encoding/json"
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/traefik/yaegi/interp"
	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/texturewrite"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// ChoirScope binds the prebound choir modules to one activation: the broker
// that executes, a session-scoped handle, and the activation identity
// reported by Context. The issuer is worker-scoped (per-session secret in
// production): the socket capability check at the broker boundary already
// authorized this activation, and in-worker handles only preserve the
// single-dispatch Broker API shape (no second trust root, no host key
// material in model reach).
type ChoirScope struct {
	broker *Broker
	// handleRef is reissued when a cell binds (the handle expires, the desk
	// session does not); a goroutine left from an earlier cell may read it
	// meanwhile, hence atomic.
	handleRef    atomic.Pointer[string]
	issuer       *HandleIssuer
	actions      []BrokerAction
	methodGrants []string
	computerID   string
	epoch        uint64
	activationID string
	readOnly     bool
	// desk is the agentprofile desk identity carried from the verified outer
	// capability (management|engineering|research|texture). It selects the
	// per-desk choir module set in ChoirExports; the model can never set it.
	desk string
	// slot is the Engineering slot carried from the verified capability
	// (implementation|verifier). Verifier-only affordances gate on it; the
	// model can never set it.
	slot string
	// Cell binding (RLM Step 4): while a cell is bound, messaging and
	// delegation stage into the tray and return in microseconds without
	// blocking; Inbox() reads the bound snapshot. Unbound scopes keep the
	// legacy synchronous broker behavior (one-shot path). The session loop
	// owns binding lifetime: exactly one cell binds at a time.
	// tray is the bound cell's tray; a cell's goroutines read it while
	// BindCell swaps it (MA6.6 review r1).
	tray  atomic.Pointer[Tray]
	inbox []IncomingMessage
	// jobs is the cell-start snapshot of this run's capsule jobs, read by
	// Poll (jobs.go).
	jobs []JobView
	// awaited are the jobs a Poll in the bound cell returned unfinished, in
	// first-poll order: the host parks the turn on them (jobs.go).
	awaitMu sync.Mutex
	awaited []string
	// doc is the cell-start texture document snapshot (R3d) a texture cell
	// reads via ReadDoc(): the bound doc's current revision id + content.
	doc       *DocSnapshot
	editorDoc *DocSnapshot // ReadDoc only. Never provides a lifecycle turn base.
	// pack is the acting desk's cell-start commitment context (R4): its
	// committed/addressed acts joined with resolution observations —
	// score-free by construction (types.ActingPack has no score fields).
	pack *types.ActingPack
	// analysis is a story research desk's entity analysis (story_analysis.go).
	analysis *StoryAnalysis
	// calibration is the cell-start record choir.Calibration() returns, and
	// calibrationRead whether the bound cell called it (C6).
	calibration     *types.CalibrationDigest
	calibrationRead atomic.Bool
	// clock is the cell-start engineer clock and clockAt the kernel's own
	// monotonic time at cell start, so Context() reports elapsed time as of
	// the call without trusting a host/guest wall-clock match.
	clock   *CellClock
	clockAt time.Time
	// updates is the cell-start snapshot of pending update_coagent records
	// (RLM prompt-as-variable): read via Updates(). The wake turn in chat
	// carries only update ids; the payload lives here.
	updates []PendingUpdate
	// records is the cell-start snapshot of records addressed to this
	// desk's inbox in (cursor, head], read via Records().
	records []InboxRecord
	// backlog is what the cell's window of records and updates left out.
	backlog *FrameBacklog
	// recordsShown is the highest record seq a Records() call in the bound
	// cell returned, 0 when the cell never called it: the cell's commit
	// marks read only what the desk was shown.
	recordsShown atomic.Int64
	// refusals are the errors choir verbs returned during the bound cell,
	// shown in its result so a refusal is never lost when the cell ends in
	// a bare call (problems/desk-verb-error-vanishes-as-final-expression-2026-10-11.md).
	refusalMu sync.Mutex
	refusals  []verbRefusal
	// helpTexts are the texts choir.Help returned in the bound cell: host
	// documentation, which the cell result does not wrap as untrusted data.
	helpMu    sync.Mutex
	helpTexts []string
	// searches is this session's async search store (search_store.go): the
	// worker's reader loop writes it, cells read it through choir.Searches,
	// and a cell's end does not clear it. searchTold is how many of each
	// search's arrivals the desk has been told about in a cell result.
	searches   *SearchStore
	searchTold map[string]int
	// The cell's search counts for the host (search_marks.go takeSearchStats):
	// pages read, searches answered from held results, wordings not sent.
	readStat    atomic.Int64
	statsMu     sync.Mutex
	heldStat    int
	notSentStat map[string]int
	// declineStat counts why in-run reuse declined a prior identical search
	// (search_measure.go); outletsMax and outletsLast are the distinct outlets
	// the run held at its sends in the cell.
	declineStat  map[string]int
	outletsMax   int
	outletsLast  int
	outletsSends int
	notes        []string
	reuseQuiet   bool
	// allStat counts SearchAll and the need test for the run summary.
	allStat allCounts
	// sendMu lets one search at a time pass the need test and start
	// (search_store.go startSearch): the second of a burst is judged against
	// the pages the first returned.
	sendMu sync.Mutex
	// ledger is this session's read ledger (read_ledger.go): every Read, its
	// capture or its error, so a failed Read is never invisible.
	ledger readLedger
	// cellOuts keeps this session's cut cell outputs for choir.CellOut (LR
	// lever 6, cell_output.go). Only a desk worker started with
	// KeepCellOutput fills it.
	cellOuts cellOutputStore
}

type verbRefusal struct {
	verb string
	err  string
}

// SessionRoleResearch is the read-only role: sessions bound to it observe
// files and directories but cannot write, execute, or message. The
// role arrives on a trusted worker flag from the verified outer capability,
// never from model input. Any other role string means full engineering scope.
const SessionRoleResearch = "research"

// SessionRoleResearchWeb and SessionRoleResearchTexture are the two child
// roles of a research cell's choir.Research (plan MA4.6, section 8.6). The
// web child has the read-only world verbs and no lease; the Texture child
// has only choir.SearchTexture, under the texture.search lease the Texture
// custodian issues it. Neither can message or write; each
// child's findings return to the parent as its Report.
const (
	SessionRoleResearchWeb     = "research_web"
	SessionRoleResearchTexture = "research_texture"
)

// SessionRoleManagementTask is a management task (management delegation
// S2a, design round 2 R2-1/R2-2): a bounded sub-RLM of the management desk
// that disposes of the captures its lease names. It reads records and
// captures and stages Cast, Feed, Decline and Done; it has no
// filesystem, assignment, message, product API or ledger authority. The
// spelling is agentprofile.ManagementTask's.
const SessionRoleManagementTask = "management_task"

// NewChoirScope mints a session-scoped handle for exactly the actions the
// desk's manifest row gives it and returns the scope the choir symbols close
// over.
// The caller (worker session setup) owns the broker lifetime.
func NewChoirScope(broker *Broker, issuer *HandleIssuer, computerID, activationID string, epoch uint64, role, slot string) (*ChoirScope, error) {
	if broker == nil {
		return nil, fmt.Errorf("choir: broker is required")
	}
	if issuer == nil {
		return nil, fmt.Errorf("choir: handle issuer is required")
	}
	desk := normalizeDeskRole(role)
	readOnly := scopeReadOnly(role, desk)
	// The handle's scopes are the desk's manifest row (internal/deskmanifest):
	// the observation actions its worker serves itself, plus the host-served
	// actions its verbs dispatch. exec and write_file are engineering's only,
	// and the retired message and emit are no desk's. A role the manifest does
	// not name gets observation only.
	actions := []BrokerAction{ActionReadFile, ActionListDir}
	if d, ok := deskmanifest.Lookup(desk); ok && desk != "" {
		actions = actions[:0]
		for _, a := range d.HandleActions() {
			actions = append(actions, BrokerAction(a))
		}
	}
	handleRef, err := issuer.Issue(computerID, "choir-session", epoch, actions, sessionHandleTTL)
	if err != nil {
		return nil, fmt.Errorf("choir: issue session handle: %w", err)
	}
	scope := &ChoirScope{broker: broker, issuer: issuer, actions: actions, computerID: computerID, epoch: epoch, activationID: activationID, readOnly: readOnly, desk: desk, slot: slot, searches: newSearchStore()}
	scope.handleRef.Store(&handleRef)
	scope.searches.readKeys = scope.readKeys
	scope.searches.triedKeys = scope.triedKeys
	return scope, nil
}

// reissueHandle gives the scope a fresh session handle with the same
// computer, epoch and actions. On failure the old handle stays and its
// verbs report expiry.
func (s *ChoirScope) reissueHandle() {
	if s.issuer == nil {
		return
	}
	if ref, err := s.issuer.Issue(s.computerID, "choir-session", s.epoch, s.actions, sessionHandleTTL); err == nil {
		s.handleRef.Store(&ref)
	}
}

// sessionHandleTTL is how long one issued session handle verifies. A var so
// a test can shorten it.
var sessionHandleTTL = time.Hour

// HandleRef returns the bound session handle for host-bound frame requests.
func (s *ChoirScope) HandleRef() string { return *s.handleRef.Load() }

// normalizeDeskRole maps a session role to the desk profile whose module set
// applies: the four desks (management, engineering, research, texture), a
// research child and a management task. Any other role, the empty one
// included, is no desk and gets no module verbs (management delegation
// R2-2): it used to resolve to engineering, so a role the kernel did not
// know silently received WriteFile, Exec, Complete and Freeze.
// scopeReadOnly reports whether a role's choir scope omits filesystem and
// capsule mutation: the research roles, a management task, and an unknown
// role, which fails closed to observation only (R2-2). desk is
// normalizeDeskRole(role).
func scopeReadOnly(role, desk string) bool {
	if desk == "" || deskmanifest.IsTaskRole(desk) {
		// A task stages acts the host reduces and touches no filesystem.
		return true
	}
	return deskmanifest.InResearchFamily(role)
}

func normalizeDeskRole(role string) string {
	if d, ok := deskmanifest.Lookup(role); ok && d.Carrier != deskmanifest.CarrierNone {
		return role
	}
	return ""
}

// BindCell binds one cell: installs the inbox snapshot and a fresh tray,
// returning hooks the session loop drives around evaluation.
func (s *ChoirScope) BindCell() CellHooks {
	var retained *DocSnapshot
	return CellHooks{
		Begin: func(frame SessionFrame) {
			s.reissueHandle()
			if s.ledger.beginRun(frame.RunID) {
				s.searches.markRunStart(frame.RunID)
			}
			s.tray.Store(&Tray{})
			s.inbox = append([]IncomingMessage(nil), frame.Inbox...)
			s.doc = frame.Doc
			s.editorDoc = nil
			if frame.EditorRevision == "" {
				retained = nil
			} else {
				s.doc = nil
				if frame.Doc != nil {
					retained = frame.Doc
				}
				if retained.editorKey() != frame.EditorRevision {
					retained = nil
					s.editorDoc = &DocSnapshot{Content: EditorUnavailable}
				} else {
					s.editorDoc = retained
				}
			}
			s.pack = frame.Pack
			s.analysis = frame.Analysis
			s.calibration = frame.Calibration
			s.calibrationRead.Store(false)
			s.clock, s.clockAt = frame.Clock, time.Now()
			s.updates = append([]PendingUpdate(nil), frame.Updates...)
			s.records = append([]InboxRecord(nil), frame.Records...)
			s.backlog = frame.Backlog
			s.jobs = append([]JobView(nil), frame.Jobs...)
			s.recordsShown.Store(0)
			s.takeAwaited()
			s.takeRefusals()
		},
		End: func() []StagedIntent {
			var out []StagedIntent
			if t := s.tray.Swap(nil); t != nil {
				out = t.Close()
			}
			s.inbox = nil
			s.editorDoc = nil
			s.doc = nil
			s.pack = nil
			s.analysis = nil
			s.calibration = nil
			s.clock = nil
			s.updates = nil
			s.records = nil
			s.backlog = nil
			s.jobs = nil
			return out
		},
		Refusals:        s.takeRefusals,
		SearchCounts:    s.cellNoteLines,
		SearchStats:     s.takeSearchStats,
		RecordsShown:    s.recordsShown.Load,
		JobsAwaited:     s.takeAwaited,
		CalibrationRead: s.calibrationRead.Load,
		HelpTexts:       s.takeHelpTexts,
	}
}

// takeRefusals returns and clears the refusals recorded since the last call.
func (s *ChoirScope) takeRefusals() []string {
	s.refusalMu.Lock()
	defer s.refusalMu.Unlock()
	out := make([]string, 0, len(s.refusals))
	for _, r := range s.refusals {
		out = append(out, "choir."+r.verb+" refused: "+r.err)
	}
	s.refusals = nil
	return out
}

// recordRefusals wraps a verb whose last result is an error so a non-nil
// error is recorded for the bound cell. The wrapped value keeps the verb's
// exact type; yaegi sees no difference.
func (s *ChoirScope) recordRefusals(name string, verb reflect.Value) reflect.Value {
	typ := verb.Type()
	errType := reflect.TypeOf((*error)(nil)).Elem()
	if typ.Kind() != reflect.Func || typ.NumOut() == 0 || typ.Out(typ.NumOut()-1) != errType {
		return verb
	}
	return reflect.MakeFunc(typ, func(args []reflect.Value) []reflect.Value {
		var results []reflect.Value
		if typ.IsVariadic() {
			results = verb.CallSlice(args)
		} else {
			results = verb.Call(args)
		}
		if last := results[len(results)-1]; !last.IsNil() {
			s.refusalMu.Lock()
			s.refusals = append(s.refusals, verbRefusal{verb: name, err: last.Interface().(error).Error()})
			s.refusalMu.Unlock()
		}
		return results
	})
}

func (s *ChoirScope) call(action BrokerAction, payload any, result any) error {
	if s == nil || s.broker == nil {
		return fmt.Errorf("choir: scope unavailable")
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return fmt.Errorf("choir: marshal %s payload: %w", action, err)
	}
	resp := s.broker.HandleRequest(context.Background(), &BrokerRequest{
		ProtocolVersion: ProtocolVersion,
		RequestID:       newReceiptID(),
		HandleRef:       s.HandleRef(),
		Epoch:           s.epoch,
		Action:          action,
		Payload:         raw,
	})
	if resp == nil {
		return fmt.Errorf("choir: %s: empty broker response", action)
	}
	if !resp.Success {
		return fmt.Errorf("choir: %s: %s", action, resp.Error)
	}
	if result != nil {
		if err := json.Unmarshal(resp.Result, result); err != nil {
			if action == ActionCall || action == ActionEval || action == ActionInfer || action == ActionWake || action == ActionSaveMethod || action == ActionReadMethod {
				return fmt.Errorf("choir.%s: invalid reply: %w", action, err)
			}
		}
	}
	return nil
}

// deskModuleSet names the choir verbs a desk's cells may stage (mission R2:
// the yaegi carrier generalized to per-desk module sets). Every desk shares
// the observation tier (ReadFile/ListDir/Context/Inbox); the semantic-act
// verbs are grouped so messaging authority is separable from world mutation.
// "file" = ReadFile+ListDir+WriteFile+Exec; "delegate" = Cast;
// "commit" = Complete+Freeze; "epistemic" = the full semantic-act surface.
//
// It is computed from the live desk registry on each call, app desks
// included: a snapshot taken at init would miss every desk registered after
// it (and the old filter excluded KindApp outright, so an app desk had no
// module set).
func deskModuleSets() map[string][]string {
	sets := map[string][]string{}
	for _, name := range deskmanifest.Names() {
		if d, _ := deskmanifest.Lookup(name); d.Carrier != deskmanifest.CarrierNone {
			sets[name] = d.Verbs
		}
	}
	return sets
}

// legacyObservation gates the observation verbs of the packet transports
// (Cut 1 L6). Every desk converses on records and reads choir.Records
// (engineering since C1e B1), so no desk reads the retired Inbox mail. Updates reads update packets: Texture and management
// keep it for the terminal outcomes still delivered as packets.
func (s *ChoirScope) legacyObservation(name string) bool {
	if s == nil {
		return false
	}
	// The module updates.read is granted by the desk's manifest row (F12).
	d, ok := deskmanifest.Lookup(s.desk)
	return ok && name == "Updates" && d.HasModule(deskmanifest.ModuleUpdatesRead)
}

func (s *ChoirScope) deskModule(name string) bool {
	if s == nil {
		return false
	}
	d, ok := deskmanifest.Lookup(s.desk)
	if s.methodGrants != nil {
		if action, _, found := deskmanifest.VerbAction(name); found {
			return MethodFrameAllowed(s.desk, 0, s.methodGrants, BrokerAction(action))
		}
		if grant, found := deskmanifest.VerbGrant(name); found {
			return ok && d.HasVerb(name) && slices.Contains(s.methodGrants, grant)
		}
		return false
	}
	return ok && d.HasVerb(name)
}

// ChoirExports returns the prebound choir package for model-authored Go,
// scoped to the desk's module set. Observation (ReadFile/ListDir/Context/
// Inbox) is universal; mutation and semantic verbs gate on the desk. Read-only
// scopes still omit file/exec mutation, and verifier affordances gate on the
// slot — a module entry only admits what the scope also authorizes.
func (s *ChoirScope) ChoirExports() interp.Exports {
	exports := map[string]reflect.Value{
		"ReadFile": reflect.ValueOf(s.ReadFile),
		"ListDir":  reflect.ValueOf(s.ListDir),
		"Context":  reflect.ValueOf(s.Context),
		"Records":  reflect.ValueOf(s.Records),
		"Pack":     reflect.ValueOf(s.Pack),
		"Help":     reflect.ValueOf(s.Help),
		"CellOut":  reflect.ValueOf(s.CellOut),
	}
	if s.legacyObservation("Updates") {
		exports["Updates"] = reflect.ValueOf(s.Updates)
	}
	verbs := map[string]func() reflect.Value{
		"WriteFile":        func() reflect.Value { return reflect.ValueOf(s.WriteFile) },
		"WriteFileBT":      func() reflect.Value { return reflect.ValueOf(s.WriteFileBT) },
		"Edit":             func() reflect.Value { return reflect.ValueOf(s.Edit) },
		"EditMulti":        func() reflect.Value { return reflect.ValueOf(s.EditMulti) },
		"Exec":             func() reflect.Value { return reflect.ValueOf(s.Exec) },
		"Start":            func() reflect.Value { return reflect.ValueOf(s.Start) },
		"Poll":             func() reflect.Value { return reflect.ValueOf(s.Poll) },
		"Stop":             func() reflect.Value { return reflect.ValueOf(s.Stop) },
		"Complete":         func() reflect.Value { return reflect.ValueOf(s.Complete) },
		"Freeze":           func() reflect.Value { return reflect.ValueOf(s.Freeze) },
		"Cast":             func() reflect.Value { return reflect.ValueOf(s.Cast) },
		"Ask":              func() reflect.Value { return reflect.ValueOf(s.Ask) },
		"Reply":            func() reflect.Value { return reflect.ValueOf(s.Reply) },
		"CancelAct":        func() reflect.Value { return reflect.ValueOf(s.CancelAct) },
		"CancelAssignment": func() reflect.Value { return reflect.ValueOf(s.CancelAssignment) },
		"Escalate":         func() reflect.Value { return reflect.ValueOf(s.Escalate) },
		"Precommit":        func() reflect.Value { return reflect.ValueOf(s.Precommit) },
		"Report":           func() reflect.Value { return reflect.ValueOf(s.Report) },
		"ReportPacket":     func() reflect.Value { return reflect.ValueOf(s.ReportPacket) },
		"Resolve":          func() reflect.Value { return reflect.ValueOf(s.Resolve) },
		"Disagreement":     func() reflect.Value { return reflect.ValueOf(s.Disagreement) },
		"ReadDoc":          func() reflect.Value { return reflect.ValueOf(s.ReadDoc) },
		"Write":            func() reflect.Value { return reflect.ValueOf(s.Write) },
		"CheckWrite":       func() reflect.Value { return reflect.ValueOf(s.CheckWrite) },
		"CheckWriteV2":     func() reflect.Value { return reflect.ValueOf(s.CheckWriteV2) },
		"WriteV2":          func() reflect.Value { return reflect.ValueOf(s.WriteV2) },
		"BeatSpawn":        func() reflect.Value { return reflect.ValueOf(s.BeatSpawn) },
		"Done":             func() reflect.Value { return reflect.ValueOf(s.Done) },
		"Wait":             func() reflect.Value { return reflect.ValueOf(s.Wait) },
		"Reject":           func() reflect.Value { return reflect.ValueOf(s.Reject) },
		"SearchStart":      func() reflect.Value { return reflect.ValueOf(s.SearchStart) },
		"SearchWait":       func() reflect.Value { return reflect.ValueOf(s.SearchWait) },
		"Searches":         func() reflect.Value { return reflect.ValueOf(s.searches) }, // a value: choir.Searches.Get(id), .List()
		"Call":             func() reflect.Value { return reflect.ValueOf(s.Call) },
		"CallMethods":      func() reflect.Value { return reflect.ValueOf(s.CallMethods) },
		"Infer":            func() reflect.Value { return reflect.ValueOf(s.Infer) },
		"Eval":             func() reflect.Value { return reflect.ValueOf(s.Eval) },
		"SaveMethod":       func() reflect.Value { return reflect.ValueOf(s.SaveMethod) },
		"ReadMethod":       func() reflect.Value { return reflect.ValueOf(s.ReadMethod) },
		"Wake":             func() reflect.Value { return reflect.ValueOf(s.Wake) },
		"Research":         func() reflect.Value { return reflect.ValueOf(s.Research) },
		"Read":             func() reflect.Value { return reflect.ValueOf(s.Read) },
		"Reads":            func() reflect.Value { return reflect.ValueOf(s.Reads) },
		"ReadAll":          func() reflect.Value { return reflect.ValueOf(s.ReadAll) },
		"Search":           func() reflect.Value { return reflect.ValueOf(s.Search) },
		"SearchAll":        func() reflect.Value { return reflect.ValueOf(s.SearchAll) },
		"Cut":              func() reflect.Value { return reflect.ValueOf(s.Cut) },
		"Outlet":           func() reflect.Value { return reflect.ValueOf(s.Outlet) },
		"Captures":         func() reflect.Value { return reflect.ValueOf(s.Captures) },
		"PollSource":       func() reflect.Value { return reflect.ValueOf(s.PollSource) },
		"SourceAPI":        func() reflect.Value { return reflect.ValueOf(s.SourceAPI) },
		"EntityVisual":     func() reflect.Value { return reflect.ValueOf(s.EntityVisual) },
		"WikiQuery":        func() reflect.Value { return reflect.ValueOf(s.WikiQuery) },
		"SearchImages":     func() reflect.Value { return reflect.ValueOf(s.SearchImages) },
		"ViewImage":        func() reflect.Value { return reflect.ValueOf(s.ViewImage) },
		"ForecastImage":    func() reflect.Value { return reflect.ValueOf(s.ForecastImage) },
		"ImagePriors":      func() reflect.Value { return reflect.ValueOf(s.ImagePriors) },
		"SelectStoryImage": func() reflect.Value { return reflect.ValueOf(s.SelectStoryImage) },
		"RefuseStoryImage": func() reflect.Value { return reflect.ValueOf(s.RefuseStoryImage) },
		"ReadCapture":      func() reflect.Value { return reflect.ValueOf(s.ReadCapture) },
		"SearchWireCorpus": func() reflect.Value { return reflect.ValueOf(s.SearchWireCorpus) },
		"CorpusCaptures":   func() reflect.Value { return reflect.ValueOf(s.CorpusCaptures) },
		"CorpusTexts":      func() reflect.Value { return reflect.ValueOf(s.CorpusTexts) },
		"CorpusNear":       func() reflect.Value { return reflect.ValueOf(s.CorpusNear) },
		"CorpusEdges":      func() reflect.Value { return reflect.ValueOf(s.CorpusEdges) },
		"RelatedStories":   func() reflect.Value { return reflect.ValueOf(s.RelatedStories) },
		"ReadStory":        func() reflect.Value { return reflect.ValueOf(s.ReadStory) },
		"SearchTexture":    func() reflect.Value { return reflect.ValueOf(s.SearchTexture) },
		"System1":          func() reflect.Value { return reflect.ValueOf(s.System1) },
		"RelateStories":    func() reflect.Value { return reflect.ValueOf(s.RelateStories) },
		"Relate":           func() reflect.Value { return reflect.ValueOf(s.Relate) },
		"RequestLease":     func() reflect.Value { return reflect.ValueOf(s.RequestLease) },
		"ReadMail":         func() reflect.Value { return reflect.ValueOf(s.ReadMail) },
		"WorldView":        func() reflect.Value { return reflect.ValueOf(s.WorldView) },
		"FrontNominations": func() reflect.Value { return reflect.ValueOf(s.FrontNominations) },
		"ReadDeskCast":     func() reflect.Value { return reflect.ValueOf(s.ReadDeskCast) },

		"ClaimLedger":          func() reflect.Value { return reflect.ValueOf(s.ClaimLedger) },
		"ConceptHistory":       func() reflect.Value { return reflect.ValueOf(s.ConceptHistory) },
		"SpeakerDependability": func() reflect.Value { return reflect.ValueOf(s.SpeakerDependability) },

		"Get":            func() reflect.Value { return reflect.ValueOf(s.Get) },
		"List":           func() reflect.Value { return reflect.ValueOf(s.List) },
		"StoryAnalysis":  func() reflect.Value { return reflect.ValueOf(s.StoryAnalysis) },
		"ReadEvidence":   func() reflect.Value { return reflect.ValueOf(s.ReadEvidence) },
		"ListEvidence":   func() reflect.Value { return reflect.ValueOf(s.ListEvidence) },
		"RunMemoryEntry": func() reflect.Value { return reflect.ValueOf(s.RunMemoryEntry) },
		"ProductAPI":     func() reflect.Value { return reflect.ValueOf(s.ProductAPI) },
		"Stories":        func() reflect.Value { return reflect.ValueOf(s.Stories) },
		"Feed":           func() reflect.Value { return reflect.ValueOf(s.Feed) },
		"Decline":        func() reflect.Value { return reflect.ValueOf(s.Decline) },
		"Verify":         func() reflect.Value { return reflect.ValueOf(s.Verify) },
		"ShotStart":      func() reflect.Value { return reflect.ValueOf(s.ShotStart) },
		"Screens":        func() reflect.Value { return reflect.ValueOf(s.Screens) },
		"VerifyFindings": func() reflect.Value { return reflect.ValueOf(s.VerifyFindings) },
		"ShotWait":       func() reflect.Value { return reflect.ValueOf(s.ShotWait) },
		"ShotVerdict":    func() reflect.Value { return reflect.ValueOf(s.ShotVerdict) },
		"InstallPacket":  func() reflect.Value { return reflect.ValueOf(s.InstallPacket) },
		"InstallVerdict": func() reflect.Value { return reflect.ValueOf(s.InstallVerdict) },
		"Delegate":       func() reflect.Value { return reflect.ValueOf(s.Delegate) },
		"CancelTask":     func() reflect.Value { return reflect.ValueOf(s.CancelTask) },
		"Calibration":    func() reflect.Value { return reflect.ValueOf(s.Calibration) },
		"Restate":        func() reflect.Value { return reflect.ValueOf(s.Restate) },
	}
	for name, mint := range verbs {
		// A verb is exported only when the desk's module set admits it AND the
		// scope permits it: mutation verbs additionally require !readOnly.
		// WriteFileBT is WriteFile with a placeholder step: it is admitted
		// by the WriteFile module entry and denied wherever WriteFile is.
		gate := name
		if name == "WriteFileBT" || name == "Edit" || name == "EditMulti" {
			gate = "WriteFile"
		}
		if !s.deskModule(gate) {
			continue
		}
		if s.readOnly && (gate == "WriteFile" || name == "Exec" || name == "Start" || name == "Stop") {
			continue
		}
		exports[name] = mint()
	}
	if s != nil && s.slot == "verifier" {
		exports["InspectBundle"] = reflect.ValueOf(s.InspectBundle)
	}
	if s != nil {
		for name, verb := range exports {
			exports[name] = s.recordRefusals(name, verb)
		}
	}
	return interp.Exports{"choir/choir": exports}
}

// mutateDenied rejects world mutation on a read-only scope. Read-only is the
// research desk: it loses filesystem/capsule writes (WriteFile, Exec) but
// KEEPS full semantic-act authority — Cast, Report and the
// rest are messaging, not world mutation, and are explicitly in research's
// module set ("read-only world access is not read-only messaging"). The
// export layer already blocks only WriteFile/Exec on readOnly; this gate
// must match it or a research cell's emitted findings are denied at call
// time while being advertised on the module surface.
func (s *ChoirScope) mutateDenied(op string) error {
	if s != nil && s.readOnly && (op == "WriteFile" || op == "Exec") {
		return fmt.Errorf("choir: %s denied for read-only role", op)
	}
	return nil
}

// ReadFile returns the full content of a jailed path.
func (s *ChoirScope) ReadFile(path string) (string, error) {
	var result ReadFileResult
	if err := s.call(ActionReadFile, ReadFilePayload{Path: path}, &result); err != nil {
		return "", err
	}
	return result.Content, nil
}

// WriteFile writes content to a jailed path, creating parents. It returns
// bytes written.
func (s *ChoirScope) WriteFile(path, content string) (int, error) {
	if err := s.mutateDenied("WriteFile"); err != nil {
		return 0, err
	}
	var result WriteFileResult
	if err := s.call(ActionWriteFile, WriteFilePayload{Path: path, Content: content}, &result); err != nil {
		return 0, err
	}
	return result.BytesWritten, nil
}

// backtickPlaceholder stands for a backtick in WriteFileBT content. A Go raw
// string, the only literal that holds a multi-line file without escaping,
// cannot contain a backtick, and Svelte and JavaScript template literals are
// made of them.
const backtickPlaceholder = "@@BT@@"

// WriteFileBT is WriteFile after replacing every @@BT@@ in content with a
// backtick, so a cell can write a file that holds backticks (a Svelte
// component, a template literal) from a Go raw string, with its own newlines
// and indentation (docs/problems/svelte-cannot-be-written-through-a-go-string-2026-10-24.md).
// It dispatches WriteFile, so the role table, the read-only denial and the
// capsule jail apply unchanged.
func (s *ChoirScope) WriteFileBT(path, content string) (int, error) {
	return s.WriteFile(path, strings.ReplaceAll(content, backtickPlaceholder, "`"))
}

// ListDir returns entry names of a jailed directory.
func (s *ChoirScope) ListDir(path string) ([]string, error) {
	var result ListDirResult
	if err := s.call(ActionListDir, ListDirPayload{Path: path}, &result); err != nil {
		return nil, err
	}
	return result.Entries, nil
}

// Exec runs a command through the broker and returns its result record.
func (s *ChoirScope) Exec(command string, args []string) (ExecResult, error) {
	if err := s.mutateDenied("Exec"); err != nil {
		return ExecResult{}, err
	}
	var result ExecResult
	if err := s.call(ActionExec, ExecPayload{Command: command, Args: args}, &result); err != nil {
		return ExecResult{}, err
	}
	return result, nil
}

// JSON is the raw JSON a world verb returns. It is a byte slice, so
// string(r), json.Unmarshal(r, &v) and []byte parameters take it, and it
// prints as text: println(r), fmt.Println(r) and %v show the JSON, not a
// list of byte values, and json.Marshal embeds it as JSON
// (problems/research-parent-cannot-read-its-children-2026-10-11.md).
type JSON []byte

func (j JSON) String() string { return string(j) }

func (j JSON) MarshalJSON() ([]byte, error) {
	if len(j) == 0 {
		return []byte("null"), nil
	}
	return j, nil
}

func (j *JSON) UnmarshalJSON(data []byte) error {
	*j = append((*j)[:0], data...)
	return nil
}

// Research runs child research activations on the host, in parallel, and
// returns each child's findings to this cell. children is one objective (a
// string), a list of objectives, or a list of {"objective", "model"} maps;
// an empty model means this desk's own. The children share this cell's
// deadline.
func (s *ChoirScope) Research(children any) ([]ResearchChildResult, error) {
	specs, err := researchChildSpecs(children)
	if err != nil {
		return nil, err
	}
	var out []ResearchChildResult
	err = s.call(ActionResearch, ResearchPayload{Children: specs}, &out)
	return out, err
}

func researchChildSpecs(children any) ([]ResearchChild, error) {
	raw, err := jsonCellArg(children)
	if err != nil {
		return nil, err
	}
	raw = strings.TrimSpace(raw)
	var specs []ResearchChild
	switch {
	case raw == "":
	case strings.HasPrefix(raw, "["):
		var objectives []string
		if json.Unmarshal([]byte(raw), &objectives) == nil {
			for _, o := range objectives {
				specs = append(specs, ResearchChild{Objective: o})
			}
		} else if err := json.Unmarshal([]byte(raw), &specs); err != nil {
			return nil, fmt.Errorf("choir: Research takes an objective, a list of objectives, or a list of {objective, role, model} maps: %w", err)
		}
	case strings.HasPrefix(raw, "{"):
		var one ResearchChild
		if err := json.Unmarshal([]byte(raw), &one); err != nil {
			return nil, fmt.Errorf("choir: Research takes an objective, a list of objectives, or a list of {objective, role, model} maps: %w", err)
		}
		specs = append(specs, one)
	default:
		specs = append(specs, ResearchChild{Objective: raw})
	}
	kept := specs[:0]
	for _, spec := range specs {
		spec.Objective = strings.TrimSpace(spec.Objective)
		spec.Model = strings.TrimSpace(spec.Model)
		spec.Role = strings.TrimSpace(spec.Role)
		if spec.Objective != "" {
			kept = append(kept, spec)
		}
	}
	if len(kept) == 0 {
		return nil, fmt.Errorf("choir: Research needs at least one objective")
	}
	// The host runs the same check on the frame (MA6.3); here it answers
	// the cell before the call crosses the socket.
	if err := ValidateResearchChildren(kept); err != nil {
		return nil, err
	}
	return kept, nil
}

// Read fetches a web page or PDF through the host's address-guarded client
// into a shared capture (a block document with its raw bytes) and returns
// the capture id, URL, title, block count and the first blocks with their
// ids; a long page also returns next_block and a digest of its headings.
// An unchanged page re-read returns its existing capture. An optional trailing
// expect map bundles a four-stroke forecast that the host mechanically scores.
func (s *ChoirScope) Read(url string, expect ...any) (JSON, error) {
	exp, err := readExpectArg("Read", expect)
	if err != nil {
		return nil, err
	}
	var out JSON
	s.noteAttempt(url)
	err = s.call(ActionRead, ReadPayload{URL: url, Expect: exp}, &out)
	s.recordRead(url, out, err)
	return out, err
}

// PollSource polls one registry source through the host and writes its
// items as shared choir.web_capture objects in the global store behind
// corpusd; returns counts and the new captures as JSON.
func (s *ChoirScope) PollSource(sourceID string, maxItems int) (JSON, error) {
	var out JSON
	err := s.call(ActionPollSource, PollSourcePayload{SourceID: sourceID, MaxItems: maxItems}, &out)
	return out, err
}

// SourceAPI calls one named endpoint of one keyed source API through the
// host gateway, which adds the key; returns the provider's answer as JSON.
func (s *ChoirScope) SourceAPI(provider, endpoint string, params map[string]any) (JSON, error) {
	var out JSON
	err := s.call(ActionSourceAPI, SourceAPIPayload{Provider: provider, Endpoint: endpoint, Params: params}, &out)
	return out, err
}

// RequestLease asks the lease service for read access an app desk does not
// have (MA3.4): scope is a map with kinds, capture_ids and capture_labels
// (owner-private labels only), or grants and refs to ask a custodian for one
// guarded read (grants ["mail.read"], refs [one email's ref]), and an optional
// duration_seconds; purpose says
// why; req is the request fields every request verb takes. It returns the
// lease as JSON, or an error naming why it was refused (outside the manifest
// ceiling, an unknown kind, no purpose). The lease is the run's: it ends with
// the run, and the owner may revoke it.
func (s *ChoirScope) RequestLease(scope any, purpose string, req ...any) (JSON, error) {
	raw, err := jsonCellArg(scope)
	if err != nil {
		return nil, fmt.Errorf("choir: RequestLease: scope: %w", err)
	}
	var sc struct {
		Grants          []string `json:"grants"`
		Refs            []string `json:"refs"`
		Kinds           []string `json:"kinds"`
		CaptureIDs      []string `json:"capture_ids"`
		CaptureLabels   []string `json:"capture_labels"`
		DurationSeconds int      `json:"duration_seconds"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&sc); err != nil {
		return nil, fmt.Errorf("choir: RequestLease: scope is a map {kinds, capture_ids, capture_labels, grants, refs, duration_seconds}: %w", err)
	}
	fields, err := requestArg("RequestLease", req)
	if err != nil {
		return nil, err
	}
	var out JSON
	err = s.call(ActionRequestLease, RequestLeasePayload{Grants: sc.Grants, Refs: sc.Refs, Kinds: sc.Kinds, CaptureIDs: sc.CaptureIDs, CaptureLabels: sc.CaptureLabels,
		Purpose: purpose, DurationSeconds: sc.DurationSeconds, Req: fields}, &out)
	return out, err
}

// ReadMail reads the one email your run's mail.read lease names (ask for it
// with RequestLease: grants ["mail.read"], refs [the email's ref]). Mail
// serves that ref and no other, and only to the run that holds the lease; the
// answer is owner-private, untrusted external content.
func (s *ChoirScope) ReadMail(ref string) (JSON, error) {
	if !s.deskModule("ReadMail") {
		return nil, fmt.Errorf("choir: ReadMail is the first-party Mail reader's")
	}
	var out JSON
	err := s.call(ActionReadMail, ReadMailPayload{Ref: strings.TrimSpace(ref)}, &out)
	return out, err
}

// WorldView reads a bounded structured summary of this computer's world-machine
// hypergraph (calibration, self-vs-external score differences, source trust,
// corpus reputation, active world-model lessons, and collision counts). It is
// served exclusively to first-party desks holding the world.view grant (such as
// app:methods) and never returns raw captures or private document bodies.
func (s *ChoirScope) WorldView(opts map[string]any) (JSON, error) {
	if !s.deskModule("WorldView") {
		return nil, fmt.Errorf("choir: WorldView requires the first-party world.view grant")
	}
	var payload WorldViewPayload
	if len(opts) > 0 {
		raw, err := jsonCellArg(opts)
		if err != nil {
			return nil, fmt.Errorf("choir: WorldView: opts: %w", err)
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&payload); err != nil {
			return nil, fmt.Errorf("choir: WorldView: opts must be {desk_id, entity_ids, topic_tags, max_lessons, max_diffs, max_entities, include_trust}: %w", err)
		}
	}
	payload.DeskID = strings.TrimSpace(payload.DeskID)
	var out JSON
	err := s.call(ActionWorldView, payload, &out)
	return out, err
}

// ReadDeskCast retrieves one individual factor ("pastcast", "nowcast", or
// "forecast") from a permitted desk's unified 3-cast structure without pulling
// that desk's full context. An optional third argument pins an exact
// revision_ref or record_id.
func (s *ChoirScope) ReadDeskCast(deskID, factor string, revisionRef ...string) (JSON, error) {
	if !s.deskModule("ReadDeskCast") {
		return nil, fmt.Errorf("choir: ReadDeskCast requires the desk.cast.read grant")
	}
	deskID = strings.TrimSpace(deskID)
	if deskID == "" {
		return nil, fmt.Errorf("choir: ReadDeskCast: deskID is required")
	}
	normFactor, err := types.ParseThreeCastFactor(factor)
	if err != nil {
		return nil, fmt.Errorf("choir: ReadDeskCast: %w", err)
	}
	payload := ReadDeskCastPayload{DeskID: deskID, Factor: string(normFactor)}
	if len(revisionRef) > 0 {
		payload.RevisionRef = strings.TrimSpace(revisionRef[0])
	}
	var out JSON
	if err := s.call(ActionReadDeskCast, payload, &out); err != nil {
		return nil, err
	}
	return out, nil
}

// Get reads one live object of your package's own kinds as the committed
// state stands: {kind, id, body, schema_version, created_at, updated_at}.
func (s *ChoirScope) Get(kind, id string) (JSON, error) {
	var out JSON
	err := s.call(ActionObjectGet, ObjectGetPayload{Kind: kind, ID: id}, &out)
	return out, err
}

// List returns your live objects of one of your package's kinds, newest
// first, as {objects: [...]}. limit 0 means 50 (at most 200).
func (s *ChoirScope) List(kind string, limit int) (JSON, error) {
	var out JSON
	err := s.call(ActionObjectList, ObjectListPayload{Kind: kind, Limit: limit}, &out)
	return out, err
}

// ReadCapture reads one shared capture (from any computer's poll or Read):
// its blocks with their ids from block fromBlock, as many as fit in
// maxChars characters (0 means 8000), and next_block when more remain.
//
// On Texture, captureID may also be a frame source handle (r1.c1): it reads
// the capture that source names. An optional trailing expect map bundles a
// four-stroke forecast that the host mechanically scores.
func (s *ChoirScope) ReadCapture(captureID string, fromBlock, maxChars int, expect ...any) (JSON, error) {
	exp, err := readExpectArg("ReadCapture", expect)
	if err != nil {
		return nil, err
	}
	if deskmanifest.IsDocumentCustodian(s.desk) {
		id, err := s.frameCaptureID(captureID)
		if err != nil {
			return nil, err
		}
		captureID = id
	}
	var out JSON
	err = s.call(ActionReadCapture, ReadCapturePayload{CaptureID: captureID, FromBlock: fromBlock, MaxChars: maxChars, Expect: exp}, &out)
	if err == nil {
		s.noteCaptureRead(out)
	}
	return out, err
}

// frameCaptureID resolves a Texture frame source handle to the capture it
// names. Anything that is not a handle passes through as a capture id.
func (s *ChoirScope) frameCaptureID(ref string) (string, error) {
	ref = strings.TrimSpace(ref)
	if !frameHandleRE.MatchString(ref) {
		return ref, nil
	}
	if s.doc != nil {
		for _, src := range s.doc.Sources {
			if src.Handle != ref {
				continue
			}
			if id := strings.TrimSpace(src.CaptureID); id != "" {
				return texturewrite.PodcastLookupKey(id, src.URL), nil
			}
			if _, ok := texturewrite.ParsePublishedStoryRef(src.URL); ok {
				return strings.TrimSpace(src.URL), nil
			}
			if _, ok := texturewrite.ParsePublishedPodcastRef(src.URL); ok {
				return strings.TrimSpace(src.URL), nil
			}
			return "", fmt.Errorf("choir: %s has no capture (%s); cite its URL, or Cast research to capture it", ref, src.URL)
		}
	}
	return "", fmt.Errorf("choir: %s is not a source in your frame; choir.ReadDoc().Sources lists them", ref)
}

var frameHandleRE = regexp.MustCompile(`^r[0-9]+\.c[0-9]+$`)

// SearchWireCorpus searches the owner's published wire corpus. An optional
// trailing expect map bundles a four-stroke forecast mechanically scored by the host.
func (s *ChoirScope) SearchWireCorpus(query string, limit int, expect ...any) (JSON, error) {
	exp, err := readExpectArg("SearchWireCorpus", expect)
	if err != nil {
		return nil, err
	}
	var out JSON
	err = s.call(ActionSearchWireCorpus, SearchWireCorpusPayload{Query: query, Limit: limit, Expect: exp}, &out)
	return out, err
}

// SearchTexture is the Texture custodian's guarded search of the owner's
// stories: ranked refs with bounded snippets labelled owner_private:texture,
// never a document body. Only the research desk's Texture child is served it,
// under the texture.search lease issued for its call. An optional trailing
// expect map bundles a four-stroke forecast mechanically scored by the host.
func (s *ChoirScope) SearchTexture(query string, limit int, expect ...any) (JSON, error) {
	exp, err := readExpectArg("SearchTexture", expect)
	if err != nil {
		return nil, err
	}
	var out JSON
	err = s.call(ActionTextureSearch, TextureSearchPayload{Query: query, Limit: limit, Expect: exp}, &out)
	return out, err
}

// ReadEvidence reads one saved evidence record by id.
func (s *ChoirScope) ReadEvidence(evidenceID string) (JSON, error) {
	var out JSON
	err := s.call(ActionReadEvidence, ReadEvidencePayload{EvidenceID: evidenceID}, &out)
	return out, err
}

// ListEvidence lists recent saved evidence for an agent or the owner scope.
func (s *ChoirScope) ListEvidence(agentID string, limit int) (JSON, error) {
	var out JSON
	err := s.call(ActionListEvidence, ListEvidencePayload{AgentID: agentID, Limit: limit}, &out)
	return out, err
}

// RunMemoryEntry retrieves one durable run-memory entry by id.
func (s *ChoirScope) RunMemoryEntry(entryID string) (JSON, error) {
	var out JSON
	err := s.call(ActionGetRunMemoryEntry, GetRunMemoryEntryPayload{EntryID: entryID}, &out)
	return out, err
}

// ProductAPI calls an allowlisted authenticated product API route as the run
// owner — the management desk's in-cell replacement for the deleted
// product_api_request tool (SMG). Method is GET/POST/PUT/DELETE; path is an
// absolute /api/... route on the product-path allowlist; body is an optional
// JSON object. The host validates and serves the route, returning a bounded
// {status_code, content_type, body} JSON result.
func (s *ChoirScope) ProductAPI(method, path string, body []byte) (JSON, error) {
	var out JSON
	err := s.call(ActionProductAPI, ProductAPIPayload{Method: method, Path: path, Body: json.RawMessage(body)}, &out)
	return out, err
}

// Stories pages the computer's story library, newest first: limit stories
// (0 means 50, at most 200) updated before before (RFC 3339; "" for the
// newest). Pass the page's Next as before for the next page (L2a A2).
func (s *ChoirScope) Stories(limit int, before string) (StoriesPage, error) {
	var out StoriesPage
	if err := s.call(ActionStories, StoriesPayload{Limit: limit, Before: strings.TrimSpace(before)}, &out); err != nil {
		return StoriesPage{}, err
	}
	return out, nil
}

// Feed feeds captures into an existing story (L2a R2-5): a typed Feed request to
// texture:<doc>, with the structured list of captures. doc is the story's doc id or its inbox; reason says what the
// captures add, and why, when you feed elsewhere than Jev's label said.
func (s *ChoirScope) Feed(doc string, captureIDs any, reason string, req ...any) (string, error) {
	t, err := s.boundTray("feed")
	if err != nil {
		return "", err
	}
	doc = strings.TrimPrefix(strings.TrimSpace(doc), deskmanifest.DocumentCustodianName()+":")
	if doc == "" || doc == "new" {
		return "", fmt.Errorf("choir: Feed needs an existing story's doc id or inbox (%[1]s:<doc>); open a new story with choir.Cast(\"%[1]s:new\", headline, spec, req)", deskmanifest.DocumentCustodianName())
	}
	ids, err := captureIDsArg(captureIDs)
	if err != nil {
		return "", fmt.Errorf("choir: Feed: %w", err)
	}
	fields, err := requestArg("Feed", req)
	if err != nil {
		return "", err
	}
	return t.Dispose(deskmanifest.DocumentInbox(doc), DispositionFeed, ids, reason, fields)
}

// Decline declines captures that open no story and feed none (L2a R2-5):
// a typed Decline request to their source, one per source,
// with the structured list of captures. Each id must be named by a
// captures record of this turn.
func (s *ChoirScope) Decline(captureIDs any, reason string, req ...any) (string, error) {
	t, err := s.boundTray("decline")
	if err != nil {
		return "", err
	}
	ids, err := captureIDsArg(captureIDs)
	if err != nil {
		return "", fmt.Errorf("choir: Decline: %w", err)
	}
	fields, err := requestArg("Decline", req)
	if err != nil {
		return "", err
	}
	sourceOf := map[string]string{}
	for _, r := range s.records {
		if r.Captures == nil {
			continue
		}
		for _, item := range r.Captures.Items {
			// An event's record names captures of many sources, each
			// with its own (event layer §15).
			src := strings.TrimSpace(item.SourceID)
			if src == "" {
				src = r.Captures.SourceID
			}
			sourceOf[item.CaptureID] = src
		}
	}
	bySource := map[string][]string{}
	var sources []string
	for _, id := range ids {
		src, ok := sourceOf[id]
		if !ok {
			return "", fmt.Errorf("choir: Decline: capture %s is not named by a captures record of this turn (r.Captures.Items)", id)
		}
		if _, seen := bySource[src]; !seen {
			sources = append(sources, src)
		}
		bySource[src] = append(bySource[src], id)
	}
	var refs []string
	for _, src := range sources {
		ref, err := t.Dispose(types.CaptureArrivalSenderInbox(src), DispositionDecline, bySource[src], reason, fields)
		if err != nil {
			return strings.Join(refs, ","), err
		}
		refs = append(refs, ref)
	}
	return strings.Join(refs, ","), nil
}

// Delegate hands only unrouted or residual capture intake to management
// tasks (management delegation S2a, R2-14) and returns at once: nothing waits
// on a task. refs are the
// record ids of captures records from choir.Records(); grouping is
// "per_record" (or "" or nil: one task per record) or a list of groups,
// each a list of those record ids given to one task, at most
// MaxTaskCaptures captures per task; a ref no group names gets its own
// task. Each task's outcome comes back later as a record from
// management-task:<id>.
//
// There is no objective or request argument (enforce flip 13.6): each
// task's objective is a constant and its Cast is marked weight zero, so no
// text a model wrote reaches the task.
func (s *ChoirScope) Delegate(kind string, refs any, grouping any) (string, error) {
	t, err := s.boundTray("delegate")
	if err != nil {
		return "", err
	}
	switch kind = strings.TrimSpace(kind); kind {
	case TaskKindIntake:
	case TaskKindAnswer:
		return "", fmt.Errorf("choir: Delegate: answer tasks are not open yet; answer the Texture yourself")
	default:
		return "", fmt.Errorf("choir: Delegate: kind is %q (one captures record or more per task)", TaskKindIntake)
	}
	ids, err := captureIDsArg(refs)
	if err != nil {
		return "", fmt.Errorf("choir: Delegate: refs are record ids from choir.Records(): %w", err)
	}
	// A captures record delegates its captures; a task's final Report
	// delegates its residuals again.
	captures := map[string]int{}
	for _, r := range s.records {
		if r.Captures != nil && len(r.Captures.Items) > 0 {
			captures[r.RecordID] = len(r.Captures.Items)
		}
		if r.TaskOutcome != nil && len(r.TaskOutcome.Residuals) > 0 {
			captures[r.RecordID] = len(r.TaskOutcome.Residuals)
		}
	}
	for _, id := range ids {
		if _, ok := captures[id]; !ok {
			return "", fmt.Errorf("choir: Delegate: %s is not a captures record or a task Report with residuals of this turn (pass r.RecordID of a record whose r.Captures or r.TaskOutcome.Residuals is set)", id)
		}
	}
	var groups [][]string
	grouped := map[string]bool{}
	switch g := grouping.(type) {
	case nil:
	case string:
		if g = strings.TrimSpace(g); g != "" && g != "per_record" {
			return "", fmt.Errorf("choir: Delegate: grouping is \"per_record\" or a list of groups of record ids, not %q", g)
		}
	default:
		raw, err := json.Marshal(g)
		if err != nil {
			return "", fmt.Errorf("choir: Delegate: grouping: %w", err)
		}
		if err := json.Unmarshal(raw, &groups); err != nil {
			return "", fmt.Errorf("choir: Delegate: grouping is \"per_record\" or a list of groups of record ids ([][]string)")
		}
	}
	inRefs := map[string]bool{}
	for _, id := range ids {
		inRefs[id] = true
	}
	var out [][]string
	for i, group := range groups {
		var kept []string
		n := 0
		for _, id := range group {
			id = strings.TrimSpace(id)
			if id == "" {
				continue
			}
			if !inRefs[id] {
				return "", fmt.Errorf("choir: Delegate: group %d names %s, which is not in refs", i+1, id)
			}
			if grouped[id] {
				return "", fmt.Errorf("choir: Delegate: %s is in two groups; each record goes to one task", id)
			}
			grouped[id] = true
			kept = append(kept, id)
			n += captures[id]
		}
		if n > MaxTaskCaptures {
			return "", fmt.Errorf("choir: Delegate: group %d holds %d captures; a task takes at most %d", i+1, n, MaxTaskCaptures)
		}
		if len(kept) > 0 {
			out = append(out, kept)
		}
	}
	// Records of one world event go to one task, so two tasks never open
	// two stories of one event (docs/problems/event-records-of-one-event-
	// delegated-apart-2026-10-16.md): a record no group names joins the
	// task holding its event's other records while they fit in one task.
	eventOf := map[string]string{}
	for _, r := range s.records {
		if r.Captures != nil && r.Captures.Event != nil && strings.TrimSpace(r.Captures.Event.EventID) != "" {
			eventOf[r.RecordID] = r.Captures.Event.EventID
		}
	}
	taskOf, size := map[string]int{}, make([]int, len(out))
	for i, group := range out {
		for _, id := range group {
			size[i] += captures[id]
			if ev := eventOf[id]; ev != "" {
				taskOf[ev] = i
			}
		}
	}
	for _, id := range ids {
		if grouped[id] {
			continue
		}
		grouped[id] = true
		if ev := eventOf[id]; ev != "" {
			if i, ok := taskOf[ev]; ok && size[i]+captures[id] <= MaxTaskCaptures {
				out[i] = append(out[i], id)
				size[i] += captures[id]
				continue
			}
			taskOf[ev] = len(out)
		}
		out = append(out, []string{id})
		size = append(size, captures[id])
	}
	objective := "Open, feed or decline every capture these records name."
	return t.DelegateWithRequest(DelegateSpec{Kind: kind, Objective: objective, Groups: out}, nil)
}

// CancelTask cancels a management task (R2-20): a running task's run is
// cancelled, a queued task's round is closed. Either way its final Report
// lists the captures it left, which you may delegate again. taskID is the
// id or its inbox (management-task:<id>).
func (s *ChoirScope) CancelTask(taskID, reason string) (string, error) {
	t, err := s.boundTray("cancel_task")
	if err != nil {
		return "", err
	}
	return t.CancelTask(types.ManagementTaskIDOfRef(taskID), reason)
}

// captureIDsArg reads a list of capture ids: a []string, a list of
// strings, or one id.
func captureIDsArg(v any) ([]string, error) {
	var ids []string
	switch t := v.(type) {
	case string:
		ids = []string{t}
	case []string:
		ids = t
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return nil, fmt.Errorf("capture ids: %w", err)
		}
		if err := json.Unmarshal(raw, &ids); err != nil {
			return nil, fmt.Errorf("capture ids must be a list of strings (for example []string{c.CaptureID})")
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no capture ids")
	}
	return out, nil
}

// Complete marks the assignment finished with a typed verdict. It stages
// into the cell tray; the reducer authors the assignment fate from it. At
// most one complete per cell. It requires a bound cell. executionRefs are
// the exact capsule-go-eval receipt_ref strings the evidence binds to; a
// terminal completed pass requires at least one.
func (s *ChoirScope) Complete(result, verdict, summary string, evidenceRefs, executionRefs []string) error {
	if err := s.mutateDenied("Complete"); err != nil {
		return err
	}
	t := s.tray.Load()
	if t == nil {
		return fmt.Errorf("choir: complete requires a bound cell")
	}
	return t.Complete(result, verdict, summary, evidenceRefs, executionRefs)
}

// Freeze stages the self-development freeze: the reducer freezes the cell's
// bound capsule diff as a verifier-ready effect bundle on cell return. The
// capsule handle is the bound handle, never model input. At most one freeze
// per cell; requires a bound cell.
func (s *ChoirScope) Freeze(buildRecipeRef string, testReceipts, dependencyToolchainRefs []string) error {
	if err := s.mutateDenied("Freeze"); err != nil {
		return err
	}
	t := s.tray.Load()
	if t == nil {
		return fmt.Errorf("choir: freeze requires a bound cell")
	}
	return t.Freeze(buildRecipeRef, testReceipts, dependencyToolchainRefs)
}

// Verify stages management's verdict on the candidate an engineering
// assignment froze (C1e step 4). assignmentID names the assignment (an
// engineering Report's evidence_refs carry "assignment:<id>" and
// "bundle:<digest>"); the reducer resolves the assignment's own operation
// and asserts bundleDigest equals its durable digest. At most one verify per
// cell; requires a bound cell. An optional fifth argument, reason, says why
// as plain text (bounded to MaxVerifyReasonChars); it is recorded with the
// verdict and, on a fail, shown on the operation.
func (s *ChoirScope) Verify(assignmentID, decision string, verifierRefs []string, bundleDigest string, reason ...string) error {
	if err := s.mutateDenied("Verify"); err != nil {
		return err
	}
	if !s.deskModule("Verify") {
		return fmt.Errorf("choir: verify is management's")
	}
	t := s.tray.Load()
	if t == nil {
		return fmt.Errorf("choir: verify requires a bound cell")
	}
	return t.Verify(assignmentID, decision, verifierRefs, bundleDigest, reason...)
}

// ShotStart starts the before/after shots of an accepted operation that owes
// shots and returns the shot job (desk-shots-and-review §3.3). Management only.
func (s *ChoirScope) ShotStart(operationID string) (ShotStartResult, error) {
	if !s.deskModule("ShotStart") {
		return ShotStartResult{}, fmt.Errorf("choir: shot verbs are management's")
	}
	var out ShotStartResult
	if err := s.call(ActionShotStart, ShotStartPayload{OperationID: strings.TrimSpace(operationID)}, &out); err != nil {
		return ShotStartResult{}, err
	}
	return out, nil
}

// Screens queues the frozen bundle's screens (a package candidate's) for the
// run's model and returns them; look at them in a LATER cell. Management only.
func (s *ChoirScope) Screens(operationID string) (ScreensResult, error) {
	if !s.deskModule("Screens") {
		return ScreensResult{}, fmt.Errorf("choir: shot verbs are management's")
	}
	var out ScreensResult
	if err := s.call(ActionScreens, ScreensPayload{OperationID: strings.TrimSpace(operationID)}, &out); err != nil {
		return ScreensResult{}, err
	}
	return out, nil
}

// VerifyFindings attaches per-screen findings to this cell's Verify. Call it
// after choir.Verify in the same cell: it errors when the cell has staged no
// Verify, and at most once per cell. The findings land on the Verify
// intent's ShotFindings. Management only.
func (s *ChoirScope) VerifyFindings(findings []map[string]any) error {
	if err := s.mutateDenied("VerifyFindings"); err != nil {
		return err
	}
	parsed, err := shotFindingsFromMaps(findings)
	if err != nil {
		return err
	}
	if !s.deskModule("VerifyFindings") {
		return fmt.Errorf("choir: verify is management's")
	}
	t := s.tray.Load()
	if t == nil {
		return fmt.Errorf("choir: verify findings require a bound cell")
	}
	return t.VerifyFindings(parsed)
}

// ShotWait waits up to maxSeconds (clamped to 0..240) on a shot job and
// returns its state; when done, the job's images are queued into the run's
// next turn. Management only.
func (s *ChoirScope) ShotWait(jobID string, maxSeconds int) (ShotWaitResult, error) {
	if !s.deskModule("ShotWait") {
		return ShotWaitResult{}, fmt.Errorf("choir: shot verbs are management's")
	}
	if maxSeconds < 0 {
		maxSeconds = 0
	}
	if maxSeconds > 240 {
		maxSeconds = 240
	}
	var out ShotWaitResult
	if err := s.call(ActionShotWait, ShotWaitPayload{JobID: strings.TrimSpace(jobID), MaxSeconds: maxSeconds}, &out); err != nil {
		return ShotWaitResult{}, err
	}
	return out, nil
}

// ShotVerdict stages management's pass or fail on an operation's shot pair,
// with one finding per screen pair. At most one per cell; requires a bound
// cell. Management only.
func (s *ChoirScope) ShotVerdict(operationID, verdict string, findings []map[string]any, reason string) error {
	if err := s.mutateDenied("ShotVerdict"); err != nil {
		return err
	}
	parsed, err := shotFindingsFromMaps(findings)
	if err != nil {
		return err
	}
	if !s.deskModule("ShotVerdict") {
		return fmt.Errorf("choir: shot verbs are management's")
	}
	t := s.tray.Load()
	if t == nil {
		return fmt.Errorf("choir: shot verdict requires a bound cell")
	}
	return t.ShotVerdict(operationID, verdict, parsed, reason)
}

// InstallPacket returns the packet of the install review management owes on a
// release: subject, risk, added ceiling entries, flow sentences, mechanical
// checks, manifest and source. Refused when no review is owed for the release.
// Management only (desk-install-review-2026-11-08 2.3).
func (s *ChoirScope) InstallPacket(releaseID string) (InstallPacketResult, error) {
	if !s.deskModule("InstallPacket") {
		return InstallPacketResult{}, fmt.Errorf("choir: install review verbs are management's")
	}
	var out InstallPacketResult
	if err := s.call(ActionInstallPacket, InstallPacketPayload{ReleaseID: strings.TrimSpace(releaseID)}, &out); err != nil {
		return InstallPacketResult{}, err
	}
	return out, nil
}

// InstallVerdict stages management's verdict on a widened-ceiling install.
// packetRef is the owed_record the packet carried: the verdict is refused when
// the release's review has since changed, so it never judges bytes the desk did
// not see. pWithinCeiling is its probability that the package stays inside its
// ceiling, accept its decision, findings plain maps with keys concern,
// evidence and blocking (a blocking finding makes the verdict a rejection),
// reason required on a reject. At most one per cell. Management only.
func (s *ChoirScope) InstallVerdict(releaseID, packetRef string, pWithinCeiling float64, accept bool, findings []map[string]any, reason string) error {
	if err := s.mutateDenied("InstallVerdict"); err != nil {
		return err
	}
	parsed, err := installFindingsFromMaps(findings)
	if err != nil {
		return err
	}
	if !s.deskModule("InstallVerdict") {
		return fmt.Errorf("choir: install review verbs are management's")
	}
	t := s.tray.Load()
	if t == nil {
		return fmt.Errorf("choir: install verdict requires a bound cell")
	}
	return t.InstallVerdict(releaseID, packetRef, pWithinCeiling, accept, parsed, reason)
}

// installFindingsFromMaps reads the findings a cell passes as plain maps (a
// cell cannot construct a host struct): keys concern, evidence (strings) and
// blocking (a bool), in lower case or capitalized. An unknown key or a value
// of the wrong type is refused by name.
func installFindingsFromMaps(raw []map[string]any) ([]InstallFinding, error) {
	out := make([]InstallFinding, 0, len(raw))
	for i, m := range raw {
		var f InstallFinding
		for k, v := range m {
			switch strings.ToLower(k) {
			case "concern", "evidence":
				str, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf("choir: install finding %d: %s must be a string", i, k)
				}
				if strings.ToLower(k) == "concern" {
					f.Concern = str
				} else {
					f.Evidence = str
				}
			case "blocking":
				b, ok := v.(bool)
				if !ok {
					return nil, fmt.Errorf("choir: install finding %d: %s must be a bool", i, k)
				}
				f.Blocking = b
			default:
				return nil, fmt.Errorf("choir: install finding %d: unknown key %q (keys: concern, evidence, blocking)", i, k)
			}
		}
		if strings.TrimSpace(f.Concern) == "" {
			return nil, fmt.Errorf("choir: install finding %d: concern is required", i)
		}
		out = append(out, f)
	}
	return out, nil
}

// InspectBundle synchronously verifies the mounted frozen self-development
// bundle: parses the draft, re-checks every runtime file digest, and returns
// the canonical receipt fields. Read-only under the observation exemption;
// verifier-slot activations only. The mount itself is the binding: the host
// installs exactly the operation's frozen bundle read-only at spawn.
func (s *ChoirScope) InspectBundle() (map[string]any, error) {
	if s == nil {
		return nil, fmt.Errorf("choir: scope unavailable")
	}
	if s.slot != "verifier" {
		return nil, fmt.Errorf("choir: inspect_bundle is restricted to the co-super verifier slot")
	}
	return inspectMountedBundle()
}

// Inbox returns the cell-start snapshot of unread messages. It is
// side-effect-free inside the cell: no network call, no cursor movement.
// The durable cursor advances only when the cell's intents reduce
// successfully. Unbound scopes observe an empty inbox.
func (s *ChoirScope) Inbox() []IncomingMessage {
	if s == nil {
		return []IncomingMessage{}
	}
	return append([]IncomingMessage(nil), s.inbox...)
}

// Updates returns the cell-start snapshot of pending update_coagent records.
// The RLM contract puts the payload here — a REPL variable — rather than
// inline in the model's context window: the chat wake turn carries only the
// update ids. Side-effect-free inside the cell; unbound scopes see an empty
// slice. A desk disposes each update through its terminal write.
func (s *ChoirScope) Updates() []PendingUpdate {
	if s == nil {
		return []PendingUpdate{}
	}
	out := append([]PendingUpdate(nil), s.updates...)
	for i := range out {
		out[i].ID = out[i].UpdateID
	}
	return out
}

// Records returns the cell-start snapshot of records addressed to this desk
// in (cursor, head]: Casts, Asks, Notes and Reports, each with its sequence
// number, sender inbox, conversation and round. Side-effect-free inside the
// cell; the cursor moves only when the cell's acts commit, and only through
// the records a Records() call returned.
func (s *ChoirScope) Records() []InboxRecord {
	if s == nil {
		return []InboxRecord{}
	}
	out := append([]InboxRecord(nil), s.records...)
	for i := range out {
		out[i].ID = out[i].RecordID
	}
	for _, r := range out {
		for {
			cur := s.recordsShown.Load()
			if r.Seq <= cur || s.recordsShown.CompareAndSwap(cur, r.Seq) {
				break
			}
		}
	}
	return out
}

// jsonCellArg normalizes a cell-authored JSON argument: a JSON-encoded string
// is used verbatim; any other JSON-marshalable Go value (map/slice literals,
// typed structs) is marshaled. Cells are Go programs — the natural literal
// form is a Go value, not a serialized string, so verbs accept both and the
// wire shape stays canonical JSON.
func jsonCellArg(v any) (string, error) {
	switch t := v.(type) {
	case nil:
		return "", nil
	case string:
		return t, nil
	case json.RawMessage:
		return string(t), nil
	case JSON:
		return string(t), nil
	case []byte:
		return string(t), nil
	default:
		raw, err := json.Marshal(v)
		if err != nil {
			return "", fmt.Errorf("choir: marshal cell argument as JSON: %w", err)
		}
		return string(raw), nil
	}
}

// Context reports the activation identity the scope is bound to.
func (s *ChoirScope) Context() map[string]string {
	if s == nil {
		return map[string]string{}
	}
	out := map[string]string{
		"computer_id":   s.computerID,
		"activation_id": s.activationID,
		"co_super_slot": s.slot,
	}
	if b := s.backlog; b != nil {
		// The frame carries a bounded window, oldest first. What is past it
		// is reached by the next cell: the cursor moves through the records
		// Records() returned.
		if b.RecordsRemaining > 0 {
			out["records_remaining"] = strconv.FormatInt(b.RecordsRemaining, 10)
		}
		if b.UpdatesRemaining > 0 {
			out["updates_remaining"] = strconv.Itoa(b.UpdatesRemaining)
		}
		if b.UpdatesTooLarge > 0 {
			out["updates_too_large"] = strconv.Itoa(b.UpdatesTooLarge)
		}
		if b.Truncated {
			out["backlog_truncated"] = "true"
		}
	}
	if c := s.clock; c != nil && c.BudgetSec > 0 {
		elapsed := c.ElapsedSec + int64(time.Since(s.clockAt)/time.Second)
		if c.AnchorUnixMS > 0 {
			if byAnchor := time.Now().UnixMilli()/1000 - c.AnchorUnixMS/1000; byAnchor > elapsed {
				elapsed = byAnchor
			}
		}
		if elapsed < 0 {
			elapsed = 0
		}
		left := c.BudgetSec - elapsed
		if left < 0 {
			left = 0
		}
		out["elapsed_min"] = strconv.FormatInt(elapsed/60, 10)
		out["budget_min"] = strconv.FormatInt(c.BudgetSec/60, 10)
		out["budget_left_min"] = strconv.FormatInt(left/60, 10)
		if c.Revision > 0 {
			out["revision"] = strconv.Itoa(c.Revision)
		}
	}
	return out
}

// ReadDoc returns the bound Texture document as the cell's frame showed it:
// its revision, text and every top-level block by alias with its full text
// (a long document's frame digests blocks; ReadDoc does not).
// Side-effect-free inside the cell; the snapshot is injected at cell launch.
// Empty for non-texture scopes.
func (s *ChoirScope) ReadDoc() DocSnapshot {
	if s != nil && s.editorDoc != nil {
		return *s.editorDoc
	}
	if s == nil || s.doc == nil {
		return DocSnapshot{}
	}
	return *s.doc
}

// Write stages the cell's revision of the bound document: edits is a script
// of directives on the frame's block aliases (see texturewrite), why says
// what the revision does. The grammar, aliases, @section headings and frame
// handles are checked now and a refusal names its script line; capture handles
// and quotes are checked when the turn commits after the cell, with the same
// line numbers.
// One Write per cell. An optional third argument, pSupported, is the
// Write's self-score: the probability that the judge finds each new
// citation's passage supports its sentence. A refused Write is remembered
// on the cell's tray, so a Done after it in the same cell is refused too
// unless an earlier Write in it staged, rather than completing the work at
// the unrevised document.
func (s *ChoirScope) Write(edits, why string, opts ...any) (string, error) {
	t, err := s.boundTray("write")
	if err != nil {
		return "", err
	}
	id, err := s.stageWrite(t, edits, why, opts)
	if err != nil {
		t.noteWriteRefused(err.Error())
	}
	return id, err
}

func (s *ChoirScope) stageWrite(t *Tray, edits, why string, opts []any) (string, error) {
	var selfP *float64
	var tense string
	var horizonHours float64
	var entities []string
	var prominenceHorizons []types.ProminenceForecastSpec
	var citedStories []string
	var citedPredictions []string
	parseOptFloat := func(v any) (float64, bool) {
		switch x := v.(type) {
		case float64:
			return x, true
		case float32:
			return float64(x), true
		case int:
			return float64(x), true
		case int64:
			return float64(x), true
		}
		return 0, false
	}
	checkTense := func(raw string) (string, error) {
		raw = strings.ToLower(strings.TrimSpace(raw))
		switch raw {
		case "", "past", "nowcast", "forecast":
			return raw, nil
		default:
			return "", fmt.Errorf("choir: Write refused, nothing staged: tense must be past, nowcast, or forecast, not %q", raw)
		}
	}
	if len(opts) > 2 {
		return "", fmt.Errorf("choir: Write refused, nothing staged: expected at most 2 optional arguments (pSupported, tense or options map), got %d", len(opts))
	}
	var threeCast *types.ThreeCast
	for _, arg := range opts {
		if arg == nil {
			continue
		}
		if p, ok := parseOptFloat(arg); ok {
			if selfP != nil {
				return "", fmt.Errorf("choir: Write refused, nothing staged: pSupported is one number for the whole Write, not one per citation")
			}
			if !(p >= 0 && p <= 1) {
				return "", fmt.Errorf("choir: Write refused, nothing staged: pSupported is a probability from 0 to 1, not %v", p)
			}
			v := p
			selfP = &v
			continue
		}
		decodeWriteOpts := func(raw string) error {
			var m struct {
				PSupported         *float64                       `json:"p_supported"`
				Tense              string                         `json:"tense"`
				HorizonHours       float64                        `json:"horizon_hours"`
				Entities           []string                       `json:"entities"`
				ThreeCast          *types.ThreeCast               `json:"three_cast"`
				ProminenceHorizons []types.ProminenceForecastSpec `json:"prominence_horizons"`
				CitedStories       []string                       `json:"cited_stories"`
				CitedPredictions   []string                       `json:"cited_predictions"`
			}
			dec := json.NewDecoder(strings.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&m); err != nil {
				return fmt.Errorf("choir: Write refused, nothing staged: options: %w", err)
			}
			if m.PSupported != nil {
				if !(*m.PSupported >= 0 && *m.PSupported <= 1) {
					return fmt.Errorf("choir: Write refused, nothing staged: p_supported must be in [0,1], not %v", *m.PSupported)
				}
				selfP = m.PSupported
			}
			ts, err := checkTense(m.Tense)
			if err != nil {
				return err
			}
			if ts != "" {
				tense = ts
			}
			combinedEntities := append(append([]string(nil), entities...), m.Entities...)
			cleanEntities, err := types.ValidateTextureWriteBounds(m.HorizonHours, combinedEntities)
			if err != nil {
				return fmt.Errorf("choir: Write refused, nothing staged: %w", err)
			}
			if m.ThreeCast != nil {
				if strings.TrimSpace(m.ThreeCast.SchemaVersion) == "" {
					m.ThreeCast.SchemaVersion = types.ThreeCastSchemaV1
				}
				if err := types.ValidateThreeCast(m.ThreeCast); err != nil {
					return fmt.Errorf("choir: Write refused, nothing staged: %w", err)
				}
				threeCast = types.NormalizeThreeCast(m.ThreeCast)
				if threeCast == nil {
					return fmt.Errorf("choir: Write refused, nothing staged: empty three_cast")
				}
			}
			combinedProm := append(append([]types.ProminenceForecastSpec(nil), prominenceHorizons...), m.ProminenceHorizons...)
			cleanProm, err := types.ValidateProminenceForecastSpecs(combinedProm)
			if err != nil {
				return fmt.Errorf("choir: Write refused, nothing staged: %w", err)
			}
			combinedStories := append(append([]string(nil), citedStories...), m.CitedStories...)
			cleanStories, err := types.ValidateTextureCitedRefs("cited_stories", combinedStories)
			if err != nil {
				return fmt.Errorf("choir: Write refused, nothing staged: %w", err)
			}
			combinedPreds := append(append([]string(nil), citedPredictions...), m.CitedPredictions...)
			cleanPreds, err := types.ValidateTextureCitedRefs("cited_predictions", combinedPreds)
			if err != nil {
				return fmt.Errorf("choir: Write refused, nothing staged: %w", err)
			}
			horizonHours = m.HorizonHours
			entities = cleanEntities
			prominenceHorizons = cleanProm
			citedStories = cleanStories
			citedPredictions = cleanPreds
			return nil
		}
		if str, ok := arg.(string); ok {
			trimmed := strings.TrimSpace(str)
			if strings.HasPrefix(trimmed, "{") {
				if err := decodeWriteOpts(trimmed); err != nil {
					return "", err
				}
				continue
			}
			ts, err := checkTense(trimmed)
			if err != nil {
				return "", err
			}
			tense = ts
			continue
		}
		raw, err := jsonCellArg(arg)
		if err != nil {
			return "", fmt.Errorf("choir: Write refused, nothing staged: options: %w", err)
		}
		if err := decodeWriteOpts(raw); err != nil {
			return "", err
		}
	}
	if s.doc == nil || strings.TrimSpace(s.doc.RevisionID) == "" {
		return "", fmt.Errorf("choir: Write has no bound document in this cell")
	}
	if strings.TrimSpace(why) == "" {
		return "", fmt.Errorf("choir: Write needs why: one line on what this revision changes and why")
	}
	handles := make(map[string]bool, len(s.doc.Sources))
	for _, src := range s.doc.Sources {
		handles[src.Handle] = true
	}
	if err := texturewrite.Check(edits, s.doc.Blocks, handles); err != nil {
		return "", fmt.Errorf("choir: Write refused, nothing staged: %w", err)
	}
	return t.TextureTurn(s.doc.RevisionID, func(turn *TextureTurn) error {
		switch {
		case turn.Write != nil:
			return fmt.Errorf("choir: one Write per cell; put every directive in one script")
		case turn.Wait != "":
			return fmt.Errorf("choir: this cell already called Wait, which records a turn without a revision; a cell either Writes or Waits")
		}
		turn.Write = &TextureWrite{
			Edits:        edits,
			Why:          strings.TrimSpace(why),
			PSupported:   selfP,
			Tense:        tense,
			HorizonHours: horizonHours,
			Entities:     entities,
			ThreeCast:    threeCast, ProminenceHorizons: prominenceHorizons,
			CitedStories:     citedStories,
			CitedPredictions: citedPredictions,
		}
		return nil
	})
}

// Done says the requested work is complete. With a Write in the same cell
// the revision completes it; alone it completes it at the current revision.
// On a management task it ends the task: the cell's acts commit, then the
// host sends management the task's final Report, listing what each leased
// capture became and, with why as their reason, the captures left
// undisposed. An optional trailing lesson map bundles a world-modeling lesson
// carrying its own testable forecast claim (WM2, R55).
func (s *ChoirScope) Done(why string, lesson ...any) (string, error) {
	parsedLesson, err := lessonArg("Done", lesson)
	if err != nil {
		return "", err
	}
	if s != nil && deskmanifest.IsTaskRole(s.desk) {
		t, err := s.boundTray("done")
		if err != nil {
			return "", err
		}
		return t.TaskDone(why, parsedLesson)
	}
	return s.closeTurn("done", why, func(turn *TextureTurn, why string) error {
		switch {
		// The turn's update runs under the tray's lock, so the field is read
		// directly.
		case turn.Write == nil && s.tray.Load().writeRefused != "":
			return fmt.Errorf("choir: Done refused, nothing staged: this cell's Write was refused (%s); fix the script and call Write again, then Done", s.tray.Load().writeRefused)
		case s.tray.Load().castRefused != "":
			return s.tray.Load().doneAfterRefusedCast()
		case turn.Done != "":
			return fmt.Errorf("choir: Done once per cell")
		case turn.Wait != "" && turn.Write == nil:
			return fmt.Errorf("choir: this cell already called Wait; the work is either done or waiting")
		}
		// After a Write, Done supersedes a Wait in the same cell: the
		// revision answers the request, so nothing is left to wait on.
		turn.Wait = ""
		turn.Done = why
		if parsedLesson != nil {
			turn.Lesson = parsedLesson
		}
		return nil
	})
}

// Wait records that the document is waiting for evidence, and why. Alone it
// is a turn without a revision; a Cast or Ask in the same cell commits
// with it. After a Write in the same cell it returns nil and the why commits
// with the revision: the request stays open and the Wait names what it waits
// on, which a Write that leaves the owner's request open with nothing
// working on it must do
// (docs/problems/texture-write-leaves-owner-request-unattended-2026-11-04.md).
// It never errors after a Write: an error there taught cells to panic, which
// rolled back the Write and the Cast with it
// (docs/problems/texture-wait-after-write-loses-intents-2026-11-03.md).
// Write after Wait stays refused, and after Done a Wait is refused.
// An optional trailing lesson map bundles a world-modeling lesson carrying its
// own testable forecast claim (WM2, R55).
func (s *ChoirScope) Wait(why string, lesson ...any) (string, error) {
	parsedLesson, err := lessonArg("Wait", lesson)
	if err != nil {
		return "", err
	}
	return s.closeTurn("wait", why, func(turn *TextureTurn, why string) error {
		switch {
		case turn.Wait != "":
			return fmt.Errorf("choir: Wait once per cell")
		case turn.Done != "" && turn.Write != nil:
			// The revision already completes the request; nothing waits.
			if parsedLesson != nil && turn.Lesson == nil {
				turn.Lesson = parsedLesson
			}
			return nil
		case turn.Done != "":
			return fmt.Errorf("choir: this cell already called Done; the work is either done or waiting")
		}
		turn.Wait = why
		if parsedLesson != nil {
			turn.Lesson = parsedLesson
		}
		return nil
	})
}

// Reject declines a record from the frame (its alias such as "r2", or its
// record id) or a leftover update packet from choir.Updates() (its update
// id), with the reason. The reason is committed with the cell's turn.
func (s *ChoirScope) Reject(record, why string) (string, error) {
	record = strings.TrimSpace(record)
	reject := TextureReject{}
	if strings.HasPrefix(record, "r") {
		if n, err := strconv.Atoi(record[1:]); err == nil && n >= 1 && n <= len(s.records) {
			reject.RecordID = s.records[n-1].RecordID
		}
	}
	for _, r := range s.records {
		if reject.RecordID == "" && r.RecordID == record {
			reject.RecordID = r.RecordID
		}
	}
	for _, u := range s.updates {
		if reject.RecordID == "" && reject.UpdateID == "" && u.UpdateID == record {
			reject.UpdateID = u.UpdateID
		}
	}
	if reject.RecordID == "" && reject.UpdateID == "" {
		return "", fmt.Errorf("choir: Reject: %q is not a record in your frame (r1..r%d or a record id) or an update id from choir.Updates()", record, len(s.records))
	}
	return s.closeTurn("reject", why, func(turn *TextureTurn, why string) error {
		for _, prior := range turn.Rejects {
			if prior.RecordID == reject.RecordID && prior.UpdateID == reject.UpdateID {
				return fmt.Errorf("choir: %s is already rejected in this cell", record)
			}
		}
		reject.Why = why
		turn.Rejects = append(turn.Rejects, reject)
		return nil
	})
}

func (s *ChoirScope) closeTurn(verb, why string, update func(*TextureTurn, string) error) (string, error) {
	t, err := s.boundTray(verb)
	if err != nil {
		return "", err
	}
	why = strings.TrimSpace(why)
	if why == "" {
		return "", fmt.Errorf("choir: %s needs why", verb)
	}
	base := ""
	if s.doc != nil {
		base = s.doc.RevisionID
	}
	if base == "" {
		return "", fmt.Errorf("choir: %s has no bound document in this cell", verb)
	}
	return t.TextureTurn(base, func(turn *TextureTurn) error { return update(turn, why) })
}

// Pack returns the acting desk's cell-start commitment pack (R4): its own
// committed/addressed acts joined with resolution observations and
// discrepancies — score-free by construction (types.ActingPack carries no
// score fields, so the epistemic boundary holds on the wire, not by
// instruction). Side-effect-free inside the cell; the snapshot is
// injected by autoputer at cell launch. Unbound scopes observe an empty
// pack.
func (s *ChoirScope) Pack() types.ActingPack {
	if s == nil || s.pack == nil {
		return types.ActingPack{Items: []types.ActingPackItem{}}
	}
	return *s.pack
}

// Calibration returns the desk's calibration record as the cell's frame
// carries it, and marks the cell as having read it (C6 of
// docs/design/calibration-wiring-permutations-2026-11-04.md): the host
// writes a read mark (run, time, whether it came before the run's first
// prediction), so whether a desk reads its record before it predicts is
// measured, not guessed. Ways it can fail, written first:
//   - the read is invisible because choir.Pack() is read for other reasons
//     -> a verb of its own, marked only when called;
//   - a cell that reads and then fails loses the mark -> the mark rides the
//     result of every cell, failed ones included;
//   - a desk with no record reads a zero value as a perfect record -> Text
//     says none is shown, N is 0.
//
// Side-effect-free inside the cell; an unbound scope reads no record.
func (s *ChoirScope) Calibration() types.CalibrationDigest {
	if s == nil {
		return types.CalibrationDigest{}
	}
	s.calibrationRead.Store(true)
	if s.calibration == nil {
		return types.CalibrationDigest{Text: "No calibration record is shown to this run."}
	}
	return *s.calibration
}

// --- Semantic-act verbs (mission R2). Each delegates to the bound tray;
// all require a bound cell and a non-read-only scope. The reducer authors
// the act and its commitment-ledger record on cell return.

func (s *ChoirScope) boundTray(op string) (*Tray, error) {
	if err := s.mutateDenied(op); err != nil {
		return nil, err
	}
	t := s.tray.Load()
	if t == nil {
		return nil, fmt.Errorf("choir: %s requires a bound cell", op)
	}
	return t, nil
}

// Cast stages delegated admission of a downstream assignment. spec is an
// optional structured payload — a JSON-encoded string or any
// JSON-marshalable Go value (""/nil stage no spec).
//
// The last argument is the request's stated fields (MA1.3), required:
// {"p_success": 0.8, "weight": 0.3, "settlement": "recipient"}. The reducer
// stamps provenance and freezes the materiality procedure; a cell cannot.
//
// A refused Cast is remembered on the cell's tray, so a Done after it in the
// same cell is refused too, unless a later Cast staged, rather than closing
// the work with its dispatch lost.
func (s *ChoirScope) Cast(desk, objective string, spec any, req ...any) (string, error) {
	t, err := s.boundTray("cast")
	if err != nil {
		return "", err
	}
	id, err := s.stageCast(t, desk, objective, spec, req)
	t.noteCast(err)
	return id, err
}

func (s *ChoirScope) stageCast(t *Tray, desk, objective string, spec any, req []any) (string, error) {
	specJSON, err := jsonCellArg(spec)
	if err != nil {
		return "", err
	}
	fields, err := requestArg("Cast", req)
	if err != nil {
		return "", err
	}
	return t.Cast(desk, objective, specJSON, fields)
}

// Ask stages a directed query that resolves on the target's Reply. The last
// argument is the request's stated fields (see Cast).
func (s *ChoirScope) Ask(toDesk, question string, req ...any) (string, error) {
	t, err := s.boundTray("ask")
	if err != nil {
		return "", err
	}
	fields, err := requestArg("Ask", req)
	if err != nil {
		return "", err
	}
	return t.Ask(toDesk, question, fields)
}

// requestArg decodes the request fields a request verb takes as its last
// argument: a JSON object (a Go map literal or a JSON string). It is required,
// so a call without it fails in the cell with the shape to send.
func requestArg(verb string, req []any) (*types.RequestFields, error) {
	if len(req) > 1 {
		return nil, fmt.Errorf("choir: %s takes one request-fields argument, not %d", verb, len(req))
	}
	var raw string
	if len(req) == 1 {
		var err error
		if raw, err = jsonCellArg(req[0]); err != nil {
			return nil, err
		}
	}
	fields, err := types.ParseRequestFields(raw)
	if err != nil {
		return nil, fmt.Errorf("choir: %s: %w", verb, err)
	}
	return fields, nil
}

// Reply answers a staged Ask. An optional trailing selfScore in [0,1] (or
// map {"self_score": p}) bundles the delegate's self-score (WM2, R35-R37).
func (s *ChoirScope) Reply(toDesk, targetRef, answer string, selfScore ...any) (string, error) {
	t, err := s.boundTray("reply")
	if err != nil {
		return "", err
	}
	sc, err := selfScoreArg("Reply", selfScore)
	if err != nil {
		return "", err
	}
	return t.Reply(toDesk, targetRef, answer, sc)
}

// CancelAct retracts a commitment by ref.
func (s *ChoirScope) CancelAct(targetRef string) (string, error) {
	t, err := s.boundTray("cancel")
	if err != nil {
		return "", err
	}
	return t.Cancel(targetRef)
}

// CancelAssignment revokes an engineering assignment capsule with executor
// acknowledgement (SMG — the verb carrier for the deleted
// cancel_co_super_assignment typed tool). Management desk only; the staged
// intent reduces through rt.cancelAssignedEngineering under the exact
// persistent-management gate.
func (s *ChoirScope) CancelAssignment(assignmentID, reason string) (string, error) {
	t, err := s.boundTray("cancel_assignment")
	if err != nil {
		return "", err
	}
	return t.CancelAssignment(assignmentID, reason)
}

// Escalate surfaces an issue to management or the owner.
func (s *ChoirScope) Escalate(toDesk, issue string, req ...any) (string, error) {
	t, err := s.boundTray("escalate")
	if err != nil {
		return "", err
	}
	fields, err := requestArg("Escalate", req)
	if err != nil {
		return "", err
	}
	return t.Escalate(toDesk, issue, fields)
}

// Precommit freezes a typed, machine-scoreable prediction on the ledger.
func (s *ChoirScope) Precommit(precommit any) (string, error) {
	t, err := s.boundTray("precommit")
	if err != nil {
		return "", err
	}
	precommitJSON, err := jsonCellArg(precommit)
	if err != nil {
		return "", err
	}
	return t.Precommit(precommitJSON)
}

// Restate states a prediction a second time, once, when the runtime asked
// for it (calibration experiment E1): management passes the Cast record id
// and the Cast's predictions block, engineering the rule kind of its own
// Precommit and {"p": ...} (a clock kind may restate its minutes). The
// first statement stays; both are scored on the same outcome.
func (s *ChoirScope) Restate(target string, statement any) (string, error) {
	t, err := s.boundTray("restate")
	if err != nil {
		return "", err
	}
	body, err := jsonCellArg(statement)
	if err != nil {
		return "", err
	}
	return t.Restate(target, body)
}

// Report asserts a typed claim with evidence refs and a named resolver.
// An optional trailing selfScore in [0,1] (or map {"self_score": p}) bundles
// the delegate's self-score (WM2, R35-R37).
func (s *ChoirScope) Report(toDesk, claim string, evidenceRefs []string, resolverID string, selfScore ...any) (string, error) {
	t, err := s.boundTray("report")
	if err != nil {
		return "", err
	}
	sc, err := selfScoreArg("Report", selfScore)
	if err != nil {
		return "", err
	}
	return t.Report(toDesk, claim, evidenceRefs, resolverID, sc)
}

func readExpectArg(verb string, expect []any) (*types.ReadExpect, error) {
	if len(expect) == 0 || (len(expect) == 1 && expect[0] == nil) {
		return nil, nil
	}
	if len(expect) > 1 {
		return nil, fmt.Errorf("choir: %s takes at most one expect argument, not %d", verb, len(expect))
	}
	raw, err := jsonCellArg(expect[0])
	if err != nil {
		return nil, fmt.Errorf("choir: %s: expect: %w", verb, err)
	}
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "null" {
		return nil, nil
	}
	parsed, err := types.ParseReadExpect(raw)
	if err != nil {
		return nil, fmt.Errorf("choir: %s: %w", verb, err)
	}
	return parsed, nil
}

func lessonArg(verb string, lesson []any) (*types.WorldModelLesson, error) {
	if len(lesson) == 0 || (len(lesson) == 1 && lesson[0] == nil) {
		return nil, nil
	}
	if len(lesson) > 1 {
		return nil, fmt.Errorf("choir: %s takes at most one lesson argument, not %d", verb, len(lesson))
	}
	raw, err := jsonCellArg(lesson[0])
	if err != nil {
		return nil, fmt.Errorf("choir: %s: lesson: %w", verb, err)
	}
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "null" {
		return nil, nil
	}
	parsed, err := types.ParseWorldModelLesson(raw)
	if err != nil {
		return nil, fmt.Errorf("choir: %s: %w", verb, err)
	}
	return parsed, nil
}

func selfScoreArg(verb string, selfScore []any) (*float64, error) {
	if len(selfScore) == 0 || (len(selfScore) == 1 && selfScore[0] == nil) {
		return nil, nil
	}
	if len(selfScore) > 1 {
		return nil, fmt.Errorf("choir: %s takes at most one selfScore argument, not %d", verb, len(selfScore))
	}
	switch v := selfScore[0].(type) {
	case float64:
		if !(v >= 0 && v <= 1) {
			return nil, fmt.Errorf("choir: %s: selfScore %v must be in [0,1]", verb, v)
		}
		return &v, nil
	case float32:
		f := float64(v)
		if !(f >= 0 && f <= 1) {
			return nil, fmt.Errorf("choir: %s: selfScore %v must be in [0,1]", verb, f)
		}
		return &f, nil
	case int:
		f := float64(v)
		if !(f >= 0 && f <= 1) {
			return nil, fmt.Errorf("choir: %s: selfScore %v must be in [0,1]", verb, f)
		}
		return &f, nil
	default:
		raw, err := jsonCellArg(v)
		if err != nil {
			return nil, fmt.Errorf("choir: %s: selfScore: %w", verb, err)
		}
		var m struct {
			SelfScore *float64 `json:"self_score"`
		}
		dec := json.NewDecoder(strings.NewReader(raw))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&m); err != nil || m.SelfScore == nil {
			return nil, fmt.Errorf("choir: %s: selfScore must be a number in [0,1] or {\"self_score\": p}", verb)
		}
		if !(*m.SelfScore >= 0 && *m.SelfScore <= 1) {
			return nil, fmt.Errorf("choir: %s: selfScore %v must be in [0,1]", verb, *m.SelfScore)
		}
		return m.SelfScore, nil
	}
}

// ReportPacket asserts a report whose body is the full coagent source-packet
// schema — the update_coagent packet contract surviving as Report's body
// (mission R2). packet is a JSON-encoded types.SourcePacket or
// its equivalent Go value (the map literal a cell writes directly); the
// reducer validates kind/claims/sources/actions/questions before commit.
func (s *ChoirScope) ReportPacket(toDesk string, packet any, resolverID string) (string, error) {
	t, err := s.boundTray("report")
	if err != nil {
		return "", err
	}
	packetJSON, err := jsonCellArg(packet)
	if err != nil {
		return "", err
	}
	packetJSON = liftPacketAliases(packetJSON)
	if packetJSON, err = checkReportPacket(packetJSON); err != nil {
		return "", err
	}
	ref, err := t.ReportPacket(toDesk, packetJSON, resolverID)
	if err == nil {
		s.notePacketSent(packetJSON)
	}
	return ref, err
}

// Resolve closes a commitment with a typed evidence-bearing resolver verdict.
func (s *ChoirScope) Resolve(targetRef string, resolve any) (string, error) {
	t, err := s.boundTray("resolve")
	if err != nil {
		return "", err
	}
	resolveJSON, err := jsonCellArg(resolve)
	if err != nil {
		return "", err
	}
	return t.Resolve(targetRef, resolveJSON)
}

// Disagreement preserves scorer versus resolver verdicts as a separate act.
func (s *ChoirScope) Disagreement(disagreement any) (string, error) {
	t, err := s.boundTray("disagreement")
	if err != nil {
		return "", err
	}
	disagreementJSON, err := jsonCellArg(disagreement)
	if err != nil {
		return "", err
	}
	return t.Disagreement(disagreementJSON)
}

// shotFindingsFromMaps reads the findings a cell passes as plain maps (a cell
// cannot construct a host struct): keys Pair, BeforeSHA256, AfterSHA256,
// Answers (q1..q6 to "yes", "no" or "n/a") and Note, in that spelling or the
// JSON one (pair, before_sha256, ...). An unknown key or a non-string value
// is refused by name, so a typo never drops an answer silently.
func shotFindingsFromMaps(raw []map[string]any) ([]ShotFinding, error) {
	out := make([]ShotFinding, 0, len(raw))
	for i, m := range raw {
		var f ShotFinding
		for k, v := range m {
			switch strings.ToLower(strings.ReplaceAll(k, "_", "")) {
			case "pair", "beforesha256", "aftersha256", "note":
				str, ok := v.(string)
				if !ok {
					return nil, fmt.Errorf("choir: finding %d: %s must be a string", i, k)
				}
				switch strings.ToLower(strings.ReplaceAll(k, "_", "")) {
				case "pair":
					f.Pair = str
				case "beforesha256":
					f.BeforeSHA256 = str
				case "aftersha256":
					f.AfterSHA256 = str
				default:
					f.Note = str
				}
			case "answers":
				answers, err := shotAnswers(v)
				if err != nil {
					return nil, fmt.Errorf("choir: finding %d: %w", i, err)
				}
				f.Answers = answers
			default:
				return nil, fmt.Errorf("choir: finding %d: unknown key %q (keys: Pair, BeforeSHA256, AfterSHA256, Answers, Note)", i, k)
			}
		}
		out = append(out, f)
	}
	return out, nil
}

func shotAnswers(v any) (map[string]string, error) {
	answers := map[string]string{}
	switch m := v.(type) {
	case map[string]string:
		for k, a := range m {
			answers[k] = a
		}
	case map[string]any:
		for k, a := range m {
			str, ok := a.(string)
			if !ok {
				return nil, fmt.Errorf("answer %s must be a string (yes, no or n/a)", k)
			}
			answers[k] = str
		}
	default:
		return nil, fmt.Errorf("Answers must be a map of q1..q6 to yes, no or n/a")
	}
	return answers, nil
}
