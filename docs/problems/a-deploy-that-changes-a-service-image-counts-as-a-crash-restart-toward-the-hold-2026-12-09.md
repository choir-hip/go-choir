# A deploy that changes a service's image counts as a crash restart toward the hold (2026-12-09)

Standing: governing | kind: happened | settled-by: a test where an image change on a running service leaves service_state.restarts unchanged, and a deployed service that keeps its full restart allowance across an image-changing deploy

## Problem

The service supervisor holds a service after 3 restarts inside one hour
(`sc.ServiceMaxRestarts` per `sc.ServiceRestartWindow`). It counts the
restart that rolls a running, healthy service onto a new image as one of
those 3, as if the service had crashed. Each deploy that changes a
service's image spends one restart. Three such deploys inside an hour
hold a healthy service and leave it stopped until the window drains. The
podcast worker's image changes with most podcast or guest-content
landings, so on a night of expedited deploys it would be held with no
crash at all.

## Evidence (read-only, 2026-12-09)

- `internal/vmctl/service_supervisor.go` about lines 596-603. For a
  running service, `behind` is true only when the site obeys an older
  placement epoch. An image or launch change at the same epoch takes
  `s.restart(..., charge = !behind)`, so it is charged. A comment two
  lines above says that bringing a site up to a raised epoch "is not a
  crash" and is not charged, but an image change at the same epoch is
  not covered by that.
- Home's `service_state` row for the probe after the service VM proof's
  run 10 held three restart times: 07:36:55Z, 07:57:47Z and 07:58:55Z.
  The first is the train 4 deploy. Before it, home's log showed
  `SERVICE-IMAGE-WAIT ... site_image=ksy13... home_image=q5nyp...`, and
  Node A re-adopted the probe at boot epoch 5 at 07:36:17Z. Home then
  logged `probe restarted at node-a (epoch 1, boot 6)` at 07:37:03Z. That
  explains why the probe was at boot epoch 6 before the proof began. The
  other two are the proof's deliberate kills.
- After the third kill (the proof's second-to-last), home logged
  `SERVICE-HELD probe at node-a: 3 restarts inside 1h0m0s`. The proof had
  expected the hold one kill later, assuming the window was empty.

## Belief

Only a restart of a service whose record is not running (a crash or a
lost process) should be charged. An image or launch change on a running,
healthy service is a planned roll, and its rate is bounded by the rate
of deploys. A fix would charge only the "record that is not running, two
consecutive looks" path at the end of that function. The image or launch
change path on a running service would pass `charge = false`, as the
raised-epoch path already does. A restart loop through repeated image
changes would need repeated deploys, and those are already bounded and
visible.

The service VM proof now reads the restarts already inside the window
before its kills (lane `proof-plan-scope`, step 6), so it no longer
depends on this.

## Remaining error

- No test or deployed run has shown the change. Whether a planned roll
  that fails to come up healthy should then be charged (once the
  restarted copy itself crashes it is a crash, so it would be charged on
  the next look) is a design choice for the fix.
- Whether `launch` changes (secrets, resources) should follow the same
  rule as image changes is not decided.
- Other callers of `RecordServiceRestart` (lines about 709 and 724) were
  not traced.
