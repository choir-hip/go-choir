package autoputer

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/yusefmosiah/go-choir/internal/deskmanifest"
	"github.com/yusefmosiah/go-choir/internal/pkgruntime"

	"github.com/yusefmosiah/go-choir/internal/actorruntime"
	"github.com/yusefmosiah/go-choir/internal/agentcore"
	"github.com/yusefmosiah/go-choir/internal/apihandler"
	"github.com/yusefmosiah/go-choir/internal/apppackage"
	"github.com/yusefmosiah/go-choir/internal/committer"
	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/content"
	"github.com/yusefmosiah/go-choir/internal/desktopstate"
	"github.com/yusefmosiah/go-choir/internal/events"
	"github.com/yusefmosiah/go-choir/internal/filecas"
	"github.com/yusefmosiah/go-choir/internal/gatewayruntime"
	"github.com/yusefmosiah/go-choir/internal/gomemlimit"
	"github.com/yusefmosiah/go-choir/internal/imageblob"
	"github.com/yusefmosiah/go-choir/internal/mediastate"
	"github.com/yusefmosiah/go-choir/internal/objectgraph"
	"github.com/yusefmosiah/go-choir/internal/provider"
	"github.com/yusefmosiah/go-choir/internal/provideriface"
	"github.com/yusefmosiah/go-choir/internal/receiptsigner"
	"github.com/yusefmosiah/go-choir/internal/recoveryplan"
	"github.com/yusefmosiah/go-choir/internal/selfdev"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/store"
	"github.com/yusefmosiah/go-choir/internal/textureowner"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
	"github.com/yusefmosiah/go-choir/internal/updater"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// bootstrapBudget is the time the steps of the bootstrap (credential exchange,
// head, key delivery, base, escrow, genesis, replay) have between them.
const bootstrapBudget = 30 * time.Minute

// rearmBootstrap gives the rest of the bootstrap its own budget after a step
// that has its own deadline took more than a quarter of the bootstrap's (the
// install of a large snapshot): the later steps (escrow, genesis, replay) were
// budgeted for a bootstrap that did not include it. A step that took less
// leaves the context as it was.
func rearmBootstrap(parent, ctx context.Context, cancel context.CancelFunc, took time.Duration) (context.Context, context.CancelFunc) {
	if took <= bootstrapBudget/4 {
		return ctx, cancel
	}
	cancel()
	fresh, freshCancel := context.WithTimeout(parent, bootstrapBudget)
	log.Printf("autoputer: the bootstrap's own %s budget starts again after a step of %s", bootstrapBudget, took.Round(time.Second))
	return fresh, freshCancel
}

// replayHealthGate serves the guest /health surface while the computer event
// tape replay is running. During replay it reports 503 ReplayInProgress with the
// applied and durably committed sequence so the host wait-for-ready probe can
// distinguish liveness (progress) from readiness (head+witness matched). Product
// readiness (HTTP 200) is served only after the replay completes and the guest
// reaches its canonical head (B5/B6/B9).
type replayHealthGate struct {
	mu       sync.Mutex
	pending  bool
	appender *computerevent.ComputerEventAppender
	base     http.HandlerFunc
	// wedge, when set, replaces the appender's WedgeStatus (tests).
	wedge func() computerevent.WedgeStatus
	// progress ticks during post-replay work (vocabulary migration, fence
	// verification) so the host stall detector sees liveness while the
	// applied sequence is stationary.
	progress uint64
	// refused, once set, is the only /health answer: a fatal startup error
	// after the server started.
	refused *ProjectionBaseRefusal
	// readyServed records that /health actually answered 200; only then has
	// the host ended its boot wait (pending=false alone does not prove it).
	readyServed bool
}

// statusRecorder captures the status code a delegated handler writes.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(status int) {
	if r.status == 0 {
		r.status = status
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(body []byte) (int, error) {
	if r.status == 0 {
		r.status = http.StatusOK
	}
	return r.ResponseWriter.Write(body)
}

func (g *replayHealthGate) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	g.mu.Lock()
	pending := g.pending
	app := g.appender
	base := g.base
	progress := g.progress
	refused := g.refused
	g.mu.Unlock()
	if refused != nil {
		writeBootRefusalHealth(w, refused)
		return
	}
	if pending {
		var snap computerevent.ReplaySnapshot
		if app != nil {
			snap = app.ReplaySnapshot()
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusServiceUnavailable)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"status":             "replaying",
			"sequence":           snap.Sequence,
			"committed_sequence": snap.CommittedSequence,
			"progress":           progress,
		})
		return
	}
	if base == nil {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	recorder := &statusRecorder{ResponseWriter: w}
	if wedge := g.wedgeStatus(app); wedge.Persistent {
		serveDegradedHealth(recorder, r, base, wedge)
	} else {
		base(recorder, r)
	}
	if recorder.status == http.StatusOK {
		g.mu.Lock()
		g.readyServed = true
		g.mu.Unlock()
	}
}

func (g *replayHealthGate) refuse(refusal *ProjectionBaseRefusal) {
	g.mu.Lock()
	g.refused = refusal
	g.mu.Unlock()
}

func (g *replayHealthGate) servedReady() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.readyServed
}

func (g *replayHealthGate) setPending(pending bool) {
	g.mu.Lock()
	g.pending = pending
	g.mu.Unlock()
}

// tick records one unit of post-replay progress. The host stall detector
// treats a changing progress counter as liveness while the applied replay
// sequence is stationary (vocabulary migration, fence verification).
func (g *replayHealthGate) tick() {
	g.mu.Lock()
	g.progress++
	g.mu.Unlock()
}

