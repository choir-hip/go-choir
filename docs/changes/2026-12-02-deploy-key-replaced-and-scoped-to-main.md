---
date: 2026-12-02
title: The deploy key is replaced and given only to runs on main
class: red
---
What: Node B accepts a second deploy key beside the old one. The new key's private half exists only as a secret of the GitHub environment "production", which GitHub gives only to runs on `main`. A later change points the deploy jobs at that environment; a last one removes the old key.
Why: the old key and the host's address were repository-level secrets, so a workflow pushed on any branch could read them, and since 2026-12-01 lane branches run CI. The old key's private half is held only by GitHub and cannot be read back, so it is replaced, not moved.
Proof: not proved. `nix eval` shows two authorized keys for `choir-deploy`, both with the same forced command.
Replaced: nothing yet; the old key still works.
Undo: revert. The old key is untouched.
