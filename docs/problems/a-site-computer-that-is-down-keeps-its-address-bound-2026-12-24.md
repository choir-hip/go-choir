# A site computer that is down keeps its address bound (2026-12-24)

Status: open. Read in the code during a review; not seen live. Not fixed here.

## Problem

Home binds a site computer's guest address (`site_guests`). When the computer
goes down by any way that does not run to its end, the binding stays until the
computer starts again. If the site gives that address to another computer first,
`BindSiteGuest` refuses the second one with `ErrAddressHeld`.

## Evidence

- A VM that crashes: nothing releases its binding. The site watch
  (`internal/vmctl/site_watch.go`) restarts it, and `RestartInPlace` binds again.
- A stop for a refresh (`RefreshInPlace`, `internal/vmctl/cold_move.go`) or for
  a read-only disk (`StopUnwritable`, `internal/vmctl/unwritable_disk.go`)
  releases it after the stop. If the site's answer is lost, the computer's lock
  expires or the release fails, it stays bound.
- It lasts a few minutes while the watch restarts the computer. It lasts for as
  long as a maintenance hold, or the watch's bound of three restarts an hour,
  keeps the computer down.

## Belief

The watch should release the binding of a computer the site proves down, under
the computer's lock, so every way of going down is covered in one place.

## Remaining error

Whether a site has ever reused an address while its holder was down is not
checked. The allocator starts again from its base port when the site's vmctl
restarts, which is when it could.