// Run starts the autoputer service.
func Run() {
	bootMark("process_main_entry")
	// The guest decides for itself whether a non-first-party desk may install:
	// from its own worker-sandbox selftest (agentcore.GuestPlatform).
	apppackage.SetPlatformSource(agentcore.GuestPlatform)
	// The daemon's soft Go memory limit, derived from guest RAM
	// (docs/archive/reports/lr-guest-memory-return-2026-10-14.md).
	log.Printf("autoputer: gomemlimit %s", gomemlimit.ApplyDaemon())
	ensureDeskCgroups()
	ensureDocToolCgroups()
	cfg := LoadConfig()
	installHostFetchRoute(cfg.ComputerID)

	s := server.NewServer("autoputer", cfg.Port)
	// Every route this server serves is an owner route (E1): its reads declare
	// the owner, unless a desk's in-process ProductAPI call names itself.
	s.WrapHandler(agentcore.OwnerRouteReader)
	boot := newStartupFailer(s, cfg.ComputerID)

	// Initialize the placeholder shell handlers.
	h := NewHandler(cfg.ComputerID)
	RegisterRoutes(s, h)

	filesRoot := provideriface.ResolveFilesRoot(os.Getenv("AUTOPUTER_FILES_ROOT"))

	// Initialize the runtime engine with persisted state.
	rtRuntimeCfg := provideriface.LoadConfig()
	rtCfg := buildRuntimeConfig(cfg, rtRuntimeCfg, filesRoot)
	bootMark("config_loaded")

	// Ensure the store directory exists.
	if err := os.MkdirAll(storeDir(rtCfg.StorePath), 0o755); err != nil {
		boot.fatalf("autoputer: create store directory: %v", err)
	}

	// Every store step before the listener logs its start, end and duration:
	// a boot that hangs names the step that has no end.
	// A snapshot capture killed in flight leaves a store-sized scratch copy. It is
	// removed before anything below needs the volume: the rebase, the store open
	// and the replay all run before Runtime.Start (docs/design/capture-static-copy-2026-11-15.md, 2.4).
	doneScratch := objectgraph.BootPhase("autoputer: startup", "snapshot-scratch-sweep")
	scratchErr := store.RemoveSnapshotScratch(rtCfg.StorePath)
	doneScratch(scratchErr)
	if scratchErr != nil {
		log.Printf("autoputer: %v", scratchErr)
	}
	// A boot restore swap interrupted between renames is recovered before any
	// store open (which would otherwise create a fresh state over a missing
	// swapped file): uncommitted restores the exact original, committed keeps
	// the complete restored state and cleans backups.
	doneRestoreSwap := objectgraph.BootPhase("autoputer: startup", "restore-swap-recovery")
	recoveredRestoreSwap, restoreSwapErr := store.RecoverRestoreSwap(rtCfg.StorePath)
	doneRestoreSwap(restoreSwapErr)
	if restoreSwapErr != nil {
		boot.fatalf("autoputer: recover interrupted restore swap: %v", restoreSwapErr)
	}
	if recoveredRestoreSwap {
		log.Printf("autoputer: recovered an interrupted boot restore swap before store open")
	}
	// A compact copy staged while the computer ran is swapped in on a planned
	// boot, before the store opens; the tape replay below brings it to the
	// canonical head (store/compact.go). A crash between its renames is
	// finished or undone here on any boot.
	doneRebase := objectgraph.BootPhase("autoputer: startup", "compact-rebase")
	rebased, rebaseErr := store.RebaseOntoCompactCopy(rtCfg.StorePath, agentcore.PlannedRestartMarkerPending(rtCfg.StorePath, bootTimelineClock.start.UTC()))
	doneRebase(rebaseErr)
	if rebaseErr != nil {
		log.Printf("autoputer: compact rebase: %v", rebaseErr)
		if _, statErr := os.Stat(store.StateDBPath(rtCfg.StorePath)); errors.Is(statErr, os.ErrNotExist) {
			boot.fatalf("autoputer: compact rebase left no state file: %v", rebaseErr)
		}
	} else if rebased != "" {
		log.Printf("autoputer: compact rebase: %s", rebased)
	}
	// The store header/body split (store_split_gate.go): an old-layout store
	// is migrated before it opens, under the early health gate, so the host
	// sees progress instead of a silent 20-45 minute boot.
	doneSplit := objectgraph.BootPhase("autoputer: startup", "store-header-body-split")
	splitRefusal := runStoreSplitUnderGate(s, cfg.ComputerID, rtCfg.StorePath)
	if splitRefusal != nil {
		doneSplit(splitRefusal)
		log.Printf("autoputer: store header-body split refused: %s", splitRefusal.Reason)
		boot.refuse(splitRefusal)
	} else {
		doneSplit(nil)
	}
	doneStoreOpen := objectgraph.BootPhase("autoputer: startup", "runtime-store-open")
	db, err := store.Open(rtCfg.StorePath)
	if err != nil && rebased != "" {
		// A swapped-in compact copy that will not open must not loop the
		// boot: put the pre-rebase original back and open that.
		log.Printf("autoputer: open runtime store after the compact rebase: %v", err)
		if restored, restoreErr := store.RestorePrecompact(rtCfg.StorePath); restored {
			db, err = store.Open(rtCfg.StorePath)
		} else if restoreErr != nil {
			log.Printf("autoputer: restore the pre-rebase original: %v", restoreErr)
		}
	}
	doneStoreOpen(err)
	if err != nil {
		boot.fatalf("autoputer: open runtime store: %v", err)
	}
	bootMark("runtime_store_open")
	defer func() {
		_ = db.Close()
	}()

	bus := events.NewEventBus()
	desktopHandler := desktopstate.NewHandler(db, bus)
	contentService := content.NewService(db, bus)
	mediaHandler := mediastate.NewHandler(db, bus)
	mediaHandler.SetSettingSource(func(ctx context.Context, ownerID, pkg string) []apppackage.SettingsSection {
		return agentcore.PackageSettings(ctx, db, ownerID, cfg.ComputerID, pkg)
	})

	// Resolve the runtime provider. VM guests route through the host-side
	// gateway so provider credentials and upstream adapter code stay out of
	// the guest image. A missing gateway falls back to the stub provider for
	// local diagnostics only.
	var rtProvider provideriface.Provider
	gatewayURL := os.Getenv("RUNTIME_GATEWAY_URL")
	if gatewayURL == "" {
		// Fallback: also check PROXY_VMCTL_URL which signals VM mode.
		gatewayURL = os.Getenv("PROXY_VMCTL_URL")
	}

	if gatewayURL != "" {
		gatewayToken := provideriface.GatewayToken()
		if gatewayToken == "" {
			log.Printf("autoputer: gateway provider configured without a token (RUNTIME_GATEWAY_TOKEN_FILE or RUNTIME_GATEWAY_TOKEN); LLM calls will fail until the VM receives a autoputer credential")
		}
		bridge := gatewayruntime.New(gatewayURL, gatewayToken)
		bridge.SetRuntimeLLMConfig(rtCfg.LLMProvider, rtCfg.LLMModel, rtCfg.LLMReasoningEffort)
		// Image refs in transcripts resolve from this computer's image
		// store only in the body to the gateway.
		bridge.SetImageResolver(imageblob.New(imageblob.DirForStorePath(rtCfg.StorePath)).Get)
		rtProvider = bridge
		log.Printf("autoputer: using gateway provider (url=%s provider=%s model=%s reasoning=%s)",
			gatewayURL, rtCfg.LLMProvider, rtCfg.LLMModel, rtCfg.LLMReasoningEffort)
	} else {
		rtProvider = provider.NewStubProvider(rtCfg.ProviderTimeout)
		log.Printf("autoputer: using stub provider (no gateway configured)")
	}

	// Compose product owners into the runtime core explicitly; adapter options
	// remain limited to actor-lifecycle concerns.
	coreOpts := []agentcore.RuntimeOption{
		agentcore.WithDesktopStateOwner(desktopHandler),
		agentcore.WithContentService(contentService),
	}
	deskReconcile, err := deskReconcileOption(db, os.Getenv("CHOIR_OWNER_ID"))
	if err != nil {
		boot.fatalf("autoputer: the image's required desk set is malformed: %v", err)
	}
	coreOpts = append(coreOpts, deskReconcile, deskLogOption(db, os.Getenv("CHOIR_OWNER_ID")))
	capsuleExecutor, capsuleConfigured, err := configuredCapsuleExecutor(db, rtCfg.StorePath, bootTimelineClock.start.UTC())
	if err != nil {
		boot.fatalf("autoputer: configure production capsule executor: %v", err)
	}
	if capsuleConfigured {
		coreOpts = append(coreOpts, agentcore.WithCapsuleExecutor(capsuleExecutor))
		log.Printf("autoputer: production networkless assignment capsule executor enabled")
	}
	var (
		replayAppender        *computerevent.ComputerEventAppender
		replayClient          *computerevent.HTTPClient
		replayCredentials     *selfdev.GuestCredentials
		replayComputerID      string
		replayBootstrapCtx    context.Context
		replayBootstrapCancel context.CancelFunc
		fileSyncService       *fileSync
		// fileObjectDigestKey derives the file object's HMAC key from the
		// computer's DEK in the guest; nil until the credential block sets it.
		fileObjectDigestKey func(context.Context) ([]byte, error)
		historyArchive      *historyArchiveRuntime
	)
	if credentialPath := strings.TrimSpace(os.Getenv("CHOIR_COMPUTER_CREDENTIAL_FILE")); credentialPath != "" {
		computerID := strings.TrimSpace(os.Getenv("CHOIR_COMPUTER_ID"))
		realizationID := strings.TrimSpace(os.Getenv("CHOIR_REALIZATION_ID"))
		platformURL := strings.TrimSpace(os.Getenv("CHOIR_PLATFORM_URL"))
		restartHandoffPath := strings.TrimSpace(os.Getenv("CHOIR_RESTART_CREDENTIAL_HANDOFF"))
		recoveryHandoffPath := strings.TrimSpace(os.Getenv("CHOIR_REVOCATION_CREDENTIAL_HANDOFF"))
		// bootRoot is the parent of every bootstrap context: the server's
		// graceful stop cancels it, so a restore in progress is not orphaned.
		bootRoot, stopBootRoot := context.WithCancel(context.Background())
		s.AddShutdownHook(func(context.Context) { stopBootRoot() })
		bootstrapCtx, cancel := context.WithTimeout(bootRoot, bootstrapBudget)
		var credentials *selfdev.GuestCredentials
		var restoredPath string
		var err error
		if _, recoveryErr := os.Stat(recoveryHandoffPath); recoveryErr == nil {
			restoredPath = recoveryHandoffPath
			credentials, err = selfdev.RestoreGuestCredentials(restoredPath, platformURL, computerID, realizationID)
		} else if !os.IsNotExist(recoveryErr) {
			err = recoveryErr
		} else if _, restartErr := os.Stat(restartHandoffPath); restartErr == nil {
			restoredPath = restartHandoffPath
			credentials, err = selfdev.RestoreGuestCredentials(restoredPath, platformURL, computerID, realizationID)
		} else if !os.IsNotExist(restartErr) {
			err = restartErr
		} else {
			var encodedEnvelope string
			encodedEnvelope, err = readComputerCredentialEnvelope(credentialPath)
			if err == nil {
				credentials, err = selfdev.ExchangeGuestCredential(bootstrapCtx, platformURL, encodedEnvelope, computerID, realizationID)
			}
		}
		if err == nil {
			err = credentials.ConfigureRecoveryHandoff(bootstrapCtx, recoveryHandoffPath)
		}
		if err == nil {
			err = credentials.CompleteCredentialExchange(bootstrapCtx)
		}
		if err == nil {
			if _, statErr := os.Stat(credentialPath); statErr == nil {
				err = eraseComputerCredentialEnvelope(credentialPath)
			} else if !os.IsNotExist(statErr) {
				err = statErr
			}
		}
		if err == nil && restoredPath != "" && restoredPath != recoveryHandoffPath {
			err = os.Remove(restoredPath)
		}
		if err == nil {
			_, err = credentials.RecoverPostRevocationCapability(bootstrapCtx)
		}
		if err != nil {
			cancel()
			if credentialStepFatal(err) {
				boot.fatalf("autoputer: acquire or recover computer event credential: %v (the boot envelope cannot become valid; ending this boot)", err)
			}
			boot.retryf("autoputer: acquire or recover computer event credential: %v", err)
		}
		eventClient, err := computerevent.NewGuestHTTPClient(platformURL, credentials.Capability)
		if err != nil {
			cancel()
			boot.fatalf("autoputer: configure computer event client: %v", err)
		}
		canonicalHead, err := eventClient.Head(bootstrapCtx, computerID)
		if err != nil {
			cancel()
			boot.retryf("autoputer: resolve canonical event head before keyring: %v", err)
		}
		privacyKeyPath := strings.TrimSpace(os.Getenv("CHOIR_PRIVACY_KEY_FILE"))
		// O21: a realization of an existing computer whose key file is missing
		// receives the key from custodian escrow, while this realization's
		// issuance capability is still valid (before base materialization).
		if canonicalHead != nil && platformURL != "" && privacyKeyPath != "" {
			if _, statErr := os.Stat(privacyKeyPath); errors.Is(statErr, os.ErrNotExist) {
				// The key and the files share this volume: a missing key over an
				// existing chain means the files root is the image seed. Mark that
				// durably before delivery, so no crash or restart can leave a
				// delivered key on an unmarked seed tree.
				if markErr := MarkFreshVolume(filesRoot); markErr != nil {
					cancel()
					boot.retryf("autoputer: privacy key delivery: %v", markErr)
				}
				commitment, issuanceToken, ok := credentials.IssuanceProof()
				if !ok {
					cancel()
					boot.fatalf("autoputer: privacy key delivery: issuance proof unavailable (restored or expired credentials); a new realization boot is required")
				}
				deliverCtx, deliverCancel := context.WithTimeout(bootstrapCtx, time.Minute)
				err := deliverPrivacyKey(deliverCtx, platformURL, computerID, commitment, issuanceToken, privacyKeyPath)
				deliverCancel()
				switch {
				case err == nil:
					log.Printf("autoputer: privacy key delivered from custodian escrow for %s (head %d)", computerID, canonicalHead.Sequence)
				case errors.Is(err, errPrivacyKeyNotEscrowed):
					cancel()
					refusal := privacyKeyBootRefusal(computerID, canonicalHead.Sequence, fmt.Errorf("%w: %v", os.ErrNotExist, err))
					log.Print(refusal.Reason)
					boot.refuse(refusal)
				case errors.Is(err, errPrivacyKeyUndeliverable):
					cancel()
					boot.fatalf("autoputer: privacy key delivery refused: %v", err)
				default:
					cancel()
					boot.retryf("autoputer: privacy key delivery: %v", err)
				}
			}
		}
		// The install of a snapshot has its own deadlines (snapshot.Install: the
		// snapshot's own from its size, and one ceiling over every candidate),
		// so it runs on bootRoot, which does not carry the bootstrap's 30
		// minutes but does carry a shutdown; whatever it takes, the steps after
		// it get a fresh budget (rearmBootstrap).
		restoreStarted := time.Now()
		recoveryPlan, materialized, baseErr := materializeProjectionBaseIfNeeded(bootRoot, rtCfg.StorePath, computerID, platformURL, credentials.Capability, db, withRestoreGate(beginRestoreGate(s)))
		bootstrapCtx, cancel = rearmBootstrap(bootRoot, bootstrapCtx, cancel, time.Since(restoreStarted))
		if baseErr != nil {
			cancel()
			// Typed refusal surface: the planner refused to proceed. The host
			// probes /health, records the witness, and kills this VM; the
			// runtime and appender never start on an unrecovered store.
			refusal := bootRefusalForError(computerID, baseErr)
			log.Printf("autoputer: required projection base refused; serving typed refusal on /health for %s: %v", bootRefusalObservationWindow, baseErr)
			boot.refuse(refusal)
		} else if materialized {
			log.Printf("autoputer: ProjectionBase materialized before reconstruct for %s", computerID)
		}
		provisionedGenesis := recoveryPlan.Action == recoveryplan.RecoveryGenesis
		privateCipher, err := computerevent.LoadGuestPrivateArtifactCipher(privacyKeyPath, computerID, canonicalHead == nil)
		if err != nil {
			cancel()
			var headSequence uint64
			if canonicalHead != nil {
				headSequence = canonicalHead.Sequence
			}
			refusal := privacyKeyBootRefusal(computerID, headSequence, err)
			log.Print(refusal.Reason)
			boot.refuse(refusal)
		}
		// Custodian escrow (Track K). Before genesis it is required: the escrow
		// wrap must exist before any history is encrypted under a key whose
		// only other copy is this realization's disk (O21). After genesis it
		// stays a best-effort per-boot check.
		if platformURL != "" {
			escrowKey := func(ctx context.Context) error {
				rawDEK, err := privateCipher.ExportKeyForEscrow(ctx, computerID)
				if err != nil {
					return err
				}
				defer clear(rawDEK)
				_, err = newKeyEscrowClient(platformURL, credentials.Capability).EnsureCustodianEscrow(ctx, computerID, rawDEK)
				return err
			}
			if canonicalHead == nil {
				escrowCtx, escrowCancel := context.WithTimeout(context.Background(), 2*time.Minute)
				err := escrowKey(escrowCtx)
				escrowCancel()
				if err != nil {
					cancel()
					boot.retryf("autoputer: custodian key escrow before genesis: %v", err)
				}
			} else {
				go func() {
					escrowCtx, escrowCancel := context.WithTimeout(context.Background(), 45*time.Second)
					defer escrowCancel()
					if err := escrowKey(escrowCtx); err != nil {
						log.Printf("autoputer: custodian key escrow deferred (will retry next boot): %v", err)
					}
				}()
			}
		}
		appender, err := computerevent.NewComputerEventAppender(
			computerID, eventClient, db, eventClient,
			computerevent.EventHeadReceiptVerifier{Keys: credentials.KeyResolver()},
		)
		if err == nil {
			appender.SetPayloadResolver(eventClient, privateCipher)
			err = db.BindProjectionTape(computerID, appender)
			db.SetCorpusdCallSource(eventClient.CallCounts)
		}
		if err == nil {
			// Projection batches are sealed under the computer key before
			// they are pinned (build sheet decision 9), and finalized event
			// bodies the guest no longer keeps come from the tape
			// (decision 8).
			err = db.SetProjectionSealer(privateCipher)
			db.SetEventSource(eventClient)
		}
		if err == nil {
			archive, archiveOpt, herr := historyArchiveStartupOption(HistoryCatalogPath(rtCfg.StorePath), computerID, db, eventClient, privateCipher, credentials.KeyResolver())
			if herr != nil {
				// Only incomplete coverage falls back to hot authority. A damaged
				// or unopenable catalog installs a refusing reader so historical
				// reads fail visibly without blocking boot or canonical writes.
				coreOpts = append(coreOpts, archiveOpt)
				log.Printf("autoputer: guest history catalog refused at startup; historical reads refuse visibly (canonical writes remain available): %v", herr)
			} else {
				historyArchive = archive
				coreOpts = append(coreOpts, archiveOpt)
				log.Printf("autoputer: guest history catalog and authorized opaque host transport wired (%s)", HistoryCatalogPath(rtCfg.StorePath))
			}
		}
		if err == nil {
			// Provisioned genesis (SA slice 0): a computer whose recovery plan
			// was RecoveryGenesis (empty store + no platform chain — provably
			// fresh; a wiped store leaves a chain and installs or refuses)
			// mints its own genesis_imported here, before the tape replay
			// phase. The replay health gate then only opens serving with a
			// canonical head >= 1, so vmctl never reports a computer active
			// pre-genesis and prompt-bar never hits the invalid-genesis 500.
			// Failure is logged, not fatal: the PF-3 admission gate and the
			// owner-scoped bootstrap-chain repair route still cover it.
			if provisionedGenesis {
				if appended, mintErr := agentcore.MintProvisionedGenesis(bootstrapCtx, db, appender, computerID, os.Getenv("CHOIR_OWNER_ID")); mintErr != nil {
					log.Printf("autoputer: provisioned genesis mint deferred (repairable via bootstrap-chain): %v", mintErr)
				} else if appended {
					log.Printf("autoputer: provisioned genesis minted for %s (empty store, no canonical chain)", computerID)
				}
			}
			// Defer the tape replay to a dedicated phase that runs AFTER the HTTP
			// surface is up, so the host wait-for-ready probe sees the replay
			// progress instead of connection refusal (B5/B6/B7/B9).
			replayAppender = appender
			replayClient = eventClient
			replayCredentials = credentials
			replayComputerID = computerID
			replayBootstrapCtx = bootstrapCtx
			replayBootstrapCancel = cancel
		} else {
			cancel()
			boot.fatalf("autoputer: acquire computer event authority: %v", err)
		}
		fileObjectDigestKey = func(ctx context.Context) ([]byte, error) {
			dek, err := privateCipher.ExportKeyForEscrow(ctx, computerID)
			if err != nil {
				return nil, err
			}
			defer clear(dek)
			return filecas.FileDigestKey(dek, computerID)
		}
		if platformURL != "" {
			fileSyncService = newFileSync(filesRoot, platformURL, credentials.Capability, computerID, privateCipher, func(ctx context.Context) (uint64, error) {
				head, err := eventClient.Head(ctx, computerID)
				if err != nil {
					return 0, err
				}
				if head == nil {
					return 0, nil
				}
				return head.Sequence, nil
			}, appender)
		}
		coreOpts = append(coreOpts, agentcore.WithComputerEventAppender(appender), agentcore.WithPrivateArtifactCipher(privateCipher), agentcore.WithEventPayloadReader(eventClient))
		if credentials != nil {
			credentials.StartBackgroundRenewal(context.Background())
			coreOpts = append(coreOpts, guestControlOptions(credentials)...)
			log.Printf("autoputer: owner-recovery and self-development mode credentials wired; proposal needs a mode that is not off (no row is apply)")
		}
		log.Printf("autoputer: computer event authority reconstructed")
		bootMark("credential_exchange_done")
	}
	if opt, ok, err := selfDevelopmentUpdaterOption(); err != nil {
		boot.fatalf("autoputer: configure self-development updater: %v", err)
	} else if ok {
		coreOpts = append(coreOpts, opt)
		log.Printf("autoputer: self-development updater root wired")
	}
	if opt, ok := packageRuntimeOption(); ok {
		coreOpts = append(coreOpts, opt)
		log.Printf("autoputer: runtime package install wired")
		// MA7.5: the guest-core signer seals install review verdicts; with
		// none, a widened-ceiling install is refused (no verdict signer).
		socket := strings.TrimSpace(os.Getenv("CHOIR_GUEST_SIGNER_SOCKET"))
		if socket == "" {
			socket = "/run/choir-signers/guest-core/signer.sock"
		}
		if verdicts, err := receiptsigner.NewClient(socket, receiptsigner.ModeGuestCore); err != nil {
			log.Printf("autoputer: install review verdict signer unavailable: %v", err)
		} else {
			coreOpts = append(coreOpts, agentcore.WithInstallReviewSigner(verdicts))
		}
	}
	if opt, ok, err := selfDevelopmentRouteOption(); err != nil {
		boot.fatalf("autoputer: configure self-development route: %v", err)
	} else if ok {
		coreOpts = append(coreOpts, opt)
		log.Printf("autoputer: self-development computer-version route wired")
	}
	if opt, ok, err := selfDevelopmentVerifierOption(); err != nil {
		boot.fatalf("autoputer: configure self-development verifier: %v", err)
	} else if ok {
		coreOpts = append(coreOpts, opt)
		log.Printf("autoputer: self-development verifier authority wired; mode remains off")
		// P4: the guest-core signer signs management's reviewer ballot for
		// corpusd's decision poster; it acts only while the mode is apply
		// (docs/archive/problems/p4-standing-consensus-autonomy-2026-10-15.md).
		socket := strings.TrimSpace(os.Getenv("CHOIR_GUEST_SIGNER_SOCKET"))
		if socket == "" {
			socket = "/run/choir-signers/guest-core/signer.sock"
		}
		if ballots, ballotErr := receiptsigner.NewClient(socket, receiptsigner.ModeGuestCore); ballotErr != nil {
			log.Printf("autoputer: standing consensus ballot signer unavailable: %v", ballotErr)
		} else {
			coreOpts = append(coreOpts, agentcore.WithSelfDevelopmentBallotSigner(ballots))
		}
	}
	var rtOpts []actorruntime.RuntimeOption
	// Ontology kernel cutover: the dispatcher is the sole delivery authority.
	// SetKernelMode runs the write-fence pending-row migration
	// (MigrateActorWakeOutbox) before the projector drains the outbox, so
	// pre-cutover pending rows resume from the tape with no sweep.
	rtOpts = append(rtOpts, actorruntime.WithKernelMode())

	// Crash or planned restart (AGENTS.md "Restarts End Work (Crash) Or
	// Resume It"): consume the planned-restart marker once, before any actor
	// runs. A replay-only recovery drive exits before the runtime starts, so
	// it leaves the marker for the boot that does.
	if strings.TrimSpace(os.Getenv("RUNTIME_RECOVERY_REPLAY_ONLY")) != "1" {
		// The marker's age is judged at process start, not here: store open
		// and credential exchange run first and take minutes on a
		// large store, and must not expire a planned refresh
		// (docs/problems/always-busy-computer-never-updates-2026-10-15.md).
		bootTimelineClock.Lock()
		processStartedAt := bootTimelineClock.start.UTC()
		bootTimelineClock.Unlock()
		bootMarker, plannedBoot := agentcore.ConsumePlannedRestartMarker(rtCfg.StorePath, processStartedAt)
		if plannedBoot {
			log.Printf("autoputer: restart kind=planned reason=%s target=%s marker_age_at_process_start=%s consumed_after=%s",
				bootMarker.Reason, bootMarker.Target, processStartedAt.Sub(bootMarker.RequestedAt).Round(time.Second), time.Since(processStartedAt).Round(time.Second))
		} else {
			log.Printf("autoputer: restart kind=crash_or_stop")
		}
		coreOpts = append(coreOpts, agentcore.WithBootRestart(bootMarker, plannedBoot))
	}
	rt := actorruntime.New(rtCfg, db, bus, rtProvider, coreOpts, rtOpts...)

	// A graceful stop (SIGTERM) seals the open run-telemetry window after the
	// HTTP server stops accepting; a crash does not, which is the loss the
	// batching ruling allows. A no-op when batching was never enabled.
	// A running store composition reading ends first (it reads the store).
	s.AddShutdownHook(func(ctx context.Context) { rt.Runtime.StopStoreComposition() })
	s.AddShutdownHook(func(context.Context) { _ = rt.Runtime.CloseHistoryArchive() })
	s.AddShutdownHook(func(ctx context.Context) {
		if err := db.DrainTelemetry(ctx); err != nil {
			log.Printf("autoputer: shutdown telemetry drain: %v", err)
		}
	})

	// Initialize the file browser handler with autoputer files root. File
	// mutations publish owner-scoped product events after the filesystem write
	// succeeds so other devices can refresh Files without manual reload UI.
	// The file object (docs/design/file-object-2026-10-24.md) records each
	// mutation as choir.file when the files.object setting is on.
	fileObjectRecorder := newFileObjects(filesRoot, db, os.Getenv("CHOIR_OWNER_ID"), rt.Runtime.TextureComputerID(), fileObjectDigestKey)
	// A reconcile waits for boot hydration to settle: a tree that is only empty
	// because the restore failed or is pending is not a tree of deletions.
	fileObjectRecorder.SetReadyCheck(func() bool { return fileSyncService == nil || fileSyncService.HydrationSettled() })
	fileHandler := NewFilesHandlerWithObserver(filesRoot, func(r *http.Request, event FileChangeEvent) {
		ownerID, authErr := server.AuthenticatedOwner(r)
		if authErr != nil {
			return
		}
		fileObjectRecorder.Record(r.Context(), ownerID, event)
		payload := map[string]any{
			"operation":        event.Operation,
			"path":             event.Path,
			"parent_path":      event.ParentPath,
			"name":             event.Name,
			"entry_type":       event.EntryType,
			"size":             event.Size,
			"source_device_id": strings.TrimSpace(r.Header.Get("X-Choir-Device")),
		}
		if event.FromPath != "" {
			payload["from_path"] = event.FromPath
		}
		_, err := rt.Runtime.EmitProductEvent(r.Context(), ownerID, desktopIDFromRequest(r), types.EventFileChanged, payload)
		if err != nil {
			log.Printf("autoputer: file change event failed: %v", err)
		}
	})
	fileHandler.SetMoveGate(fileObjectRecorder.MoveAllowed)
	fileHandler.SetPolicyActRecorder(func(r *http.Request, act *PolicyAct) error {
		return recordPlatformPolicyAct(r, rt.Runtime, act)
	})
	RegisterFileRoutes(s, fileHandler)
	RegisterAppPackageObjectRoutes(s, db, cfg.ComputerID)
	RegisterFileObjectRoutes(s, fileObjectRecorder)
	RegisterFileSyncRoute(s, fileSyncService)
	// Install the per-profile tool registries.
	if err := rt.Runtime.InstallDefaultAgentTools(); err != nil {
		boot.fatalf("autoputer: install default agent tools: %v", err)
	}

	textureHandler := textureowner.NewHandler(rt.Runtime)
	// Algorithm2's proposals and round clock live beside the store, not in the
	// owner's synced files: the behavior ledger they come from never leaves
	// the computer.
	if rtCfg.StorePath != "" {
		textureHandler.Algorithm2Dir = strings.TrimSuffix(rtCfg.StorePath, filepath.Ext(rtCfg.StorePath)) + ".algorithm2"
	}
	if err := rt.BindTextureOwner(textureHandler); err != nil {
		boot.fatalf("autoputer: bind Texture lifecycle owner: %v", err)
	}
	// R3d: texture is a full-RLM desk — its registry is desk_go_eval only;
	// authoring is a choir.* cell verb committed by the bound owner via
	// ApplyTextureTurn. Do NOT register the retired typed texture tools
	// (patch/rewrite/decision/email-draft) onto the sealed cell registry.
	// The owner is the committer for texture_revision: a desk holding
	// commit.texture_revision hands it its turn (app-agent desks F7). It
	// lives as long as the process, so its dispose is not kept.
	if _, err := rt.Runtime.Committers().Register(agentcore.TextureRevisionKind, committer.Func(textureHandler.CommitCellTextureAuthor)); err != nil {
		boot.fatalf("autoputer: register the Texture committer: %v", err)
	}
	// Station TE: a frozen candidate's captures are embedded in its
	// trajectory's document by Texture's own package (texture.evidence_embeds).
	rt.Runtime.SetTextureEvidenceEmbedder(textureHandler)
	// Frozen self-development candidates are judged by the gateway's
	// pinned decision model (Jev), not by a second engineering run.
	if gatewayURL != "" {
		rt.Runtime.SetCandidateJudge(candidateJudge{client: gatewayruntime.NewJudgmentClient(gatewayURL, provideriface.GatewayToken())})
	}
	// Register canonical API routes (overrides default /health).
	bootMark("runtime_built")
	runtimeHandler := agentcore.NewAPIHandler(rt.Runtime)
	apiHandler := apihandler.NewHandler(rt.Runtime.Store())
	apiHandler.SetOwnerEventReader(rt.Runtime)
	apihandler.RegisterRoutes(s, runtimeHandler, textureHandler, apiHandler, desktopHandler, contentService, mediaHandler, rtRuntimeCfg.EnableTestAPIs)
	// SMG: the management desk reaches the product API in-cell via
	// choir.ProductAPI (broker ActionProductAPI); the typed
	// product_api_request tool is deleted. The canonical route table is
	// the same server `s`, bound to this computer's boot identity (the
	// computer routes require it; docs/archive/problems/surface-broken-calls-2026-10-14.md).
	rt.Runtime.SetProductAPIHandler(s, strings.TrimSpace(os.Getenv("CHOIR_COMPUTER_ID")))
	log.Printf("autoputer: tool profiles enabled (conductor=%d super=%d researcher=%d texture=%d)",
		sizeOfRegistry(rt.Runtime.ToolRegistryForProfile(deskmanifest.FrontDoorName())),
		rt.Runtime.ToolRegistryForProfile(deskmanifest.AdmitterName()).Size(),
		sizeOfRegistry(rt.Runtime.ToolRegistryForProfile(deskmanifest.ResearcherName())),
		sizeOfRegistry(rt.Runtime.ToolRegistryForProfile(deskmanifest.DocumentCustodianName())),
	)

	RegisterComputerSurface(s, NewComputerSurfaceFromEnv())

	// S0a boot observer: read-only internal diagnostics for the per-boot
	// timeline and tap reachability probes. Registered before Start so they
	// answer during the replay-gated window too.
	s.HandleFunc("/internal/boot/timeline", handleBootTimeline)
	s.HandleFunc("/internal/diag/tcp-dial", handleDiagTCPDial)
	// Guest views for deployed-proof steps with no shell (record:
	// docs/problems/guest-proof-steps-have-no-route-2026-10-23.md).
	s.HandleFunc("/internal/diag/dns", handleDiagDNS)
	s.HandleFunc("/internal/diag/gateway-body-cap", handleDiagGatewayBodyCap)
	// The capture read scope refusals, seen from a bound guest (host peer only,
	// fixed reads, statuses only; diag_capture_scope.go).
	s.HandleFunc("/internal/diag/capture-scope", captureScopeHandler(liveCaptureScopeDeps(
		envCaptureScopeOwner, rt.Runtime.TextureComputerID, rt.Runtime.CorpusdURL)))
	// The isolation drill load (diag_drill.go): host peer only, bounded, run
	// on d@e for the guest isolation drills.
	s.Handle("/internal/diag/drill", newDiagDrill(drillScratchDir))
	// The store header/body split's rollback copy is removed by the ring
	// tooling once the differential is green (host peer only).
	s.HandleFunc("/internal/store/split-finalize", splitFinalizeHandler(rtCfg.StorePath))
	// runtimeServing flips once rt.Start has returned; the heal route answers
	// 503 until then.
	var runtimeServing atomic.Bool
	// The explicit heal for historic last_intent_error stamps (host peer only;
	// GET is a dry run, POST appends one batch). Never a boot step.
	s.HandleFunc("/internal/self-development/operation-stamp-heal", operationStampHealHandler(rt.Runtime, strings.TrimSpace(os.Getenv("CHOIR_COMPUTER_ID")), runtimeServing.Load))
	s.SetOnListen(func() { bootMark("http_listen_ready") })

	// Capture boot/reconcile log into a bounded ring before Start so guest
	// observability is servable through the product API, not only shell access.
	rt.Runtime.CaptureBootLog(512)

	// Start the runtime engine and supervisor. When a computer event authority is
	// present, the server starts FIRST with the replay-aware health gate so the
	// long tape replay is observable as 503 ReplayInProgress; the runtime starts
	// only after the replay reaches the canonical head (B5/B6/B9).
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gate := &replayHealthGate{base: s.HealthHandler()}
	if replayAppender != nil {
		gate.mu.Lock()
		gate.pending = true
		gate.appender = replayAppender
		gate.mu.Unlock()
		s.SetHealthHandler(gate.ServeHTTP)
		boot.setGate(gate)
		bootMark("replay_begin")
		go runReplayPhase(boot, gate, replayAppender, replayClient, replayCredentials, replayComputerID, rtCfg.StorePath, db, replayBootstrapCtx, replayBootstrapCancel, func() error {
			if historyArchive != nil {
				if startErr := historyArchive.Start(ctx, replayComputerID); startErr != nil {
					log.Printf("autoputer: history catalog catch-up worker unavailable (hot store remains authoritative): %v", startErr)
				} else {
					log.Printf("autoputer: history catalog catch-up worker started (durable cursor, asynchronous)")
				}
			} else if startErr := rt.Runtime.BindHistoryArchiveStartContext(ctx, replayComputerID); startErr != nil {
				log.Printf("autoputer: history catalog catch-up worker start after rematerialize refused: %v", startErr)
			}
			if fileSyncService != nil {
				restored, err := fileSyncService.HydrateIfNeeded(ctx)
				if err != nil {
					log.Printf("autoputer: file tree hydration deferred: %v", err)
				} else if root := fileSyncService.hydratedRoot(); root != "" {
					log.Printf("autoputer: file tree hydrated %d files from CAS root %s", restored, root)
				}
			}
			if err := rt.Start(ctx); err != nil {
				return err
			}
			runtimeServing.Store(true)
			// The side table's online check starts after the runtime: never on
			// the boot path (docs/archive/problems/store-hot-reads-need-a-rollback-safe-side-table-2026-10-21.md).
			db.StartDerivedKeyValidation(ctx)
			db.SetActorContentPruner(rt.PruneProcessedActorContent)
			db.StartTelemetryRetirement(ctx, func() bool {
				return (fileSyncService == nil || fileSyncService.HydrationSettled()) && db.TelemetryRetireOn(ctx, os.Getenv("CHOIR_OWNER_ID"))
			}, func() bool { return db.CompactForceOn(ctx, os.Getenv("CHOIR_OWNER_ID")) })
			StartPeriodicFileSync(ctx, fileSyncService, fileSyncIntervalFromEnv())
			StartPeriodicFileObjectReconcile(ctx, fileObjectRecorder, fileObjectIntervalFromEnv())
			return nil
		})
	} else {
		if fileSyncService != nil {
			restored, err := fileSyncService.HydrateIfNeeded(ctx)
			if err != nil {
				log.Printf("autoputer: file tree hydration deferred: %v", err)
			} else if root := fileSyncService.hydratedRoot(); root != "" {
				log.Printf("autoputer: file tree hydrated %d files from CAS root %s", restored, root)
			}
		}
		// Vocabulary cutover: migrate any retained V1 rows and hold the
		// serving fence closed before the runtime starts serving authority.
		doneVocab := objectgraph.BootPhase("autoputer: startup", "vocabulary-migration")
		_, vocabErr := db.FenceServingVocabularyAtBoot(ctx, false, nil)
		doneVocab(vocabErr)
		if vocabErr != nil {
			boot.fatalf("autoputer: vocabulary migration refused: %v", vocabErr)
		}
		if err := rt.Start(ctx); err != nil {
			boot.fatalf("autoputer: runtime startup refused: %v", err)
		}
		runtimeServing.Store(true)
		db.StartDerivedKeyValidation(ctx)
		db.SetActorContentPruner(rt.PruneProcessedActorContent)
		db.StartTelemetryRetirement(ctx, func() bool {
			return (fileSyncService == nil || fileSyncService.HydrationSettled()) && db.TelemetryRetireOn(ctx, os.Getenv("CHOIR_OWNER_ID"))
		}, func() bool { return db.CompactForceOn(ctx, os.Getenv("CHOIR_OWNER_ID")) })
		StartPeriodicFileSync(ctx, fileSyncService, fileSyncIntervalFromEnv())
		StartPeriodicFileObjectReconcile(ctx, fileObjectRecorder, fileObjectIntervalFromEnv())
	}

	s.Start()
}

