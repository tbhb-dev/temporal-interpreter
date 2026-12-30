----------------------------- MODULE Lifecycle -----------------------------
EXTENDS Naturals, FiniteSets
\* One head, two candidates, two required jobs. A generation change
\* retires results. The maker lease survives a transient worker failure.
VARIABLES generation, owners, reviewer, jobs, retries, down, phase
vars == <<generation, owners, reviewer, jobs, retries, down, phase>>
Agents == {1,2}
Tasks == {"ci","review"}
Empty == [t \in Tasks |-> 0]
Reset == owners = {} /\ reviewer = 0 /\ jobs = Empty /\ retries = Empty
Init == generation = 1 /\ Reset /\ down = FALSE /\ phase = "open"
Claim == /\ owners = {} /\ \E a \in Agents : owners' = owners \cup {a}
         /\ UNCHANGED <<generation, reviewer, jobs, retries, down, phase>>
Finish(t,g,a) ==
    /\ owners # {} /\ jobs[t] = 0
    /\ IF g = generation /\ (t = "ci" \/ a \notin owners)
       THEN /\ jobs' = [jobs EXCEPT ![t] = g]
            /\ reviewer' = IF t = "review" THEN a ELSE reviewer
       ELSE UNCHANGED <<jobs, reviewer>>
    /\ UNCHANGED <<generation, owners, retries, down, phase>>
Retry(t) == /\ owners # {} /\ jobs[t] = 0 /\ retries[t] < 2
            /\ retries' = [retries EXCEPT ![t] = @ + 1]
            /\ UNCHANGED <<generation, owners, reviewer, jobs, down, phase>>
Push == /\ generation = 1 /\ generation' = 2 /\ owners' = {} /\ reviewer' = 0 /\ jobs' = Empty /\ retries' = Empty /\ UNCHANGED <<down, phase>>
Join == /\ \A t \in Tasks : jobs[t] = generation
        /\ phase' = "merged"
        /\ UNCHANGED <<generation, owners, reviewer, jobs, retries, down>>
Cancel == /\ phase' = "canceled"
          /\ UNCHANGED <<generation, owners, reviewer, jobs, retries, down>>
Toggle == /\ down' = ~down
          /\ UNCHANGED <<generation, owners, reviewer, jobs, retries, phase>>
Work == /\ phase = "open" /\ ~down
        /\ (Claim \/ Join \/ Push \/ Cancel \/ (\E t \in Tasks : Retry(t))
            \/ (\E t \in Tasks, g \in 1..generation, a \in Agents : Finish(t,g,a)))
Next == Work \/ (phase = "open" /\ Toggle) \/ (phase # "open" /\ UNCHANGED vars)
Spec == Init /\ [][Next]_vars /\ SF_vars(Work) /\ WF_vars(Toggle)
Safe == /\ Cardinality(owners) <= 1 /\ reviewer \notin owners
        /\ \A t \in Tasks : jobs[t] \in {0,generation} /\ retries[t] <= 2
        /\ (phase = "merged" => (\A t \in Tasks : jobs[t] = generation))
Closed == [][phase # "open" => UNCHANGED vars]_vars
Progress == <>(phase # "open")
=============================================================================
