---- MODULE FourStroke ----
\* Abstract model of docs/design/world-machine-spec-2026-12-10.md (ratified 2026-12-16).
\* Safety only. Verifies:
\*   - Strict per-source L4 matching (closes 2026-12-10 TLC Finding 1).
\*   - Grace-buffered horizon settlement L3 (closes 2026-12-10 TLC Finding 2).
\*   - Forecast supersession (R92): superseded forecasts receive no new wakes/deliveries
\*     after supersession, yet still settle once after hor + Grace.
\*   - Crash vs. planned restart & bootstrap completeness (L6, L10).
\* Variant: "ok" | "union_l4" (seeded L4 defect) | "early" (seeded L6/L10 defect) | "ratchet" (seeded L7 defect)
\* GuardL8: TRUE = a delivery from a desk to itself writes no inbox record.
\* SteadyState: TRUE = start post-bootstrap (for exhaustive multi-forecast supersession checking).
EXTENDS Naturals, Integers, FiniteSets, TLC

CONSTANTS Ent, Desks, Parent, Child, Subj, Src, Fid, Ev,
          MaxClock, MaxBoots, Grace, Variant, GuardL8, SteadyState, TrackQuiet,
          Fam, Span, None, Null, Host

VARIABLES clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons,
          inbox, cursor, marker, boots, canBoot, tree, adoptDone, marked,
          windowDone, execs, hwoke, quiet

vars == <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons,
          inbox, cursor, marker, boots, canBoot, tree, adoptDone, marked,
          windowDone, execs, hwoke, quiet>>

NoTime == -1
Q(x) == IF TrackQuiet THEN x ELSE 0

\* ---------- derived (operators only, never variables) ----------
SrcOf(e)   == {s \in Src : <<e, s>> \in backs}
EvEnts(e)  == UNION {men[s] : s \in SrcOf(e)}
MinOf(S)   == CHOOSE x \in S : \A y \in S : x <= y
MaxOf(S)   == CHOOSE x \in S : \A y \in S : x >= y
EvSpan(e)  == IF SrcOf(e) = {} THEN <<>> ELSE <<MinOf({arr[s] : s \in SrcOf(e)}), MaxOf({arr[s] : s \in SrcOf(e)})>>
Live(f)    == fc[f] # Null

\* Strict per-source witness (ratified L4): the witnessing post-call source itself mentions a joined entity.
SWitness(f, s) == /\ \E e \in Ev : <<e, s>> \in backs
                  /\ arr[s] > fc[f].called /\ arr[s] <= fc[f].hor
                  /\ men[s] \cap fc[f].joins # {}
StrictMet(f) == Live(f) /\ \E s \in Src : SWitness(f, s)

\* Legacy event-union witness (seeded defect Variant = "union_l4" only): reproduces 2026-12-10 Finding 1.
UnionWitness(f, s) == \E e \in Ev : /\ <<e, s>> \in backs
                                    /\ arr[s] > fc[f].called
                                    /\ arr[s] <= fc[f].hor
                                    /\ EvEnts(e) \cap fc[f].joins # {}

Witness(f, s) == IF Variant = "union_l4" THEN UnionWitness(f, s) ELSE SWitness(f, s)
Met(f)        == Live(f) /\ \E s \in Src : Witness(f, s)
PastGrace(f)  == Live(f) /\ clock > fc[f].hor + Grace
Elig(s, f)    == /\ Live(f) /\ ~fc[f].sup /\ settled[f] = "none"
                 /\ arr[s] > fc[f].called /\ arr[s] <= fc[f].hor
                 /\ men[s] \cap fc[f].joins # {}
Deliverable(f) == ~fc[f].legacy \/ adoptDone

\* ---------- records ----------
Rec(kind, from, to, cause, s, f, ev, n) ==
  [kind |-> kind, from |-> from, to |-> to, cause |-> cause, s |-> s, f |-> f,
   at |-> clock, ev |-> ev, n |-> n]

Init ==
  /\ clock = 0 /\ arr = [x \in Src |-> NoTime] /\ men = [x \in Src |-> {}]
  /\ backs = {} /\ attached = {} /\ fc = [f \in Fid |-> Null]
  /\ settled = [f \in Fid |-> "none"]
  /\ dlv = {} /\ matched = {} /\ held = {} /\ lessons = {}
  /\ inbox = {} /\ cursor = {} /\ marker = FALSE /\ boots = 0 /\ canBoot = FALSE
  /\ tree = SteadyState /\ adoptDone = SteadyState /\ marked = SteadyState /\ windowDone = SteadyState
  /\ execs = [tree |-> IF SteadyState THEN 1 ELSE 0,
              adopt |-> IF SteadyState THEN 1 ELSE 0,
              mark |-> IF SteadyState THEN 1 ELSE 0,
              done |-> IF SteadyState THEN 1 ELSE 0,
              win |-> [x \in Src |-> 0]]
  /\ hwoke = {} /\ quiet = 0

