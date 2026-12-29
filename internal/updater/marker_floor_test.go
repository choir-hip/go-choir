package updater

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/yusefmosiah/go-choir/internal/contentmanifest"
	"github.com/yusefmosiah/go-choir/internal/storeschema"
)

// Model an imported database before Open repairs its independent workspace.
func (r updaterFenceRig) addSharedMarker(t *testing.T) {
	t.Helper()
	db, err := sql.Open("sqlite", r.statePath)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := contentmanifest.EnsureSQLSchema(context.Background(), db); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec("INSERT INTO store_meta(key,value) VALUES ('content_sharing','texture_revision_manifests_v1')"); err != nil {
		t.Fatal(err)
	}
}

func TestUpdaterMarkerFloor(t *testing.T) {
	for _, floor := range []uint64{0, 7} {
		for _, epoch := range []uint64{7, 0, 8} {
			for _, action := range []string{"apply", "recovery"} {
				t.Run(fmt.Sprintf("%s/floor%d/epoch%d", action, floor, epoch), func(t *testing.T) {
					testMarkerTarget(t, action, floor, epoch)
				})
			}
		}
	}
}

func testMarkerTarget(t *testing.T, action string, floor, epoch uint64) {
	r := newUpdaterFenceRig(t)
	target := r.release(t, "target", epoch)
	req := target
	var state string
	var workspace map[string]string
	inject := func() error {
		if floor != 0 {
			if err := storeschema.WriteFloor(r.workspace, floor, "older feature"); err != nil {
				t.Fatal(err)
			}
		}
		if f, found, err := storeschema.ReadFloor(storeschema.FloorPath(r.schema)); err != nil || found != (floor != 0) || f.Version != floor {
			t.Fatalf("fixture floor = %+v, found %v, err %v", f, found, err)
		}
		r.addSharedMarker(t)
		state = updaterFenceFileHash(t, r.statePath)
		workspace = updaterFenceWorkspaceHashes(t, r.workspace)
		return nil
	}
	if action == "recovery" {
		if _, err := r.engine.Apply(context.Background(), target); err != nil {
			t.Fatal(err)
		}
		req = r.release(t, "broken", 8)
		r.prober.failDigest = req.Manifest.ContentDigest
		r.prober.mutate = inject
	} else {
		inject()
	}
	result, err := r.engine.Apply(context.Background(), req)
	if state == "" || state != updaterFenceFileHash(t, r.statePath) || !maps.Equal(workspace, updaterFenceWorkspaceHashes(t, r.workspace)) {
		t.Fatal("fixture did not run or updater changed store")
	}
	if epoch == 8 {
		if action == "apply" && err != nil || action == "recovery" && (result.RecoveryReceipt == nil || r.service.recoveries != 1) {
			t.Fatalf("compatible target refused: %v", err)
		}
		return
	}
	if err == nil || !strings.Contains(err.Error(), "floor 8") && !strings.Contains(err.Error(), "floor is 8") {
		t.Fatalf("expected shared floor refusal, got %v", err)
	}
	if action == "apply" {
		if _, statErr := os.Lstat(filepath.Join(r.root, "releases", target.Manifest.ContentDigest)); !os.IsNotExist(statErr) || result.Outcome != "refused" || r.service.restarts != 0 {
			t.Fatal("unsafe apply staged or restarted")
		}
	} else if got, _, readErr := r.engine.currentRelease(); readErr != nil || got != req.Manifest.ContentDigest || r.service.recoveries != 0 || result.RecoveryReceipt != nil {
		t.Fatal("unsafe recovery swapped, restarted or signed")
	}
}

func TestUpdaterMarkerFloorResumedRestart(t *testing.T) {
	r := newUpdaterFenceRig(t)
	prior := r.release(t, "prior", 7)
	ctx := context.Background()
	if _, err := r.engine.Apply(ctx, prior); err != nil {
		t.Fatal(err)
	}
	digest, target, err := r.engine.currentRelease()
	if err != nil {
		t.Fatal(err)
	}
	r.addSharedMarker(t)
	journal := operationJournal{RecoverySwapped: true}
	receipt, err := r.engine.restorePrior(ctx, prior, target, digest, "failed", fmt.Errorf("failed probe"), time.Now(), &journal, filepath.Join(t.TempDir(), "journal.json"))
	if !errors.Is(err, ErrStoreFloorRefused) || receipt != nil || r.service.recoveries != 0 {
		t.Fatalf("resumed unsafe restart: %v, restarts %d", err, r.service.recoveries)
	}
}
