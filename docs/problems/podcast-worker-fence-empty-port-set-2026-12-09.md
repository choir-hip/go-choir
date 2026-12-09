# The podcast worker service VM never starts its feeds process: the fence has an empty port set (2026-12-09)

Standing: governing | kind: happened | settled-by: the deployed service VM's feeds unit is active, its fence flag file exists and its state directory holds intake

## Problem

The service image sets `choirPodcastWorker.ownAddressTcpPorts = [ ]`. The fence text rendered `tcp dport {  } accept`, which nft rejects, so the ruleset never loaded.

## Evidence (staging, 2026-12-09)

- A dry run of `nft -c -f` on the built fence file in the service image gives "syntax error, unexpected '}'" at that line.
- The fence oneshot never fails by design, so it finished without writing its flag file; podcast-feeds then refused to start ("the fence is not loaded") and retried every 300 s.
- The worker's egress counter was flat and its state directory empty.
- The W4 observe step passed on the VM's health alone.

## Belief

The empty set is the whole cause: Node B's setting (443) renders a valid line, and an empty `dnsAddresses` renders only a blank line, which nft accepts. The fix renders the line only for a non-empty list.

## Remaining error

- A proof gap: health does not show that the feeds process runs, so the observe passed while no intake happened. The observe should check the feeds unit or a state-directory change.
- The fix is evaluated, not parsed by nft locally (no nft on the build Mac); only the deploy proves the table loads.
- Whether the other service images carry a similar generated rule set is not checked beyond `nix/podcast-worker.nix`.
