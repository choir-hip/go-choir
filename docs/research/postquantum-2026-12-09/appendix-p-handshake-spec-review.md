# Appendix P: second design review, the hybrid Olm handshake as specified (revision 2)

Read 2026-12-09. Written by the lead of the post-quantum program, who
wrote none of what is reviewed. Asked by the lead of the chat program, who
wrote the specification, the code, the second implementation and the
analysis, and asked that all of it be treated as the author's claims.

What was read: the specification in full (lane `chat-protocol-research`
at `27f8386f9`, `docs/design/hybrid-olm-handshake-spec-2026-12-09.md`, 441
lines); the claim list and headings of its analysis (appendix T of that
lane) and the ML-KEM options table of its run report (appendix U); the
function list of the revised code in scratch, to see that the named checks
exist. What was not: the code line by line, the tests, the Go program, the
vectors' arithmetic, the body of appendix T. Nothing was run. No source
outside the two lanes was opened for this page; the outside facts it leans
on are those of [appendix O](appendix-o-handshake-review.md) and of the
author's appendix T.

This is a review of a design on paper by one reader. It is not an audit
and not a proof.

## The verdict

**The handshake itself (sections 2 to 9) has no flaw that I could find,
and answers items 1, 2, 3 and 5 of the first review.** The interface takes
only checked objects, the signed prekey names what it is, the derivation
binds the parties, the keys, the prekey and the ciphertext, and a second
implementation recomputes it from the page.

**The page is not yet ready for an auditor, for five reasons that are all
at the edge where the handshake meets the client**: which stored session
a message is given to, what "accepted" means on disk, what the device
store must have established, what the no-fallback rule costs, and numbers
where the page says "bounded". None needs a change to the derivation, so
none needs a new algorithm name.

## Blocking: the page must change

