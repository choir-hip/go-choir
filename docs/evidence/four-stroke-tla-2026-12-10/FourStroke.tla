---- MODULE FourStroke ----
\* Abstract model of MACHINE.md (four-stroke learning engine). Safety only.
\* Variant: "ok" (the machine as written) | "early" (seeded defect a) | "ratchet" (seeded defect b)
\* GuardL8: TRUE = a delivery from a desk to itself writes no inbox record.
EXTENDS Naturals, Integers, FiniteSets, TLC

CONSTANTS Ent, Desks, Parent, Child, Subj, Src, Fid, Ev,
          MaxClock, MaxBoots, Variant, GuardL8, TrackQuiet, Fam, Span, None, Null, Host

VARIABLES clock, arr, men, backs, attached, fc, dlv, matched, held, lessons,
          inbox, cursor, marker, boots, canBoot, tree, adoptDone, marked,
          windowDone, execs, hwoke, quiet

vars == <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons,
          inbox, cursor, marker, boots, canBoot, tree, adoptDone, marked,
          windowDone, execs, hwoke, quiet>>
NoTime == -1
Q(x) == IF TrackQuiet THEN x ELSE 0

\* ---------- derived (operators only, never variables) ----------
SrcOf(e)   == {s \in Src : <<e, s>> \in backs}
EvEnts(e)  == UNION {men[s] : s \in SrcOf(e)}            \* entities: union of mentions
MinOf(S)   == CHOOSE x \in S : \A y \in S : x <= y
MaxOf(S)   == CHOOSE x \in S : \A y \in S : x >= y
EvSpan(e)  == IF SrcOf(e) = {} THEN <<>> ELSE <<MinOf({arr[s] : s \in SrcOf(e)}), MaxOf({arr[s] : s \in SrcOf(e)})>>
Live(f)    == fc[f] # Null
\* literal reading of MACHINE.md s4: event shares an entity (event's union), backed by a post-call source in span
Witness(f, s) == \E e \in Ev : /\ <<e, s>> \in backs
                               /\ arr[s] > fc[f].called
                               /\ arr[s] <= fc[f].hor
                               /\ EvEnts(e) \cap fc[f].joins # {}
Met(f)     == Live(f) /\ \E s \in Src : Witness(f, s)
Past(f)    == Live(f) /\ clock > fc[f].hor
Lapsed(f)  == Past(f) /\ ~Met(f)
\* strict reading: the witnessing source itself mentions a joined entity
SWitness(f, s) == /\ \E e \in Ev : <<e, s>> \in backs
                  /\ arr[s] > fc[f].called /\ arr[s] <= fc[f].hor
                  /\ men[s] \cap fc[f].joins # {}
StrictMet(f) == Live(f) /\ \E s \in Src : SWitness(f, s)
Elig(s, f) == /\ Live(f) /\ ~fc[f].sup
              /\ arr[s] > fc[f].called /\ arr[s] <= fc[f].hor
              /\ men[s] \cap fc[f].joins # {}
Deliverable(f) == ~fc[f].legacy \/ adoptDone    \* a not-yet-adopted story has no tree row

\* ---------- records ----------
Rec(kind, from, to, cause, s, f, ev, n) ==
  [kind |-> kind, from |-> from, to |-> to, cause |-> cause, s |-> s, f |-> f,
   at |-> clock, ev |-> ev, n |-> n]

Init ==
  /\ clock = 0 /\ arr = [x \in Src |-> NoTime] /\ men = [x \in Src |-> {}]
  /\ backs = {} /\ attached = {} /\ fc = [f \in Fid |-> Null]
  /\ dlv = {} /\ matched = {} /\ held = {} /\ lessons = {}
  /\ inbox = {} /\ cursor = {} /\ marker = FALSE /\ boots = 0 /\ canBoot = FALSE
  /\ tree = FALSE /\ adoptDone = FALSE /\ marked = FALSE /\ windowDone = FALSE
  /\ execs = [tree |-> 0, adopt |-> 0, mark |-> 0, done |-> 0, win |-> [x \in Src |-> 0]]
  /\ hwoke = {} /\ quiet = 0

\* ---------- instructions ----------
Arrive(s, M) ==
  /\ arr[s] = NoTime /\ M \in Fam
  /\ arr' = [arr EXCEPT ![s] = clock] /\ men' = [men EXCEPT ![s] = M]
  /\ held' = IF marked THEN held ELSE held \cup {s}
  /\ quiet' = Q(0)
  /\ UNCHANGED <<clock, backs, attached, fc, dlv, matched, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke>>

Attach(s, e) ==
  /\ tree /\ arr[s] # NoTime /\ s \notin attached
  /\ backs' = backs \cup {<<e, s>>} /\ attached' = attached \cup {s}
  /\ UNCHANGED <<clock, arr, men, fc, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

Split(e, e2, X) ==
  /\ tree /\ e # e2 /\ SrcOf(e2) = {}
  /\ X \subseteq SrcOf(e) /\ X # {} /\ X # SrcOf(e)
  /\ backs' = (backs \ {<<e, x>> : x \in X}) \cup {<<e2, x>> : x \in X}
  /\ UNCHANGED <<clock, arr, men, attached, fc, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

Merge(e1, e2) ==
  /\ tree /\ e1 # e2 /\ SrcOf(e1) # {} /\ SrcOf(e2) # {}
  /\ backs' = (backs \ {<<e1, x>> : x \in SrcOf(e1)}) \cup {<<e2, x>> : x \in SrcOf(e1)}
  /\ UNCHANGED <<clock, arr, men, attached, fc, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

\* call: a forecast; g (or None) is one of the author's own earlier forecasts it supersedes
Call(f, a, J, h, g) ==
  /\ fc[f] = Null /\ a \in Desks /\ J \in Fam /\ h \in clock..(IF clock + Span > MaxClock THEN MaxClock ELSE clock + Span)
  /\ g = None \/ (g \in Fid /\ Live(g) /\ fc[g].author = a /\ ~fc[g].sup)
  /\ LET new == [author |-> a, joins |-> J, called |-> clock, hor |-> h, sup |-> FALSE,
                 legacy |-> ~tree]
     IN fc' = IF g = None THEN [fc EXCEPT ![f] = new]
              ELSE [fc EXCEPT ![f] = new, ![g].sup = TRUE]
  /\ UNCHANGED <<clock, arr, men, backs, attached, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

Learn(f) ==
  /\ tree /\ Live(f) /\ f \in hwoke /\ \A l \in lessons : l[1] # f
  /\ lessons' = lessons \cup {<<f, IF Met(f) THEN "met" ELSE "lapsed">>}
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

\* match one source against every forecast; delivery + wake to each eligible, adopted holder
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
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, lessons, held, cursor, marker, boots, canBoot,
                 tree, adoptDone, marked, windowDone, execs, hwoke>>

HorizonWake(f) ==
  /\ tree /\ Live(f) /\ ~fc[f].sup /\ f \notin hwoke /\ Deliverable(f)
  /\ \/ clock > fc[f].hor
     \/ (Variant = "ratchet" /\ clock >= fc[f].hor)
  /\ hwoke' = hwoke \cup {f}
  /\ inbox' = inbox \cup {Rec("wake", Host, fc[f].author, "horizon", None, f, fc[f].hor, quiet)}
  /\ quiet' = Q(quiet + 1)
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs>>

\* a desk consumes a record (cursor). In the ratchet variant a horizon wake issues a new forecast
\* with an immediate horizon in the same slot.
Run(r) ==
  /\ Variant = "ratchet" /\ r \in inbox /\ r \notin cursor
  /\ cursor' = cursor \cup {r}
  /\ IF Variant = "ratchet" /\ r.kind = "wake" /\ r.cause = "horizon" /\ Live(r.f)
     THEN /\ fc' = [fc EXCEPT ![r.f] = [author |-> r.to, joins |-> fc[r.f].joins, called |-> clock,
                                         hor |-> clock, sup |-> FALSE, legacy |-> FALSE]]
          /\ hwoke' = hwoke \ {r.f}
          /\ dlv' = {p \in dlv : p[2] # r.f}
     ELSE UNCHANGED <<fc, hwoke, dlv>>
  /\ UNCHANGED <<clock, arr, men, backs, attached, matched, held, lessons, inbox, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, quiet>>