// runReplayPhase replays the computer event tape (30m resume quanta per B7),
// reconciles fenced pending lifecycle receipts (B9), then starts the runtime.
// A quantum expiry is a controlled end-of-session: the reconstruct loop has
// already flushed a durable checkpoint, so exiting lets systemd
// (Restart=on-failure) restart the guest and the next boot resumes from the
// committed head. Never CAS during replay (B8); the appender is read-only over
// the canonical tape.
func runReplayPhase(boot *startupFailer, gate *replayHealthGate, appender *computerevent.ComputerEventAppender, client *computerevent.HTTPClient, credentials *selfdev.GuestCredentials, computerID, storePath string, db *store.Store, bootstrapCtx context.Context, cancel context.CancelFunc, afterReplay func() error) {
	defer cancel()
	// B14 host-drive boundary: when RUNTIME_RECOVERY_REPLAY_ONLY is set the
	// reconstruct is a one-shot, deterministic projection materialization on
	// the host against the retained disk. It MUST NOT start the runtime,
	// reconcile lifecycle receipts, or append any semantic event; the process
	// exits after the target head is reached (or a quantum boundary) with the
	// workspace durably checkpointed. The guest boot afterwards sees
	// local==platform and takes over verification + route authority.
	replayOnly := strings.TrimSpace(os.Getenv("RUNTIME_RECOVERY_REPLAY_ONLY")) == "1"
	appender.SetReplayMode(true)
	err := appender.Reconstruct(bootstrapCtx, client)
	appender.SetReplayMode(false)
	if err == nil {
		// Replay deposits are upcast to V2 at deposit time (versioned
		// projection-deposit upcast); FenceServingVocabularyAtBoot checks the
		// rows this boot replayed (an unfenced store takes the one-time
		// migration) before the health gate opens or the runtime serves. A
		// fenced store never pays the whole-store pass here (station V); the
		// gate heartbeat keeps the host stall detector alive while checks run.
		// replayed means rows were actually applied this boot — not that the
		// local head sits at a nonzero sequence. Sequence>0 conflates the
		// head position with the delta (docs/problems/s0-vocab-rescan-fires-
		// on-any-replay-2026-10-01.md): one applied row pushed it to 240k and
		// forced a full-tape vocabulary rescan.
		replayed := appender.ReplaySnapshot().AppliedRows > 0
		bootMark("reconstruct_done") // raw tape apply complete
		doneVocab := objectgraph.BootPhase("autoputer: startup", "vocabulary-migration")
		_, migErr := db.FenceServingVocabularyAtBoot(bootstrapCtx, replayed, gate.tick)
		doneVocab(migErr)
		if migErr != nil {
			boot.fatalf("autoputer: vocabulary migration refused: %v", migErr)
		}
		bootMark("vocab_fenced") // forward-migrate + serving fence complete
		// The eager stream_seq seed: replay has finished, so the local head is
		// the platform head and the exact scan (a computer with no trusted
		// lease pays it once) cannot race an applied row. Event appends that
		// arrive first wait for it rather than fail. The goroutine is the
		// store's own and ends with its Close, not with this boot phase
		// (docs/problems/stream-seq-high-water-mark-design-2026-10-23.md,
		// section 4).
		if !replayOnly {
			db.StartStreamSeqSeed()
		}
	}
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
			// 30m resume quantum complete; the final durable checkpoint was flushed
			// inside the reconstruct loop before this error returned.
			log.Printf("autoputer: replay quantum complete; resuming on next boot (progress seq=%d)", appender.ReplaySnapshot().Sequence)
			os.Exit(1)
		}
		boot.fatalf("autoputer: reconstruct computer event authority: %v", err)
	}
	if replayOnly {
		snap := appender.ReplaySnapshot()
		log.Printf("autoputer: recovery replay-only drive complete (seq=%d committed=%d); exiting without runtime start or reconciliation", snap.Sequence, snap.CommittedSequence)
		os.Exit(0)
	}
	bootMark("record_indexes")
	replaySnap := appender.ReplaySnapshot()
	bootSetReplay(replaySnap.Sequence, replaySnap.CommittedSequence, replaySnap.AppliedRows)
	bootMark("replay_done")
	gate.tick()
	gate.setPending(false)
	if err := agentcore.ReconcilePendingLifecycleReceipts(appender, credentials, computerID, bootstrapCtx); err != nil {
		boot.fatalf("autoputer: reconcile pending lifecycle receipts: %v", err)
	}
	bootMark("lifecycle_reconciled")
	gate.tick()
	if afterReplay != nil {
		if err := afterReplay(); err != nil {
			boot.fatalf("autoputer: runtime startup refused: %v", err)
		}
	}
	bootMark("runtime_started")
	log.Printf("autoputer: computer event authority reconstructed (replay complete)")
}

