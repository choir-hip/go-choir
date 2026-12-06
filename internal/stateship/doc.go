// Package stateship ships one btrfs subvolume ("state") from a source host
// to a replica as read-only snapshots, and proves the copy by rehearsing it.
//
// Specification: docs/design/multi-host-2026-12-02.md, "The standby: one
// state subvolume, shipped as snapshots". Operator page:
// docs/reference/STATE-SHIP.md.
//
// One binary (cmd/stateship) with these subcommands, each the single program
// that an ssh forced command or a systemd unit runs, never through a shell:
//
//	source:  send confirm manifest reap
//	replica: pull rehearse check
//
// Every call to btrfs, ssh, PostgreSQL and SQLite goes through the
// interfaces in deps.go; the tests run with fakes (the tests have never
// run a real btrfs). The real implementations are in real*.go.
//
// Arguments are never paths. The only argument the source accepts is a
// snapshot identifier this program issued, read from SSH_ORIGINAL_COMMAND
// and parsed with the exact grammar in ids.go.
package stateship
