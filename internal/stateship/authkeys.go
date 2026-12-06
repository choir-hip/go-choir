package stateship

import "fmt"

// AuthorizedKeyLine is one authorized_keys entry of the source's account: the
// key may only run its one command, from one address, with nothing else
// (restrict: no pty, no forwarding, no agent, no rc file). The nix module
// (nix/choir-state-ship.nix, `entry`) writes exactly this form with command =
// "<sudo> -n <program> -config <file> <subcommand>"; the real tier's throwaway
// sshd uses this function with command = "<program> -config <file>
// <subcommand>" (no sudo hop). A unit test and scripts/test-state-ship-eval.sh
// pin the same literal, so the two cannot drift apart unseen.
func AuthorizedKeyLine(from, command, publicKey string) string {
	return fmt.Sprintf(`restrict,from="%s",command="%s" %s`, from, command, publicKey)
}