// storeDir extracts the directory portion of a file path.
func storeDir(path string) string {
	if path == "" {
		return "/tmp/go-choir-m3"
	}
	for i := len(path) - 1; i >= 0; i-- {
		if path[i] == '/' {
			return path[:i]
		}
	}
	return "."
}

func buildRuntimeConfig(cfg Config, rtRuntimeCfg provideriface.Config, filesRoot string) provideriface.Config {
	rtCfg := provideriface.Config{
		ComputerID:                      cfg.ComputerID,
		StorePath:                       cfg.StorePath,
		PromptRoot:                      rtRuntimeCfg.PromptRoot,
		SkillsRoot:                      rtRuntimeCfg.SkillsRoot,
		ProviderTimeout:                 rtRuntimeCfg.ProviderTimeout,
		TextureActorParkIdle:            rtRuntimeCfg.TextureActorParkIdle,
		VmctlURL:                        rtRuntimeCfg.VmctlURL,
		MaildURL:                        rtRuntimeCfg.MaildURL,
		CorpusdURL:                      rtRuntimeCfg.CorpusdURL,
		ProxyURL:                        rtRuntimeCfg.ProxyURL,
		LLMProvider:                     rtRuntimeCfg.LLMProvider,
		LLMModel:                        rtRuntimeCfg.LLMModel,
		LLMReasoningEffort:              rtRuntimeCfg.LLMReasoningEffort,
		ModelPolicyPath:                 rtRuntimeCfg.ModelPolicyPath,
		EnableTestAPIs:                  rtRuntimeCfg.EnableTestAPIs,
		RunMemoryContextThresholdTokens: rtRuntimeCfg.RunMemoryContextThresholdTokens,
		RunMemoryKeepRecentTokens:       rtRuntimeCfg.RunMemoryKeepRecentTokens,
	}
	if rtCfg.StorePath == "" {
		rtCfg.StorePath = provideriface.DefaultStorePath
	}
	if strings.TrimSpace(rtCfg.ModelPolicyPath) == "" {
		rtCfg.ModelPolicyPath = provideriface.DefaultModelPolicyPath(filesRoot)
	}
	if platformURL := strings.TrimSpace(os.Getenv("CHOIR_PLATFORM_URL")); platformURL != "" {
		rtCfg.CorpusdURL = platformURL
	}
	return rtCfg
}

