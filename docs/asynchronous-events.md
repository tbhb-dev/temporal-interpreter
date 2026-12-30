# Proposal 02 · Events during a running workflow

**Design and executable experiment · 2026-12-30.** The [test model](eventmodel/pull_test.go) is separate from the studio. The [v1 driver](../internal/runtime/workflow.go) still blocks on activity results and listens for decisions only at approval steps.

**Follow-up from afakt's design.** [What afakt changes about the pull experiment](afakt-pull.md) distinguishes a stale command reply from evidence that remains valid when the plan changes. It also describes the race between withdrawing a check and the forge merging independently.

## Recommendation

Give a pull request one long-lived Temporal workflow. Within it, run a bounded graph against a snapshot of the pull. A head or intent change can retire that graph during any step. The pull workflow stays alive, records the reason and starts a fresh attempt when appropriate.

**Only the current attempt can advance.** A superseded activity may still finish. Its completion belongs to the old trace. Even a current attempt must pass independent authorization at the service that performs a privileged effect.

The smallest useful implementation has one workflow event loop, one current interpreter state and a set of outstanding commands. The loop owns all state transitions. The interpreter can still expose pure prepare and complete operations as proposed in [the data-flow design](types-and-dataflow.md). An attempt does not need a child workflow yet.

| Approach | What it handles well | Where it breaks down |
| --- | --- | --- |
| Wait for events at dedicated nodes | A request for approval at a known step | A new head can arrive during the preceding agent activity |
| Add interrupt edges to every node | A local exception can have a custom route | Every author must reproduce mandatory invalidation behavior. Those edges also complicate the termination proof |
| One event loop outside the bounded graph | Invalidation applies everywhere. The graph handles typed results at declared steps | The host needs a clear contract for retiring attempts and routing evidence |
| A Temporal child for every attempt | Independent histories and lifecycle boundaries | Requires coordination of starts, cancellation, outstanding waits and late replies. Revisit if one history becomes unwieldy |

A general engine needs a subject identifier, generation, typed messages, pending command IDs and retirement rules. A software factory adapter supplies repository identity, pull number, head SHA, intent, checks and policy. Reuse this division for a work item whose intent changes during planning.

## The race we exercised

Two simulated agents run on a separate activity worker. The test intentionally allows A to finish. Replacing the workflow worker must preserve B's evidence and must not reconnect A to B's continuation.

| Sequence | Incoming fact or action | Expected current state |
| --- | --- | --- |
| 1 | Start A and hold its activity open | A, waiting for agent |
| 2 | Observe head B and start B's activity | B, no inherited outputs |
| 3 | Stop the workflow worker. Signal green CI for B and then A | Both messages accepted by local Temporal |
| 4 | Start a replacement workflow worker | B, green CI, still waiting for agent |
| 5 | Release A and inspect state after its completion | Exactly the state observed before A finished |
| 6 | Release B | B, ready for a decision |
| 7 | Send A's approval followed by B's approval | Only B's approval ends the experiment |

The [local integration test](eventmodel/restart_test.go) passed this sequence using the Compose Temporal service and a unique queue. Both workflow workers ran successively in one Go test process. The activity worker stayed running. This exercises workflow worker replacement, not loss of the whole host or an external agent process.

## Identity and authority

Use a stable subject ID such as repository ID plus pull number. Assign generations monotonically within that subject. A change A → B → A creates three generations. Approving the first A cannot approve the third. Editing intent without moving the head also creates a generation.

| Identity | What it answers |
| --- | --- |
| Source and delivery ID | Have we accepted this transport delivery? |
| Subject and generation | Which attempt can use this observation? |
| Head, intent version and source evidence ID | What was actually checked, and against which requirements? |
| Generation, scope and invocation step | Which command, wait or human question can this reply resolve? |
| Logical operation ID | Has the requested external effect already committed? |

A generation is local to the application. GitHub does not assign it. The proposed adapter records trusted observations, associates checks with the expected check run and head, and serializes changes for each subject. Capture the intent version and graph revision when starting the attempt. Commands from that attempt carry their generation through completion. Never stamp a late callback with whatever generation happens to be current on receipt.

The test begins with already correlated snapshots. The hard integration case is an intermediate change the observer missed. If two reads both show A, they cannot distinguish A → A from A → B → A. Preserve source transition identities where available. If continuity is uncertain, retire the attempt and require new evidence. An older notification triggers reconciliation against current state. It cannot directly overwrite a newer snapshot. A timestamp comparison alone is insufficient.

## Delivery and evaluation

