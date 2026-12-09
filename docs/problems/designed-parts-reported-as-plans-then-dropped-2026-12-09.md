# Two designed parts of the paper are not in force, and the owner believed they were (2026-12-09)

Standing: governing | kind: happened | settled-by: the owner's verdict on the draft redesign of the paper's structure, which says for each of the two parts whether it is built, retired or replaced

## Problem

On 2026-12-09 the owner said a story Texture is "a persistent, addressable RLM, a subrlm of root texture. That's my design But the code may not be my design." Two parts of that design are not what the owner believed.

- **The root desk** exists in code and is off by default. Nothing in the repository turns it on, and a story Texture has no parent.
- **The capture desk** (source intake that does not depend on management) was designed in the first-design mission and never built. Management tasks still decide each capture.

## Evidence

Code at 7a04185c2; the full fact base is [paper-redesign-fact-base-2026-12-09.md](../design/paper-redesign-fact-base-2026-12-09.md).

- Root desk. The setting `texture.root_desk` defaults to false (internal/store/computer_setting.go:190). The owner's POST to `/api/computer-settings` is its only runtime writer, and no nix, deploy or config file sets it (internal/agentcore/computer_settings.go:93-175). Whether any computer stores `true` was not read. No document or run record has a parent field (internal/types/texture.go:58-87). The code on main landed on 2026-10-25 behind the setting (commit d7831d8a2). A rework of the desk (lane `root-desk-r3`) was sent back by review six times and stopped on 2026-11-20, and nothing of that rework is on main (docs/problems/texture-root-desk-six-reviews-no-landing-2026-11-20.md:1-4). The overnight report of that day told the owner and asked three questions (docs/reports/overnight-exact-search-entities-2026-11-20.md:9, 57). No reply to them is found in the repository. The system map says "built and off" (docs/system-map.md:360).
- Capture desk. The first-design goal file closed on 2026-12-01 as `checkpoint_incomplete`; its closed note says G1 and G2 landed and "G3 to G6 (delegation as a protocol act, the capture desk, the root as designed) are not built" (docs/definitions/choir-first-design-2026-11-22.md:322-325). No Go, json, nix or yml file names a capture desk. The path from arrival to management task to story is live (internal/agentcore/capture_arrival.go:109; arrival_task.go:93; management_tasks.go:339).
- How it was recorded. The facts were written in docs: the goal file's closed note; the closing audit under a column headed "Not built, and where it goes" (docs/evidence/old-missions-audit-2026-12-01.md:17, 20); docs/inbox.md of 2026-11-27 (:368-374); three problem records of 2026-11-24; the system map (docs/system-map.md:357-358); and, for the root desk, the report of 2026-11-20.
- How it was reported. No report after 2026-11-24 names the capture desk or G3, and none says the mission was paused. The closing of 2026-12-01 came from an audit the owner ordered, and its commit message and change entry do not name G3 to G6 (docs/changes/2026-12-01-eight-older-missions-closed-out-of-the-campaign.md).
- What could suggest the parts exist. `docs/reference/CORPUS-REPL.md:30` describes "A capture desk" as one manifest step. The doctrine's "persistent root RLM desks" (docs/choir-doctrine.md:409) means the system desks, not the root Texture. The goal file's finish line is written in the present tense.

## Belief

- Both parts were recorded in docs as not built or off, but the stop was never reported to the owner as a decision to stop. For the root desk, the report asked three questions and no answer is found.
- The first-design goal file closed through a general audit of eight older missions, so the decision to leave the capture desk unbuilt was not put to the owner as its own item.
- The owner's belief that the design was in force is consistent with this.

## Remaining error

- Whether the owner saw any of the docs listed above is unknown; the repository does not show it.
- Whether the owner replied to the three questions of 2026-11-20 elsewhere is unknown.
- Whether any computer, the paper's included, holds `texture.root_desk` set to true is unread; one read of the stored setting settles it.
- Whether G1 and G2 were proved on staging is unknown; their claims C244 and C249 are open.
