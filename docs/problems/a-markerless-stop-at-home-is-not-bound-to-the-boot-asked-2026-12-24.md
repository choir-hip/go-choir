# A stop with no marker at home is not bound to the boot that was asked (2026-12-24)

Status: open. Not fixed. Found by reading the code during review; not observed
on a live computer.

## Problem

Two acts at home restart a computer with no planned-restart marker, and neither
says which boot it means. A computer that restarted in between is restarted
again, and that newer boot's open work is closed as interrupted.

## Evidence

- The operator's restart in place goes on without a marker when the guest's
  answer is unavailable or unsupported (`deployRefreshWith`,
  `internal/vmctl/deploy_refresh.go`). It reads the ownership first, asks the
  guest, then calls `RefreshVMForDesktop` by user and desktop.
- `refreshVMForDesktop` (`internal/vmctl/ownership.go`) reads the ownership again
  under the registry lock and refreshes whatever boot it finds.
- `POST /internal/vmctl/refresh` (`HandleRefresh`, `internal/vmctl/handlers.go`)
  never asks the guest. That is its documented behaviour.

## Belief

The boot that was asked (VM id and epoch) has to be compared inside
`refreshVMForDesktop`, under the registry lock. A comparison in the caller
leaves a gap between it and the refresh.
