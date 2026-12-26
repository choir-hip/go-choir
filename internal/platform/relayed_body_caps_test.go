package platform

import (
	"bytes"
	"io"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/computerevent"
	"github.com/yusefmosiah/go-choir/internal/keyescrow"
	"github.com/yusefmosiah/go-choir/internal/siterelay"
)

// Every relayed corpusd handler that takes a body reads a bounded one before it
// has authorized anything (the computer a capability is for is named in the
// body, so the body comes first). The table is the door's own allowlist: each
// (method, path) a guest may send with a body gets an endless one, and the
// handler may read no more than its declared cap. A relayed JSON handler with
// no cap reads all of it and fails here; one that needs a larger body than the
// default says so, with the reason, in bodyCaps.

const defaultRelayedBodyCap = 1 << 20

// bodyCaps lists the handlers that legitimately read more than the default,
// with the size of the real record each is sized to.
var bodyCaps = map[string]struct {
	cap    int64
	reason string
}{
	"/internal/computers/keys/escrow":         {maxKeyEscrowBody, "one SealDEK wrap (keyescrow/keyescrow.go:83-86 refuses any DEK but 32 bytes): well under a KiB"},
	"/internal/computers/files/snapshot-root": {maxSnapshotRootBody, "a snapshot's chunk list (maxSnapshotRootChunks digests); the bound the handler already had"},
	"/internal/computers/files/held-chunks":   {maxHeldChunkBody, "a list of at most maxHeldChunkDigests digests (67 bytes each, about 275 KB); equal to the default cap, listed so the pairing is explicit"},
	"/internal/computers/files/chunks/":       {maxFileCASChunkBytes, "one sealed chunk; the bound the handler already had"},
	"/internal/computers/selfdev-builds":      {4 << 20, "a host build request: a patch of up to hostbuild.MaxPatchBytes (2 MiB) in base64 (the handler's own MaxBytesReader)"},
	"/internal/platform/captures":             {64 << 20, "a capture write with its bodies (the object-graph handler's own bound, answered 413)"},
	"/internal/platform/search-leads":         {4 << 20, "a lead write: up to 500 results (the handler's own bound)"},
	"/internal/platform/support-verdicts":     {4 << 20, "a verdict batch (the handler's own bound)"},
}

// boundedByTheDoorOnly are relayed handlers that read a JSON body with no bound
// of their own, and have never had one: a relayed call is bounded by the
// door's cap (siterelay.DefaultMaxBody), a local call is unchanged. None has a
// bound enforced on its sender or at admission to derive one from, and a
// handler cap lower than the door's could cut a real record (a file manifest
// has an entry per file and the guest bounds none), so these are named
// residuals, not caps. A relayed handler that reads without a bound and is not
// listed here fails.
var boundedByTheDoorOnly = map[string]string{
	"/internal/computers/events/pin":                    "a pinned payload: no bound at the sender or at admission (the 64 MiB constants are client read limits)",
	"/internal/computers/events/append":                 "one admitted event: DecodeAdmissionCASRequest and the appender enforce no size",
	"/internal/computers/files/root":                    "a file manifest: one entry per file, unbounded in the guest (autoputer/file_sync.go)",
	"/internal/computers/checkpoints":                   "a checkpoint request: no size bound at the sender or the authority",
	"/internal/computers/route-projection-certificates": "a route projection request: no size bound at the sender or the authority",
}

// tails name a route under a prefix row, for the driver.
var tails = map[string]string{
	"/internal/platform/captures/":     "search",
	"/internal/platform/search-leads/": "tried",
}

// answersBeforeReading are relayed handlers the fixture cannot drive to the
// point of reading the body (they answer 403, 405 or 503 first, for a missing
// verifier, poster or owner authority). Each is bounded in its own code, read
// there, and a handler added to the door's table that reads nothing here and
// is not listed fails.
var answersBeforeReading = map[string]string{
	"/internal/computers/keys/realization-delivery":        "needs a configured key release; bounded by decodeKeyEscrowJSONCapped (maxKeyEscrowBody), tested below",
	"/internal/computers/files/chunks/":                    "answers 403 before reading a chunk without its capability",
	"/internal/computers/self-development/mode":            "owner authority first; reads through MaxBytesReader (64 KiB)",
	"/internal/computers/self-development/consensus":       "needs a decision poster; reads through MaxBytesReader (maxConsensusRequestBytes)",
	"/internal/computers/self-development/package-publish": "needs a publisher; reads through MaxBytesReader (maxPackagePublishBody)",
}

