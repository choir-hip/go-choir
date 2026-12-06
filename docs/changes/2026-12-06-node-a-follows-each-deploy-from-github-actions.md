---
date: 2026-12-06
title: Node A follows each deploy from GitHub Actions
class: red
---
What: the deploy job has a last step, "Node A follows the deploy". It logs in to Node A with a key that can run one command and pass no argument; Node A then reads home's deployed commit from home's public address, rebuilds itself on that commit of go-choir, switches only if the build differs, and restarts its controller. The address, the key and the host keys are three secrets of the `production` environment, set with `gh secret set`. The service and the restricted login are in Node A's private configuration.
Why: the owner, 2026-12-05: "we should add node a to gh actions". Until now Node A was rebuilt by hand after every deploy, and its computers stayed on the old release until someone did.
Proof: not proved yet (claim 20261206T0020Z-node-a-follows-the-next-deploy-by-itself). By hand on 2026-12-06 00:08 UTC the key ran `follow` (answer: already on the deployed commit), was refused another command (`usage: follow`) and was refused a port forward.
Replaced: the re-pin by hand (`flake.nix`, lock, archive, build, switch, restart).
Undo: revert; to withdraw the access, `gh secret delete NODE_A_FOLLOW_SSH_KEY --env production` and remove the key from Node A's configuration. A failed follow does not fail or undo the deploy to home; the step is marked failed and Node A's computers stay on the release they run.
