package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/yusefmosiah/go-choir/internal/placement"
	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// setUpServiceHome reads the service catalog named by VMCTL_SERVICE_CATALOG
// once and logs what it found (build plan S5a1). An unset variable or an absent
// file is an empty catalog; a file that cannot be used is logged loudly and
// yields no service action. Nothing here can stop vmctl or a computer: the
// reading is a value. The placer and the supervisor that act on it are S5a2's.
func setUpServiceHome(store *placement.Store, siteID string) *vmctl.ServiceHome {
	var signer *vmctl.InstructionSigner
	if keyPath := instructionKeyPath(os.Getenv); keyPath != "" {
		// A key that does not load is already reported by the cold move's own start.
		if key, err := vmctl.LoadInstructionPrivateKey(keyPath); err == nil {
			signer = vmctl.NewInstructionSigner(key)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return vmctl.NewServiceHome(ctx, os.Getenv("VMCTL_SERVICE_CATALOG"), store.Sites, store, siteID, signer, log.Printf)
}