\* ---------- instructions ----------
Arrive(s, M) ==
  /\ arr[s] = NoTime /\ M \in Fam
  /\ arr' = [arr EXCEPT ![s] = clock] /\ men' = [men EXCEPT ![s] = M]
  /\ held' = IF marked THEN held ELSE held \cup {s}
  /\ quiet' = Q(0)
  /\ UNCHANGED <<clock, backs, attached, fc, settled, dlv, matched, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke>>

Attach(s, e) ==
  /\ tree /\ arr[s] # NoTime /\ s \notin attached
  /\ backs' = backs \cup {<<e, s>>} /\ attached' = attached \cup {s}
  /\ UNCHANGED <<clock, arr, men, fc, settled, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

Split(e, e2, X) ==
  /\ tree /\ e # e2 /\ SrcOf(e2) = {}
  /\ X \subseteq SrcOf(e) /\ X # {} /\ X # SrcOf(e)
  /\ backs' = (backs \ {<<e, x>> : x \in X}) \cup {<<e2, x>> : x \in X}
  /\ UNCHANGED <<clock, arr, men, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

Merge(e1, e2) ==
  /\ tree /\ e1 # e2 /\ SrcOf(e1) # {} /\ SrcOf(e2) # {}
  /\ backs' = (backs \ {<<e1, x>> : x \in SrcOf(e1)}) \cup {<<e2, x>> : x \in SrcOf(e1)}
  /\ UNCHANGED <<clock, arr, men, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