func readComputerCredentialEnvelope(path string) (string, error) {
	return readComputerCredentialEnvelopeOwned(path, 0)
}

func readComputerCredentialEnvelopeOwned(path string, expectedUID uint32) (string, error) {
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("credential path must be absolute")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok || stat.Uid != expectedUID || !info.Mode().IsRegular() || info.Mode().Perm() != 0o400 || info.Size() <= 0 || info.Size() > 128<<10 {
		return "", fmt.Errorf("credential file must be root-owned mode-0400 regular input")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	encoded := strings.TrimSpace(string(raw))
	for index := range raw {
		raw[index] = 0
	}
	if encoded == "" {
		return "", fmt.Errorf("credential file is empty")
	}
	return encoded, nil
}

func eraseComputerCredentialEnvelope(path string) error {
	return eraseComputerCredentialEnvelopeOwned(path, 0)
}

func eraseComputerCredentialEnvelopeOwned(path string, expectedUID uint32) error {
	if _, err := readComputerCredentialEnvelopeOwned(path, expectedUID); err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("erase consumed credential file: %w", err)
	}
	return nil
}

func desktopIDFromRequest(r *http.Request) string {
	if r == nil {
		return types.PrimaryDesktopID
	}
	if desktopID := strings.TrimSpace(r.URL.Query().Get("desktop_id")); desktopID != "" {
		return desktopID
	}
	if desktopID := strings.TrimSpace(r.Header.Get("X-Choir-Desktop")); desktopID != "" {
		return desktopID
	}
	return types.PrimaryDesktopID
}

