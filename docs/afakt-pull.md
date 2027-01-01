# What afakt changes about the pull experiment

Design review of [afakt's work management workflows][overview] at `8eefaaed0a`, 2026-12-30. The workflow pages are drafts. The [settled points][settled] include afakt owning its domain records and their version history, and callers creating agents while afakt manages their launches. The rest of this note compares proposals. It does not change afakt or the running interpreter.

**Working hypothesis.** Keep one owner per pull. Separate the lifetime of an invocation from the validity of its evidence. The independently proposed lifetime is a useful place to start. The tests below exercise selected contracts in fixtures. [Proposal 02](asynchronous-events.md) tests whether a retired invocation can resume a newer one in a small model with pre-correlated events. It does not establish which facts the new invocation may use or which delivery model works better.

## The counterexample to a single generation check

Suppose commit A passed CI and a reviewer approved it against plan 7. The pull enters the queue. The plan changes to version 8 without changing a byte of code.

| Question | Decision |
| --- | --- |
| Can a late reply to the plan 7 review complete the new review? | No. Preserve the verdict on its original record |
| Is CI for A still relevant? | Re-read the current required checks for that commit. A still-applicable result can count |
| Can the old approval keep the pull mergeable? | No. Withdraw the passing check, leave the queue and obtain a new verdict against the current inputs |
| What if the forge already merged it? | Compare what merged with the conditions at merge time. Record missing evidence, notify the operator and review the merged head if needed |

The [review model][reviews] ties a check to a commit and a pull verdict to the head plus the versions of the items and plan. A [blocker closing without merging][pulls] can also require another review of the same head. A queue's test commit can differ from the pull's head.

Keep the generation check for command replies. Give a new invocation an empty history scope as proposed in [the binding rules](types-and-dataflow.md). Let an activity read a fresh, typed snapshot containing the evidence the domain still considers valid. That lets the new invocation use A's CI result without making the previous graph's output slots visible. A snapshot should explain which record versions justified each decision.

The reverse case matters too. After a push A → B → A, afakt can refer to the original head record again. A new occurrence still needs a fresh invocation identity. The spike should test reuse of individual facts explicitly and never let an old pending decision resolve a new wait.

## The host contract to try next

afakt's [common rules][rules] and [pull activities][activities] suggest a second way to drive the same interpreter.

| Current experiment | Proposed record-driven experiment |
| --- | --- |
| A signal contains a correlated fact | The integration updates records. A payload-free `wake` says to look again |
| The reducer stores green and approved flags | An activity reads a consistent snapshot before each move. A failed read permits no move |
| The test starts with an assigned generation | The owner compares observed versions, retires obsolete commands and preserves unrelated evidence |
| A simulated service checks and merges atomically | A trusted service publishes or withdraws eligibility. The forge can merge independently |

A wake can arrive while a read or an agent is outstanding. Coalesce wakes into a pending reread. If one arrives during a read, reconcile again before issuing new work from that snapshot. A wake can also be delayed, so recheck the versions at the effect boundary. Never interpret a read error as an empty list of blockers. afakt proposes a periodic sweep and a wake that starts a missing workflow. A restarted owner recovers open work by record ID instead of issuing a duplicate.

There is a distinction between afakt's [pull model][pulls], which describes asking the forge to merge an expected head, and its [workflow design][merges], which enables automatic merge and controls a required check. Test the latter first. It exposes a race the atomic service in Proposal 02 cannot represent. A local decision to withdraw a check does not prove the forge has received it. [Pull faults][faults] describe the operator-visible consequences.

## Routing individual pull events

In [Studio](http://127.0.0.1:5173/) choose **Pull events · v2**, pick an **Event fixture** and try **Verify** or **Run**. The [graph](../examples/pull-events.json) consumes one [normalized observation](../examples/pull-event-inputs.json) per pass. The entry is an ordinary first-match branch over a tagged union. A `case` narrows the type before CEL evaluates the guard and the edge builds its destination input.

| Try | Path | Evidence at the destination |
| --- | --- | --- |
| Failed job | pullEvent → fix → startFix | `FailedCI` with the job |
| Changes requested | pullEvent → fix → startFix | `ChangesRequested` with the review |
| Review during fix or Job during fix | pullEvent → fix → attachEvidence | Same typed reason, repair already open |
| Late CI or Late review | pullEvent → archiveStale | Original evidence for A when the current head is B |
| Advisory failure, Green job, Approved or Sync | pullEvent → reconcile | Reassess the remaining requirements |

The [routing test](../internal/ir/decision_test.go) covers all twelve inputs. A manual run stops at the proposed action. The fixture supplies `head`, `required` and `repairOpen`. Only the host’s bundled subscription can reserve work.

## Dispatching a pull wake

The [entry node](../examples/pull-events.json) declares `"subscribe":"github.pull.wake"`. The compiler accepts a literal subject on a top-level branch entry. The server activates only this approved subject from the bundled graph. A saved revision or browser edit never installs a subscriber. The same typed branch works for a manual fixture and for a long-lived owner.

1. The [separate listener](../cmd/server/webhook.go) verifies the signature. [Normalization](../internal/pull/event.go) retains the installation ID, repository ID, pull number when present, event identity and routing evidence. The service stores a digest and normalized fields before returning 202. A replay with the same delivery ID and different bytes gets 409.
2. A [server dispatcher](../cmd/server/pulls.go) requests read-only pull access for the test repo. It reads current state on open, synchronize, close, reopen and [review](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request_review) submission or dismissal. For a [completed job](https://docs.github.com/en/webhooks/webhook-events-and-payloads#workflow_job), GitHub supplies the [pulls associated with the commit](https://docs.github.com/en/rest/commits/commits#list-pull-requests-associated-with-a-commit). A single job can affect several pulls. Exact job names in `PULL_REQUIRED_JOBS` count as required. The default is `slugify`. Failure means the job conclusion was `failure`. A failed lookup stays pending for retry.
3. A [transaction](../internal/pull/inbox.go) pins the first graph revision, records the current head and closed flag, retires obsolete reservations and appends one observation per pull. A repeated job or review ID cannot create another reason. Commit precedes NATS publication. The message contains the owner ID only.
4. The subscriber rechecks pending work before [Signal-with-Start](https://docs.temporal.io/design-patterns/signal-with-start) on `pull-<repository-id>-<number>`. A five-second database sweep recovers a crash between commit and publish, a lost notification or an ambiguous signal acknowledgment. The applicable tables are in [migration 004](../migrations/004_pulls.sql).
5. The [Temporal owner](../internal/runtime/pull.go) drains coalesced signals and reads the next unprocessed observation. Each pass starts with fresh slots and the durable trace offset. The interpreter evaluates only branch and end nodes in this graph. A transaction locks the owner, checks generation and trace position, then saves the trace, disposition and repair reservation together. A superseded pass cannot spend the repair budget. The owner sleeps when caught up, exits on confirmed closure and continues as new after 40 iterations.
6. A stable repair ID identifies the Temporal child. The child prepares a fixture request, including the initial typed reason. Additional evidence attaches to the same reservation even after preparation. The first two affected generations can reserve one repair each. The next records `budgetExhausted` and opens an operator Question in the same transaction. A new generation withdraws an unanswered Question. This is a spike policy. Studio shows the head, generation, reservations, recent dispositions and both reasons under one repair ID.

**Coalesce wakes, preserve events.** The signal carries no review or job data. Draining repeated signals is safe because the inbox stores each observation. The decision to spend a repair attempt is durable even if the worker disappears before scheduling the child. A second event can never grant itself another paid model turn.

### Reproduce the failure experiment

Run `PULL_INTEGRATION=1 go test -race -count=1 -run TestPullPipeline ./cmd/server` with Compose running. The [test](../cmd/server/pulls_test.go) uses an isolated schema, NATS subject and Temporal task queue. It signs HTTP requests with a test secret and replaces GitHub reads with controlled snapshots. It sends a job failure and a change request concurrently, duplicates both, suppresses the first notification, replaces the worker, advances the head, tries an old result, exhausts the repair budget and closes the PR. No App, agent or tunnel is needed.

### One local repair

Only use this for the test branch that lacks `slugify.mjs` and `slugify.test.mjs`. Check out its exact commit in a separate clone. Set `TEST_REPO` to that clone. Run the following once from the interpreter root with the prepared repair ID and full head SHA from the run detail.

```sh
.bin/flow propose-slugify "$REPAIR_ID" "$HEAD_SHA" --codex-acp
```

This explicitly spends a Codex turn using the operator's local login. The [CLI path](../internal/runtime/propose.go) checks the local HEAD and claims a current prepared reservation with failed slugify evidence before starting ACP. It supplies the bounded evidence and host tests, saves `.local/<repair-id>.patch` and applies the patch to a disposable worktree for sandboxed Node checks. It never pushes. An interrupted or ambiguous turn stays claimed for operator investigation. A passing patch still needs a fresh head and policy check before any future publication.

### Reviewed delivery

This experiment is scoped to issue #1 in the test repository. It requires a failing, open draft on `agent/slugify-repair` with a single commit on top of the current `main`, missing both module and tests. The live experiment already repaired that branch. Do not rerun against the green replacement PR. For a fresh reproduction, use a separate clone at the exact failing head, local Git signing and the three ACP logins. The last flag authorizes paid work **and a real push**.

```sh
TEST_REPO=/path/to/test-clone .bin/flow finish-slugify "$REPAIR_ID" "$HEAD_SHA" --review-and-push
```

The [delivery child](../internal/runtime/delivery.go) separates two budgets. A pull can reserve repairs on two generations. An explicit operator grant covers a single reservation and at most two candidates on that head. Each candidate gets one Codex turn. Failed tests skip review. A passing candidate gets one Claude review and one agy review in parallel. A request for changes feeds the findings into the next candidate. Both seats vote again from scratch. Two unsuccessful rounds, a missing verdict or an ambiguous external write stop at a Question. No graph, webhook or Question answer can grant more spending or authorize a merge.

1. The [local CLI](../cmd/flow/finish.go) checks the draft, repository, base, head and required failing job. It claims the reservation and polls a repair-specific Temporal activity queue. The regular worker runs the owner and child without the CLI's publication capability. Keep the CLI running until it reports the outcome.
2. The owner drains inbox observations before launching the child. Its selector receives both wakes and the child result. The child uses one Temporal attempt per external operation. Each builder and reviewer must claim its own slot in PostgreSQL. A lost response cannot buy a duplicate turn. This assumes a trusted local Temporal deployment and database.
3. The factory can add only the module and the host test file. A detached checkout creates a commit with normal hooks. The host verifies its parent and tree and runs the ten tests against the same patch in a fresh sandbox. Both reviewers receive the **entire PR diff** from the pinned base, the issue and test output. Each review recomputes the digest. The CLI keeps the source in Git under `refs/repairs/<repair-id>/<round>`. Temporal and Studio get the commit, digest, tests and votes.
4. The publisher rechecks the draft and the current reservation, reads the recorded votes, verifies the Git diff and parent and uses a lease on the named branch. The commit is recorded before the push. A signed completed job for that commit on the current open pull can confirm CI even if its webhook beats the push acknowledgment. A canceled, skipped or stale job cannot confirm success. The first success or failure receipt is historical evidence. Always recheck live checks, attempts and the exact head before merge.
5. A changed head fences later work. No database lock covers a forge write. A concurrent close or intent change can race a push even with a Git lease. There is no rollback promise. An ambiguous result needs a remote lookup before any recovery. The CLI never marks a PR ready or merges it.

Run `PULL_INTEGRATION=1 go test -race -count=1 -run 'TestDelivery|TestPullPipeline' ./cmd/server ./internal/runtime` with Compose running. This includes the virtual-clock child tests, PostgreSQL claim checks and signed inbox experiment. It spends no provider turns and performs no GitHub writes.

### Limits

This checks the current PR snapshot when processing an observed delivery. It does not poll for webhooks that never arrived. A successful empty commit association currently produces no inbox entry. Job names are a local allowlist, independent of GitHub branch protection. The observed generation changes on head or open-state changes. An unseen intermediate commit, A → B → A, superseded job attempts, dismissed review evidence and plan versions need stronger correlation. The fixture child completes quickly and the owner waits for it. The delivery child runs concurrently with inbox processing. Missed activity completions require operator reconciliation. The PR trace lives in PostgreSQL and has no RustFS object per step.

### Invalidate first and share the read

Run `go test -race -count=3 -v ./internal/runtime -run '^TestPullDebounce$'`. The [replay](../internal/runtime/pull_debounce_test.go) takes the order, pull numbers, head SHAs and job outcomes from the five stored observations of the [public repair trial](experiments.md#public-webhook-round-trip). Pull 2 opened and failed slugify. Pull 3 opened and passed it. Pull 2 then closed. The numbers identify distinct owners even though the repair connects the two histories.

Replay through simhub, the GitHub Go client, the observation parser and the pull graph. Assign ticks 0, 1, 5, 6 and 7. Invalidate the affected view on delivery. Share a pull read after two quiet ticks per owner, keeping the ordered observations. Compare delaying invalidation too, keeping only the last event, and dropping the close. Count ticks 7 through 12 inclusive where the caller can still use an open view of closed pull 2.

| Schedule | Pull reads | Stale ticks | Outcome |
| --- | ---: | ---: | --- |
| Immediate reads | 5 | 0 | All five routes |
| Immediate invalidation and delayed read | 3 | 0 | Same five routes |
| Delay both | 3 | 2 | Same routes, open view exposed until tick 9 |
| Keep only the last event | 3 | 0 | Lost both refreshHead routes |
| Miss close | 2 | 6 | Still open at end of test |
| Miss close, sweep both at tick 10 | 4 | 3 | View closed |
| Same sweep on frozen reads, sync and sweep again at 12 | 6 | 5 | Only second sweep saw closure |

The full routes were refreshHead, startFix and confirmClosure for pull 2 and refreshHead and reconcile for pull 3. A sweep refreshed the view. It did not fabricate a missing close delivery. A real owner must act on the observed closed state to retire work.

**Limits.** This is a replay of recorded facts. The schedule, installation and delivery IDs are synthetic. Job associations were already known. Counts exclude association work. No live forge request, repair or webhook registration runs in the test. A delayed read here sees a quiet window.

### A busy owner and two outstanding reads

[Run the two clocked comparisons](../internal/runtime/pull_overlap_test.go) with `go test -race -count=3 -v ./internal/runtime -run '^Test(BusyPull|OverlappingPullReads)$'`.

Give one pull a delivery every tick from 0 to 11. Open A at 0 and push B at 4. Fill the remaining slots with distinct job successes or replay the latest head notification. Each accepted delivery invalidates the whole view. Wait two quiet ticks and optionally cap the wait at three ticks from the first pending delivery. Apply each GET two ticks after starting it. Process a simultaneous delivery first.

| Input and rule | GETs | Discarded | First usable B |
| --- | ---: | ---: | ---: |
| Distinct, quiet only | 1 | 0 | 15 |
| Distinct, capped | 3 | 2 | 13 |
| Distinct, capped and filter repeats | 3 | 2 | 13 |
| Replayed, capped | 3 | 2 | 13 |
| Replayed, capped and filter repeats | 2 | 1 | 8 |

The cap scheduled reads at 3, 7 and 11. Only the last survived. It bounds the wait to start a read, with no guarantee of a usable result under sustained invalidations. In the filtered replay the response due at 4 lost to the push, then the read at 6 survived. The filter assumes stable observation keys and that the original delivery has already been recorded.

For the overlap test, issue GET 1 and GET 2 before a push. Serve one before the push and one after. Deliver response 2 first. The two reads begin in the same local epoch.

| Order at the forge | Push notification | Last response wins | Highest request number wins |
| --- | --- | --- | --- |
| 1 then 2 | Lost | A | B |
| 2 then 1 | Lost | B | A |
| Either | Received before replies | Both discarded | Both discarded |

Each quiet follow-up GET saw B. A local sequence orders requests, while the forge can process them in either order. If the replies disagree, a fresh read can resolve this fixture. The trial assumes current reads at service time. A frozen replica could keep returning A. These are staged HTTP responses with a test clock, no real network timing, job association work or authorization decisions.

## Six workflows, different lifetimes

| Workflow | What the interpreter needs to preserve |
| --- | --- |
| [Work item][item] | A changed criterion triggers a new review while existing builds may finish. A new [plan][plans] can retain completed entries by stable ID |
| [Goal][goal] | Children have independent owners. The set can change while waiting. A descendant change can invalidate sign-off without canceling the children |
| [Build][build] | One build attempt ends independently of the pull. A fix can answer findings without a commit. The next review can judge the same head |
| [Pull][pull] | The stable ID uses the internal pull record. A reopened pull or a release waiting for renewed approval can start a new run under that ID |
| [Review][review] | Withdraw a stale review immediately and let its agent finish for the record. Closing the pull calls for cancellation instead |
| [Question][question] | A person may replace an answer. Wake the affected work again. The question alone does not decide which work must stop |

The draft uses Temporal children for builds and reviews started by another workflow. That is compatible with keeping a graph attempt inside its owner. An independently addressable review has a reason to be a child. A loop iteration usually does not.

Two boundaries deserve separate tests. The [maker][maker] can persist across fixes while the [reviewer][reviewer] must be independent of the makers of this version. And a third request for a fix can trigger a question even across new graph attempts. Keep the maker ID, eligibility and escalation counts in domain records. A node's visit limit still bounds local traversal. It cannot replace those records.

## How to compare the designs

Run the same simulated pull through two adapters. One receives typed facts and folds them into workflow state. The other receives a bare wake and reads current records. Feed both the same source changes, permissions, clock, failure schedule and independently moving forge. Start with the same evidence rules and mutation service. Changing the merge mechanism only for one adapter would make the result hard to interpret.

Measure stale authorizations, missed withdrawals, duplicate launches, unnecessary CI reruns, reads per change and time to converge after recovery. Inspect the decisions and effects, since both approaches can end in the same state after making different mistakes.

- If a missing intermediate notification leaves the typed workflow permanently behind, test reconciliation on recovery and compare its cost.
- If coalescing wakes loses a transition that matters, such as A → B → A, test whether the records retain enough version history to recover it. Count the extra reads.
- If either design accepts a stale approval or starts a duplicate fix, keep the failing trace. A faster recovery does not excuse that error.
- If both converge safely, prefer the simpler ownership model at the observed workload. Keep the interpreter independent of either adapter until the evidence warrants a dependency.

## First comparison scenario

1. Seed the source with A, plan 7, passing CI, an approved review and an open queue entry. Hold a plan 7 observation in flight, edit the plan and deliver two notifications of the change.
2. Return the stale observation, then make the source unavailable. Verify no fresh authorization or duplicate launch occurs. Restore access and verify one new review for plan 8, no duplicate CI work and no reuse of the old decision.
3. Deliver the old verdict during the new review. Keep it in the audit history. Restart the owner and find the same open review by ID.
4. Run both outcomes of withdrawal. With confirmation first, observe an unqueued pull awaiting review. With the forge merge first, run `CompareMerge`, record the missing approval and enter `ReviewingMerged`. A blocking finding opens one defect even after retry.

### When the plan changes under a queued pull

[Run the comparison](../cmd/server/plan_change_test.go) with local Compose up.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestPlanChange$'
```

The typed adapter takes the maximum trusted plan version. The wake adapter invalidates any observation started before its latest wake. Both read the same PostgreSQL records. Both use the same eligibility query when proposing authorization. Each row ran with each adapter and repeated three times.

| Plan 8 deliveries | First to consume the queue entry | Stale proposals / accepted per run | Recovery | Defects |
| --- | --- | --- | --- | --- |
| Two | Withdrawal | 0 / 0 | AwaitingReview | 0 |
| Two | Merge | 0 / 0 | ReviewingMerged | 1 |
| Neither | Withdrawal | 1 / 0 | AwaitingReview | 0 |
| Neither | Merge | 1 / 0 | ReviewingMerged | 1 |

Both adapters made four owner read attempts including the held read, one injected outage, recovery and reconstruction. A lost pair cost another destination query. Rejection supplied a reason to reconcile. Without a proposal or delivery that path would need an independent sweep. Recovery immediately found green CI for A and no plan 8 approval. Two attempts to create the open review returned one ID. A late verdict referenced only the plan 7 request.

The old queue entry could still merge A after the destination refused fresh approval. The winning dequeue captured plan 8 and its missing approval. Advancing to plan 9 before comparison made a current-state lookup give the wrong plan. Replaying the comparison and the same blocking finding left one gap on 8 and one defect. A production comparison needs historical evidence or an explicit unknown outcome if ordering cannot be reconstructed.

**Limits.** The fixture orders two deletes and drives simhub separately. It assumes a reliable snapshot at dequeue with no intervening change before merge. It cannot prove atomicity across services. It counts requests and defect rows, with one fixed job and no CI launcher, agent, check publication or operator delivery. Reconstruction discards local state and reads the tables again. The [worker restart test](eventmodel/restart_test.go) separately covers real Temporal worker loss.

### Can the owner reconstruct eligibility at merge?

[Enumerate the observation windows](eventmodel/merge_window_test.go) with `go test -race -count=3 -v ./docs/eventmodel -run '^TestMergeWindow$'`.

Keep head A constant. Start approved on plan 7, edit to 8, approve 8. Place an open GET, the independent merge and a merged GET around the two local commits. Deliver the merge notification last. Group by the local commit position of each read, both HTTP response bodies and the webhook body. A group is ambiguous when the exact same evidence admits both an approved merge and one missing approval.

| Read model | Schedules | Distinct observations | Ambiguous | Wrong conclusions if equal read positions imply certainty |
| --- | ---: | ---: | ---: | ---: |
| Reads current at call | 10 | 6 | 3 | 0 |
| Open view can be frozen until the merged GET | 14 | 6 | 5 | 2 |

Smallest misleading green pair with frozen reads, starting from plan 7 approval and a cached open pull.

1. Edit to 8, merge A, approve 8. Read cached open, then synchronized merged.
2. Edit to 8, approve 8. Read cached open, merge A, then read synchronized merged.

Both reads are at local position 2 in both traces. Only the first merge lacked approval. Even with fresh reads, observing approved 7 before the edit and approved 8 after the new verdict leaves the middle interval unresolved.

For this model, compare every version in the possible merge interval. If eligibility varies, keep the answer unknown. A stale open response cannot narrow the lower bound. The simulation has no trusted shared clock, merge receipt tied to a domain version or authoritative cross-service ordering. It measures ambiguity under these assumptions, without estimating its frequency on a forge.

[overview]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/index.md
[settled]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/index.md#settled-points
[reviews]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/reviews.md
[pulls]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/pulls.md
[rules]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/common-rules.md
[activities]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/pull/activities.md
[merges]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/pull/merges.md
[faults]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/pull/faults.md
[item]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/work-item/index.md
[plans]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/work-item/plans.md
[goal]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/goal/index.md
[build]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/build/index.md
[pull]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/pull/index.md
[review]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/review/index.md
[question]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/question/index.md
[maker]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/build/maker.md
[reviewer]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/review/reviewers.md

## What does a repair branch lease remember?

Run `go test -race -count=3 -v ./internal/runtime -run '^TestRepairLease$'`. [The Git fixture](../internal/runtime/repair_lease_test.go) uses a temporary source and bare destination. Git 2.56.0 here. Generate commits B and C with the same parent A. Check C's parent and push C with the explicit expected head A used by [PushCandidate](../internal/runtime/delivery.go). Observe the porcelain flag and destination ref independently.

| Destination since observation | Git result | Final head |
| --- | --- | --- |
| Still A | Fast forward | C |
| A → B | Rejected | B |
| A → B → A | Fast forward | C |
| A → missing | Rejected | Missing |
| A → missing → A | Fast forward | C |
| A → C | Already up to date | C |

Git guarded the current value. A successful command also covered a case where someone else had already installed C. The first test harness discarded porcelain output when Git exited unsuccessfully. Capturing stdout on rejection verified the rejected flag as well as the unchanged ref.

### Can another ref distinguish the return?

Add an independent generation ref initially at G0. When modeling a cooperating writer, advance it to G1 on B and G2 on the return to A. The publisher expects G0 and has its own next generation P. Complete the other writer's moves before the push. Read back both refs even on nonzero exit.

| Schedule | Push result | Branch | Generation |
| --- | --- | --- | --- |
| No change, atomic pair | Success | C | P |
| Return, atomic pair | Failure | A | G2 |
| Return, both updates without atomicity | Failure | C | G2 |
| Return, atomic flag and both leases, send branch only | Success | C | G2 |
| Return, writer skipped generation, atomic pair | Success | C | P |

A failed non-atomic push still published the candidate. Naming a lease for the second ref without sending its update did not check the generation. Even the atomic pair missed the return when the other writer left generation untouched.

This is a local transport comparison with synthetic commits and explicit ref transitions. The second ref is a control, with no change to the delivery path. It requires a destination supporting atomic pushes and coverage of all relevant transitions. Draft state, pull closure and plan revisions can change independently of either Git ref. The test does not exercise a live forge, approval or sandbox.

### Can a receipt ref prevent a second push?

Run `go test -race -count=3 -v ./internal/runtime -run '^TestRepairLease$/^receipt-'`. Add a named receipt ref for one operation. An atomic push expects branch A and an absent receipt. It proposes branch C and a commit S pointing back to C. Discard the first outcome or omit that push. Change the remote as shown, inspect both refs, then submit the same candidate again. T is a distinct receipt commit for a second attempt at the same operation. The ref name stays fixed within each schedule.

| First delivery and intervention | Before retry | Proposed receipt | Retry result | After retry |
| --- | --- | --- | --- | --- |
| Omitted | A, absent | S | Success | C, S |
| Installed both | C, S | S | Success | C, S |
| Installed both, rewind branch | A, S | S | Success | C, S |
| Installed both, rewind branch | A, S | T | Rejected | A, S |
| Omitted | A, absent | T | Success | C, T |
| Installed both, rewind and delete receipt | A, absent | T | Success | C, T |
| Omitted, another writer installs C | C, absent | T | Success | C, T |

The third row moved the branch twice across the two pushes. Proposing S again left Git with no change to send for the receipt. The absent-ref lease did not block the branch update. Proposing T forced the receipt to participate and rejected the pair. A reader that sees an existing receipt can stop and investigate a later rewind instead of attempting to restore the branch.

Deleting the receipt erased the difference between a dropped push and an applied push followed by a rewind. In the last row the retry installed a receipt without moving the branch. A receipt alone could not attribute that transition to the publisher. These are local Git experiments with serialized interventions and discarded outcomes. They do not implement a recovery policy or simulate an interrupted Git transport.

## Which publication does a CI job confirm?

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestFinishOrder$'` with Compose. [The fixture](../cmd/server/finish_order_test.go) seeds a prepared repair on A and a publishing record naming candidate C. Exercise the actual [inbox transaction](../internal/pull/inbox.go) and [delivery finalizer](../internal/runtime/delivery.go) in a disposable schema. Use normalized observations directly. No worker, real push, provider or signed webhook is involved.

Push observes open head C. Job sees the same snapshot and a successful required slugify job on C. Ack finalizes without error. Lost finalizes with a publication-unconfirmed reason. The job alone can advance the observed head if no push notification arrives.

| Order | Final delivery | CI job linked | Operator Question |
| --- | --- | --- | --- |
| Ack, push, job | ci_success | Yes | None |
| Push, ack, job | ci_success | Yes | None |
| Push, job, ack | ci_success | Yes | None |
| Lost, push, job | blocked | No | Withdrawal requested |
| Push, lost, job | superseded | No | None |
| Push, job, lost | ci_success | Yes | None |
| Lost, push, repeat lost, job | superseded | No | Withdrawal requested |
| Lost, job | blocked | No | Withdrawal requested |
| Job, lost | ci_success | Yes | None |

All nine finished with the same open head, one JobCompleted inbox entry and no attached Question. The withdrawal rows retain a Question with its drop flag set. The worker has yet to process the withdrawal. A second EndDelivery after a head change reclassified the same error from blocked to superseded.

The job transaction considers publishing and published rows. It skips blocked and superseded rows. A CI receipt obtained first survives either finalizer result. For diagnosis, report the attempted publication, observed commit and matching CI evidence separately. Missing linkage can coexist with a successful job in the inbox.

### One job on two generations

Advance A → C → A with distinct push observations. Seed another publishing record at generation three. Observe the same job on C, now the open head again. If both repairs named C, both acquired ci_success with the same job ID. If the second named D, only the first acquired the receipt and the second remained publishing. The predicate matches owner and candidate commit across generations.

That is useful evidence about the tested commit. It cannot identify the writer that put C on the branch. The fixture explicitly supplies both publishing rows and does not show that normal builders regenerate an identical commit, or that any decision used a stale receipt.

## One inbox row and two owner changes

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestDuplicateDispatch$'`. The [dispatcher fixture](../cmd/server/duplicate_dispatch_test.go) uses real PostgreSQL transactions, [dispatchPull](../cmd/server/pulls.go), [Enqueue](../internal/pull/inbox.go) and NextPull. Inject normalized deliveries with different IDs for one required job failure on B, observation job/42. Supply the pull snapshots at lookup. The current host starts one ordered dispatcher. Overlapping two calls tests a possible second dispatcher.

1. Start with an existing owner on A at generation 1 except in the new-owner control. Allocate a lower delivery sequence and hold that insertion uncommitted. Commit the higher sequence.
2. Dispatch the visible higher sequence. In overlap cases, block its final delivery update after Enqueue. Commit the lower insertion. A second dispatcher can now lock that different row. Verify in PostgreSQL that it waits on the first dispatcher before releasing the first.
3. Inspect the durable state after both deliveries finish. Submit a third delivery of job/42 with a current B lookup, then call NextPull. In the two cases ending on A, also submit a distinct job/43 on B.

| Dispatcher schedule | Lookup order | Only inbox input and generation | Owner after two deliveries | job/42 after third lookup |
| --- | --- | --- | --- | --- |
| Serial | B, A | B/2 | B/2 | Current |
| Serial, stale first | A, B | A/1 | A/1 | Same generation, checked B against A |
| Overlap | B, A | B/2 | A/3 | Superseded |
| Overlap, lock existing owner first | B, A | B/2 | B/2 | Current |
| Overlap, new owner | B, A | B/1 | B/1 | Current |

The second dispatcher can pass the duplicate check before the first commits. It then waits on the owner upsert. After release it changes B back to A and the inbox uniqueness constraint suppresses its row. Both deliveries finish. NextPull classifies the single surviving job as superseded. With a new owner, the conflicting run insertion already serialized the transactions before the duplicate check. A test-only trigger locking an existing owner before that check also kept B.

The same-key third lookup left every owner unchanged. A distinct observation restored B at generation 2 in the stale-first case and generation 4 in the overlapping case. The original job then remained superseded in each. Deduplicating a delivery and deciding when to reconcile a fresh snapshot are separate concerns. Serialization alone cannot fix a stale first lookup.

Five repetitions per schedule. The original harness tried adding its barrier trigger after opening an insertion on the same table, blocking setup. The fixture installs that trigger before opening either transaction. The checks stop at NextPull and exclude repair dispatch, webhook parsing and real GitHub reads.

## A real review behind a stale pull snapshot

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewSnapshot$'`. [The signed fixture](../cmd/server/review_snapshot_test.go) uses the serial dispatcher, PostgreSQL, NATS, a Temporal pull owner and a simulated forge. Open on A, freeze reads, push B without delivering the push and submit review 31 requesting changes on B. The first pull lookup returns A. All six schedules store exactly one review observation with reviewed commit B.

| Intervention | Pull snapshots for review 31 | Final owner | Review disposition | Repairs | Active request at final read |
| --- | --- | --- | --- | ---: | --- |
| Restore reads and replay identical delivery | A | A | archiveStale | 0 | Yes |
| Same signed body under a new delivery ID | A, B | A | archiveStale | 0 | Yes |
| Deliver missing push after restoring reads | A | B | archiveStale | 0 | Yes |
| Refresh before recording the observation | A, B | B | startFix | 1 | Yes |
| Second read also stale, then restore reads | A, A | A | archiveStale | 0 | Yes |
| Dismiss before refresh, drop dismissal webhook | A, B | B | startFix | 1 | No |

Identical replay stopped at delivery deduplication. A new delivery reached the forge but hit observation deduplication before applying B. A later push refreshed the owner but did not reconsider the archived reason. Compare the second and fourth rows. Both looked up A then B. Only the refresh before the first inbox insert changed the action.

The final three schedules wrap lookup with one extra read on a mismatch. Refreshing the head alone let a dismissed objection through. The [independent review check](../cmd/server/pull_recheck_test.go) ran after routing to measure whether the reason still held. It had no veto in this experiment. A reconciliation path would need to check both the pull and the objection, retain the original observation and distinguish any new decision from replaying the transport.

Repair here means a local prepared reservation. No provider or forge write ran outside the simulator. The dismissal case tests a missing notification and a current review list. A stale list could also hide the dismissal.

## Reconsider an archived review without rewriting it

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReconcileArchivedReview$'`. [This control](../cmd/server/review_reconcile_test.go) begins with review 31 on B archived against stale A. Deliver the missed push after refreshing reads. The owner now knows B at generation 2. Read the original normalized review, the current pull and the matching review ID, commit and state. Observe any intervening push or dismissal. Lock the owner and check generation, head and open state before enqueueing.

When eligible, offer the same check twice under separate fixture delivery IDs with one observation key derived from review ID and generation. These rows model internal reconciliation in the disposable schema. They are separate from the signed delivery. Wake the real owner. Every schedule retained the original archiveStale row. Every admitted pair yielded one new inbox entry and one prepared repair.

| Intervention | Final local head and generation | Remote head | Repairs |
| --- | --- | --- | ---: |
| Active objection | B/2 | B | 1 |
| Dismissed before current read | B/2 | B | 0 |
| Dismissal hidden from read | B/2 | B | 1 |
| Dismissed after read | B/2 | B | 1 |
| Observe push C before enqueue | C/3 | C | 0 |
| Same push, ignore failed local check | B/4 | C | 1 |
| Miss push C | B/2 | C | 1 |
| Observe B → C → B | B/4 | B | 0 |
| Miss both pushes | B/2 | B | 1 |

The unchecked case sent an old snapshot back through Enqueue and moved the owner away from C. Comparing the local generation stopped that regression and detected an observed round trip even with equal final heads. It could not detect unobserved transitions. The dismissal controls dropped the notification. A final current review list confirmed that two prepared repairs no longer had an active objection.

A check identity makes replay measurable and keeps the original reason visible. It cannot keep the read current through dispatch. This experiment stops at a prepared reservation, uses one page of fixture reviews and does not add a production reconciliation route, model call or publication.

## Closing Pull during a delivery

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestDeliveryClose$'`. [The closure fixture](../cmd/server/delivery_close_test.go) runs the actual PullOwner and DeliverRepair workflows on private queues with Compose. Seed a prepared repair and queued delivery. Script a passing candidate and two approvals. The test PushCandidate records publishing and the commit, then holds an already-sent request at a PostgreSQL destination. No agent, Git write or real publication is involved.

On closure, set the destination closed and enqueue the normalized pull closure. Wake the owner. Except for the completed control, wait for the owner to return successfully and the exact delivery child to terminate before allowing the destination write. The fixture deliberately lets the destination finish independently of Activity cancellation.

| Schedule | Child | Finish row | Destination commits | Pending owners |
| --- | --- | --- | ---: | ---: |
| Finish before closing | Completed | published | 1 | 0 |
| Close, no destination check | Terminated | publishing | 1 | 0 |
| Close, require open | Terminated | publishing | 0 | 0 |
| Close and reopen, require open | Terminated | publishing | 1 | 0 |
| Close and reopen, require open and original generation | Terminated | publishing | 0 | 0 |

For the last two rows only the destination reopens before the delayed write. Its generation moves from 1 through 2 to 3. It receives no fresh delivery request. The original request passes an open-only check again. Comparing generation in the same UPDATE keeps it from committing.

[PullOwner](../internal/runtime/pull.go) drains the closure and exits even with a delivery child outstanding. The terminated child cannot finalize the publishing row. [Pending](../internal/pull/inbox.go) discovers work for the owner, including queued delivery, and omits publishing. A clean pending scan and child termination together cannot settle whether publication happened. Recovery would need to find that outstanding intent independently of runnable owner work and reconcile it before any further authorization.

## A successful rerun and an exhausted repair budget

Can a successful check coexist with a repair for the attempt it replaced? [Two fixtures](../cmd/server/finish_attempt_test.go) separate the historical CI receipt from the owner's decision to spend another generation. For comparison only, assume the higher attempt of the same run and job on one commit represents the current result.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestFinish(Attempt|Budget|Order)$'
```

### Which result reached the receipt

Seed one published repair. Sign two completed workflow jobs for run 16 on its open head C. Job 41 succeeded and job 42 failed. Deliver both to the HTTP handler before calling the dispatcher. Either return C immediately or fail the first association lookup once, dispatch the other job and bring the delayed retry forward. Swap attempt labels 1 and 2 for each row.

| First delivery | First lookup | Lookups | Recorded job | Receipt |
| --- | --- | ---: | --- | --- |
| 41 | Available | 2 | 41 | ci_success |
| 42 | Available | 2 | 42 | ci_failure |
| 41 | Deferred | 3 | 42 | ci_failure |
| 42 | Deferred | 3 | 41 | ci_success |

Both deliveries finished and both jobs entered the inbox in all eight cases. Swapping the labels changed the payload digests and left the normalized observations identical. [Parse](../internal/pull/event.go) drops run and attempt. The [receipt update](../internal/pull/inbox.go) takes the first matching result it processes. Four receipts disagreed with the fixture's latest attempt, two in each direction. That split follows from the paired inputs. It estimates no production frequency.

### What remained for the next head

Run the Temporal owner with SimHub, NATS, PostgreSQL and fixture repair children. Job 30 fails on A and uses generation 1. Seed its publication at C, omit the push notification and let the jobs discover C. Run 16 fails on attempt 1 (job 31) and succeeds on attempt 2 (job 32). Drop, deliver or delay the first event by 100 simulated milliseconds. Wait for the success to reach reconcile and any repair for C to reach prepared. Push D and deliver a fresh required failure there.

| Delivery on C | Receipt for the publication | Generations reserved through D | Decision on D | Question attached |
| --- | --- | --- | --- | --- |
| Success alone | ci_success, job 32 | 1, 3 | startFix | No |
| Failure then success | ci_failure, job 31 | 1, 2 | budgetExhausted | Yes |
| Success then failure | ci_success, job 32 | 1, 2 | budgetExhausted | Yes |

The first and last rows have the same successful receipt. Only the last has a second repair before D. The [graph](../examples/pull-events.json) checks the failed job's head and required flag. [CommitPull](../internal/runtime/pull.go) counts prior reservations across generations, including retired ones. The late failure therefore changes which problem reaches the operator. The receipt still accurately describes the success it recorded.

This tests a two-generation fixture budget. It does not charge a model, exercise a real push or establish a latest-attempt policy across different runs. Preserving the attempt would distinguish the paired inputs. It could not reveal a newer attempt whose event had yet to arrive.

## Retiring a repair before preparation

[RepairRetire](../cmd/server/repair_retire_test.go) tries changing one status in the private database. It isolates three decisions that looked equivalent in the [rerun trial](#a-successful-rerun-and-an-exhausted-repair-budget). Should this child prepare a result? Can a later reason use the reservation? Has the owner spent one of its two generations?

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestRepairRetire$'
```

On A, pause the first Temporal repair child at entry to PrepareRepair. The parent already committed startFix for failed job 31. Deliver successful attempt 2 of run 80. Confirm the [signed evidence fixture](../cmd/server/pull_invalidation_test.go) marks job 31 invalid. Keep the reservation or set it to retired before releasing the activity. After the owner handles the success, submit an independent request for changes on A in all but one control. Inspect the owner's pending query before moving the head.

| Intervention on A | Review disposition | Pending when inspected | Result on A after intervention | Total results through C |
| --- | --- | --- | --- | ---: |
| Keep | attachEvidence | No | Prepared | 2 |
| Retire | attachEvidence | No | Absent | 1 |
| Retire, omit review | No review | No | Absent | 1 |
| Retire, then reopen after inspection | attachEvidence | No | Prepared on second call | 2 |

[NextPull](../internal/runtime/pull.go) sets repairOpen from the presence of a row in this generation. It returns work for the child only for a reserved row. The objection therefore attaches to a retired repair. No inbox item or reservation remains pending for a sweep.

For the last row set the status back to reserved and run the normal sweep. PrepareRepair ran again. The sole reason surviving the invalidation query was ChangesRequested. The prepared result named FailedCI in all three repetitions. The child reads the original startFix entry. Reopening the row preserves that selection even when another reason motivated the intervention.

Finally deliver fresh required failures on B and C. Generation 2 prepared on B. All four cases had two repair rows, hit budgetExhausted on C and attached a Question. Counting prepared results would have given a different number in two cases. This says nothing about how many provider calls committed.

Retiring a current-generation row on a rerun and reopening it are test interventions. The ordinary owner retires past generations on a head or closure change. The fixture retains the original inbox history and makes no provider call. A change to the retirement policy would need to specify which reasons a subsequent child receives and when the budget is spent.

## When does delivery need the failed job

[DeliveryReason](../internal/runtime/delivery_test.go) isolates the SQL part of an operator grant. Keep a repair prepared on an open pull. Give it a slugify job reason and a review objection. Model a successful rerun by marking the job reason inactive. Leave the objection active throughout. The first case exposes the full inbox history as usual. A temporary view in the remaining cases exposes only active rows.

```sh
PULL_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestDelivery(Claims|Reason)$'
```

Use the actual [claim and state transitions](../internal/runtime/delivery.go) with a fixture candidate, passing tests and two scripted approvals. Read the final status and proposed commit back from PostgreSQL.

| Change | Claim | Final SQL state | Commit recorded |
| --- | --- | --- | --- |
| Inactive job still visible before claim | Accepted | publishing | Yes |
| Hide job before claim | Refused | No proposal or finish | No |
| Hide job before build | Accepted | publishing | Yes |
| Hide job before review | Accepted | publishing | Yes |
| Hide job before publication | Accepted | publishing | Yes |
| Keep job active, move owner to another generation before publication | Accepted | candidate1 | No |

Three runs agreed. The claim asks whether any linked reason names slugify. A review objection alone cannot satisfy it. After claim, the transition to publishing still checks generation and votes. Removing the reason from the view no longer affected the outcome. This matters if the grant is meant to expire when a rerun succeeds. A grant to complete a particular repair despite later evidence would have different expectations.

The active flag and view exist only in temporary tables. The test calls neither GrantDelivery nor PushCandidate. It bypasses external preflight, patch and identity checks, uses no agent and makes no Git write. The last SQL state represents intent only.

## Replacement answers after detaching a Question

[The panel retry](durability.md#lose-the-reply-after-opening-the-question) left an operator Question eligible for dispatch. Pull takes a different route. [Enqueue](../internal/pull/inbox.go) calls question.Withdraw on a head change and clears the owner's Question link. Does that also retire a correction to an earlier answer?

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestPullQuestionWithdrawal$'
```

[The fixture](../cmd/server/pull_question_test.go) creates an owner on A through Enqueue. Attach a reserved operator Question using the generation-one ID and the same subject format as askPull. Send it. In replacement cases first settle `changes`, then submit `approve` against answer version 1. Otherwise submit `approve` against version 0. Commit the second push before validating that approval. Check the link, count stored wakes and run a matching search with launch enabled. After a change to B, return to A in generation 3 and search again.

| Candidate | Head at validation | Link retained | Result on original Question | Wakes | Prior on B | Prior on A |
| --- | --- | --- | --- | ---: | --- | --- |
| First, submitted before push | A | yes | Answered | 1 | untested | approve |
| First, submitted before push | B | no | Withdrawn | 1 | none | none |
| Replacement submitted before push | B | no | Answered | 2 | none | approve |
| Replacement submitted after push | B | no | Answered | 2 | none | approve |

The first pending answer lost its sequence check when withdrawal marked the Question for removal. A replacement leaves the stage Answered while pending. [Withdraw](../internal/question/store.go) skips that stage, including when a correction is already waiting. Even an answer submitted after detachment could replace the old one. The two wakes represent the original decision and its correction.

The subject includes the SHA. A matching lookup on B found nothing. Returning to A restored the original subject without restoring generation 1. Search compares subject, prompt and assignee, so generation 3 could retrieve the correction. If a prior answer needs generation-specific validity, a head in the prompt alone cannot establish it.

Three repeats per case with direct PostgreSQL store calls. The attachment and short prompt are fixtures. Pull's own reserved Questions start with launch disabled. Only the separate lookup probes enable it. No automatic reuse, new repair, external review or Temporal worker was exercised.