\* call: a forecast; g (or None) is one of the author's own earlier unsuperseded, unsettled forecasts it supersedes (R92)
Call(f, a, J, h, g) ==
  /\ fc[f] = Null /\ a \in Desks /\ J \in Fam /\ h \in clock..(IF clock + Span > MaxClock THEN MaxClock ELSE clock + Span)
  /\ g = None \/ (g \in Fid /\ g # f /\ Live(g) /\ fc[g].author = a /\ ~fc[g].sup /\ settled[g] = "none")
  /\ LET new == [author |-> a, joins |-> J, called |-> clock, hor |-> h, sup |-> FALSE,
                 legacy |-> ~tree]
     IN fc' = IF g = None THEN [fc EXCEPT ![f] = new]
              ELSE [fc EXCEPT ![f] = new, ![g].sup = TRUE]
  /\ UNCHANGED <<clock, arr, men, backs, attached, settled, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

\* SettleAndWake: after hor + Grace, stamps horizon_settlement once (never overwritten).
\* Active forecasts wake their author; superseded forecasts still settle silently (R92).
SettleAndWake(f) ==
  /\ tree /\ Live(f) /\ settled[f] = "none" /\ Deliverable(f)
  /\ \/ clock > fc[f].hor + Grace
     \/ (Variant = "ratchet" /\ clock >= fc[f].hor)
  /\ settled' = [settled EXCEPT ![f] = IF Met(f) THEN "met" ELSE "lapsed"]
  /\ IF ~fc[f].sup
     THEN /\ hwoke' = hwoke \cup {f}
          /\ inbox' = inbox \cup {Rec("wake", Host, fc[f].author, "horizon", None, f, fc[f].hor, quiet)}
          /\ quiet' = Q(quiet + 1)
     ELSE UNCHANGED <<hwoke, inbox, quiet>>
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs>>

Learn(f) ==
  /\ tree /\ Live(f) /\ f \in hwoke /\ settled[f] # "none" /\ \A l \in lessons : l[1] # f
  /\ lessons' = lessons \cup {<<f, settled[f]>>}
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

\* match one source against every eligible, adopted, unsuperseded, unsettled forecast
DoMatch(s) ==
  LET T == {f \in Fid : Elig(s, f) /\ Deliverable(f)} IN
  /\ dlv' = dlv \cup {<<s, f>> : f \in T}
  /\ inbox' = inbox
       \cup {Rec("deliver", Child, fc[f].author, "source", s, f, arr[s], 0)
             : f \in {g \in T : ~GuardL8 \/ fc[g].author # Child}}
       \cup {Rec("wake", Host, fc[f].author, "source", s, f, arr[s], 0) : f \in T}
  /\ quiet' = Q(quiet + Cardinality(T))
  /\ matched' = matched \cup {s}

MatchLive(s) ==
  /\ marked /\ arr[s] # NoTime /\ s \notin held /\ s \notin matched
  /\ DoMatch(s)
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, lessons, held, cursor, marker, boots, canBoot,
                 tree, adoptDone, marked, windowDone, execs, hwoke>>

\* In the ratchet variant a horizon wake re-issues an immediate forecast in the same slot.
Run(r) ==
  /\ Variant = "ratchet" /\ r \in inbox /\ r \notin cursor
  /\ cursor' = cursor \cup {r}
  /\ IF Variant = "ratchet" /\ r.kind = "wake" /\ r.cause = "horizon" /\ Live(r.f)
     THEN /\ fc' = [fc EXCEPT ![r.f] = [author |-> r.to, joins |-> fc[r.f].joins, called |-> clock,
                                         hor |-> clock, sup |-> FALSE, legacy |-> FALSE]]
          /\ settled' = [settled EXCEPT ![r.f] = "none"]
          /\ hwoke' = hwoke \ {r.f}
          /\ dlv' = {p \in dlv : p[2] # r.f}
     ELSE UNCHANGED <<fc, settled, hwoke, dlv>>
  /\ UNCHANGED <<clock, arr, men, backs, attached, matched, held, lessons, inbox, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, quiet>>

Tick ==
  /\ clock < MaxClock /\ clock' = clock + 1 /\ quiet' = Q(0)
  /\ UNCHANGED <<arr, men, backs, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke>>

WriteMarker ==
  /\ ~SteadyState /\ ~marker /\ boots < MaxBoots /\ marker' = TRUE
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

BootCrash ==
  /\ ~SteadyState /\ ~marker /\ boots < MaxBoots
  /\ boots' = boots + 1 /\ canBoot' = FALSE
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor,
                 marker, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

BootPlanned ==
  /\ ~SteadyState /\ marker /\ boots < MaxBoots
  /\ marker' = FALSE /\ boots' = boots + 1 /\ canBoot' = TRUE
  /\ inbox' = IF tree THEN inbox \cup {Rec("wake", Host, d, "boot", None, None, boots + 1, 0) : d \in Desks}
              ELSE inbox
  /\ quiet' = Q(IF tree THEN Cardinality(Desks) ELSE 0)
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons, cursor,
                 tree, adoptDone, marked, windowDone, execs, hwoke>>

\* ---------- bootstrap steps (only while canBoot) ----------
StepTree ==
  /\ canBoot /\ ~tree /\ tree' = TRUE /\ execs' = [execs EXCEPT !.tree = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor,
                 marker, boots, canBoot, adoptDone, marked, windowDone, hwoke, quiet>>
StepAdopt ==
  /\ canBoot /\ tree /\ ~adoptDone /\ adoptDone' = TRUE /\ execs' = [execs EXCEPT !.adopt = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor,
                 marker, boots, canBoot, tree, marked, windowDone, hwoke, quiet>>
StepMark ==
  /\ canBoot /\ tree /\ ~marked /\ (Variant = "early" \/ adoptDone)
  /\ marked' = TRUE /\ execs' = [execs EXCEPT !.mark = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor,
                 marker, boots, canBoot, tree, adoptDone, windowDone, hwoke, quiet>>
StepWin(s) ==
  /\ canBoot /\ marked /\ s \in held /\ s \notin matched
  /\ DoMatch(s)
  /\ execs' = [execs EXCEPT !.win[s] = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, lessons, held, cursor, marker, boots, canBoot,
                 tree, adoptDone, marked, windowDone, hwoke>>
StepDone ==
  /\ canBoot /\ marked /\ adoptDone /\ ~windowDone /\ held \subseteq matched
  /\ windowDone' = TRUE /\ execs' = [execs EXCEPT !.done = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons, inbox, cursor,
                 marker, boots, canBoot, tree, adoptDone, marked, hwoke, quiet>>

Next ==
  \/ \E s \in Src, M \in Fam : Arrive(s, M)
  \/ \E s \in Src, e \in Ev : Attach(s, e)
  \/ \E e, e2 \in Ev, X \in SUBSET Src : Split(e, e2, X)
  \/ \E e1, e2 \in Ev : Merge(e1, e2)
  \/ \E f \in Fid, a \in Desks, J \in Fam, h \in 0..MaxClock, g \in Fid \cup {None} : Call(f, a, J, h, g)
  \/ \E f \in Fid : SettleAndWake(f) \/ Learn(f)
  \/ \E s \in Src : MatchLive(s) \/ StepWin(s)
  \/ \E r \in inbox : Run(r)
  \/ Tick \/ WriteMarker \/ BootCrash \/ BootPlanned
  \/ StepTree \/ StepAdopt \/ StepMark \/ StepDone

Spec == Init /\ [][Next]_vars

\* ---------- properties ----------
TypeOK == /\ clock \in 0..MaxClock /\ boots \in 0..MaxBoots
          /\ attached \subseteq Src /\ matched \subseteq Src /\ held \subseteq Src
          /\ \A f \in Fid : settled[f] \in {"none", "met", "lapsed"}

L2 == /\ \A s \in attached : Cardinality({e \in Ev : <<e, s>> \in backs}) = 1
      /\ \A b \in backs : b[2] \in attached

\* L3: grace-buffered horizon settlement — never both, stable once stamped, lessons match settled verdict
L3_never_both == \A f \in Fid : ~(settled[f] = "met" /\ settled[f] = "lapsed")
L3_settled_implies_live == \A f \in Fid : settled[f] # "none" => Live(f)
L3_settled_stable == [][\A f \in Fid : settled[f] # "none" => settled'[f] = settled[f]]_vars
L3_lesson_matches_verdict == \A l \in lessons : settled[l[1]] = l[2] /\ settled[l[1]] # "none"

\* L4: strict per-source matching (no pre-call source may contribute entity or date)
L4_literal == \A f \in Fid : Met(f) => \E s \in Src : arr[s] > fc[f].called
L4_deliveries == \A p \in dlv : arr[p[1]] > fc[p[2]].called /\ (men[p[1]] \cap fc[p[2]].joins # {})
L4_strict == \A f \in Fid : Met(f) => StrictMet(f)

\* Supersession (R92): once superseded, no new delivery or horizon wake is sent to the old forecast
L_sup_no_new_delivery == [][\A f \in Fid : (Live(f) /\ fc[f].sup) =>
                             ({s \in Src : <<s, f>> \in dlv'} = {s \in Src : <<s, f>> \in dlv})]_vars
L_sup_no_new_hwake == [][\A f \in Fid : (Live(f) /\ fc[f].sup /\ f \notin hwoke) => f \notin hwoke']_vars

\* L6
L6_crash_quiet == [][(boots' # boots /\ ~marker) =>
                      UNCHANGED <<clock, arr, men, backs, attached, fc, settled, dlv, matched, held, lessons,
                                  inbox, cursor, marker, tree, adoptDone, marked, windowDone, execs, hwoke>>]_vars
L6_step_needs_marker == [][(tree' # tree \/ adoptDone' # adoptDone \/ marked' # marked
                            \/ windowDone' # windowDone \/ execs' # execs) => (canBoot /\ boots' = boots)]_vars
L6_once == /\ execs.tree <= 1 /\ execs.adopt <= 1 /\ execs.mark <= 1 /\ execs.done <= 1
           /\ \A s \in Src : execs.win[s] <= 1
L6_order == /\ adoptDone => tree
            /\ marked => adoptDone
            /\ windowDone => marked
            /\ \A s \in Src : execs.win[s] > 0 => marked
L6_canboot_only_after_marker == (canBoot => boots >= 1)

\* L7: horizon wakes require clock > hor + Grace
ValidWake(r) == r.kind = "wake" =>
  CASE r.cause = "source"  -> r.ev <= r.at
    [] r.cause = "horizon" -> r.at > r.ev + Grace
    [] r.cause = "boot"    -> r.n = 0 /\ r.ev >= 1
    [] OTHER               -> FALSE
L7_cause == \A r \in inbox : ValidWake(r)
L7_chain_bound == quiet <= Cardinality(Src) * Cardinality(Fid) + Cardinality(Fid) + Cardinality(Desks)

\* L8
L8 == \A r \in inbox : r.from # r.to

\* bootstrap completeness
L10_window == windowDone => held \subseteq matched
L10_delivered == \A s \in matched : \A f \in Fid : Elig(s, f) => <<s, f>> \in dlv

Sym == Permutations(Src) \cup Permutations(Fid) \cup Permutations(Ev)

\* reachability probes (expected to be VIOLATED to prove non-vacuity)
Probe_met == \A f \in Fid : settled[f] # "met"
Probe_lapsed == \A f \in Fid : settled[f] # "lapsed"
Probe_sup_settled == \A f \in Fid : ~(Live(f) /\ fc[f].sup /\ settled[f] # "none")
Probe_late_attach_after_settle == \A f \in Fid : ~(settled[f] = "lapsed" /\ Met(f))
====
