package agentcore

import (
	"context"
	"encoding/json"
	"net"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/gatewayruntime"
)

func TestJevNextStepOrdersTheChecks(t *testing.T) {
	rate := jevErr("gateway client: Jev judgment rate limit exceeded")
	if act, _ := jevNextStep(rate, 0, 0, true); act != jevRetry {
		t.Fatal("a 429 backs off")
	}
	if act, _ := jevNextStep(rate, 2, 0, true); act != jevFail {
		t.Fatal("a 429 is not halved when the tries are spent")
	}
	size := jevErr("openrouter: max_tokens_exceeded")
	if act, by := jevNextStep(size, 0, 0, true); act != jevHalve || by != "vendor_refused" {
		t.Fatalf("a known size refusal halves at once: %v %s", act, by)
	}
	gw := jevErr("gateway client: Jev judgment provider unavailable")
	if act, _ := jevNextStep(gw, 0, 0, true); act != jevRetry {
		t.Fatal("an unknown failure is asked once more")
	}
	if act, by := jevNextStep(gw, 1, 0, true); act != jevHalve || by != "call_failed" {
		t.Fatalf("an unknown failure that failed twice halves: %v %s", act, by)
	}
	if act, _ := jevNextStep(gw, 1, jevHalvingDepth, true); act != jevFail {
		t.Fatal("halving stops at the depth")
	}
	if act, _ := jevNextStep(gw, 1, 0, false); act != jevFail {
		t.Fatal("a single unit cannot be halved")
	}
}

type jevErr string

func (e jevErr) Error() string { return string(e) }

// A cleanly closed short body (the client invalid JSON response) is a
// transient drop, so it gets the ordinary retry and halving.
func TestJevNextStepTreatsAShortBodyAsTransient(t *testing.T) {
	short := jevErr("judgment client: invalid JSON response")
	if act, _ := jevNextStep(short, 0, 0, true); act != jevRetry {
		t.Fatal("a short body is asked once more")
	}
}

// closedGatewayJudge is the production client pointed at a port nothing
// listens on, which is what a restarting gateway looks like from the guest.
// The port is drawn again until its digits hold neither 429 nor 529.
func closedGatewayJudge(t *testing.T) CandidateJudge {
	t.Helper()
	for {
		l, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		addr := l.Addr().String()
		_ = l.Close()
		if strings.Contains(addr, "429") || strings.Contains(addr, "529") {
			continue
		}
		judge := gatewayJudge{client: gatewayruntime.NewJudgmentClient("http://"+addr, "test-token")}
		// Another process may have taken the port in the meantime: keep it
		// only if a call fails as a dial failure, else draw again.
		_, err = judge.Judge(context.Background(), json.RawMessage(`{}`), map[string]json.RawMessage{"q": json.RawMessage(`{}`)})
		if err != nil && jevTransportDown(err) {
			return judge
		}
	}
}

func TestJevNextStepATransportDialFailureFailsOnceNeverRetriedNeverHalved(t *testing.T) {
	judge := closedGatewayJudge(t)
	_, err := judge.Judge(context.Background(), json.RawMessage(`{}`), map[string]json.RawMessage{"q": json.RawMessage(`{}`)})
	if err == nil {
		t.Fatal("D1: a closed port answered")
	}
	if !jevTransportDown(err) {
		t.Fatalf("D1: the production client's dial failure is not jevTransportDown: %v", err)
	}
	for depth := 0; depth <= jevHalvingDepth; depth++ {
		if act, by := jevNextStep(err, 0, depth, true); act != jevFail || by != "" {
			t.Fatalf("D1: a dial failure at depth %d: %v %q; want jevFail", depth, act, by)
		}
	}
	if jevTransportDown(jevErr("gateway client: Jev judgment provider unavailable")) {
		t.Fatal("D1: a 502 is not a dial failure")
	}
}

func TestJevNextStepADialAddressWithRateDigitsIsStillADialFailure(t *testing.T) {
	for _, port := range []string{"42913", "52900", "8429"} {
		err := jevErr("judgment client: http call: Post \"http://x:" + port + "/provider/v1/judgments\": dial tcp 127.0.0.1:" + port + ": connect: connection refused")
		if act, _ := jevNextStep(err, 0, 0, true); act != jevFail {
			t.Fatalf("D2: a dial failure to port %s is not failed at once: %v", port, act)
		}
	}
	// A refusal that carries a rate signal and no dial is still a backoff.
	if act, _ := jevNextStep(jevErr("gateway client: status 429"), 0, 0, true); act != jevRetry {
		t.Fatal("D2: a 429 no longer backs off")
	}
}
