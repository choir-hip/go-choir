package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/server"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// setUpServiceHome reads the service catalog named by VMCTL_SERVICE_CATALOG
// once and logs what it found (build plan S5a1, S5b). An unset variable or an
// absent file is an empty catalog; a file that cannot be used is logged loudly
// and yields no service action. Nothing here can stop vmctl or a computer: the
// reading is a value. When local is non-nil, services placed on siteID (home's
// own host) are supervised directly through local. startServiceSupervisor
// (S5a2/S5b) acts on it.
func setUpServiceHome(store *placement.Store, siteID string, local vmctl.ServiceEndpoint) *vmctl.ServiceHome {
	var signer *vmctl.InstructionSigner
	if keyPath := instructionKeyPath(os.Getenv); keyPath != "" {
		// A key that does not load is already reported by the cold move's own start.
		if key, err := vmctl.LoadInstructionPrivateKey(keyPath); err == nil {
			signer = vmctl.NewInstructionSigner(key)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return vmctl.NewServiceHomeWithLocal(ctx, os.Getenv("VMCTL_SERVICE_CATALOG"), store.Sites, store, siteID, local, signer, log.Printf)
}

// startServiceSupervisor ticks the service supervisor every
// vmctl.DefaultServiceSupervisorInterval, in its own goroutine, until ctx ends
// (build plan S5a2). Each tick runs the one placer first (the catalog is read
// once, at start, so a tombstone's stop is retried by the next tick, not by the
// next start), then supervises. The first tick comes at once; a tick that
// overruns delays the next one (ticks never overlap and none is queued). With an
// empty or unusable catalog the loop runs and does nothing: no service is
// placed, no site is called. It is started only on the home role and only after
// the placement store is ready. The returned channel is closed when the loop
// ends; the operator is what registerServiceOperator puts on the server. A service placed on home's own site is never supervised (S5b lifts it).
func startServiceSupervisor(ctx context.Context, h *vmctl.ServiceHome, store *placement.Store, homeID string) (<-chan struct{}, *vmctl.ServiceOperator) {
	sup := &vmctl.ServiceSupervisor{
		Store:     store,
		Endpoints: h.Endpoints,
		Placer:    h.Placer(store, log.Printf),
		HomeID:    homeID,
		Reading:   h.Reading,
		Logf:      log.Printf,
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		sup.Run(ctx, vmctl.DefaultServiceSupervisorInterval)
	}()
	// The operator routes (S7a) record and observe; they wake this loop after a change.
	op := &vmctl.ServiceOperator{Store: store, Endpoints: h.Endpoints, Reading: h.Reading, HomeID: homeID, Logf: log.Printf, Wake: sup.Wake}
	return done, op
}

// registerServiceOperator puts the three internal operator routes on s. A host
// that is not home passes nil and has none: the routes do not exist there.
func registerServiceOperator(s *server.Server, op *vmctl.ServiceOperator) {
	if op != nil {
		op.RegisterOperatorRoutes(s.HandleFunc)
	}
}
