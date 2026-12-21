package proxy

import (
	"context"
	"errors"
	"net/http"

	"github.com/yusefmosiah/go-choir/internal/vmctl"
)

// writeComputerSurfaceResolveError answers a desktop page load whose
// computer is starting, recovering or briefly blocked. A browser gets a
// public page with a notice over it that retries itself (the small standalone
// page when no public page is configured); API callers keep the
// structured JSON (docs/archive/problems/recovering-computer-shows-raw-json-2026-10-09.md).
func (h *Handler) writeComputerSurfaceResolveError(w http.ResponseWriter, r *http.Request, err error) {
	if !isDocumentNavigation(r) {
		writeResolveError(w, err)
		return
	}
	if ne := computerNotEntitledFromError(err); ne != nil && !ne.Unreadable {
		// The free tier has no cloud computer: say so once, with no reload loop.
		h.serveComputerNotice(w, r, computerNotice{
			Title:     "This account has no cloud computer yet.",
			Detail:    "Autoradio keeps working on your phone.",
			Permanent: true,
		})
		return
	}
	retry := 5
	message := "Your computer is starting up."
	detail := "This page will reload by itself."
	if ref := routeRefusalFromError(err); ref != nil {
		retry = ref.RetryAfterSeconds
		message = ref.Message
		detail = "This page will reload by itself."
	} else if refusal := recoveryRefusalFromError(err); refusal != nil {
		retry = refusal.RetryAfterSeconds
		switch refusal.Kind {
		case "projection_base_missing", "recovery_tail_excess":
			message = "Your computer is being restored."
			detail = "This usually takes about a minute. This page will reload by itself."
		case "guest_reattach_pending":
			// Running but not answering. vmctl restarts a guest that stays
			// unreachable by itself (wedge.go); the owner never has to
			// (docs/archive/problems/owner-computer-stranded-after-vmctl-restart-2026-10-10.md).
			message = "Your computer is not answering."
			detail = "If it stays this way it restarts by itself within a few minutes. This page will keep checking."
		case "privacy_key_unavailable":
			message = "Your computer is waiting for its key."
			detail = "It cannot start until its key is available. This page will keep checking."
		default:
			message = "Your computer cannot start right now."
			detail = "This page will keep checking."
		}
	}
	var wake *computerWakeError
	if routeRefusalFromError(err) == nil && recoveryRefusalFromError(err) == nil && errors.As(err, &wake) {
		message, detail = wakeNoticeWords(wake)
	}
	h.serveComputerNotice(w, r, computerNotice{Title: message, Detail: detail, Retry: retry})
}

const computerStartingPage = `<!doctype html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
%s
<title>Choir</title>
<style>
:root{--bg:#f7f7f5;--fg:#1d1d1b;--muted:#6b6b66}
@media (prefers-color-scheme: dark){:root{--bg:#141413;--fg:#ececea;--muted:#9a9a94}}
body{margin:0;min-height:100vh;display:grid;place-items:center;background:var(--bg);color:var(--fg);font:16px/1.5 system-ui,-apple-system,sans-serif;padding:16px}
main{max-width:28rem;text-align:center}
h1{font-size:1.25rem;font-weight:600;margin:0 0 .5rem}
p{margin:0;color:var(--muted)}
</style></head>
<body><main><h1>%s</h1><p>%s</p></main></body></html>
`

// wakeNoticeWords is what a wake that did not finish reads as, by the state the
// computer was in before it. The API body of this refusal ("computer_waking_failed",
// state, cause) has no kind and no consumer needs one (no frontend code reads
// it); the words come from the state here. Each sentence says only what the
// state shows (internal/vmctl/ownership.go): it never promises a restart, and a
// request that ended while waiting does not change what the state says.
//
//	stopped, hibernated  "Your computer did not start."          "Waking it has not worked yet."
//	failed               "Your computer stopped unexpectedly."   "Starting it again has not worked yet."
//	degraded             "Your computer is not answering well."  "It is running but not healthy."
//	booting              "Your computer is starting."
//	stopping             "Your computer is shutting down."
//	unknown state, request ended  "Your computer is taking a while to answer."
//	unknown state        "Your computer cannot be reached right now."
func wakeNoticeWords(wake *computerWakeError) (title, detail string) {
	keep := "This page keeps trying."
	switch wake.State {
	case string(vmctl.VMStateStopped), string(vmctl.VMStateHibernated):
		return "Your computer did not start.", "Waking it has not worked yet. " + keep
	case string(vmctl.VMStateFailed):
		return "Your computer stopped unexpectedly.", "Starting it again has not worked yet. " + keep
	case string(vmctl.VMStateDegraded):
		return "Your computer is not answering well.", "It is running but not healthy. " + keep
	case string(vmctl.VMStateBooting):
		return "Your computer is starting.", "This page will reload by itself."
	case string(vmctl.VMStateStopping):
		return "Your computer is shutting down.", keep
	}
	if errors.Is(wake.Err, context.Canceled) || errors.Is(wake.Err, context.DeadlineExceeded) {
		return "Your computer is taking a while to answer.", keep
	}
	return "Your computer cannot be reached right now.", keep
}
