package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/homeswitch/switchprog"
)

func TestUnjoinedCommandRefusesToActAndSaysWhy(t *testing.T) {
	var out, errb bytes.Buffer
	code := run([]string{"run", "--owner-present", "--state-dir", private(t)}, &out, &errb)
	if code != 1 || !strings.Contains(errb.String(), "not joined") {
		t.Fatalf("code=%d stderr=%q", code, errb.String())
	}
}

func TestUsage(t *testing.T) {
	for _, args := range [][]string{nil, {"bogus"}, {"abort", "--no-such-flag"}, {"preflight", "--dry-run"}} {
		var out, errb bytes.Buffer
		if code := run(args, &out, &errb); code != 2 {
			t.Errorf("%v: code %d", args, code)
		}
	}
}

func TestJoinErrorIsReported(t *testing.T) {
	old := join
	defer func() { join = old }()
	join = func(switchprog.Config, switchprog.Journal, switchprog.Locker) (switchprog.Deps, error) {
		return switchprog.Deps{}, errors.New("boom")
	}
	var out, errb bytes.Buffer
	if code := run([]string{"abort", "--state-dir", private(t)}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "boom") {
		t.Fatalf("%d %q", code, errb.String())
	}
}

func TestSecondProcessChangesNothing(t *testing.T) {
	dir := private(t)
	rel, err := (switchprog.FlockLocker{Dir: dir}).Acquire(context.Background(), "home-switch")
	if err != nil {
		t.Fatal(err)
	}
	defer rel()
	// a torn tail the first process is "still writing": a second process must not seal it
	path := filepath.Join(dir, "journal.jsonl")
	before := []byte("{\"seq\":1,\"kind\":\"intent\",\"lab")
	if err := os.WriteFile(path, before, 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"run", "--owner-present", "--state-dir", dir}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "holds the lock") {
		t.Fatalf("code=%d stderr=%q", code, errb.String())
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatalf("a refused second process changed the journal: %q", after)
	}
}

func TestStateDirMustBePrivate(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o777); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run([]string{"run", "--state-dir", dir}, &out, &errb); code != 1 || !strings.Contains(errb.String(), "only its owner") {
		t.Fatalf("code=%d stderr=%q", code, errb.String())
	}
}

func private(t *testing.T) string {
	d := t.TempDir()
	if err := os.Chmod(d, 0o700); err != nil {
		t.Fatal(err)
	}
	return d
}