func sizeOfRegistry(registry *toolregistry.ToolRegistry) int {
	if registry == nil {
		return 0
	}
	return registry.Size()
}

const defaultSelfDevelopmentUpdaterSocket = "/run/choir/updater.sock"

// guestControlOptions mounts owner-recovery publication and signed mode reads
// on the same guest credential. Mode remains platform-controlled; this does
// not set mode, arm the outbox, or start the materializer.
func guestControlOptions(credentials *selfdev.GuestCredentials) []agentcore.RuntimeOption {
	if credentials == nil {
		return nil
	}
	return []agentcore.RuntimeOption{
		agentcore.WithOwnerRecoveryControl(credentials),
		agentcore.WithSelfDevelopmentControl(credentials),
	}
}

// selfDevelopmentUpdaterOption wires the boot and checkpoint serving-join
// repair to the same CHOIR_UPDATER_ROOT that ComputerSurface serves. A missing
// current/frontend remains fail-closed until the trusted immutable baseline is
// imported through the permissioned updater contract.
func selfDevelopmentUpdaterOption() (agentcore.RuntimeOption, bool, error) {
	root := strings.TrimSpace(os.Getenv("CHOIR_UPDATER_ROOT"))
	if root == "" {
		return nil, false, nil
	}
	socket := strings.TrimSpace(os.Getenv("CHOIR_UPDATER_SOCKET"))
	if socket == "" {
		socket = defaultSelfDevelopmentUpdaterSocket
	}
	client, err := updater.NewClient(socket)
	if err != nil {
		return nil, false, err
	}
	return agentcore.WithSelfDevelopmentUpdater(
		client,
		root,
		strings.TrimSpace(os.Getenv("CHOIR_COMPUTER_ID")),
		strings.TrimSpace(os.Getenv("CHOIR_REALIZATION_ID")),
	), true, nil
}

