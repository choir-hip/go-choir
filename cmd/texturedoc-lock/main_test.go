package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/yusefmosiah/go-choir/internal/texturedoc"
	"github.com/yusefmosiah/go-choir/internal/texturedoc/v2lock"
)

// The checker passes on this tree and fails on each way a lock can be damaged (the deskprotocol-lock tests' counterparts).
func repoRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs("../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestCheckPassesOnThisTree(t *testing.T) {
	problems, err := run(repoRoot(t), "", false, false, false)
	if err != nil || len(problems) > 0 {
		t.Fatalf("err %v problems %v", err, problems)
	}
}

func TestCheckFailsWhenTheSurfaceHasNoLock(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, filepath.FromSlash(v2lock.LockDir)), 0o755); err != nil {
		t.Fatal(err)
	}
	src, err := os.ReadFile(filepath.Join(repoRoot(t), filepath.FromSlash(v2lock.LockDir), texturedoc.V2Version+".json"))
	if err != nil {
		t.Fatal(err)
	}
	// a lock named for another version holds a body that says this version: refused (F7)
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(v2lock.LockDir), "9.9.9.json"), src, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(dir, "", false, false, false); err == nil {
		t.Fatal("a lock under the wrong name was accepted")
	}
}

func TestWriteIsOnceAndHistoryRefusesAnEditedLock(t *testing.T) {
	dir := t.TempDir()
	run1 := func(args ...string) string {
		out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run1("init", "-q", "-b", "main")
	run1("config", "user.email", "t@example.test")
	run1("config", "user.name", "t")
	if _, err := run(dir, "", false, true, false); err != nil {
		t.Fatal(err)
	}
	if _, err := run(dir, "", false, true, false); err == nil || !strings.Contains(err.Error(), "only ever added") {
		t.Fatalf("a second write: %v", err)
	}
	run1("add", ".")
	run1("commit", "-q", "-m", "lock")
	if problems, err := run(dir, "HEAD", false, false, false); err != nil || len(problems) > 0 {
		t.Fatalf("a clean history: %v %v", err, problems)
	}
	path := filepath.Join(dir, filepath.FromSlash(v2lock.LockDir), texturedoc.V2Version+".json")
	b, _ := os.ReadFile(path)
	if err := os.WriteFile(path, []byte(strings.Replace(string(b), `"quota": true`, `"quota": false`, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(dir, "HEAD", true, false, false); err == nil {
		t.Fatal("an edited lock was accepted (its own seal must fail)")
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(v2lock.LockDir), "9.9.9.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(dir, "HEAD", true, false, false); err == nil {
		t.Fatal("a renamed lock was accepted")
	}
}