var endlessSpaces = bytes.Repeat([]byte{' '}, 64<<10)

type endlessBody struct {
	n     *int64
	limit int64
}

func (e endlessBody) Read(p []byte) (int, error) {
	if *e.n >= e.limit {
		return 0, io.EOF
	}
	if rest := e.limit - *e.n; int64(len(p)) > rest {
		p = p[:rest]
	}
	for off := 0; off < len(p); {
		off += copy(p[off:], endlessSpaces)
	}
	*e.n += int64(len(p))
	return len(p), nil
}

func TestEveryRelayedHandlerReadsABoundedBodyBeforeItAuthorizes(t *testing.T) {
	r := newBootRig(t, "site-a")
	escrowPrivate, _, err := keyescrow.GenerateKeyPair()
	if err != nil {
		t.Fatal(err)
	}
	if err := r.f.handler.ConfigureKeyEscrow(escrowPrivate, ""); err != nil {
		t.Fatal(err)
	}
	handler := r.front.Config.Handler
	if int64(computerevent.EventPayloadMaxResponseBytes) > 64<<20 {
		t.Fatal("the payload bound grew; maxPinBody and this table follow it")
	}
	type routeProbe struct {
		method, path, target string
		limit, bodyLimit     int64
		residual             bool
	}
	var probes []routeProbe
	for _, line := range siterelay.RelayedRoutes()[8086] {
		fields := strings.Fields(line)
		path := fields[len(fields)-1]
		for _, method := range fields[:len(fields)-1] {
			if method == "GET" || method == "HEAD" {
				continue
			}
			target := path
			if strings.HasSuffix(target, "/") {
				if tail, ok := tails[path]; ok {
					target += tail
				} else {
					target += strings.Repeat("a", 64)
				}
			}
			limit := int64(defaultRelayedBodyCap)
			_, residual := boundedByTheDoorOnly[path]
			if c, ok := bodyCaps[path]; ok {
				limit = c.cap
				if c.reason == "" {
					t.Errorf("%s: a larger cap needs its reason", path)
				}
			}
			// Offer strictly more than limit + 256 KiB so any uncapped or
			// over-capped handler fails the bound check; for door-only
			// residuals (which assert only read > 0), 4 KiB suffices instead
			// of scanning 192 MiB of whitespace per route under -race.
			bodyLimit := limit + (1 << 20)
			if residual {
				bodyLimit = 4 << 10
			}
			probes = append(probes, routeProbe{
				method: method, path: path, target: target,
				limit: limit, bodyLimit: bodyLimit, residual: residual,
			})
		}
	}
	if len(probes) < 20 {
		t.Fatalf("only %d relayed handlers were driven", len(probes))
	}
	// Run probes concurrently against the thread-safe HTTP handler so the
	// 64 MiB /internal/platform/captures check overlaps with all other routes.
	var wg sync.WaitGroup
	for _, p := range probes {
		wg.Add(1)
		go func(p routeProbe) {
			defer wg.Done()
			var read int64
			req := httptest.NewRequest(p.method, p.target+"?computer_id=c", endlessBody{&read, p.bodyLimit})
			req.RemoteAddr = "192.0.2.7:1"
			rec := httptest.NewRecorder()
			handler.ServeHTTP(rec, req)
			// A reader's buffer reads ahead a little; the cap is the bound.
			if !p.residual && read > p.limit+(256<<10) {
				t.Errorf("%s %s read %d bytes of an endless body, cap %d: read it through a capped reader", p.method, p.path, read, p.limit)
			}
			if read == 0 {
				if _, ok := answersBeforeReading[p.path]; !ok {
					t.Errorf("%s %s read nothing (%d %.60s): drive it past its first refusal, or list it in answersBeforeReading with its bound", p.method, p.path, rec.Code, rec.Body.String())
				}
			}
		}(p)
	}
	wg.Wait()
}
