---
date: 2026-12-24
title: an operator restart happens now or not at all
class: red
---
What: when a computer refuses an operator's restart in place (a
self-development apply, a live capsule, a pending decision, a refresh already
running), vmctl answers `deferred` with the reason and queues nothing. The
operator asks again. A pending update a deploy left for the computer is not
touched.

Why: the queue silently dropped the restart after a minute, or turned it into
an ordinary refresh
(`docs/problems/a-deferred-operator-restart-is-dropped-2026-12-24.md`).

Proof: tests in `internal/vmctl/owner_restart_in_place_test.go`; not exercised
on a host.

Replaced: the queue entry of a deferred operator restart and its `restart`
field.

Undo: revert the commit.
