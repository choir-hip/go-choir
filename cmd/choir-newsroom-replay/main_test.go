package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"testing"
)

func TestFixtureReceipt(t *testing.T) {
	if os.Getenv("CHOIR_REPLAY_FIXTURE_CHILD") == "1" {
		os.Args = []string{"choir-newsroom-replay", "-scenario", "../../internal/newsroom/testdata/sports_geography.json"}
		main()
		os.Exit(0)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestFixtureReceipt$")
	cmd.Env = append(os.Environ(), "CHOIR_REPLAY_FIXTURE_CHILD=1")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := fmt.Sprintf("%x", sha256.Sum256(raw)); got != "343679603a869fb9429a3113ec4e27e7ab6f7fd4c37d14b450fb1d5beb536c4e" {
		t.Fatalf("unexpected fixture receipt %s", got)
	}
}
