package agentcore

import (
	"context"
	"log"
	"strings"

	"github.com/yusefmosiah/go-choir/internal/runtimeprompts"
	"github.com/yusefmosiah/go-choir/internal/toolregistry"
	"github.com/yusefmosiah/go-choir/internal/types"
)

// systemPromptRecorder keeps the text of the system prompt a run's tool loop
// sends, once per distinct text on this computer (store.RecordSystemPrompt),
// under the system_sha256 every loop.progress line of the run carries. The
// loop calls it once per loop, not per call, and the store writes nothing for
// a text it already holds. A failure is logged and never fails the run: the
// record is evidence of the call, not a condition of making it. A hash that
// failed to write is tried again at the next loop.
func (rt *Runtime) systemPromptRecorder(rec *types.RunRecord) toolregistry.SystemPromptRecorder {
	if rt == nil || rt.store == nil || rec == nil {
		return nil
	}
	ownerID := rec.OwnerID
	computerID := strings.TrimSpace(rec.ComputerID)
	if computerID == "" {
		computerID = rt.cfg.ComputerID
	}
	return func(ctx context.Context, sha256, text string) {
		if _, err := rt.store.RecordSystemPrompt(context.WithoutCancel(ctx), ownerID, computerID, sha256, text); err != nil {
			log.Printf("system prompt record: run %s: %v", rec.RunID, err)
		}
	}
}

// deskPromptVersion is the edition of the desk's prompt overlays in force,
// the version the commitment records already stamp (inertPromptVersion). It is
// not the text: the stored role prompt an owner may edit is not part of it,
// which is why the text itself is recorded under system_sha256.
func deskPromptVersion(rec *types.RunRecord) string {
	return runtimeprompts.Version(agentProfileForRun(rec))
}