// packageRuntimeOption wires runtime install (S12,
// docs/design/s12-runtime-install-build-2026-11-04.md): the module builder
// runs node with this computer's locked frontend dependencies
// ($CHOIR_FRONTEND_DEPS), and the module store is CHOIR_PACKAGE_STORE, or
// <CHOIR_UPDATER_ROOT>/packages: persistent, and outside the source tree
// and the served release. Without both, installs answer install_unavailable.
func packageRuntimeOption() (agentcore.RuntimeOption, bool) {
	dir := strings.TrimSpace(os.Getenv("CHOIR_PACKAGE_STORE"))
	if dir == "" {
		if root := strings.TrimSpace(os.Getenv("CHOIR_UPDATER_ROOT")); root != "" {
			dir = filepath.Join(root, "packages")
		}
	}
	deps := strings.TrimSpace(os.Getenv("CHOIR_FRONTEND_DEPS"))
	if dir == "" || deps == "" {
		return nil, false
	}
	return agentcore.WithPackageRuntime(pkgruntime.Builder{DepsDir: deps}, dir), true
}

// selfDevelopmentRouteOption mounts signed computer-version route reads for
// kernel-capability probes. Mode is not set.
func selfDevelopmentRouteOption() (agentcore.RuntimeOption, bool, error) {
	baseURL := strings.TrimSpace(os.Getenv("RUNTIME_VMCTL_URL"))
	if baseURL == "" {
		baseURL = strings.TrimSpace(os.Getenv("PROXY_VMCTL_URL"))
	}
	ownerID := strings.TrimSpace(os.Getenv("CHOIR_OWNER_ID"))
	if baseURL == "" || ownerID == "" {
		return nil, false, nil
	}
	if !strings.HasPrefix(baseURL, "http://") && !strings.HasPrefix(baseURL, "https://") {
		return nil, false, fmt.Errorf("self-development route: absolute http(s) vmctl URL is required")
	}
	desktopID := strings.TrimSpace(os.Getenv("CHOIR_DESKTOP_ID"))
	if desktopID == "" {
		desktopID = "primary"
	}
	return agentcore.WithSelfDevelopmentRoute(vmctl.NewClient(baseURL), ownerID, desktopID), true, nil
}

