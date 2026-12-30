--------------------------- MODULE Interpreter ---------------------------
EXTENDS Naturals
\* A family of valid v1 graphs. 1 supplies a bit, 2 branches on that
\* bit, 3 terminates. 0 means finished. The exit on exhaustion survives.
VARIABLES cfg, pc, visits, bit, steps, path
vars == <<cfg, pc, visits, bit, steps, path>>
Init ==
  /\ cfg \in ((1..2) \X (1..6) \X (1..3) \X (1..3) \X (2..3))
  /\ pc = 1 /\ visits = <<0,0,0>> /\ bit = 0 /\ steps = 0 /\ path = 1
limit == cfg[1]
budget == cfg[2]
Stopped == pc = 0 \/ steps = budget
Exhausted == pc = 1 /\ visits[1] = limit
Advance ==
  /\ ~Stopped
  /\ UNCHANGED cfg
  /\ steps' = steps + 1
  /\ IF Exhausted
     THEN /\ pc' = cfg[5] /\ UNCHANGED <<bit, visits>>
     ELSE /\ visits' = [visits EXCEPT ![pc] = @ + 1]
          /\ CASE pc = 1 -> /\ bit' \in 0..1 /\ pc' = cfg[3 + bit']
               [] pc = 2 -> /\ UNCHANGED bit /\ pc' = IF bit = 1 \/ cfg[5] = 2 THEN 3 ELSE 1
               [] pc = 3 -> /\ UNCHANGED bit /\ pc' = 0
  /\ path' = 2 * path + bit'
Next == Advance \/ (Stopped /\ UNCHANGED vars)
Spec == Init /\ [][Next]_vars /\ WF_vars(Advance)
Bounds == /\ visits[1] <= limit /\ steps <= budget
          /\ visits[1] + visits[2] + visits[3] <= steps
          /\ (pc = 0) = (visits[3] = 1)
ExhaustionPreservesInput == [][(Exhausted /\ ~Stopped) =>
    (pc' = cfg[5] /\ bit' = bit /\ visits' = visits)]_vars
Terminates == <>Stopped
=============================================================================