Tick ==
  /\ clock < MaxClock /\ clock' = clock + 1 /\ quiet' = Q(0)
  /\ UNCHANGED <<arr, men, backs, attached, fc, dlv, matched, held, lessons, inbox, cursor, marker,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke>>

WriteMarker ==
  /\ ~marker /\ boots < MaxBoots /\ marker' = TRUE
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, inbox, cursor,
                 boots, canBoot, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

BootCrash ==                      \* no marker: runs no instruction; only the boot counter moves
  /\ ~marker /\ boots < MaxBoots
  /\ boots' = boots + 1 /\ canBoot' = FALSE
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, inbox, cursor,
                 marker, tree, adoptDone, marked, windowDone, execs, hwoke, quiet>>

BootPlanned ==                    \* consumes the marker; permits one bootstrap run; wakes the desks
  /\ marker /\ boots < MaxBoots
  /\ marker' = FALSE /\ boots' = boots + 1 /\ canBoot' = TRUE
  /\ inbox' = IF tree THEN inbox \cup {Rec("wake", Host, d, "boot", None, None, boots + 1, 0) : d \in Desks}
              ELSE inbox
  /\ quiet' = Q(IF tree THEN Cardinality(Desks) ELSE 0)
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, cursor,
                 tree, adoptDone, marked, windowDone, execs, hwoke>>