1. **Accept.** Verify and normalize the event at the dedicated webhook listener. For real ingress, persist the unique delivery and its pending dispatch together before acknowledging. Retry dispatch with the same identity until Temporal accepts it. Duplicate delivery and duplicate evidence are separate cases. The [current issue-only receiver](../cmd/server/webhook.go) does not implement this inbox.
2. **Observe.** Use [Temporal signals](https://docs.temporal.io/develop/go/workflows/message-passing) for durable notifications. Read changing external facts in activities. Reconcile notifications that arrive while a read is in flight. NATS can update the UI but never determines which decision wins.
3. **Reduce.** Listen for messages, timers and activity completions with the [Go SDK selector](https://docs.temporal.io/develop/go/selectors). Its matching order is unspecified when several cases are ready. Record the chosen transition, enforce the generation check for either order, and avoid treating one callback as higher priority because it was registered first. No blocking activity waits inside the reducer.
4. **Retire.** Mark old commands and waits ineligible before requesting cancellation. A new attempt starts with a fresh entry input, visit counts and historical output slots. A dropped subject stops accepting work. [Cancellation and heartbeats](https://docs.temporal.io/develop/go/cancellation) help release resources. Correctness must survive a late completion or a late error.
5. **Consume.** A check is evidence that can precede a wait. Retain it under its exact identity, then match on wait creation or event arrival. A human answer is addressed to an already open question. Reject a premature answer, a duplicate answer or an answer for another generation. A completion advances one pending invocation at most once.

If a future event arrives before the corresponding generation is reconciled, retain the raw observation in the inbox. The model's current-generation filter assumes dispatch has already done that correlation. Discarding every nonmatching raw event at ingress would lose useful evidence.

If an effect finishes first, the attempt might legitimately advance before a queued change is observed. Retirement then invalidates that progress. If the change wins first, the result is stale immediately. Both orders must be safe even if they leave different traces.

### Privileged effects

A workflow can request a merge. The mutation service checks live authority, current intent, expected head and required evidence from trusted records independently of the request. Deleting every policy and review step in a graph must never grant merge rights. A graph's Cedar rule can further restrict what it requests.

A service must reconcile an ambiguous response using the same logical operation ID. Recheck the expected head at mutation time. The [test service](eventmodel/pull_test.go) models one atomic decision and one simulated merge per pull. A real forge call and a local database transaction are separate operations. If a drop races an already accepted merge, record what actually committed and route the discrepancy for review. Do not claim rollback or exactly-once delivery.

## Consequences for IR v2 and the studio

- Resolve `root`, visit counters and `nodes.ID.previous.output` inside the attempt. A reference never silently crosses a generation. Persist provenance with the subject, generation, invocation and route. Carrying an artifact into a later attempt requires explicit selection and a fresh validity check.
- Keep graph-level limits for bounded feedback loops. Keep the subject's failure and escalation counters across attempts. Invalidation costs no fix visit and must not erase an existing escalation. A graph can have a finite transition bound while a pull remains open indefinitely.
- Use typed waits for expected business events and explicit routes for their results. Lifecycle invalidation remains in the host. If an event merely supplies context for a future step, retain evidence rather than restarting the graph.
- Expose active waits with their actor, deadline, reason and invocation. Separate superseded attempts in the timeline. A click on an old approval should explain what replaced it. Conversations can link to the pinned run without assuming fixed stages.

## Evidence and reproducibility

From the repository root, the first command runs pure model and simulated-clock tests. The second requires Temporal on loopback port 7233 and creates a short-lived test execution with a unique queue. Neither command sends a GitHub request, starts a model or writes studio data.

```sh
go test -count=1 ./docs/eventmodel
go test -tags=integration -count=1 -v -run TestRestartWhileAgentRuns ./docs/eventmodel
```

- [Ordering tests](eventmodel/pull_test.go) enumerate all 720 permutations of six events after observing B. They repeat deliveries at seven prefix boundaries per ordering, check that old observations cannot change B, then require a fresh decision. This is a bounded test over the specified inputs.
- [Additional cases](eventmodel/pull_test.go) exercise a return to the same SHA, intent-only changes, drop, missing evidence, missing permission and duplicate merge requests.
- [SDK test](eventmodel/temporal_test.go) delivers an early CI result, a delayed completion and premature and stale approvals using a virtual clock. The live test above adds a worker restart.

**Next implementation checkpoint.** Replace the test model's three booleans with the v2 evaluator's pending invocation and typed evidence. Run the same scenarios without changing expected outcomes. Before accepting real pull events, add tests for failed dispatch after inbox commit, changes during reconciliation, ambiguous check attribution, check reruns, evidence revocation and drops during an external write. History rollover and persistence of an open subject across rollover remain open design work.
