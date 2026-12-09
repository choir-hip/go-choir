---
date: 2026-12-09
title: The podcast worker fence renders no empty port set
class: orange
---
What: `nix/podcast-worker.nix` renders the fence's loopback accept line (`tcp dport { ... } accept` for `ownAddressTcpPorts`) only when the list is not empty. With an empty list every loopback packet of the feeds user is rejected, except the resolver rules from `dnsAddresses`, which are unchanged; the rule order and the default (443) text are unchanged. `scripts/test-podcast-worker-eval.py` gains S6e (no rendered fence, default, empty or two ports, has an empty set; the empty list renders no loopback accept line and keeps the other rules in order) and `scripts/test-service-image-eval.py` pins that the service image has no own-address port and an empty-set-free fence. An empty `dnsAddresses` was already safe (it renders a blank line).
Why: the service image sets `ownAddressTcpPorts = [ ]`, which rendered `tcp dport {  } accept`, a syntax error to nft. The fence oneshot never fails by design, so it ended without its flag file, feeds refused to start ("the fence is not loaded") and retried every 300 s: the worker service VM never did intake.
Proof: not proved. The S6e checks failed before the change and pass after it, as an evaluation (nft was not available to parse the text locally). The deployed proof is that the service VM's feeds unit is active and its state directory fills.
Replaced: the unconditional loopback accept line.
Undo: revert; the service VM's feeds process stops starting again.