\* ---------- bootstrap steps (only while canBoot) ----------
StepTree ==
  /\ canBoot /\ ~tree /\ tree' = TRUE /\ execs' = [execs EXCEPT !.tree = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, inbox, cursor,
                 marker, boots, canBoot, adoptDone, marked, windowDone, hwoke, quiet>>
StepAdopt ==
  /\ canBoot /\ tree /\ ~adoptDone /\ adoptDone' = TRUE /\ execs' = [execs EXCEPT !.adopt = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, inbox, cursor,
                 marker, boots, canBoot, tree, marked, windowDone, hwoke, quiet>>
StepMark ==
  /\ canBoot /\ tree /\ ~marked /\ (Variant = "early" \/ adoptDone)
  /\ marked' = TRUE /\ execs' = [execs EXCEPT !.mark = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, inbox, cursor,
                 marker, boots, canBoot, tree, adoptDone, windowDone, hwoke, quiet>>
StepWin(s) ==
  /\ canBoot /\ marked /\ s \in held /\ s \notin matched
  /\ DoMatch(s)
  /\ execs' = [execs EXCEPT !.win[s] = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, lessons, held, cursor, marker, boots, canBoot,
                 tree, adoptDone, marked, windowDone, hwoke>>
StepDone ==
  /\ canBoot /\ marked /\ adoptDone /\ ~windowDone /\ held \subseteq matched
  /\ windowDone' = TRUE /\ execs' = [execs EXCEPT !.done = @ + 1]
  /\ UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons, inbox, cursor,
                 marker, boots, canBoot, tree, adoptDone, marked, hwoke, quiet>>

Next ==
  \/ \E s \in Src, M \in Fam : Arrive(s, M)
  \/ \E s \in Src, e \in Ev : Attach(s, e)
  \/ \E e, e2 \in Ev, X \in SUBSET Src : Split(e, e2, X)
  \/ \E e1, e2 \in Ev : Merge(e1, e2)
  \/ \E f \in Fid, a \in Desks, J \in Fam, h \in 0..MaxClock, g \in Fid \cup {None} : Call(f, a, J, h, g)
  \/ \E f \in Fid : Learn(f) \/ HorizonWake(f)
  \/ \E s \in Src : MatchLive(s) \/ StepWin(s)
  \/ \E r \in inbox : Run(r)
  \/ Tick \/ WriteMarker \/ BootCrash \/ BootPlanned
  \/ StepTree \/ StepAdopt \/ StepMark \/ StepDone

Spec == Init /\ [][Next]_vars

\* ---------- properties ----------
TypeOK == /\ clock \in 0..MaxClock /\ boots \in 0..MaxBoots
          /\ attached \subseteq Src /\ matched \subseteq Src /\ held \subseteq Src

L2 == /\ \A s \in attached : Cardinality({e \in Ev : <<e, s>> \in backs}) = 1
      /\ \A b \in backs : b[2] \in attached
L3_never_both == \A f \in Fid : ~(Met(f) /\ Lapsed(f))
L3_never_neither == \A f \in Fid : (Live(f) /\ clock > fc[f].hor) => (Met(f) \/ Lapsed(f))
\* stronger, the useful reading: once the horizon has passed the verdict never changes
L3_verdict_stable == [][\A f \in Fid : (Live(f) /\ ~fc[f].sup /\ clock > fc[f].hor /\ fc'[f] = fc[f])
                          => (Met(f) <=> Met(f)')]_vars
\* a post-call source is needed to meet (literal)
L4_literal == \A f \in Fid : Met(f) => \E s \in Src : arr[s] > fc[f].called
L4_deliveries == \A p \in dlv : arr[p[1]] > fc[p[2]].called
\* strict: the source that meets must itself mention a joined entity
L4_strict == \A f \in Fid : Met(f) => StrictMet(f)

\* L6
L6_crash_quiet == [][(boots' # boots /\ ~marker) =>
                      UNCHANGED <<clock, arr, men, backs, attached, fc, dlv, matched, held, lessons,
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

\* L7
ValidWake(r) == r.kind = "wake" =>
  CASE r.cause = "source"  -> r.ev <= r.at     \* source arrival after the call is enforced by Elig; see L4_deliveries
    [] r.cause = "horizon" -> r.at > r.ev      \* the horizon has strictly passed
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
\* reachability probes (expected to be VIOLATED: they show the scenario is reachable)
Probe_met == \A f \in Fid : ~Met(f)
Probe_lapsed == \A f \in Fid : ~Lapsed(f)
Probe_strictgap == \A f \in Fid : ~(Met(f) /\ ~StrictMet(f))
Probe_crashmid == ~(tree /\ ~adoptDone /\ boots >= 2 /\ ~canBoot)
Probe_windowDone == ~(windowDone /\ held # {} /\ dlv # {})
Probe_resumeAfterCrash == ~(execs.done = 1 /\ execs.tree = 1 /\ boots = 3 /\ execs.adopt = 1 /\ canBoot /\ held # {})
Probe_wakeverdict == ~(\E f \in Fid : Lapsed(f) /\ f \in hwoke)
====
