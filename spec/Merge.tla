------------------------------- MODULE Merge -------------------------------
EXTENDS Naturals
CONSTANT Atomic
VARIABLES plan, verdict, green, merged
vars == <<plan, verdict, green, merged>>
Init == plan = 7 /\ verdict = 0 /\ green = 0 /\ merged = 0
Approve == verdict # plan /\ verdict' = plan /\ UNCHANGED <<plan, green, merged>>
Publish == verdict = plan /\ green # plan /\ green' = plan /\ UNCHANGED <<plan, verdict, merged>>
Edit == plan = 7 /\ plan' = 8 /\ UNCHANGED <<verdict, green, merged>>
Withdraw == green # 0 /\ green # plan /\ green' = 0 /\ UNCHANGED <<plan, verdict, merged>>
Forge == green # 0 /\ (~Atomic \/ green = plan) /\ merged' = green /\ UNCHANGED <<plan, verdict, green>>
Move == merged = 0 /\ (Approve \/ Publish \/ Edit \/ Withdraw \/ Forge)
Next == Move \/ (merged # 0 /\ UNCHANGED vars)
Spec == Init /\ [][Next]_vars /\ WF_vars(Move)
Fresh == merged = 0 \/ merged = plan
Progress == <>(merged # 0)
=============================================================================