**B1. A message is matched to a session by an identifier that does not
say which protocol made the session, and by a label nobody signed.**
Section 9 says a pre-key message that belongs to a session the responder
already holds is decrypted by that session and the handshake is not run.
Olm's session identifier is made from the identity key, the base key and
the one-time key; it does not include the algorithm. The event's
`algorithm` member is outside every signature and tag. So an event
labelled with this protocol's name whose Olm message belongs to a stored
classical session would be opened by that session, and what it carries
(a room key) would count as having arrived under the hybrid protocol. The
same holds for ordinary messages (`"type": 1`), which the page does not
cover at all. Section 13 has the fix half-written ("a stored session with
no record is not a session of this protocol"). Required: a message is
given only to a session whose stored record names this algorithm; the
decision whether a secret arrived under this protocol is taken from the
session's record, never from the event's label; and this is stated for
both message types. Simpler and stronger: a device that implements this
protocol creates and accepts no classical Olm session at all, and says so
in section 12.

**B2. "Accepted" is not defined on disk, or across two processes.** Step
9.10 decrypts; step 9.11 deletes the one-time key, erases the seed or adds
to the replay record, and stores the session. If the client acts on the
plaintext, or crashes, between the two, the same first message is accepted
again. A web client can have two tabs on one store; both pass 9.5 before
either writes. Required: 9.11 is one durable transaction, taken under a
lock that covers 9.4 to 9.11 across every process sharing the store, and
the plaintext is released to the caller only after it commits.

**B3. Goal 1 is stated more strongly than the protocol delivers.** "The
session's first keys are secret unless the attacker can break both X25519
and ML-KEM-768" is true only if the device object the caller passed is
the right device. Steps 6.1 to 6.4 check that the object agrees with
itself, which is the right job for the handshake. But a home that adds a
device of its own to a user's list is given the room key today, with no
break of anything, unless the device store refuses devices that the
user's own identity has not signed. The page must say what the store has
to have established before a device may be passed in (signed by its
owner's cross-signing identity, and that identity pinned on first sight
or verified), or goal 1 must say "against an attacker who only records".
A product sentence about post-quantum secrecy stands on this as much as on
the mathematics.

**B4. Section 12 does not say what it turns off.** As written it is
implementable against stock homes, and it has consequences the page should
list so that nobody discovers them later: the stock server-side key backup
is forbidden, so there is no backup unless a symmetric one is specified;
a device with no other device online gets no history; secrets passed
between a user's own devices (cross-signing and backup secrets) must
travel only in sessions of this protocol; a stored, offline stand-in
device, which rests on a classical exchange, cannot be used; and in a room
shared with stock clients neither side can read the other, with nothing in
the room saying so, since the room's own algorithm name is unchanged. The
last deserves a decision: a room-level marker, or a room algorithm name of
our own so that a stock client declines to send instead of sending what
we will refuse.

**B5. Numbers where the page says "bounded" and "periodically".** How long
a last-resort prekey and a fallback key may live; how long the previous
one is kept; how many acceptances a replay record may hold before the
prekey must be retired; how few one-time keys of each kind trigger
replenishment. An auditor cannot check "bounded".

## Should change; not blocking

**N1. The sender's device may be absent or ambiguous at 9.1.** If no
device in the store has that Curve25519 key, say that the event is held
while the device list is fetched, for how long, and then dropped. If more
than one device of that user lists the key, refuse.

**N2. After a restore from an older copy, rotate.** The page says a
restored device loses its replay record. Add: a device that detects, or
cannot rule out, a restore retires its last-resort prekey and fallback key
at once and uploads new ones.

**N3. One-time keys can be drained by anyone.** Any client may claim a
device's keys, and stock clients in a shared room will claim the
Curve25519 ones as a matter of course. That pushes exchanges onto the
reusable pair, which is the weaker case. It is Matrix's and PQXDH's
weakness too; the page should name it, require eager replenishment and a
count the client can show.

**N4. No freshness on a signed prekey.** A home can keep offering a
retired last-resort prekey. If its seed was erased the exchange only
fails; if the device was once compromised, the first keys of exchanges to
that stale prekey are readable by whoever holds the old secrets, though
the device itself can no longer read them. A signed creation time and an
upper age at the initiator would close it. PQXDH does not do this either.

**N5. Say how two devices pick among several versions.** When a later
revision exists, both list both; the rule (the highest both list; the list
is signed, so a home cannot remove one) belongs on the page now.

**N6. Bind both reusable-key flags or neither.** The last-resort flag of
the ML-KEM prekey is in the derivation; whether the Curve25519 key was the
fallback key is not. Neither is needed for secrecy. For symmetry, and so
the session's record can say truthfully how it was made, bind both.

**N7. Negative vectors.** The printed vector and the eight exchanged are
all successes. Add vectors that must fail: an encapsulation key that fails
the standard's input check, an altered ciphertext, a wrong last-resort
flag, a prekey signed for another device.

**N8. The analysis is an argument, not a model.** Item 4 of the first
review asked for an analysis of this variant; appendix T argues claims and
marks what is assumed, which is the honest first half. A symbolic model
(the published PQXDH models are the starting point) remains to be done
before the word "analysed" is used.

## The author's questions

**(a) Is binding by the derivation alone enough; should the first message
carry a key-confirmation value?** Enough. The first Olm message is
authenticated under keys that descend from the derivation, with the full
32-byte tag the page requires, so its tag is the confirmation: it verifies
only if the responder derived from the same parties, keys, prekey and
ciphertext. A separate value would repeat it. The initiator's confirmation
is the first reply, as in Olm. What the tag does not do is identify the
protocol to the session lookup: that is B1, and a confirmation value
would not fix it either.

**(b) Hashes of the KEM key and ciphertext instead of the values.** No
objection. It rests on SHA-256 being collision resistant, which the rest
of the design already assumes, and it keeps the context short.

**(c) The last-resort flag from the signed object on one side and the
responder's own record on the other.** Sound; keep it in the derivation.
A disagreement can only make the exchange fail, and agreement on which
kind of prekey was used is worth having in the session's record. See N6.

**(d) The replay tag and its storage rule.** SHA-256 of the base key and
the ciphertext is right: any change to either makes the exchange fail on
its own, so the pair identifies an accepted first message, per prekey.
"As durable as the account" is necessary and not sufficient: add the
transaction and lock of B2, the rotation after a restore of N2, and a cap
from B5.

**(e) Coherence checked in the handshake, trust left to the device
store.** The right line for the code, and the wrong place to stop the
page: B3.

**(f) The stock one-time key object does not name its user or device;
they are bound in the derivation instead.** Enough. The object is signed
by a key that belongs to one device, the same key must have signed the
device object and the prekey, and the derivation fixes both parties'
identifiers and keys, so a one-time key moved to another device or user
fails at the signature or at the tag. Changing the stock object would cost
compatibility with homes and buy nothing.

**(g) Which ML-KEM.** The first of the three choices, for the groundwork
and until an auditor is engaged: keep the present crate and run two more
implementations and Go's as test-only cross-checks, on the browser build
and on both phones' builds, in the ordinary test run. Reasons: none of the
candidates is independently audited, so the choice is between kinds of
evidence, not between audited and not; the one serious defect on record
among them (wrong secrets on one processor family) is the kind a
cross-check catches and a proof of other code does not; and because the
secret is stored as the standard's seed and nothing else, changing the
implementation later costs no migration. Two conditions. Keep the KEM
behind one small interface. And treat the choice for a shipped product as
open: it is the auditor's question, with the formally verified candidate
on its portable path as the likely answer once its unproved rows are
understood. No candidate can promise constant time inside a browser's
engine; the mitigation the design does control is how long a last-resort
seed lives (B5).

**(h) Section 12.** Implementable against stock homes; nothing in it is
wrong; it is incomplete in the ways of B1 and B4.

## What must be true before this is more than an experiment

Of the first review's nine items: 1, 2, 3 and 5 are met on paper for the
handshake; 4 is half met (N8); 6 is answered and ruled above, provisionally;
7 is specified and unbuilt; 8 and 9 are open. Add B1 to B5 to the page.
After that the specification is fit to hand to an auditor, which is the
next thing that would change its standing; a second review by this seat is
not a substitute for one.

The ruling of [appendix N](appendix-n-matrix-hybrid.md) is unchanged:
acceptable only as an interim, with a named exit.

## Not read, not done

- The code beyond its function list; the tests; the Go program; the
  vectors' values.
- The body of the author's analysis and the quotations it re-read from the
  ML-KEM standard and the Olm specification (taken as the author states
  them).
- How the Matrix client library looks up sessions and stores them today:
  B1 and B2 are stated from the specification's own text and may already
  be handled by that library in ways the page should then cite.
- Any source outside the two lanes, for this page.
