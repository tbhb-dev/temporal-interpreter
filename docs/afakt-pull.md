# What afakt changes about the pull experiment

Design review of [afakt's work management workflows][overview] at `8eefaaed0a`, 2026-12-30. The workflow pages are drafts. The [settled points][settled] include afakt owning its domain records and their version history, and callers creating agents while afakt manages their launches. The rest of this note compares proposals. It does not change afakt or the running interpreter.

**Working hypothesis.** Keep one owner per pull. Separate the lifetime of an invocation from the validity of its evidence. The independently proposed lifetime is a useful place to start. None of afakt's workflow designs has been tested. [Proposal 02](asynchronous-events.md) tests whether a retired invocation can resume a newer one in a small model with pre-correlated events. It does not establish which facts the new invocation may use or which delivery model works better.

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

Afakt's [common rules][rules] and [pull activities][activities] suggest a second way to drive the same interpreter.

| Current experiment | Proposed record-driven experiment |
| --- | --- |
| A signal contains a correlated fact | The integration updates records. A payload-free `wake` says to look again |
| The reducer stores green and approved flags | An activity reads a consistent snapshot before each move. A failed read permits no move |
| The test starts with an assigned generation | The owner compares observed versions, retires obsolete commands and preserves unrelated evidence |
| A simulated service checks and merges atomically | A trusted service publishes or withdraws eligibility. The forge can merge independently |

A wake can arrive while a read or an agent is outstanding. Coalesce wakes into a pending reread. If one arrives during a read, reconcile again before issuing new work from that snapshot. A wake can also be delayed, so recheck the versions at the effect boundary. Never interpret a read error as an empty list of blockers. Afakt proposes a periodic sweep and a wake that starts a missing workflow. A restarted owner recovers open work by record ID instead of issuing a duplicate.

There is a distinction between afakt's [pull model][pulls], which describes asking the forge to merge an expected head, and its [workflow design][merges], which enables automatic merge and controls a required check. Test the latter first. It exposes a race the atomic service in Proposal 02 cannot represent. A local decision to withdraw a check does not prove the forge has received it. [Pull faults][faults] describe the operator-visible consequences.

## Routing individual pull events

In [Studio](http://127.0.0.1:5173/) choose **Pull events · v2**, pick an **Event fixture** and try **Verify** or **Run**. The [graph](../examples/pull-events.json) consumes one [normalized observation](../examples/pull-event-inputs.json) per execution. The entry is an ordinary first-match branch over a tagged union. A `case` narrows the type before CEL evaluates the guard and the edge builds its destination input.

| Try | Path | Evidence at the destination |
| --- | --- | --- |
| Failed job | pullEvent → fix → startFix | `FailedCI` with the job |
| Changes requested | pullEvent → fix → startFix | `ChangesRequested` with the review |
| Review during fix or Job during fix | pullEvent → fix → attachEvidence | Same typed reason, repair already open |
| Late CI or Late review | pullEvent → archiveStale | Original evidence for A when the current head is B |
| Advisory failure, Green job, Approved or Sync | pullEvent → reconcile | Reassess the remaining requirements |

The [routing test](../internal/ir/decision_test.go) covers all twelve inputs. Every leaf stops at a proposed action. There is no live subscription or repair launch in this example. The fixture supplies `head`, `required` and `repairOpen`. A real owner must derive those fields from trusted records. The SHA comparison alone misses A → B → A, dismissed reviews, obsolete job attempts and changes to the plan.

For a live subscription, use the [completed job event](https://docs.github.com/en/webhooks/webhook-events-and-payloads#workflow_job) so a required failure can be handled while other jobs still run. Normalize a [submitted pull review](https://docs.github.com/en/actions/reference/workflows-and-actions/events-that-trigger-workflows#pull_request_review) with its state and reviewed commit. Reconcile again on dismissal or a rerun. Display the subscription as an event source with typed edges. The server owns the NATS connection. The compiled graph can reuse the branch above.

**Coalesce wakes, preserve events.** If CI fails and a review requests changes before the owner reads, a single dirty flag cannot describe both reasons. Store each delivery in a per-pull inbox. Drain pending observations in sequence and make each disposition durable. Under the pull lock, verify the current generation and evidence, deduplicate the logical observation and either append a reason to the open repair or reserve one new repair and charge its budget once. Recheck before dispatch. Two callers can both read `repairOpen=false` so a graph guard alone cannot provide this guarantee.

## Dispatching a pull wake

The live [GitHub receiver](../cmd/server/webhook.go) currently handles opened issues. For pulls, try the [Question and Review dispatcher](../cmd/server/v2.go) first. It can signal Temporal directly. NATS is optional.

1. After verifying the delivery, commit the delivery ID and affected pull IDs to PostgreSQL. Advance a per-pull dirty sequence in the same transaction. A check event may affect several pulls. A delayed webhook must never set the current head back to an earlier value.
2. For each dirty pull, dispatch [Signal-with-Start](https://docs.temporal.io/design-patterns/signal-with-start) to `pull/<repository-id>/<number>` with signal `wake`. Supply the pinned graph and stable pull identity as start arguments. A running owner receives the signal. A missing owner starts and reads the same record. Check the record before restarting a closed pull. Use signal-only for a command addressed exclusively to a particular live execution.
3. If dispatch runs separately, publish the pull key on NATS after commit and let a subscriber perform step 2. A sweep redrives dirty rows even after a successful send. A crash between commit and publish or a signal during close must leave recoverable work. Acknowledge only the observed sequence after reconciliation, preserving newer changes. Independently refresh from the forge to detect events that never reached us.
4. In the workflow, a [Go signal receive](https://docs.temporal.io/develop/go/workflows/message-passing) consumes the hint. Today [`wait` starts a fresh pass](v2.md#how-a-wake-returns-to-entry). The entry activity reads a typed snapshot. CEL routes from that snapshot. Several hints can share one read because the underlying deliveries are durable.

**While work is running.** The current driver can block on an activity future. For the pull experiment, have the owner use a [selector](https://docs.temporal.io/develop/go/workflows/selectors) over wakes, deadlines and pending work. A wake marks a reread pending. Only the owner advances the interpreter. Drain queued wakes before acting on a completed read and read again if one arrived during it. Guard every privileged effect against fresh versions even if no signal has arrived.

For example, B replaces A during a review. Mark eligibility stale immediately. After confirming B, retire A's invocation and request cancellation. Record a late A verdict against A. Reuse an already running B review by operation ID. A duplicate wake must neither spend another review turn nor replenish the repair allowance. Test both orders when a wake and completion are ready together.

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

This test needs a simulated forge with independent state. The existing [restart test](eventmodel/restart_test.go) remains the baseline for late activity replies. The record-driven cases above have not run.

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
