# The witness machine (station C1): definition and install steps

**Not yet run.** The definition evaluates on the Mac and its tests pass there; no machine has run it. Every step below is unproved. Change entry: [the witness machine is defined](../changes/2026-12-08-the-witness-machine-is-defined.md). Mission: [durable hosts](../definitions/choir-durable-hosts-2026-12-08.md), station C1.

## What it is

A small rented arm64 machine outside both servers, defined by `nixosConfigurations.choir-witness` in its own flake, `witness/flake.nix` (module `witness/choir-witness.nix` on nixpkgs' `nixos/modules/virtualisation/amazon-image.nix`, the revision in `witness/flake.lock`, the same as the root lock's). It is a flake of its own, used as a subdirectory flake of a checkout, so no input of the guest content digest or the guest floor digest changes when it does: defining or changing the witness refreshes no computer. Two things and no more:

1. a prober (`scripts/choir-witness-probe`, a oneshot on a one-minute timer);
2. the record the prober appends to (`/var/lib/choir-witness/record/witness.jsonl`), which an operator reads when a promotion is asked for;

Not built: a receiver for a third copy of the sign-in and mail data (see "The receiver, not built" below). It runs no Choir service, carries no traffic for people (the owner said "a micro aws box for routing"; the lead's recorded reading is that the witness does not carry traffic, and C1 follows that reading until the owner says otherwise), holds no signing key, no restic or S3 credential, and cannot delete anything in S3. Only port 22 is open.

## Reading the record

Read as root: `jq -c 'select(.t >= "T1" and .t <= "T2")' /var/lib/choir-witness/record/witness.jsonl` (times are UTC ISO strings; `epoch` is seconds). Each run is `look-begin`, one `observation` per target, `look-end` (`looked`, `not_up`, `errors`). A gap between runs is a minute-timer that did not fire or a machine that was down; the record cannot tell which. Results: `up`, `unhealthy` (the server answered and was not well), `unreachable` (no answer; could be the server or the witness's own network), `unresolvable` (the name did not resolve: the witness's resolver or the name), `malformed` (a 2xx that is not a JSON object, or a body over 64 KiB). A `look-error` line means the prober could not look (targets file missing, empty or not URLs); it says nothing about a server. The record only advances while the machine is up; it is evidence, not authority, and nothing in it promotes.

**What the record holds.** Each line carries `seq` (its line number) and `prev` (the sha256 of the previous line's text), the directory is root-owned, and the file is root-owned with the append-only attribute, so the prober's own user can append and cannot rewrite, rename or unlink it, and a line later changed, removed or inserted breaks the chain: `scripts/choir-witness-verify /var/lib/choir-witness/record/witness.jsonl` names the first broken line. It does not hold against root on the machine, who can undo the attribute and rewrite the whole chain, nor against lines cut off the end, so a later line's hash kept somewhere else (the owner, a server) would make that visible; nothing does that yet. A line is a sample of what a URL returned (`up` is a 2xx and a JSON object with status ok; a compromised server can say what it likes): use https targets. The file cannot be rotated while append-only (about 1 MB a day at one look a minute of two targets): to trim, `chattr -a`, move the file away, and start a new chain. If `chattr +a` fails, the unit fails before any line is written (the journal and `systemctl --failed` show it; the record shows a gap).

A later station may add `replica-lag` lines to this same file; none is written today.

## Files the operator puts on the machine (never in the repository)

| path | content | mode |
|---|---|---|
| `/var/lib/choir-witness/targets` | the two servers' public health URLs, one per line (`#` comments allowed) | 0644 root |
| `/var/lib/choir-witness/keys/operator` | public keys allowed to log in as root | 0644 root |

The module creates `/var/lib/choir-witness`, `keys/` and `record/`. With no targets file the prober fails with exit 2 and a `look-error` record; it never reports all well.

## Install steps (unrun)

**Run them with `scripts/witness-first-install`** (read it first; `--dry-run` prints every step; its header lists what the lead needs). It does steps 1 to 5 below as checked, idempotent steps (0 to 12 in the script), refuses on any unexpected state, and names the manual steps. Its selftest (a fake ssh) is `scripts/selftest-witness-first-install`, run by `scripts/gates`. The script has not been run on the instance. The instance today (read-only, 2026-12-08) is stock NixOS, aarch64, reached as root through a jump host with the operator's key, so the install is a switch, not a conversion; the witness flake is `aarch64-linux`. The instance has **no AWS access**: the owner emptied its role (no policies), the witness uses no instance credential, and the script neither calls AWS nor queries the instance metadata service (no token, no credential endpoint; its selftest refuses such a command). Step 12 only prints the manual steps, first among them M0: the owner checks in the console that no IAM role is attached to the instance. The later DNS flip reads the signed epoch record from the servers over HTTPS and verifies it (design revision 7); it needs no AWS access on the witness. A named residual: in nixpkgs' EC2 image a boot-time metadata fetcher may put the launch key back into `/root/.ssh/authorized_keys` on reboot (UNVERIFIED from memory; the script's step 11 reports whether the service exists); the module does not disable it.

The machine is a bare NixOS install on arm64 reachable only by ssh through a server.

1. Create the three files above on the machine (`scp`/`ssh` through the jump host with `-o ProxyJump=<server>`; the host names are the operator's, not in the repository). The ssh login the install used is the instance's launch key; add your own key to `keys/operator` before switching. `keys/operator` holds the keys of the PEOPLE who maintain the witness and never a server's: a server that holds root on the witness could rewrite what the witness saw of it. The servers have no login on the witness at all. The instance must have no cloud role (nothing on the machine uses one).
2. From a git checkout of `origin/main` (the flake reads `../scripts/choir-witness-probe`, so it must be used as a subdirectory flake of the checkout, with the files committed), on a machine with nix: `NIX_SSHOPTS="-o ProxyJump=<server>" nixos-rebuild switch --flake "git+file://$PWD?dir=witness#choir-witness" --target-host root@<witness> --build-host root@<witness>`. The evaluation is local (it works on the Mac; checked), the build is on the witness, which needs `nix-command flakes` (the module enables them for later switches; the first switch may need `--option experimental-features 'nix-command flakes'` on the install's own nix).
3. Remove the instance's launch key from `/root/.ssh/authorized_keys` once your own login by `keys/operator` is confirmed: sshd still reads that file after the switch (the module adds the operator file to the defaults), so the launch key stays a way in until you do. Check from a second session that you can still log in.
4. First look: read the record's first lines. `unresolvable` or `unreachable` with `curl_exit` 6 or 7 on every target means the witness's own resolver or network, not the servers (the sandbox allows inet, a local socket and netlink for name resolution; unproved). Then: `systemctl list-timers 'choir-witness*'`, `systemctl status choir-witness-probe`, `lsattr /var/lib/choir-witness/record/witness.jsonl` (an `a` flag), `journalctl -u choir-witness-probe -n 20`, `ss -ltn` (only 22).
5. The servers pin the witness's host key out of band (ssh-keyscan from a server is not proof; read it on the machine: `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`).

## The receiver, not built

A receiver for a third copy of the small sign-in and mail SQLite data is NOT built, pending owner decision D9: design revision 5 has the witness as a watcher that holds no copy by default, because Litestream 0.5.19 keeps one replica per database. The design, so it is not lost (it was built and evaluated in an earlier commit of this lane, then removed): an unprivileged `choir-replica` account with a nologin shell, `Match User` in sshd with `ChrootDirectory` to one root-owned directory holding a `data/` subdirectory, `ForceCommand internal-sftp -d /data -u 0077`, no forwarding, no tty, no password, its keys from a file on the machine (`/var/lib/choir-witness/keys/replica`), and an hourly oneshot that fails when the directory passes a budget (20 GiB) or the disk 85% (an alarm, not a quota). Litestream on each server would write an SFTP replica to it; the witness would hold no credential. What it could destroy: nothing but its own directory. What could destroy it: a server's Litestream key can delete what it wrote (Litestream deletes its own old files), so a compromised server could empty the copy, and nothing verifies the copy restores. The other shape, a pull and verify from S3 on a timer, needs a read-only S3 identity, which is the owner's act and which this repository has no path for.

## What is not proved (needs the machine)

- the image boots on the rented instance type and the root filesystem is the layout `amazon-image.nix` assumes (`/dev/disk/by-label/nixos`, ext4, `boot.growPartition`); the module does not check the instance's actual disks;
- `chattr +a` works there, and the unit's sandbox (`ProtectSystem=strict`, `SystemCallFilter`, `MemoryDenyWriteExecute`) lets curl and jq run;
- sshd accepts the `AuthorizedKeysFile` path under `/var/lib/choir-witness/keys` with StrictModes;
- the instance's clock source (`amazon-image.nix` sets the hypervisor time server): the record's times are only as good as it;
- the first-switch path, name resolution inside the unit's sandbox (step 4), and that the launch key is removed (step 3; the module does not remove it).

## What does not reach the owner (a named residual; the owner's decision)

A failed look fails the prober's unit, and that is all: the journal and `systemctl --failed` on the witness and the record show it. Nothing mails or tells anyone until a path to the owner exists, and which path is the owner's decision: a mail-sending credential for the witness, or an authenticated route to the servers' maild host-alert route (the servers' own alert sweep, `scripts/node-b-host-alerts`, sees only the servers' own units). A witness that cannot see one server also cannot tell that server's death from its own network; two servers both unreachable is the stronger signal, and the record shows it only when read.
