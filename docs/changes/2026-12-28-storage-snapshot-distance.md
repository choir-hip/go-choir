---
date: 2026-12-28
title: Report Paper tape distance beside snapshot age
class: yellow
---
What: status-storage shows the signed difference between the current tape
head and the latest snapshot sequence. Missing heads produce unknown.
Why: A 33-hour root triggered the age warning while the producer remained
below the normal event threshold. The age and fast-drain warnings remain.
Proof: The new case initially failed with missing tail_events. All 229
status checks then passed. A read-only Node B report returned 210743
events and kept the original three flags. No restore was attempted.
Replaced: Age-only snapshot context in the hourly report.
Undo: Revert the report and fixture. No stored data changes.
