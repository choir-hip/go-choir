package stateship

// A refusal by the source reaches the replica in-band, as a typed record, over a
// transport that delivers nothing of the source's stderr (the fake runs the
// source through runCommand and drops stderr; an ssh forced command's stderr is
// not something the design relies on). The replica prints the code and the text
// and exits with a distinct status.

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func pullRefusal(t *testing.T, e *env) *Refusal {
	t.Helper()
	err := pull(t, e)
	var ref *Refusal
	if !errors.As(err, &ref) {
		t.Fatalf("expected a typed refusal, got %v", err)
	}
	if len(complete(e)) != 0 {
		t.Fatalf("something is complete: %v", complete(e))
	}
	return ref
}

func TestRefusalNoHistory(t *testing.T) {
	e := newEnv(t)
	e.remote.m.Full = false
	if ref := pullRefusal(t, e); ref.Code != CodeNoHistory || !strings.Contains(ref.Text, "pull -full") {
		t.Fatalf("%+v", ref)
	}
	if st := status(t, e); !strings.Contains(st.LastError, "no-history") {
		t.Fatalf("the status does not say why: %q", st.LastError)
	}
}

func TestRefusalFrozen(t *testing.T) {
	e, _, rp := freezeEnv(t)
	_ = os.WriteFile(e.src.FreezeFile, nil, 0o600)
	// the replica itself is not frozen: only the source is
	e.rep.FreezeFile = ""
	if ref := pullRefusal(t, e); ref.Code != CodeFrozen {
		t.Fatalf("%+v", ref)
	}
	// the exit status of the replica's program is distinct, and says the code
	e.rep.FreezeFile = ""
	_ = SaveConfigForTest(rp, e.rep)
	var errb bytes.Buffer
	code := Run(context.Background(), []string{"-config", rp, "pull"}, func(string) string { return "" }, e.repD, io.Discard, &errb)
	if code != exitRefused || !strings.Contains(errb.String(), "frozen") {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
}

func TestRefusalBusy(t *testing.T) {
	e := newEnv(t)
	e.src.LockWait = 30 * time.Millisecond
	sl, err := lockFile(filepath.Join(e.src.SnapshotsPath, sendLockName), true, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer sl.Close()
	if ref := pullRefusal(t, e); ref.Code != CodeBusy {
		t.Fatalf("%+v", ref)
	}
}

func TestRefusalStanding(t *testing.T) {
	e := newEnv(t)
	e.srcSys.nocow = []string{"pg/data/base/1"}
	if ref := pullRefusal(t, e); ref.Code != CodeStanding || !strings.Contains(ref.Text, "copy-on-write") {
		t.Fatalf("%+v", ref)
	}
}

func TestRefusalSpace(t *testing.T) {
	e := newEnv(t)
	e.srcSys.free[e.src.SnapshotsPath] = 5 << 30
	if ref := pullRefusal(t, e); ref.Code != CodeSpace {
		t.Fatalf("%+v", ref)
	}
}

func TestRefusalGrammarAndUnknownIDOverTheTransport(t *testing.T) {
	e := newEnv(t)
	rc, _ := e.remote.Send(context.Background(), "../../etc")
	b, _ := io.ReadAll(rc)
	if !bytes.HasPrefix(b, []byte(refusedMagic+"grammar ")) {
		t.Fatalf("%q", b)
	}
	_ = rc.Close()
	err := e.remote.Confirm(context.Background(), "ss-20260101T000000Z-aaaaaaaa")
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Code != CodeUnknownID {
		t.Fatalf("%v", err)
	}
	// and a malformed confirm word
	err = e.remote.Confirm(context.Background(), "x")
	if !errors.As(err, &ref) || ref.Code != CodeGrammar {
		t.Fatalf("%v", err)
	}
}

func TestRefusalOnTheManifestCommand(t *testing.T) {
	e, _, _ := freezeEnv(t)
	_ = os.WriteFile(e.src.FreezeFile, nil, 0o600)
	_, err := e.remote.Manifest(context.Background())
	var ref *Refusal
	if !errors.As(err, &ref) || ref.Code != CodeFrozen {
		t.Fatalf("%v", err)
	}
}

func TestRefusalRecordGrammar(t *testing.T) {
	r := refuse(CodeFrozen, "line\nbreak\x00 and a very long text %s", strings.Repeat("x", 400))
	l := r.line()
	if strings.Count(l, "\n") != 1 || !strings.HasSuffix(l, "\n") || len(l) > maxHeader {
		t.Fatalf("%d %q", len(l), l)
	}
	got, ok := parseRefusal(strings.TrimSuffix(l, "\n"))
	if !ok || got.Code != CodeFrozen {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{"", "stateship-refused 2 x y", "stateship-refused 1 ", "stateship-send 1 id=x"} {
		if _, ok := parseRefusal(bad); ok {
			t.Errorf("%q parsed", bad)
		}
	}
	// a refusal is never mistaken for a header, and a header never for a refusal
	if _, _, err := splitHeader(l); err == nil {
		t.Fatal("a refusal parsed as a header")
	}
}

// the refusal does not count against a parent, and does not leave anything behind
func TestRefusalIsNotAParentFailure(t *testing.T) {
	e := newEnv(t)
	if err := pull(t, e); err != nil {
		t.Fatal(err)
	}
	e.srcSys.nocow = []string{"x"}
	for i := 0; i < parentFailLimit+1; i++ {
		e.clk.Advance(time.Minute)
		_ = pull(t, e)
	}
	if st := status(t, e); st.ParentFailCount != 0 {
		t.Fatalf("%+v", st)
	}
}
