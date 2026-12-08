---
date: 2026-12-08
title: the service VM proof reads what the hosts really hold
class: yellow
---
What: `scripts/proofs/service-vm.sh` had never run against a host; its first run on staging stopped at "observe.computers ... unreadable". Each reader was read against the code that writes what it reads. Failure list, written before the fixes, each with a `--selftest` case that fails without the fix (the fake `ssh` now serves a file only under the name the real controller writes, so a wrong name is a failure, not an answer):
1. The site's record was read from `host-ops-state.json`. That file is HOME's (`cmd/vmctl/host_guard.go`); a site's controller writes `.site-instructions.json` (`vmrecords.SiteInstructions`, `cmd/vmctl/site_mode.go`), a hidden file a plain `ls` does not show. Case `record-missing` (a missing record is "unreadable", never zero computers).
2. A null VM record, or a record with no `vms` object, was counted as a computer (boot epoch 0) or as none. Now refused. Case `record-null-vm`.
3. The default service tap was `vm-ifwzuy5rmuwh`, the computer form; `tapNameForVMID` gives a service `vm-0` plus 11 characters, `vm-0ifwzuy5rmuw`, so the rules reader would find no rule. The selftest compares it with the name `scripts/proofs/service-tap-netns.sh` holds (a Go test checks that one); the fake host answers only for the name asked.
4. The retention unit, a oneshot that has not run, reports `Result=success`; observe read that as a pass. It now needs an `ExecMainStartTimestamp`. Case `retention-never-ran`.
5. The default `--since` was a UTC time with no zone, read by `journalctl` in the host's zone. It now says UTC. Checked on the script the fake host receives.
Also noted: Node A has no `jq` and no `python3`; every remote body is plain `sh` and the parsing happens on the Mac (kept, and stated in the script).
Why: owner, 2026-12-08: "yes, transcription requires the service vm working." The proof is the first thing that must run.
Proof: `scripts/proofs/service-vm.sh --selftest` passes; with the tap name put back it fails. Not run against a host.
Replaced: the host-ops-state reader.
Undo: revert the commit.
