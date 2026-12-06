# A host in its site form would be flipped back by the next deploy, and the draft that would put it there has holes (2026-12-06)

Standing: undecided | kind: wanted | settled-by: a landing that builds a deploy which knows a host's form, the standby database and `vmctl adopt-home`, and a rehearsal of the switch on the two hosts

## Problem

The owner ruled that Node A becomes home and Node B a site that can become home
again by a rehearsed manual act. A draft makes that act the activation of a second
form of one system (a NixOS specialisation: Node B's `specialisation.site`) and
prints the steps in a plan (`scripts/home-switch-plan`). The draft lives on the local
branch `home-role-site-form`; it is not on main and must not land as it is. What
lands first is the part it rests on: `nix/choir-home.nix` takes effect only on a
home, and the host's facts are options with no default.

The reviewers (2026-12-06) found that the draft depends on things that do not exist
yet. A second form that ships before them puts a system into Node B that the next
deploy replaces.

## Evidence

The reviewers' findings, checked against the draft's code where it is the draft that
is at fault (items 2 to 6); item 1 is the reviewers' reading of the deploy program,
not re-read by the author. Nothing was run on a host.

1. The deploy builds and switches a host's DEFAULT form (`.github/scripts/node-b-ci-deploy`
   switches the system profile). A host running its site specialisation is switched to
   the default (home) form by the next deploy, silently, with home's services starting
   on a host that is a site.
2. The draft's site-form controller environment is the minimum a site needs and is not the
   home's launch configuration (data discard, memory caps, checkpoint cadence, the
   entries in a computer's launch-config hash). A computer that moves between the forms
   cold boots, and a launch configuration that differs from home's is not refused by
   placement.
3. The printed plan promotes the standby with `pg_promote()` while the old primary may
   still run; it stops timers and services but not every writer (the writers' list was
   written by hand, not read from the module's units).
4. The way back for a specialisation was written as `/run/current-system/specialisation/<form>/...`.
   After a switch into a specialisation, `/run/current-system` is that specialisation, which
   has no sibling specialisations; the way back is the profile path
   (`/nix/var/nix/profiles/system/bin/switch-to-configuration`), and which one applies depends
   on the host's default form.
5. The off-host backup stays in the site form, where its dump finds no database; it would
   fail and its freshness check would alarm for as long as the host is a site.
6. The preflight compared only the public halves of the instruction and forward keys. A
   matching public half does not show the private half was copied.

## Belief

The role of a host is correctly a build-time fact and two prebuilt forms is a sound shape.
The draft is not ready: each item above has to be designed, and (1) first, because until
a deploy knows the form a host is in, a second form is a trap. Not believed: that any of
this can be settled by evaluation alone.

## Remaining error

- Whether a specialisation's boot entry persists a switch across a reboot has not been seen
  on a host.
- Whether `vmctl adopt-home` (landing now) renames everything the plan assumes is not known.
- The standby database (`choirSeam.databasePeer`) is in review; the site form's database story
  is therefore undefined.
- The size of the launch-configuration difference between the forms is not measured.
