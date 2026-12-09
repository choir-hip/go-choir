---
date: 2026-12-09
title: a guest's capture reads name only its own owner and computer, and an owner-private capture reads as not found to others
class: red
---
What: in the proxy, a bound guest's GET under `/internal/platform/captures/` that carries `owner`, `computer`, `owner_id` or `computer_id` (every value of each) must name the guest's own owner and computer, else 403 and corpusd is not reached; reads that name none (by id, by hash) pass as before, and a by-url read naming none passes and corpusd answers 400. In corpusd, `HandleCaptureRead` answers 404 "capture not found", the same as a missing id, for a capture with an owner-private label unless the caller is host-internal or a guest of the capture's owner. The proxy names the owner it bound for a guest in `X-Choir-Bound-Owner` (`guestident.HeaderBoundOwner`), which corpusd reads only from a host-internal caller. `captures/bodies/<hash>` is unchanged.
Why: through the proxy corpusd saw a guest as host-internal and took the owner and computer of a by-url read from the query, and the by-id read had no label check ([problem](../problems/guest-capture-read-scope-2026-12-09.md)). A count on staging found no capture with an owner-private label, and no production writer stamps one, so the by-id refusal guards a feature not built yet.
Proof: not proved on staging. Local: `TestGuestCaptureReadsNameOnlyTheGuestsOwnOwnerAndComputer`, `TestHostInternalCaptureReadMayNameAnyOwner`, `TestGuestPrivateCaptureReadThroughProxyFollowsTheBoundOwner` (internal/proxy), `TestCaptureReadRefusesAnOwnerPrivateCaptureToOtherOwners` (internal/platform); the first and last fail on the code before the change.
Replaced: the unconditional pass for guest GETs under the captures prefix, and the unlabelled by-id read.
Undo: revert the two commits; no data or setting to undo.