// selfDevelopmentVerifierOption mounts verifier-control certificate signing.
// The materializer still no-ops unless updater, verifier, control, and route
// are all present and an authorized operation exists. Mode is not set.
func selfDevelopmentVerifierOption() (agentcore.RuntimeOption, bool, error) {
	socket := strings.TrimSpace(os.Getenv("CHOIR_VERIFIER_AUTHORITY_SOCKET"))
	if socket == "" {
		return nil, false, nil
	}
	client, err := receiptsigner.NewClient(socket, receiptsigner.ModeVerifier)
	if err != nil {
		return nil, false, fmt.Errorf("self-development verifier: %w", err)
	}
	return agentcore.WithSelfDevelopmentVerifier(client), true, nil
}

// candidateJudge adapts the gateway judgment client to the runtime's
// CandidateJudge seam.
type candidateJudge struct {
	client *gatewayruntime.JudgmentClient
}

func (j candidateJudge) Judge(ctx context.Context, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	return j.JudgeScoped(ctx, "", state, questions)
}

// JudgeScoped draws on the named gateway rate bucket (intake labels have
// their own, L2a R2-3).
func (j candidateJudge) JudgeScoped(ctx context.Context, scope string, state json.RawMessage, questions map[string]json.RawMessage) (json.RawMessage, error) {
	response, err := j.client.Decide(ctx, gatewayruntime.JudgmentRequest{State: state, Questions: questions, Scope: scope})
	if err != nil {
		return nil, err
	}
	return response.Distribution, nil
}
