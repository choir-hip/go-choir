# Node A's host disk filled and nobody was told

Date: 2026-12-23

## Problem

Node A's host disk filled at 2026-12-23T18:49Z. Nobody was told; three
computers could not write their data disks for about 12 hours. The host had
been carrying 863 GiB of unpruned guest releases and stale jails and Nix
generations before the fill; whether the alarm would have arrived early enough
is the question this fix answers.

## Evidence

- Node A's root filesystem filled after a build-up of guest release
  directories (`docs/changes/2026-12-23-site-guest-release-and-nix-retention-parity.md`:
  99% used, 17 GiB free, 863 GiB in 402 release directories, 70 GiB stale jails,
  159 NixOS generations).
- Node B's host disk alarm (`scripts/node-b-host-disk-alarm`) only writes
  journald lines and always exits 0; Node B's host alert sweep
  (`scripts/node-b-host-alerts`) mails when a unit ends failed, through
  maild's loopback host-alert route with Node B's host-internal token.
  Neither unit ran on Node A: `nix/choir-home.nix` is home-only, and
  `nix/choir-site.nix` had retention units but no disk alarm or alert path.
- Node A has no maild credential of its own and the host-alert route is
  refused to relayed callers (loopback only, host token). Its only channel to
  home is the WireGuard tunnel, whose firewall admitted no port for a host
  status read on Node A.
- Read on the repository and the hosts in the change entry: Node B's disk
  alarm thresholds are 60/20 GiB warning and 24/10 GiB error for its 476 GiB
  disk; the site's are the same fractions of Node A's 953 GiB root.

## Belief

The outage lasted because low disk on Node A produced no state anyone read.
Sharing the existing alarm script on both hosts, exposing Node A's alarm line
only over the tunnel to home, and having home turn a low or unreadable answer
into a failed unit the existing host alert sweep mails (once per incident,
24 h reminder, one recovery) closes the missing early warning without moving
or copying a mail credential to Node A.

## Remaining error

Not proved on the hosts yet (no deploy in this lane). Node A's private
configuration is not in this repository; only the shared modules are
evaluated here, so the private configuration must still apply the change and
its hardware/disk facts are assumed unchanged. The thresholds are fixed
constants based on Node A's 953 GiB root, not derived from its declared
hardware profile. Only the host root filesystem is read, not the data disks
inside guest VMs. Node B's own host disk alarm still only writes journal
lines and does not mail. If the tunnel or Node B is down, Node A's local alarm
still writes its journal line but no mail leaves. The home poll fails its unit
when the site is unreachable, so an outage of the tunnel or the site status
socket also reaches the owner as that failed unit (recovering with one mail
when it answers again).
