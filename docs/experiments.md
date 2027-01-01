# Spike log and handoff to afakt

## How we work with afakt

The spike can explore ahead of the design. A passing experiment establishes what a particular implementation did under stated conditions. afakt records the guarantees it chooses to make.

1. **Ask.** The afakt design thread sends an open question, the observations that matter and a link to the draft when one exists. The spike can also initiate an exchange when it finds a counterexample. Keep active experiments on the [work list](../TODO.md).
2. **Try.** The spike thread sends back a public commit permalink, the smallest input or event trace, a reproduction command, expected and observed behavior, and limits or competing explanations. Link to an existing experiment here instead of copying it.
3. **Interpret.** The design thread replies with what the evidence supports, what remains open and a link to the relevant page or pull request. A follow-up question can start another experiment. Each thread owns changes in its own repository.
4. **Decide.** Bring the operator a concrete choice when a new need appears, domain expectations conflict, a public guarantee would change or a cost would be irreversible. Include the consequences of each choice.

Send a short message at a meaningful handoff. The receiving thread can finish its current work and checks first. Keep independent work moving. Silence leaves the question open. Keep private context out of public evidence.

### Finding a counterexample

Each linked trial gives a reproduction command and the limits of its fixture. Start with the decision you need to make.

| Decision | Evidence to compare |
| --- | --- |
| Did we already review this change? | [Follow one request from provider calls to conflict notices](fault-campaign.md#did-we-already-review-this-change) and replay the combined regression suite. |
| Which files did the approval cover? | [A base movement](simulators.md#the-review-diff-and-the-integrated-tree) can change the integrated tree without changing the patch. [Two best bases](simulators.md#two-merge-bases-and-a-missing-deletion) each missed a deletion. |
| Did the reviewer run twice? | A [single committed launch](fault-campaign.md#one-recorded-launch-can-hide-two-model-calls) hid two generations. [Two reviewer runs](durability.md#a-different-reviewer-worker-reads-the-stored-verdict) reused one verdict but disagreed with Pull about a new blocker. |
| Can another writer safely publish this verdict? | [Stale reads and two writers](fault-campaign.md#observations) both produced two reviews from one verdict. A [reservation without confirmation](fault-campaign.md#where-recovery-stops) also occurred with zero writes. |
| Does the publication receipt still authorize action? | [A retained response can outlive dismissal](fault-campaign.md#how-long-must-the-destination-remember-a-review). A [queued merge](fault-campaign.md#a-merge-after-workflow-completion) can also outlive a blocked workflow. |
| Can the operator safely retry an acknowledgement? | Compare a [rollback before retry](fault-campaign.md#an-acknowledgement-blocked-behind-a-row-lock) with [unchanged IDs after dismissal](fault-campaign.md#same-review-ids-different-approval-state). |
| What did the last repair slot buy? | A [delayed failed attempt](afakt-pull.md#a-successful-rerun-and-an-exhausted-repair-budget) used the slot after success. A [retired reservation](afakt-pull.md#retiring-a-repair-before-preparation) counted even without a prepared result. |
| Is the wait still active? | [Identical sleeping responses](studio.md#one-sleeping-response-for-three-timer-states) span three timer states. [A late answer](durability.md#the-answer-after-timerfired) can still supersede a reminder after the timer fires. |
| Does this answer belong to this wait? | Compare [two buffered selections](durability.md#two-waits-sharing-the-selection-channel), [reused steps after reset](durability.md#different-prompts-at-the-same-step-after-reset) and [correct coverage with reversed destinations](verification.md#both-ends-covered-with-both-events-reversed). |
| When is a canceled build settled? | [Worker context delivery](durability.md#a-second-heartbeat-after-closure) and [SQL write ordering](durability.md#order-a-patch-against-the-cancellation-record) give different answers. A [late repair](durability.md#can-replaying-a-canceled-object-hide-a-replacement) can hide a newer completion. |
| Which child supplied the result? | Compare [completed child histories](durability.md#reset-a-completed-child-or-its-parent) with [a live child at reset](durability.md#reset-while-a-leaf-is-evaluating). The latest execution and the recorded completion can disagree. |
| Which authoring errors survive export? | Compare [conflicting declarations](../authoring/README.md#two-declarations-of-the-same-wait), [typed values after save](../authoring/README.md#duplicate-names-at-the-v2-save-boundary) and [source locations](../authoring/locations/README.md). |
| Is this evidence enough to plan? | [Token budgets](#2026-12-31--can-one-more-token-displace-a-component) can displace a component. [Question collisions](#2026-12-31--two-questions-sharing-an-id) can leave three citations for two questions. [A changed request](#2026-12-31--same-git-head-different-research-question) can invalidate a finding at the same commit. |
| Can I resend a draft after a failed refresh? | Compare [a retained draft](studio.md#a-draft-that-crosses-an-answer-replacement) with [an edit during the POST](studio.md#editing-during-submission). |
| Can a retry change a race winner? | [Repeat a destructive read](#a-destructive-read-can-change-the-winner), then [put two requests on the same queue](#two-requests-sharing-the-queue). |

### Replaying the review and runtime trials

Run from the repository root with the local Compose services running and the simulator modules cached. Go 1.27.3 and Node 26.13.1 were used for these runs. The counts give top-level tests and immediate subtests. Neither selection skipped any cases.

| Commit | Shuffle seed | Server | Runtime |
| --- | ---: | --- | --- |
| `bbbd51b` | 3107 | 57 + 262 in 209.767 s | 9 + 64 in 41.749 s |
| `585553f` | 5841 | 64 + 299 in 170.266 s | 12 + 77 in 34.950 s |

The commands below reproduce the second selection. It includes the [combined publication trial](fault-campaign.md#two-publishers-and-a-lost-reply-on-one-request), [blocked answer writers](studio.md#two-writers-blocked-behind-settlement), [queue conflicts](#a-receipt-hidden-from-its-competing-writer) and [merge base comparisons](simulators.md#two-merge-bases-and-a-missing-deletion). For the first selection use [the original commands](https://github.com/tbhb-dev/temporal-interpreter/blob/c0342b62d02d1e362007ecc9b6010f78f0674408/docs/experiments.md#replaying-the-review-and-runtime-trials) at `bbbd51b`. The selections differ and these single timings do not establish a speedup. Shuffling varies test order and leaves the forced interleavings inside each test intact.

```sh
export GOMAXPROCS=2
DURABILITY_INTEGRATION=1 STUDIO_CAPTURE=1 \
  go test -p 1 -parallel 1 -race -timeout 35m -count=1 -shuffle=5841 -v ./cmd/server \
  -run '^Test(Review.*|Publication.*|Answer.*|Record.*|Queue(Receipt|Head|Visibility|Conflict)|WaitProjection|Question(Draft|Receipt)|PullQuestionWithdrawal|ReminderDelivery|ReplacementAnswer|DismissedReviewIdentity|ReconcileArchivedReview|RequestIdentity|SupersededReviewRecovery)$'
DURABILITY_INTEGRATION=1 RESEARCH_INTEGRATION=1 \
  go test -p 1 -parallel 1 -race -timeout 15m -count=1 -shuffle=5841 -v ./internal/runtime \
  -run '^Test(FirstSuccessDelivery|Race.*|ReviewBase.*|Research.*|SettledDiagnostics)$'
node --test web/test/*.test.mjs
(
  export GOWORK=off GOPROXY=off
  for module in faultlab simhub simllm; do
    (cd "$module" && go mod verify && go vet ./... &&
      go test -race -p 1 -count=1 -shuffle=5841 ./...) || exit 1
  done
)
```

All 13 Node tests passed. Each standalone module passed verification, vet and race tests with cached dependencies. The Node fixtures exercise callbacks outside a browser. The Go selections use fixture providers and isolated local state. They exclude the separate [authoring modules](../authoring/README.md). Check the selected names when comparing later commits because the patterns also include new tests.

### Two waits in six authoring formats

[Compare the sources, original error locations, edit sizes and dependency counts](../authoring/README.md). JSON, CUE, Jsonnet, workflow-specific HCL blocks, Pkl and Dhall produced identical concrete values in the fixture. CUE reported two bad routes at one shared source location, but inheriting a concrete deadline broke an independent edit. HCL needed a host-owned transformation. No runtime or graph format changed.

### First question from design

Can a first-success race expand into ordinary branches and registered operations? Compare the primitive and the proposed expansion on this trace.

1. Start A and B. A succeeds. Deliver A's completion twice.
2. Request cancellation of B. B commits one external write and then reports success.
3. Compare how many results the caller receives, when it can continue, who receives cancellation, how many writes commit and who can observe B's late result.

**Partial evidence at [dda2fd6](https://github.com/tbhb-dev/temporal-interpreter/tree/dda2fd6b4ed4667a9c88b132bdf6a95b8419ee97).** Expect one winner despite duplicate and late replies. Run `spec/check.sh` and look for `TestV2Conformance`. The [Go comparison](../internal/review/conformance_test.go) matched all 2,244 bounded prefixes in the [independent model](../spec/V2.tla) across all four modes. Race path `1112` starts at 1 and appends A, A, B. A remains the sole winner.

**Still open.** The reducer models replies, not external writes. The [Temporal driver](../internal/runtime/scope.go) requests cancellation when leaving the race. That does not establish when B observes it. The [current compiler](../internal/ir/parallel.go) restricts which operations can race directly. Compare the two implementations with an independently recorded write before drawing a conclusion about the language.

### First success on a live Temporal queue

Run `DURABILITY_INTEGRATION=1 go test -count=1 -v ./internal/runtime -run '^Test(FirstSuccessDelivery|RaceBoundary)$'` with local Temporal. The [experiment](../internal/runtime/race_boundary_test.go) compares [race](../internal/runtime/testdata/race/primitive.json) with [registered operations and a branch](../internal/runtime/testdata/race/expanded.json). Both must return the first success once and request cancellation of the other branch. Test A and B winning separately. Both jobs have started before we report a result.

| Observation | Race | Start twice, read a FIFO, branch and stop |
| --- | --- | --- |
| Duplicate winner delivery | Temporal rejected the second completion with `NotFound` | Left in the external inbox |
| Stop recipient | History identifies the losing activity | The external stop operation names the loser |
| When the caller continued | Before the late write | After the stop call returned, before the late write |
| Late success after one injected external write | Temporal rejected the completion with `NotFound` | Behind the duplicate in the inbox |
| History events in this run | 55 | 107 |

All four histories replayed with matching steps and results. The unit test also sends an initial failure, a conflicting success for the same branch and then a success for its sibling. Only the sibling wins.

**Limits.** The test substitutes asynchronous completions for script execution and simulates the external service with task tokens, a local file and a volatile inbox. The write is deliberately injected after the caller returns. It demonstrates what cancellation permits, not how often a service ignores it. The expansion handles successful replies only. It depends on an ordered inbox, an explicit stop and independent jobs. A plain fork would wait for both. An operation can implement these semantics if it owns the lifecycle. Ordinary routing alone cannot preserve the native cancellation command or the visibility of late replies. Keep the primitive for now. Failure aggregation, a crash during stop and an explicit cleanup guarantee remain open.


### When can the next writer reuse a workspace?

Run `DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./internal/runtime -run '^Test(RaceCleanup|SettledDiagnostics)$'`. The [cleanup probe](../internal/runtime/race_cleanup_test.go) fixes A as first to succeed and asks Temporal to wait for cancellation of B. It isolates the stop protocol in a test workflow. The interpreter still uses the earlier race behavior.

Expect A to remain the winner. If waiting for a terminal activity suffices, a simulated detached writer should never overwrite a successor after the workflow returns. Both runs gave the same counterexamples. History contained one cancellation request per run.

| Schedule after A wins | Activities started | B future | Last writer |
| --- | ---: | --- | --- |
| B on unpolled queue | 1 | Canceled | Successor |
| B acknowledges cancellation, detached write after reuse | 2 | Canceled | B |
| B reports success, detached write after reuse | 2 | Completed with B | B |
| B acknowledges cancellation, stale release, last write, current release | 2 | Canceled | Successor |

A stayed the winner throughout. The first two futures look identical even though only the second had a writer. The third delivered a late success to the open workflow. The earlier closed race rejected that completion. In the last row a query showed A and one rejected release while the execution was still running. Only a release for this run and branch allowed it to return.

**Limit.** The test controls the final write to a temporary file and trusts the sender to report exit truthfully. A matching identifier correlates a release. It cannot prove exit or prevent further writes. A real workspace manager needs to confirm shutdown or fence old access. A lost release leaves reuse blocked. The fixture uses one attempt per activity and no rollover. Repeated leases would need distinct generations.

#### Settling independent diagnostics

The [graph](../internal/runtime/testdata/race/settled.json) opts into a typed finding inside each completed check. The [SDK test](../internal/runtime/settled_test.go) runs the actual interpreter and scripts. In both runs lint returned `Completed(Failed("unused import"))` alongside docs returning `Completed(Passed)`. Excluding lint produced `Skipped` and one invocation. Excluding both produced two skips and zero invocations. A worker error and a malformed check each failed the workflow.

This covers expected diagnostic failures with the current fork. Consumers must inspect the finding before treating a completed check as passing. A flat three-way outcome that also collects infrastructure failures would change the fork contract. Keep that question separate from partial diagnostic reports, especially for required checks.

### Undoing an interrupted workspace setup

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestWorkspaceCompensation$'`. The [workflow fixture](../internal/runtime/compensation_test.go) owns one fresh temporary directory per run. It registers directory removal before creating the directory, then file removal before attempting the write. On failure a disconnected workflow context executes those steps in reverse order. Each cleanup step gets at most two explicit calls with SDK retries disabled. The caller decodes the cause, every cleanup error and the remaining steps from the terminal error details.

| Injection | Observed cleanup calls in order | Reported cleanup errors | State when the caller returned |
| --- | --- | ---: | --- |
| Cancel before writing | unlink, rmdir | 0 | Absent |
| Cancel after writing | unlink, rmdir | 0 | Absent |
| Lose write acknowledgment | unlink, rmdir | 0 | Absent |
| Also lose unlink acknowledgment | unlink, unlink, rmdir | 1 | Absent |
| Instead lose rmdir acknowledgment | unlink, rmdir, rmdir | 1 | Absent |
| Lose write acknowledgment and deny unlink | unlink, unlink | 2 | File and directory pending |
| Cancel after writing and deny unlink | unlink, unlink | 2 | File and directory pending |

The caller still received cancellation on the cancellation paths and a setup failure on the other paths. The file could be absent because the write never happened or because the first unlink succeeded. Both allowed directory removal. After two denials the original file still held the run's marker. The workflow left both steps pending, and test teardown reclaimed the private directory.

**Boundary.** A lost acknowledgment here means the activity changed disk and then returned an error. Cancellation was delivered at a barrier with no writer in flight. This leaves the [detached writer problem](#when-can-the-next-writer-reuse-a-workspace) open. An absent file is sufficient only with exclusive ownership and no later creation. The fixture has no recovery daemon and makes no attempt to undo a forge operation.

### Does bounded research improve coverage?

Run `DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./internal/runtime -run '^TestResearchBatch$'` from a Git checkout with local Temporal. The [comparison](../internal/runtime/research_batch_test.go) uses the sample issue about documenting local development. At one commit, find the commands to start the [stack, worker and Studio](https://github.com/tbhb-dev/temporal-interpreter/blob/64483fb4d5d85c9bf776b331e29e271a7102f8cd/README.md#L46-L58). The host supplies pinned excerpts to a typed graph. One script processes the batch or a foreach with concurrency two uses a scoped child per unique question. Both run the same Starlark line extractor. The host accepts a finding for the plan only when its ID, quotation, commit-specific line link and current head agree.

| Input | Verified plan coverage in both shapes |
| --- | --- |
| Three sources | 3/3 |
| Duplicate worker question removed before dispatch | 3/3 |
| Worker source omitted | 2/3, worker absent |
| Worker quotation points to stack line | 2/3, worker absent |
| Simulated head change on first script call | 0/3 |

Two repetitions of each case produced identical coverage. The single pass invoked one script per execution and took 357–890 ms across ten runs. Foreach invoked three and took 768–1014 ms. These times include starting and awaiting the workflow on a local service with a running worker. Source preparation and worker startup are excluded. No paid requests ran.

For a small common source budget, splitting deterministic extraction increased activity count without adding verified material. The host already chose the relevant excerpts. The scripts perform no independent retrieval. The plan here is a map of verified commands, and missing entries remain missing. This measures coverage and scheduling overhead. Model synthesis quality, token cost, external source latency and a push after the final check remain open.

### Can a publication permit expire safely?

The [withdrawal experiment](afakt-gaps.md#two-tests-for-independent-work) asks when an external write begins. Suppose a yes from `MayWrite` authorizes one publish request at tick 0. Withdrawal commits at 1. The permit expires at 5. At 6, a fully current destination read sees every commit through tick 6. Assume no other outstanding work and no further checks once the read shows absence. These are proposed rules in a model, with no real registry or Temporal worker involved.

| Worker checks expiry | Sends | Destination commits | Observed with worker expiry |
| --- | --- | --- | --- |
| 7 | — | — | Renewal refused because withdrawal already committed |
| 4 | 7 | 8 | Worker stalled after its check. Release closed at 6 and missed the write |
| 4 | 4 | 8 | Request was already in transit. Release closed at 6 and missed the write |

Reproduce with Python 3. Each triple gives the planned times absent a refusal.

```sh
python3 - <<'PY'
from itertools import combinations_with_replacement
times = list(combinations_with_replacement(range(2, 11), 3))
late = [(check, send, commit) for check, send, commit in times if commit > 6]
missed = [t for t in late if t[0] < 5]
print(len(times), len(late), len(missed))
assert (7, 7, 8) in late and (7, 7, 8) not in missed
assert (4, 7, 8) in missed and (4, 4, 8) in missed
PY
```

Observed `165 130 78`. Of 165 schedules, 130 allowed an unseen late write without expiry and 78 still did with expiry. These counts depend on the chosen ticks and say nothing about production probabilities.

Expiry reduces stale dispatches. It cannot establish absence at the destination. Even an extra read at 10 catches a commit at 8 and misses one at 11. For a hard guarantee, test whether the destination can atomically reject an obsolete generation at commit, including when withdrawal finds nothing to remove. Otherwise keep uncertain writes visible to reconciliation after withdrawal. The draft still needs to say who checks them and when that responsibility ends.

### When can two reasons share a pull review?

In the afakt draft at [323327fd9b](https://github.com/tbhb-dev/afakt/blob/323327fd9b237a88ae7f0bbc67f91007efb36cb7/docs/src/content/docs/knowledge/engineering/architecture/work-management/pulls.md#L64), closing a blocker without merging it requires a fresh judgment about whether the pull works alone. The head, item and plan can all stay the same. Can we fold this into an existing request until the reviewer begins?

Try one pending request prompted by an item change. The worker reads its inputs, claims the work, sends the inputs and records the agent ID. [RecordAgent follows CreateAgent](https://github.com/tbhb-dev/afakt/blob/323327fd9b237a88ae7f0bbc67f91007efb36cb7/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/review/activities.md#L28-L29). Insert one blocker closure into each of the five gaps before, between and after those steps.

**Counterexample.** Send the inputs, close the blocker, then record the agent. If the request stays editable until that last step, it now includes a question the reviewer never received. A lost start reply makes this interval longer.

Compare two proposed rules with Python 3. The first freezes at agent recording. The second compares the inputs and freezes them in one claim transaction before dispatch. Expect each cause to reach the reviewer, force a reread or require a successor request.

```sh
python3 - <<'PY'
def run(events, freeze):
    needed = {"item"}
    frozen = None
    for event in events:
        if event == "read":
            seen = needed.copy()
        elif event == "claim":
            if freeze == "claim" and seen != needed:
                return "reread"
            if freeze == "claim":
                frozen = seen
        elif event == "send":
            delivered = seen
        elif event == "record":
            if freeze == "record":
                frozen = seen
        elif event == "blocker":
            if frozen is not None:
                return "successor"
            needed.add("blocker")
    return "missing" if delivered != needed else "covered"

steps = ["read", "claim", "send", "record"]
orders = [steps[:i] + ["blocker"] + steps[i:] for i in range(5)]
for freeze in ("record", "claim"):
    results = [run(order, freeze) for order in orders]
    print(freeze, results)
    assert results.count("missing") == (3 if freeze == "record" else 0)
PY
```

Observed three missed causes with late recording and none with a checked claim. This model stops at the decision to reread or open a successor. It assumes serialized updates to one request and proves nothing about actual delivery, retry or progress.

In a real implementation, compare a durable revision covering inputs, eligibility and causes. Keep the claim immutable through retries, including a return to [Choosing after an invalid verdict](https://github.com/tbhb-dev/afakt/blob/323327fd9b237a88ae7f0bbc67f91007efb36cb7/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/review/index.md#L51-L55). A duplicate delivery of an existing cause should find its original request even after the claim. A distinct cause can update a pending successor. Recheck the current request when consuming a verdict.

## 2026-12-30 · First walking skeleton

This repository is independent of afakt. The question is whether a typed, executable graph is a good way to describe factory behavior. There is no dependency on afakt's architecture, deployment model, tooling or source tree. The graphs here are experiments. No proposed change to afakt follows automatically.

### What is worth inspecting

- Start with the [bounded fix loop](../examples/fix-loop.json). Follow the two failure tags into a shared fix node. Then read [the cycle check](../internal/engine/compile.go) and [the transition function](../internal/engine/state.go).
- Compare that to [the Temporal driver](../internal/runtime/workflow.go). It handles durable waits, activities and cancellation. The evaluator determines which effect is due and where the result goes.
- [Issue research](../examples/research.json) includes a Starlark transform, CEL eligibility, Cedar authorization, an agent and a human decision. [The agent notes](agents.md) distinguish protocol support from authenticated model execution.
- [The browser](http://127.0.0.1:5173/) shows the persisted graph of a selected run. Expand trace entries to inspect the input tag, visit count, next node, output and object key.

### Observed experiments

| Experiment | Observation | What it tells us |
| --- | --- | --- |
| Invalid graph | Unknown targets, incompatible records, missing fallback, invalid guards and unbounded cycles are rejected | Several classes of workflow errors can surface before starting Temporal |
| Ordinary recovery | Stopped the worker at approval step 5. Sent approval while offline. Restarted the worker. Run 1bbed4a2-2be6-46e6-a767-d22f95ec2942 completed with one output for each of six nodes | A durable human wait can survive a worker restart. This says nothing about crashes during external side effects |
| CI and review | Run 24e0ec2e-a2f9-4fce-8329-e2db8cbdc0f4 took both fix paths and reached the simulated merge | Distinct incoming tags let one node serve both failures |
| Exhaustion | With reviewPassAt set to 9, run 5b504296-c0eb-40a1-9038-1deec7dc179a exhausted fix at step 11 and waited at step 12. Rejection ended the run | The attempted third visit did not execute another fix |
| Webhook | A synthetic signed issues.opened payload sent twice through the tunnel produced one github-issue-899999999999997 run. Modifying the body invalidated its signature. The API and broker paths returned 404. Canceled the waiting test run | The public origin is isolated and issue IDs deduplicate deliveries. No actual GitHub issue was created |
| Local ACP | Run 7151ffc3-9d1d-4abb-84f1-1ead43bd3846 counted one worktree entry and read an empty first page of GitHub issues through the broker. The worktree was removed. Approval completed the run | End-to-end, sandboxed subprocess I/O works with the local ACP test double |
| Vendor adapters | All three responded to ACP initialize using protocol 1 inside the sandbox | This verifies the installed binaries and initial negotiation only |
| Studio | A temporary Chrome profile loaded React Flow and CodeMirror, validated an example, started it, approved the wait and observed completion | The main browser path works against the running services |

The IDs are local examples. They can disappear when the dev environment is reset. The [quick start](../README.md) uses fresh IDs.

### What surprised us

1. Exhaustion edges are part of the termination proof. A bounded node whose exhausted route returns to its predecessor can still cause an infinite traversal. Keeping those edges during the cycle check closes that hole.
2. An execution step and a node visit need separate identities. The exhaustion attempt has its own step but the visit count stays at two. The same distinction makes retries and stale human decisions easier to reason about.
3. A single JSON format is workable for the canvas and text editor. Layout is currently derived from breadth-first traversal and manual positions stay in browser memory. Complex loops need better edge routing.
4. Apple process startup requires common system sandbox rules on this host. The first restricted profile aborted before ACP negotiation. Importing system.sb and using a canonical, private scratch home allowed the adapters to initialize. Codex objected to a helper location under the system temporary directory.
5. There are several independent failure domains in one step. Temporal records the activity result, RustFS stores an event, PostgreSQL projects it, and NATS distributes updates. Reusing the event identity helps retries. It does not give a distributed transaction or exactly-once effects.

### What remains unproven

- The full Research → Plan → Build → Test → Review → Merge factory. Current tests simulate CI, review, revision increments and merge. No code is pushed and no PR is merged.
- A real vendor model turn, authenticated provider access, process recovery during a turn, and live interruption. ACP follow-ups queue until a turn ends.
- Durable external event routing beyond opening a test issue. A real factory needs head SHA correlation, stale-result handling and idempotent writes.
- Parallelism, joins, containers, child workflows, typed historical bindings, large object references, WASM validation and replay compatibility across interpreter changes.
- Host isolation against malicious workloads. The local editor can author scripts. The sandbox covers agent subprocesses only. There is no tenant or production security model.

### Pull experiment

**2026-12-30 update.** [Proposal 02 and its test model](asynchronous-events.md) exercise the first race. The ordering test passed 720 permutations with duplicate deliveries. On local Temporal, a replacement workflow worker retained B's green check while a simulated agent for A finished late. Only B's approval completed the workflow. The integration suite passed three consecutive runs. This experiment uses correlated test events and a simulated mutation service. Real webhook correlation and forge writes remain untested.

**Proposed after feedback from the afakt Conversations work.** Start with one simulated pull. Can a new head invalidate a running agent, an outstanding approval, and a queued merge request without leaving an old result eligible for the new head? No live merges or new GitHub subscriptions are required to test this.

Separate two lifetimes. The pull stays open across commits. A graph invocation works against one snapshot of the pull's head and intent. First try a long-lived Temporal workflow for the pull that runs one bounded graph at a time. Compare that to adding event handlers inside the graph only if the outer workflow cannot express a case we need.

1. Accept a durable event even during an activity or human wait. Serialize decisions in one place. Track delivery identity for duplicates. Reconcile current head and intent through an activity so an old notification cannot roll the pull back.
2. Give each attempt a generation. When the head or intent changes, retire the old generation before requesting cancellation. Clear its pending approvals and start a fresh scope with the new snapshot. A dropped item retires the generation and stops further work. Late completions stay visible in the trace.
3. Bind results to the subject, generation, head, intent version and pending invocation. Cancellation helps stop wasted work. The generation check protects the transition even when cancellation fails. An event may invalidate work without consuming another fix visit.
4. Make a separate service the only path to the simulated merge. It checks the caller's authority, current target, current intent and required evidence from trusted records. Enforce the expected head at the point of change. A graph-authored Cedar decision can add a restriction. It cannot waive these checks.

| Inject during the run | Required observation |
| --- | --- |
| Start an agent on A, push B, then finish the agent on A | Record the completion for A. No output or historical reference in B resolves to A |
| Receive green CI for B before the graph asks for it | Retain the evidence. When the wait opens, match the exact check and head without waiting for redelivery |
| Restart the worker, deliver green CI for A twice and a stale head notification | Keep B current. No duplicate transition or extra fix visit |
| Keep B but change intent while approval is pending | The previous decision cannot release the new wait, even with the same SHA |
| Return to A after B | A new generation prevents reuse of the old approval solely because the SHA matches |
| Drop the item while merge is queued | Refuse the queued mutation. If an external effect already committed, record the actual outcome and reconcile it |
| Delete the policy and review nodes and request merge directly | The service still denies the request without required evidence |
| Supply fresh evidence for the current attempt and repeat the merge request | Observe exactly one simulated mutation with a stable operation ID |

The [graph termination argument](interpreter.md#why-cycles-terminate) concerns a single attempt. Record-level work may wait indefinitely for outside changes. Count repeated failures at the appropriate lifetime so restarting an attempt cannot silently bypass an escalation rule.

### Conversations handoff

An agent can propose an editable draft in chat. A tab can show the exact revision, diagnostics and requested effects. Starting it should bind the conversation to the execution ID and pinned revision. An edit after start creates a new draft. Report completion, cancellation or a request for a decision back to the originating conversation.

The Work tab can derive rows from open waits instead of assuming fixed factory stages. Show the item, what it needs, who can act, the deadline if present, and a link to the exact invocation. A pull with two outstanding requirements can have two waits. Invalidate their actions when the generation changes. These are suggestions for the afakt RFC, not changes to that project.

### First operator feedback

The first studio kept the Issue input when switching to a definition that accepted Change. The engine correctly rejected it, but the UI had made it easy to submit the wrong record. The editor now keys draft inputs by the first accepted entry tag and its field schema. The bundled examples supply defaults. Other records start with empty strings, zeroes and false. Reset input replaces a malformed draft. Syntax errors identify the input or workflow editor.

A browser regression run reproduced the original mismatch. After the fix it switched to Change, recovered from malformed JSON, retained a modified review threshold across two switches, ran to escalation, and rejected the decision. This also uncovered and fixed a separate Reject endpoint bug. A second browser run approved the research example to completion. Both use temporary Chrome profiles. The production web build passes with a large-chunk warning.

### Repeat the recovery check

Start the fixture example in the studio and wait for review. In the worker terminal press Ctrl-C, leaving the server and containers running. Approve from the CLI with the recorded run ID and step. Verify the dashboard still shows the wait. Restart the worker, then inspect the trace. The ordered output IDs should be extract, eligible, authorize, research, review, complete, each once.

To exercise the public receiver without creating an issue, use a synthetic payload with a unique test issue database ID and a locally computed GitHub signature. Send exactly the same body twice. Expect two HTTP 202 responses and one run. Change one byte without resigning and expect 401. Never log the signature, the secret or the private key.

## 2026-12-30 · Verification and injected faults

[Reproduction guide and results](verification.md) · [Work list](../TODO.md) · [afakt gap review](afakt-gaps.md)

The verifier exercises the same Go transition functions with supplied effect results. A separate TLA+ model agrees on 1,456 prefixes in a bounded graph family. The comparison caught a deliberately altered initial state. Worker tests check example Starlark results against their simulation fixtures. Each comparison catches a different source of drift.

The most consequential finding remains the plan edit between publishing green and merging. A perfectly replayable workflow can still authorize an obsolete action if the forge acts on a stale check. Keep freshness enforcement at the mutation boundary as an open requirement.

The gap review makes Question a useful next experiment. Try one bounded pass per wake, including a replacement answer after a duplicate delivery. Review then adds retirement during agent work. Revisit Pull with those primitives. Treat all three designs as hypotheses.

## 2026-12-30 · Typed passes, Question and fork/join

[Walkthrough](v2.md) · [Generated models and a reproducible counterexample](verification.md#generated-v2-models)

The original fix-loop proposal now runs unchanged as a v2 example. On local Temporal, the serial graph reached merge in eight steps and parallel checks in nine, both on revision 2. An early parallel run failed decoding an empty activity contract on the wire. Keeping host retry metadata out of the payload fixed that failure. The branch wire test and an SDK test that blocks CI until review starts now cover the boundary.

With PostgreSQL and Temporal running, the CLI delivered a candidate twice, accepted it once and replaced it after completion. A new matching Question took the earlier-answer path and withdrew. The SDK clock also advanced through a daily reminder and a later withdrawal. A browser run exercised edge selection and editing, all three v2 scenarios, and answer replacement. ELK now lays out both graph versions. The web build reports a large lazy-loaded layout chunk.

A deliberately wrong but well-typed route bypassed acceptance. The offline domain check caught it. TLC reached the same unsafe state using the exported relation. This illustrates why independently authored properties matter. Checking the generated relation alone cannot reveal a transition that Go never emitted.

## 2026-12-30 · Review, typed children and forked simulations

[Walkthrough](v2.md#versioned-review) · [Independent checks](verification.md#independent-v2-comparison)

A v8 command arrived while the v7 judge was in flight. PostgreSQL showed Outdated before the activity returned. Its approval remained on v7 with counted false. Repeating the command returned accepted false. A maker conflict created a reserved Question. An operator answer of changes resumed Review without manual signal delivery. A sandboxed local ACP fixture also completed a review of the pinned test checkout.

The first multi-step stage uncovered an SDK decoding error. Deserializing the activity result into a value still holding the input map kept fields from the prior type. An exact record check caught it. Clearing the destination before decoding fixed the live run. The two mirror winners both occurred across repeated runs. A batch processed scores in order, and separate inputs reached the averaging failure and loop cap. Live release, hold and workflow-wide withdrawal were exercised. The SDK clock reached the timeout.

Browser checks expanded the Linux stage, paused at a breakpoint, forked Review with version 8, restored the original path, downloaded a regression and reproduced retirement from the CLI. The earlier editor, edge, Question and verification checks still passed. The race detector covered the IR, Review, runtime and verification packages.

The initial native Codex ACP prompt returned error −32603. It supplied no verdict and escalated to Question. A session handshake and an HTTPS request from Node had both passed. A check through the actual Codex app-server then failed on workspace routing and fetching rate limits. Supplying the system CA bundle and permitting system configuration and trust services in the dedicated sandbox made both app-server checks pass. A provider connection alone does not establish that a model turn succeeded.

One authorized retry through the same pinned definition and commit completed using Codex ACP 2.18.0. Codex returned an approve verdict while stating the manifest contained only an empty README and there was no executable code or test suite to assess. Review committed the structured verdict for v7. The input's maker and version were synthetic. This verified the live transport and eligibility check. It provided no evidence about source quality. No worktree or scratch home remained afterward. The earlier failed attempt is a separate run with an unanswered operator Question.

## 2026-12-30 · Claude and agy over ACP

[Permission matrix and session check](agents.md#tested-macos-sandbox-permissions) · [Try Review](v2.md#versioned-review)

Both new reviewers judged v7 at `051522d386`. The maker was the synthetic `builder`. The tree contained a single zero-byte README. Both returned `changes`, explained the missing content and qualified their findings. Studio showed each verdict as counted. The earlier Codex turn approved that same tree with a caveat. A typed reply and an independent reviewer still leave the acceptance criteria underspecified. A better comparison would pin a rubric and a change with a known defect.

agy 1.6.6 failed before a turn because its embedded language server could not bind 127.0.0.1 on an ephemeral port. Allowing a loopback listener was sufficient. The review completed without general outbound loopback access. A subsequent session check also passed with Node and adapter packages removed from the agy rules.

Claude Agent ACP 0.120.1 opened a session even when the selected login could not complete a turn. The first prompt failed with −32603 and Review created an operator Question. The CLI had reported `loggedIn` with `oauth_token` in an isolated home. Neither the worker nor its launch environment supplied an OAuth token variable. The native shell instead reported `claude.ai`. Offline login checks narrowed the difference to the native username, home path and the Apple Keychain helper. We dropped access to the alternate Anthropic account files and the sealed credential directory. The adapter's local usage command then reported a subscription, and a new run returned the counted verdict. The first Question remains separate. The initial error alone cannot tell us whether the provider charged for that attempt.

One session test also caught a CLI child writing to scratch after the adapter exited. Review now cancels the process group. All three session checks passed, and the two completed reviews left the test checkout clean.

## 2026-12-30 · Parallel review panel

[Walkthrough and limitations](v2.md#parallel-review-panel) · [Eligibility tests](../internal/review/panel_test.go) · [Temporal overlap test](../internal/runtime/v2_test.go)

A single live fork sent the same v7 subject and manifest for `051522d386` to the three reviewers. Codex approved because it saw no defect. Claude and agy requested changes because the tree contained only an empty README. Claude also observed that an intentionally empty placeholder could be valid. The operator Question stayed open with all three notes. Unanimity prevented a split from becoming a counted verdict. This repeated the earlier independent runs and showed that the disagreement concerns what to accept, even when the reviewers agree on what they saw.

With deterministic votes, Studio exercised the complete Question round trip. An operator answer of `changes` resumed the panel without another fork. Majority counted the same split directly. A different run advanced to v8 with all three seats pending. All three late v7 notes survived and none counted. The simulator explored 42 states and 41 transitions without a violation under the supplied scenario. This is bounded evidence. The Go decision tests separately cover all eight binary ballots under both policies plus unavailable, maker conflict, edited evidence and retirement cases.

A result from a sibling must not invalidate an outstanding vote. Incrementing the shared review sequence for each completion would do exactly that. Reserve a seat and update only its evidence, then advance the sequence at tally. The join checks the shape and names of the votes. PostgreSQL checks their provenance and freshness. The same split takes two different paths without changing the fork.

## 2026-12-30 · First issue to tested patch

[Walkthrough](v2.md#software-factory) · [Runtime checks](../internal/runtime/factory_test.go) · [Record checks](../internal/review/factory_test.go) · [Fault scenario](../examples/scenarios/factory.json)

The live run `a8ea44d7-5493-4701-b2eb-83a20d4443fa` read [issue 1](https://github.com/tbhb-dev/temporal-interpreter-test/issues/1) in one broker attempt at base `051522d3863a764fd53e3e44c659f686753d719a`. Codex built a dependency-free module. Node passed all eight issue examples and two extra Unicode checks. Claude and agy approved independently. Codex agreed in its advisory seat. Four model turns, zero repairs. The downloaded patch matched SHA-256 `f1e59da0546b0e2e90535bc9b38bec03aeca7b463fd2fecff6778ca19704cbcb` and passed `git apply --check`. The test repository stayed clean.

The fixture failed on the first example, repaired once, passed all ten checks and reached review. It exposed a useful distinction. A patch retry needs fresh evidence, while a broker retry should stay within one node visit. [Failsafe-go](https://failsafe-go.dev/retry/) handles the second case. A scripted HTTP server exercised 502 → 503 → 200, exhaustion, cancellation, malformed data and terminal 403 and 429 responses. This run only introduces service resilience at the issue read. Paid turns have no automatic retry.

The factory scenario explored 300 states and 299 transitions with all 15 nodes covered. TLC checked the exported relation in `spec/check.sh`. Verify substitutes settled broker outcomes, test outcomes and complete ballots. It exercises retirement before tally, unavailable votes, repair exhaustion and operator resolution. It abstracts away network timing, worker loss and individual provider internals. The generated relation shares Go's transition logic, so it cannot independently establish that the Go policy is correct.

## 2026-12-30 · Selective dispatch and loop exits

[Guard semantics](v2.md#grouped-routes) · [Loop semantics](v2.md#loop-exits) · [Eligibility tests](../internal/ir/decision_test.go)

Four local Temporal runs exercised the new controls without using provider credits. Both checks ran in `e7312b72-ead2-4de6-95d6-a99857d20176`. Changing just the match mode in Studio selected only the browser check in `0624d0de-eecb-4a76-b232-20033fc59199`. The draft in `37b8bc8b-9bd7-4b29-a193-e993a14608a2` skipped every check and the empty race returned Skipped. In `f57d179f-6042-433e-9729-8e336fa20f6d`, the three visits continued, returned normally and broke on the last permitted visit.

A race can cancel a scheduled loser before the activity starts. The [overlap test](../internal/runtime/control_test.go) now holds both activities until they have started. Twenty repeated runs passed. The independent comparison matched 2,244 prefixes, including 341 for loop exits. The separate withdrawal counterexample in the verification script still reproduces as expected.

## 2026-12-30 · Replay across interpreter changes

The [replay suite](verification.md#temporal-history-replay) ran locally against six parent and four child histories, plus a prefix of Question while asleep. The pre-selective Contest still chose east. The loop returned continue, normal completion and break from three children. Question re-entered at step 6 after its wake and accepted the answer without sending another question.

Several stored races had both activity results by the time the winner was recorded. To actually exercise cancellation, an isolated local queue ran the selective fixture with a heartbeating server branch and a web branch that waited for server startup. Web won and the service recorded a cancellation request. No provider call was needed. Cleanup after the request remains a separate experiment.

An unconditional test timer broke replay at the first activity. A version marker preserved the older path while the fresh timer test advanced one second. The Go suite, vet and replay race checks passed locally. These captures preserve execution relationships but carry no trustworthy mapping to exact worker commits. Record the producing revision alongside future captures.

## 2026-12-30 · Two deliveries, one repair

[Pull event handling](afakt-pull.md#dispatching-a-pull-wake) now binds the bundled graph to NATS. The first signed local test deliberately had no subscriber. After the sweep, two concurrent reasons and their duplicates produced one prepared child. Replacing the Temporal worker and changing the head retired that reservation. The next job on the old commit took the stale path. A third affected generation exhausted the budget. The integration test passed again with the Go race detector. The Studio run detail returned the expected inbox and repair counts.

The test branch [spike/pull-event-repair](https://github.com/tbhb-dev/temporal-interpreter-test/tree/spike/pull-event-repair) adds just an Actions workflow. Importing the missing slugify module reproduced the failure locally. The App listed the expected subscriptions and its read-only commit lookup succeeded. The first draft creation attempt lacked write access, so we tested the paid path against the local reproduction.

One operator-approved Codex ACP turn used an isolated fixture reservation and the actual branch commit `e3b7180970c2963b452b64190b831e20d54949eb`. Its local proposal applied cleanly and passed the ten host acceptance checks. No repair was pushed. A separate local Studio fixture, `pull-42-8`, shows the NATS path with a simulated push, failed job, requested change and stale result. The two typed reasons share one reservation. The fixture uses no paid turn.

### Public webhook round trip

After write access was granted, opening [draft PR #2](https://github.com/tbhb-dev/temporal-interpreter-test/pull/2) started [the PR owner in Studio](http://127.0.0.1:5173/#run/pull-1518658757-2). Its first pass took `pullEvent → refreshHead` and slept. The [slugify job](https://github.com/tbhb-dev/temporal-interpreter-test/actions/runs/52887685842/job/163731797996) failed at the missing module check on the same commit. The inbox recorded `job/163731797996` and the same Temporal run took `pullEvent → fix → startFix`. One child prepared a fixture request with reason `FailedCI`. The owner returned to sleep. No additional model call or push occurred. The requested-change path still has local integration coverage only.

### From a failed job to a reviewed commit

The operator granted a fresh Codex repair on PR #2 and up to one correction with independent re-review. The existing owner started `pull-1518658757-2-fix-1-delivery` from its original reservation. Codex produced the same module as the earlier local proposal. Commit `f4f294e672237e29d4ae670d9b6ae94d225e135e` passed all ten sandboxed checks. Claude and agy independently approved the full diff from `051522d` including the workflow. Its SHA-256 was `eafde02d65def552ecd04ac13857284ea484e043d493e16029b0238ba73447ad`. Cost in turns was one build and two reviews.

The installed pre-push guard rejected the original `spike/` destination. A dry run confirmed the branch rule and the API confirmed PR #2 still pointed at `e3b7180`. The child stopped at [an operator Question](http://127.0.0.1:5173/#run/operator-pull-1518658757-2-1). The local commit, both verdicts and the test output survived. A useful failure to inject in future tests is a denied destination after review. Moving a reviewed commit to a new pull changes the identity of the owner even when the diff stays identical.

With separate authorization, the operator path rechecked the votes, diff digest, parent and base, then pushed the signed commit unchanged to `agent/slugify-repair` using the normal hooks. [Replacement PR #3](https://github.com/tbhb-dev/temporal-interpreter-test/pull/3) created a [new owner](http://127.0.0.1:5173/#run/pull-1518658757-3). Its signed [success receipt for job 163744611026](https://github.com/tbhb-dev/temporal-interpreter-test/actions/runs/52891578928/job/163744611026) matched GitHub's job and commit. The graph took `reconcile` and reserved no repair. The original delivery still records its blocked push. The replacement's green result belongs to the replacement. Recovery used no additional model calls. Future paid grants check the allowed branch before starting Codex.

The replacement was marked ready. The repository merge tool checked `--expect-head f4f294e672237e29d4ae670d9b6ae94d225e135e` and refused the dry run because GitHub returned no review decision. GitHub showed zero reviews. The two ACP votes decide whether to publish. Merge separately requires GitHub's `APPROVED` decision and the workspace's review and check evidence. Auto-merge was disabled. Closing #2 as superseded produced `confirmClosure` and withdrew the outstanding Question. Issue #1 stayed open.

### Whose session signed off?

The commit for PR #3 carried the outer Codex session's Git attribution. The earlier ACP client discarded its sessions. We cannot reconstruct the builder or reviewer launches from their text. That run remains historical evidence, with no retroactive approval.

Setup-only sessions with the installed adapters reported Codex ACP 2.18.0 with `gpt-6.3-astra` and low effort, Claude ACP 0.120.1 with `default` for both fields, and Antigravity ACP 1.6.6 with `gemini-4-neon` and high effort. The Claude usage fallback was tested with a synthetic completed-turn transcript. No paid turn was needed. A synthetic message passed the installed `tbhbdev identity trailer` and `identity check` commands. The hooks retained the ACP line and added the outer session as a second author. The [local review fixture](http://127.0.0.1:5173/#run/93b47153-09e8-4b06-b8bd-a84b08a4632b) linked its verdict to a PostgreSQL session record without issuing a real trailer.

### A seventh Studio tab stalled before navigation

The run API and HTML responded in under 100 ms while a new Chrome tab hung. In an isolated Chrome profile the first six tabs each held an HTTP/1.1 event stream. The seventh timed out waiting for the document. A separate HTTP client could still connect. Restarting the Go API had also left open browser connections at the Vite proxy without corresponding upstream connections.

Studio now shares one EventSource through a [SharedWorker](../web/src/events.worker.ts). Browsers without that API connect only while visible. The development proxy closes an interrupted downstream stream so EventSource can reconnect. Vite explicitly allows the bundled examples folder because preloaded imports sometimes arrived before Vite discovered them after a restart.

To reproduce, open the same completed run in eight tabs of one browser profile. Check the run inspector and Live indicator in every tab. Close the first tab, reload the last, and start another local fixture. In the isolated retest, tab seven was ready in 506 ms. With five-second polling disabled in the test browser, all seven remaining tabs received the new run in 409 ms.

### 2026-12-30 · Visit evidence and offline forks

[Reproduce in Studio](studio.md). A selected wire describes the definition. A selected visit identifies one decision. An earlier true predicate and an earlier matched branch are different evidence. The first can be tested hypothetically, the second comes from recorded decisions. For older rows without those decisions the UI can still show the recorded destination and available sources.

The Chrome walkthrough changed the first Fix result in CI and review from revision 1 to 2. The original execution remained eight visits. The downloaded regression produced Test → Fix → Test → Review → Merge in the Go CLI with zero violations on that path. The browser also reproduced node order for the factory, versioned review, build and race, loop exits, batch and one pull pass. This checks an offline reconstruction. It makes no claim about replaying individual model turns, external system state or child internals.

Reconnecting Test directly to Merge bypassed Review and made its prior-result binding invalid. The server refused the edit and the draft stayed unchanged. Reconnecting the final decision in Selective checks to another compatible end worked and was undoable. Extracting two inserted scripts created a stage with a three-step body. The [fixture tests](../web/test/fixtures.test.mjs) cover conditional joins, concrete race winners, child exits and omitting patch bodies from simulated factory test outcomes.

The local stack had nine older pull receipts. Their first step was never stored. Migration 007 preserves that uncertainty. New inbox rows record the first step in the same transaction as the disposition. The isolated [pipeline test](../cmd/server/pulls_test.go) checked duplicate deliveries, conflicting content and duplicate observations under different delivery IDs with real Postgres, NATS and Temporal. No new external GitHub write or model call was needed.

## Score tree

2026-12-30 · [Studio walkthrough](v2.md#score-tree) · [Fault injection](verification.md#partition-faults) · [Tests](../internal/runtime/hierarchy_test.go)

The experiment asked whether a tree makes the parent cheaper. Both local runs consumed scores 1 through 17 with concurrency four and returned a total of 153, count 17 and mean 9. The flat graph copied each score in a `foreach` child then summarized in a parent script. The tree used eight mapper children, seven reducers and a separate scorecard call. These numbers are a single observation of different implementations. The tree also writes per-partition traces.

| Local Temporal run | Parent events | Parent bytes | All events | All bytes | Elapsed |
| --- | ---: | ---: | ---: | ---: | ---: |
| Flat | 179 | 49,228 | 366 | 101,173 | 7.13 s |
| Tree | 65 | 18,139 | 550 | 191,060 | 7.16 s |

Measured elapsed time between first and last parent history timestamps. Bytes sum the protobuf sizes of individual history events, following every child start recursively. They exclude storage overhead and PostgreSQL. The parent had 64% fewer events. Total bytes nearly doubled. Keep the flat option for small batches. The extra histories buy parent isolation. Reduce repeated payloads before scaling this design to large artifacts.

| Intervention | Observed on local Temporal |
| --- | --- |
| First score −1 | One fallback ran. Recovered indexes 0 and 1. Count 17, sum 151. |
| First score −2, partial enabled | Both attempts failed. Count 15, sum 150, missing indexes 0 and 1. |
| Same −2, strict handling | Failure reached four generations. Nine partitions completed, one canceled and one never started. The parent followed `failure` to `unavailable`. |
| Cancel during a 140-record input | All 14 started partitions recorded cancellation. No running child records remained. |
| Publish a rounded scorecard and run both parent revisions on the same 17 scores totaling 155 | The original child truncated the mean to 911 hundredths. The new revision returned 912. Loading a parent by exact references reproduced its original digest. |

The [offline planner tests](../internal/hierarchy/tree_test.go) cover empty and uneven partitions, repeated values, 1,024 inputs across 341 partitions, missing paths, failed reducers and preflight limits. The example scenario visited 11 states and 11 transitions. Chrome checks covered deep linking to a child tree, following a leaf to its Temporal history, switching visits, incompatible revision rejection and all three offline interventions. No model calls or forge mutations were part of these checks.

## 2026-12-31 · One verdict can still produce two approvals

[Ten traces, commands and limits](fault-campaign.md#does-a-valid-review-prevent-another-turn-and-another-post)

One scripted reviewer launch produced two identical approvals after either a stale retry or two concurrent empty reads. Reserving the publication intent before sending kept both runs to one write. A later positive read resolved a lost reply. Interrupting before send instead left zero writes and two completed workflows reporting unresolved. Losing the local receipt while reads lagged also brought the duplicate back.

A stored verdict with no publication needed only a POST after lookup. An already published verdict needed neither another turn nor another write while its receipt survived. A new claimed request on the same commit needed both in this fixture. Whether to permit another send after an inconclusive read remains a separate recovery decision.

## 2026-12-31 · An empty current read can precede two commits

[Recovery matrix and reproduction](fault-campaign.md#can-an-operator-safely-authorize-a-resend)

Delay the original POST, read an empty list, authorize one resend, finish the replacement, then deliver the original. Both committed. Waiting avoided the duplicate but stranded a truly dropped request. A simulated destination checking the same intent at commit stored one approval in all three schedules. A second lost reply showed that a one-use grant limits attempts without guaranteeing one effect. Reconciliation also replaced receipt 2 with 1 when both copies became visible.

## 2026-12-31 · A stale response after a known duplicate

[Schedule, evidence and limits](fault-campaign.md#what-survives-a-late-duplicate)

The first-match publisher reported review 1 even after a current GET returned both 1 and 2. Keeping all observed IDs per intent exposed the conflict. A delayed response containing only 1 or no matches could not erase it. A new same-head request retained its own review 3. Earlier callers still saw success before the duplicate appeared. A consumer needs a separate rule for acting on that provisional evidence.

## 2026-12-31 · Approval history and merge eligibility

[Thirteen schedules and reproduction](fault-campaign.md#does-dismissal-restore-eligibility)

After observing a duplicate, dismissing either copy left one active approval and two historical IDs. A veto on historical conflicts held the merge. Counting current approvals alone permitted it. If dismissal preceded the first scan, retaining only active IDs missed the conflict. A late dismissal or duplicate still passed simhub's SHA check, while a changed head returned 409. No real merge was attempted.

## 2026-12-31 · Newer evidence delivered first

[Signed webhook schedules and routes](simulators.md#when-a-delayed-failure-still-starts-a-repair)

The current pull owner prepared a fixture repair for a delayed failure after a successful rerun and for a delayed request for changes after dismissal. It archived a failure on A while at B and started work after a return to A. A transient empty association lookup lost the observation even after an identical redelivery. The next comparison is to recheck the reason and recover missing associations without treating every unrelated job as permanent work.

## 2026-12-31 · Two kinds of empty dispatch

[Bounded recovery and reason checks](simulators.md#can-another-read-recover-the-right-work)

Two extra lookups recovered up to two transient empty associations without duplicate repairs. The third empty response exhausted the budget one read before discovery. Revalidating the job attempt or review filtered stale reasons with current reads, but prepared both stale repairs when reads lagged behind newer webhooks. An obsolete reason and an unknown association produced the same empty target list.

## 2026-12-31 · Signed evidence during read lag

[Eight comparisons](simulators.md#when-the-webhook-is-newer-than-the-read)

A higher attempt of the same run or a dismissal naming the exact review prevented stale work despite lagging GETs. Dropping either delivery reproduced the stale repair. A higher attempt reporting only a different job exposed the distinction between invalidating an old failure and establishing a new success. The comparison ends at dispatch.

## 2026-12-31 · A pending check can outlive retirement

[Reservation interleavings and transaction counts](simulators.md#can-a-retired-failure-still-reserve-work)

A joined read waited on the owner while the other transaction retired the inbox reason. After the lock cleared the worker still prepared one repair. Rejecting the overwrite in the same transaction as reservation rolled back the repair and three graph events. One activity retry observed retirement. An invalidation after commit could no longer retire pending work.

## 2026-12-31 · Two reasons for one prepared repair

[Claim and launch comparison](simulators.md#which-reasons-survive-until-launch)

After a green rerun, the review attached to a CI repair could still require work. A late dismissal left only the job. Comparing the complete active set at launch stopped obsolete work and refused to silently absorb a new finding. A separate decision recovered the three changed cases with surviving work. Launches here are PostgreSQL rows.

## 2026-12-31 · A cleanup candidate became live again

[Read-only report and timeline](durability.md#read-only-evidence-report)

The first of two chains closed earlier but controlled the later deadline. A third chain registered after the shared patch appeared as a candidate, read it across rollover and extended retention. A known abandoned upload passed its grace period while unknown ownership stayed protected. All four fixture bodies verified after the report.

## 2026-12-31 · Waiting for a lock did not refresh the read

[Seven final-check schedules](durability.md#a-late-reader-at-the-cleanup-boundary)

An UPDATE checking for no readers marked an object even after blocking behind a reader transaction. A separate check after locking saw the new reference under Read Committed. With the order reversed, a foreign key protected existence but allowed a reference to a marked object. A locking selection refused the reference. These were simulated marks only.

## 2026-12-31 · A retry in the same graph visit

[Deadline validation and ten live schedules](durability.md#a-durable-retry-after-deadline)

A recorded Retry-After survived worker replacement and an early wake across rollover. The negative control lost the hint before storage, then made a second HTTP request before the deadline in the same fetch visit. Pre-recording an outstanding read prevented the extra request but ended uncertain. One count cannot stand in for service requests, activity attempts and graph visits.

## 2026-12-31 · A queued merge after a plan change

[Compare trusted plan versions with bare wakes](afakt-pull.md#when-the-plan-changes-under-a-queued-pull)

Both adapters discarded a held approval after duplicate notifications and proposed it after a missed pair. The destination rejected both stale proposals. An existing queue entry still merged when withdrawal lost. The fixture needed the saved plan 8 evidence to attribute the gap after a subsequent edit to plan 9.

## 2026-12-31 · The same merge evidence with opposite verdicts

[Enumerate merge positions around an edit and reapproval](afakt-pull.md#can-the-owner-reconstruct-eligibility-at-merge)

Three of six observation groups admitted both outcomes with current reads. Freezing the open view raised that to five. Two schedules gave the wrong answer even when both reads occurred at the same local version. A delayed merge notification did not distinguish them.

## 2026-12-31 · Which token should an author edit?

[Six Go API probes](../authoring/locations/README.md)

CUE and HCL retained earlier declarations after deleting a retry expression. Both lost later structure in this case. Two CUE paths shared one typo. The imported type was a related location. An imported Jsonnet function produced identical JSON from different branches. The path alone could not decide which line to edit. The range checks refused a stale main file and a changed CUE import.

## 2026-12-31 · One guard, several source spellings

[Underline score in review.score >= 3](../authoring/locations/README.md#underlining-score-inside-a-workflow-guard)

All six exporters preserved the guard. Four fixture mappings located the escaped token after decoding, with template-specific assumptions for Jsonnet. Splitting the name across two literals eliminated a single edit range. HCL block decoding accepted a number as text, while checking the expression before conversion exposed its original type.

## 2026-12-31 · A deadline for starting a read

[Five busy schedules and four overlapping read orders](afakt-pull.md#a-busy-owner-and-two-outstanding-reads)

A cap bought two ticks at the cost of two discarded reads on a stream of distinct deliveries. Filtering replays helped when the same delivery recurred. After a missed push, accepting the last response and accepting the highest request number each installed the old head in one order. The next quiet read repaired the view.

## 2026-12-31 · Same head, different review scope

[Git and simhub across nine publication schedules](simulators.md#the-review-diff-and-the-integrated-tree)

Moving main to a parallel change kept the review diff while changing the integrated tree. Moving it to an ancestor of the reviewed head changed the diff while keeping the integrated tree. The simulator accepted an approval in both cases after a stale read or a late base change.

## 2026-12-31 · Green after dismissal

[Order check writes and retain signed dismissal evidence](durability.md#a-delayed-green-check-after-dismissal)

A late write for the correct review ID overrode a newer negative conclusion. A simulated revision check rejected it. A frozen list plus a forgotten or missing dismissal manufactured a newer green decision that all three destinations accepted. A synchronized read repaired the state.

## 2026-12-31 · An approval listed before the worker started

[Three visibility and rollover probes](durability.md#which-run-is-waiting-for-approval)

A wait category survived rollover and remained searchable after approval unless explicitly cleared. Updating the old run variable while building the next input made a pinned query on the predecessor show the successor's digest. Passing a separate value preserved the old digest. Only the successor had the applied receipt.

## 2026-12-31 · Which answer was rejected?

[Exchange two command IDs and compare durable state](durability.md#can-studio-reconstruct-a-question-receipt)

The normalized Question records were identical after a rejection and withdrawal in either command order. Recording the candidate ID as it disappeared distinguished the outcomes. A receipt collision rolled back the answer and left the command pending for retry.

## 2026-12-31 · Replacing a counted operator verdict

[Seven Review and Question schedules](durability.md#replacing-the-answer-after-review-finishes)

When both answers arrived before consumption, Review counted changes. When it read the approval first, the same final Question left a counted approval even after a forced read. Repeating approve also advanced the wake sequence. The existing dispatcher did not select the finished Review.

## 2026-12-31 · A locking read mixed two answer versions

[Hold the Question wake insert and queue a reader](durability.md#a-new-answer-beside-an-old-wake)

A locking query saw the replacement as settled yet returned the earlier wake. Checking only pending and the wake number would have admitted the prior approval. A new statement after lock acquisition saw both parts of the replacement.

## 2026-12-31 · A read made an older answer win

[Eight prior-answer schedules](durability.md#which-prior-answer-gets-offered)

A fresh ReadQuestion activity and a rejected replacement both moved an older answer ahead of a newer one. Replaying the same activity token did not. The offer kept the earlier text even when its source changed twice before withdrawal.

## 2026-12-31 · A replay that silently changed targets

[Two negative controls on the saved Review history](verification.md#same-routes-and-result-different-activity-inputs)

Changing the logical run ID altered four activity calls. Replacing the subject altered two. Both mutations preserved SDK compatibility, route traces and the final result. The replay suite now compares the target, token, operation and typed input of InvokeV2 calls against the histories.

## 2026-12-31 · Child code changed under a compatible parent replay

[Cross-check child definitions at dispatch](verification.md#a-parent-can-replay-with-a-different-child-definition)

Incrementing by two instead of one left the saved loop replay at 3 but produced 4 with fresh children. The parent replay sent a different graph revision on all three starts. All four unmodified parent and child pairs agreed on IDs, inputs and results.

## 2026-12-31 · Replaying a changed retry budget

[Four worker registries with identical activity arguments](verification.md#same-operation-key-different-delivery-limits)

SDK replay accepted changing ReadReview from three attempts to one. A fresh activity with one transient failure stopped on its first attempt. The original settings recovered on the second. Replay now compares the scheduled retry limit and start-to-close and heartbeat timeouts.

## 2026-12-31 · Time left in a pass after the server suggests rollover

[Four history count trials](durability.md#how-far-past-a-history-suggestion)

With the count suggestion set to 55, the first flagged task was at event 57. Runs ended at 71 or 89 events depending on the pass. The legacy input stayed in one run through 161 events. A one-pass bound rolled before the suggestion.

## 2026-12-31 · One pass can keep starting children

[One, sixteen and sixty-four attached children](durability.md#a-suggestion-inside-one-fan-out)

With a host limit of one pass and sixteen available slots, all 64 children completed in one parent run. The parent issued 48 starts after the first rollover suggestion. Copies of the definition made up 40,832 of the 46,838 child argument bytes.

## 2026-12-31 · A script child compiled the parent catalog

[Measure a smaller normalization definition](durability.md#does-a-script-child-need-the-entire-parent)

Keeping the normalization body and all type declarations saved 85,632 bytes across 64 starts and preserved the doubled scores. A parent-only registered activity prevented the script child from compiling on a worker lacking the operation. The smaller definition has a distinct revision.

## 2026-12-31 · A smaller start can produce a larger history

[Replay a script with a missing or changed definition](durability.md#where-does-the-pinned-definition-live)

Passing a revision cut the start input from 2,167 to 195 bytes. A worker preload required the original definition at replay. An Activity result preserved replay and made the history larger than inline delivery. Both reference paths rejected a changed script before fresh execution.

## 2026-12-31 · A successful rerun beside a failed partition

[Compare the children handler with Temporal after terminal write failures](durability.md#whose-partition-result-does-studio-show)

The first map evaluation failed and its failure row committed. All three terminal save deliveries reported an error. A second execution on the same path succeeded with total 7. The children handler still returned only the first execution's failed row. Losing all three saves before SQL instead left a running row that the rerun replaced.

[Terminating the tree root](durability.md#two-closed-workflows-still-marked-running) closed both Temporal executions while both partition records still said running. Canceling the root instead left both records canceled.

## 2026-12-31 · A decline got HTTP 200 after the next gate opened

[Two approvals and a delayed vote](durability.md#two-successful-replies-for-one-approval)

Both opposing votes received 200 while the worker was offline. Run detail stayed identical. The first delivered vote won. A decline checked at gate one and sent during gate two also received 200, while a fresh submission for gate one received 409. Neither decided gate two.

## 2026-12-31 · Release accepted on both sides of a timeout

[Selection order across worker downtime](durability.md#which-clock-closes-a-selection)

Both requests got HTTP 200. Signal at event 18 and timer at 20 yielded release. Reversing the order yielded timeout. Delaying the selecting Activity reply also let a four-second selection accept release after more than five seconds of visible wait.

## 2026-12-31 · A duplicate event changed which command the API accepted

[Replay the previous waiting record during a selection](durability.md#can-the-same-wait-record-reopen-an-old-step)

A direct store redelivery left the trace unchanged and reset status to waiting. The old decline got 200 and the current release got 409. Conditioning the SQL status update on a new event prevented regression but could not repair it by repeating the current event.

## 2026-12-31 · One Activity token published two different requests

[Open R9 between deliveries of the R8 publisher](fault-campaign.md#can-one-retry-publish-the-next-request)

R8 committed and lost its reply. Resolving the current request on retry launched R9 and returned its review ID while R8 remained unresolved. Reusing the original intent recovered R8 or reported uncertainty under stale reads. Both approaches eventually produced identical counts after explicit reconciliation and separate successor dispatch.

## 2026-12-31 · Two complete review lists with opposite current verdicts

[Reverse the order of two distinct same-head requests](fault-campaign.md#does-a-higher-review-id-identify-the-current-request)

The same reviewer could have changes at ID 1 and approval at ID 2 with either verdict current. Replaying R8 added no third review. Matching the current request distinguished the histories and returned unknown when only R8 was visible.

## 2026-12-31 · One write can still return the wrong verdict

[Compare opposite verdicts under three destination rules](fault-campaign.md#what-if-the-same-request-carries-opposite-verdicts)

Including verdict in the key allowed both writes. Using only request identity returned HTTP 200 with the other writer's verdict. Comparing the stored decision before replay returned conflict, preserved exact retries and allowed a new request.

## 2026-12-31 · Did separate searches improve the plan?

Run `RESEARCH_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestResearchRetrieval$'` with commit `07f36a7733bfb14abdbbad7b6e5676596d979ca2` in Git history. The [retrieval comparison](../internal/runtime/research_retrieval_test.go) follows the [shared excerpt trial](#does-bounded-research-improve-coverage). It asks for the runtime and README portion of a plan to move Studio and the API from ports 5173 and 8090. No ports are changed.

Search the pinned README, cmd, web/src and Vite configuration with Git. Keep at most nine matching lines in Git order. Compare one search for either port with independent searches per port. Score after selection against nine source locations. Count a component only when all its required evidence survived.

- Guide needs the [Studio link](https://github.com/tbhb-dev/temporal-interpreter/blob/07f36a7733bfb14abdbbad7b6e5676596d979ca2/README.md#L19) and [both port entries](https://github.com/tbhb-dev/temporal-interpreter/blob/07f36a7733bfb14abdbbad7b6e5676596d979ca2/README.md#L97-L98).
- CLI needs the [API base URL](https://github.com/tbhb-dev/temporal-interpreter/blob/07f36a7733bfb14abdbbad7b6e5676596d979ca2/cmd/flow/main.go#L152).
- Server needs the [listener](https://github.com/tbhb-dev/temporal-interpreter/blob/07f36a7733bfb14abdbbad7b6e5676596d979ca2/cmd/server/main.go#L68) and [both host and origin checks](https://github.com/tbhb-dev/temporal-interpreter/blob/07f36a7733bfb14abdbbad7b6e5676596d979ca2/cmd/server/main.go#L380-L384).
- Studio needs [both its own port and the API proxy target](https://github.com/tbhb-dev/temporal-interpreter/blob/07f36a7733bfb14abdbbad7b6e5676596d979ca2/web/vite.config.ts#L8-L14).

| Selection | Matches | Retained | Relevant | Complete components |
| --- | ---: | ---: | ---: | ---: |
| Combined | 16 | 9 | 7 | 3/4 |
| Separate, limits 4 and 5 | 16 | 9 | 8 | 3/4 |
| Combined excluding Go tests | 9 | 9 | 9 | 4/4 |
| Separate excluding Go tests, 4 and 5 | 9 | 9 | 9 | 4/4 |
| Separate excluding Go tests, 3 and 6 | 9 | 8 | 8 | 3/4 |
| Same 3 and 6, share unused slots | 9 | 9 | 9 | 4/4 |
| Share unused slots with tests included, 3 and 6 | 16 | 9 | 7 | 3/4 |

The extra relevant line from splitting found the Studio port but still missed its proxy. Filtering to the requested scope improved both approaches. The 4/5 allocation fits the observed distribution exactly. Moving one slot to API left an unused slot there and dropped the Studio port. Filling unused slots from the remaining results in query order recovered the port. With tests included both searches filled their allocations. Sharing alone freed no space and both Studio lines were missing.

This measures retrieval and deterministic grouping on one small task. A full implementation plan would also need test updates. Excluding them here follows the scoring scope. The experiment counts lines, not tokens, and leaves model synthesis and human judgment of plan quality open.

## 2026-12-31 · A repair lease accepted a branch that returned to A

[Eleven local Git schedules](afakt-pull.md#what-does-a-repair-branch-lease-remember)

A lease expecting A blocked B and a deleted branch. It accepted A after a rewind or recreation. An atomic pair with a generation update detected a cooperating writer's return. A non-atomic push reported failure while publishing the candidate. Naming the second lease without sending that ref did not block publication.

## 2026-12-31 · A create-only receipt lease allowed a second branch update

[Retry after losing a push result](afakt-pull.md#can-a-receipt-ref-prevent-a-second-push)

Rewind C to A while preserving the receipt. Repeating the same atomic push moved the branch back to C. A different proposed receipt at the same name forced a conflict. Deleting the receipt removed that protection. When another writer had already installed C, the retry could create the receipt without changing the branch.

## 2026-12-31 · The same CI job could link to zero, one or two repairs

[Reorder delivery finalization and CI observations](afakt-pull.md#which-publication-does-a-ci-job-confirm)

Finalizing an uncertain push first could leave the matching job in the inbox without a CI receipt. Job first produced ci_success even after an uncertain finalizer. With two publishing generations naming the same candidate, one job supplied both receipts. Commit evidence alone could not identify a particular push.

## 2026-12-31 · Two deliveries, one inbox event and a stale owner

[Race dispatchers on a duplicate job](afakt-pull.md#one-inbox-row-and-two-owner-changes)

A second dispatcher moved the owner from B/2 back to A/3 while the only inbox event still described B/2. The owner treated that failure as superseded. Serializing before checking for duplicates kept B. In a separate serial trial, a stale first read survived two fresh duplicate lookups. A distinct job restored B.

## 2026-12-31 · Reading A then B produced two different review outcomes

[Replay a signed review after the pull snapshot recovers](afakt-pull.md#a-real-review-behind-a-stale-pull-snapshot)

A second delivery read the right head too late to change the archived observation. Rechecking before intake started one repair. The same intervention started a repair for a dismissed review when its dismissal webhook was lost. A later push alone left the live objection archived.

## 2026-12-31 · A separate review check recovered a missed objection

[Reconsider an archived review with a generation check](afakt-pull.md#reconsider-an-archived-review-without-rewriting-it)

Two submissions of the same check recovered one repair without editing the original archive. Comparing generation and head stopped a known push and a known round trip. A missed push, a hidden dismissal and a dismissal after the read each admitted work on obsolete evidence.

## 2026-12-31 · No pending owner while publication remained uncertain

[Close a pull after dispatch and before destination commit](afakt-pull.md#closing-pull-during-a-delivery)

The owner completed and Temporal terminated its delivery child. Both a late commit and a blocked commit left publishing with zero pending owners. Reopening before the delayed write defeated an open-only check. Checking the original generation at the destination rejected it.

## 2026-12-31 · Three hundred wakes and a stranded start

[Exercise recovery behind a full page of dirty Questions](durability.md#can-an-older-backlog-hide-a-committed-start)

Repeated scans selected the same 100 Questions. A timestamp-only cursor skipped 92 tied rows after eight attempts. Including run ID reached every original row and completed the new workflow. A late older row waited for the scan to wrap.

## 2026-12-31 · A second run changed a recommendation

[Delay a Question wake past completion](durability.md#a-late-wake-changed-the-next-offer)

The older answer won the next lookup after a late signal. Its version and wake count both stayed at one. Ordering the matching versions by wake insertion kept the newer answer in five paired runs.

## 2026-12-31 · Which acceptance came last?

[Pause one of two writers on either side of wake insertion](durability.md#two-acceptances-in-opposite-commit-order)

B committed before A in both schedules. FindAnswers picked B both times. Moving the pause changed the highest wake ordinal from A to B. A shared lock before allocation held B until A committed.

## 2026-12-31 · Two accepted replies to one offer

[Queue opposing replies and cross a deadline under lock](durability.md#which-offer-reply-survives-expiry)

The last distinct reply controlled the action after worker recovery. Exact retries preserved that choice. Both blocked submissions spanned the real deadline. Only the one blocked after validation committed.

## 2026-12-31 · A positive ID with zero evidence

[Mix review publishers during a receipt upgrade](fault-campaign.md#a-publisher-upgrade-with-two-receipt-formats)

An empty evidence default yielded unresolved/1 on a stale read and posted/1 when only review 2 was active. Capturing old writes preserved the conflict for the new publisher. The older publisher still reported success.

## 2026-12-31 · A rejected write followed by a successful retry

[Release an old review response after conflict and retry through Temporal](fault-campaign.md#can-a-late-writer-undo-a-receipt-conflict)

The delayed scalar writer could overwrite the receipt while both IDs survived. Rejecting that update stopped the attempt. After dismissal of the remaining approval, the old retry completed with posted/1 and the evidence-aware retry returned conflict/0. Both retained the same database evidence.

## 2026-12-31 · A duplicate without stale data or competing writers

[Put a matching approval on page two](fault-campaign.md#when-the-matching-review-is-on-page-two)

With no local receipt the publisher ignored the next link and published again. Combining pages recovered the existing review on a stable list. A dismissal followed by replacement between reads made two historical approvals appear current together.

## 2026-12-31 · One active approval and two publication IDs

[Reorder signed review events and pages](fault-campaign.md#can-an-old-page-revive-a-dismissed-approval)

A late approval could revive a dismissal even with a fresh read. Remembering dismissal per ID agreed with final state in all 168 orders containing dismissal evidence. Both consumers missed it in all six orders with no such evidence.

## 2026-12-31 · A blocked retry after a successful merge

[Dismiss approval between two merge Activity attempts](fault-campaign.md#which-approval-does-a-merge-retry-use)

Temporal repeated the merge Activity with the same approval input. A fresh check blocked the resend in both the unsent and already-merged schedules. Looking up merged state recovered the outcome but could not tell a peer merge from this workflow's own write.

## 2026-12-31 · The merge arrived after workflow completion

[Retain an HTTP request across Activity timeout](fault-campaign.md#a-merge-after-workflow-completion)

The workflow completed blocked while the pull was still open. Delivering the retained body then merged the unchanged head. A replacement approval at the same head satisfied an any-approval check. Requiring the original review ID rejected the late request.

## 2026-12-31 · Reset changed the object behind a completed SQL event

[Reset a completed review workflow at three different tasks](durability.md#reset-a-completed-review-publication)

Resetting before publication with an empty list returned review 2. The first SQL completion still showed review 1 and its RustFS object now showed review 2. Retaining the publication reservation prevented another review but the referenced object's Temporal run still changed.

## 2026-12-31 · A decline crossed a reset with signal reapplication disabled

[Delay a checked approval request across a completed workflow reset](durability.md#can-an-approval-cross-a-reset)

A fresh reply got 409. The held decline got 200 and rejected the reset run while SQL stayed completed. Targeting the original run kept the decline out of the new history. Resetting before BeginV2 produced a new step and required a fresh vote.

## 2026-12-31 · Identical Update replies across different reset outcomes

[Change an approval expiry after reset](durability.md#which-update-did-the-reset-run-apply)

The original receipt and both same-ID submissions all said applied. The reset execution stored expiry 11 or 12 depending on reapplication and arrival order. Independent transport IDs exposed which payload conflicted.

## 2026-12-31 · A replayed wake found a replacement payload

[Restore an approval inbox with either record missing](durability.md#what-survives-an-inbox-reset)

The complete SQL pair retained expiry 11. A receipt alone returned applied with no decision. Losing only the receipt made the original submission conflict. Losing both let the original wake apply expiry 12 with no fresh signal.

## 2026-12-31 · One step, two operation tokens

[Compare an Activity retry and a workflow reset](durability.md#does-a-reset-preserve-the-operation-token)

A token reservation allowed a second R8 publication after reset. Workflow ID plus step incorrectly returned R8 for a legitimate R9. A request reservation handled both schedules under the fixture's one-post rule.

## 2026-12-31 · Reset left an interrupted builder reserved

[Compare recovery of BuildPatch and Judge](durability.md#reset-with-a-reserved-builder-or-reviewer)

Both reset points sent the interrupted reviewer to an operator. The builder either failed on the existing reservation or completed with ready false and the reservation still pending. Supplying its original token reached the interrupted-turn Question without a second launch.

## 2026-12-31 · A terminated builder saved a patch after reset

[Release an active callback after its original execution terminates](durability.md#can-the-terminated-builder-still-save-a-patch)

The old callback moved the review to Testing after the reset run had already completed or failed. Reusing the original token for interrupted-turn recovery left the review Asking with no patch. The escalated judge did not count the late approval.

## 2026-12-31 · Late audit evidence cleared a pending version wake

[Advance a Review between reservation and callback return](durability.md#which-late-result-clears-the-version-wake)

The outdated builder stayed eligible for dispatch. Saving a late verdict cleared that flag. After escalation the verdict carried an agent run ID alongside reviewer operator. None of these cases counted an approval.

## 2026-12-31 · A late operator answer survived its parent

[Start an operator Question after the Review is outdated](durability.md#the-question-that-outlived-its-review)

The operator answered changes. The Review kept its uncounted agent approval and consumed no wake. A separate exact v1 search found the human answer. A v2 prompt did not.

## 2026-12-31 · Same authoring bytes, different deadlines

[Vary one synthetic input across six authoring adapters](../authoring/README.md#can-the-environment-change-a-deadline)

All unedited sources retained the control tree. With explicit environment reads, Pkl and Dhall changed the retry deadline while passing the workflow checks. Restricting Pkl resources and normalizing Dhall before conversion preserved the original tree and rejected those inputs.

## 2026-12-31 · A rounded value passed the authoring comparison

[Probe numeric spelling and integer precision in six exporters](../authoring/README.md#when-a-tree-comparison-hides-a-changed-integer)

Default Go decoding hid a one-unit change above the v2 integer limit. Preserving number tokens detected the difference and kept all prior two-wait comparisons passing. HCL and Jsonnet also normalized 5.0 and 5e0 to 5.

## 2026-12-31 · A local edit stopped inheriting a later route

[Customize one wait, then extend both](../authoring/README.md#change-one-inherited-route-then-add-another)

A CUE sibling copied the intended fields and matched the first JSON target. The next shared route silently missed retry. A default retained inheritance where overriding the target was acceptable. The existing HCL adapter rejected a nested route.

## 2026-12-31 · Cancellation left a window for a patch

[Cancel during a reserved build](durability.md#cancel-during-a-reserved-build)

A silent builder persisted one patch after the run closed, even when cancellation landed inside the receipt transaction. Waiting for heartbeat cancellation prevented both saves. Subject replacement independently rejected the old output. All five schedules disappeared from the wake scan.

## 2026-12-31 · One earlier heartbeat changed the result

[A second heartbeat after closure](durability.md#a-second-heartbeat-after-closure)

A post-close heartbeat returned with a live Activity context when the builder had just sent another heartbeat. Immediate return saved the patch three times. Waiting for context cancellation saved none.

## 2026-12-31 · A run lock ordered only the cancellation that reached SQL

[Order a patch against the cancellation record](durability.md#order-a-patch-against-the-cancellation-record)

A snapshot and FOR KEY SHARE both allowed the patch after closure. FOR SHARE made cancellation wait for an earlier writer and rejected a later one. Exhausting three Record attempts left a canceled object beside a running SQL row. A version change then started a replacement that completed Outdated. A single failed attempt recovered and the same change left the run canceled.

## 2026-12-31 · A repaired cancellation hid an answered Question

[Replay the stored cancellation during replacement startup](durability.md#can-replaying-a-canceled-object-hide-a-replacement)

The latest SQL step still named the original execution after Begin updated the run. Replaying the old event at that point left a successful replacement labeled canceled and excluded a fresh answer from the wake query. Inserting just the historical event preserved completed and wake eligibility.

## 2026-12-31 · Three delayed wakes after cancellation

[Deliver queued wakes after repair](durability.md#can-a-queued-wake-cross-repaired-cancellation)

After the cancellation row recovered, a fresh scan did nothing. Three already eligible calls delivered serially produced three distinct canceled executions, zero new SQL events and no consumption of the pending answer.

## 2026-12-31 · A child reset did not revise its parent's result

[Reset a completed child or its parent](durability.md#reset-a-completed-child-or-its-parent)

An injected second leaf response of 8 reached the reducer only when the parent reset before child dispatch. A leaf-only reset left the parent at 7 even while the reducer reply was paused. Resetting the leaf first and then rerunning the reducer also produced 7. Both terminal partition rows still described the original executions in all six schedules.

## 2026-12-31 · A failed reset left the leaf running

[Reset while a leaf is evaluating](durability.md#reset-while-a-leaf-is-evaluating)

Reset before child dispatch collided with the live child ID. The replacement failed while the leaf remained running and could finish. Retaining the start let the replacement use that result. Both schedules evaluated the leaf once.

## 2026-12-31 · Conflicting deadlines under one step name

[Duplicate a full wait in six formats](../authoring/README.md#two-declarations-of-the-same-wait)

The Go JSON control accepted both orders and chose the last value. CUE located both numbers and unified an identical pair. Dhall reported the shared answer route first. Jsonnet, Pkl and the HCL adapter identified the second declaration. The comparison includes static deletion costs.

## 2026-12-31 · The typed budget changed during a save

[Compare typed source, canonical revision and PostgreSQL](../authoring/README.md#duplicate-names-at-the-v2-save-boundary)

The interpreter rejected repeated budget keys, including an escaped equivalent. With two different capitalizations Go read the last member into one field. One order read as 9 before save and 8 in the canonical bytes and database. Both orders shared one revision ID.

## 2026-12-31 · A delayed review outlived its receipt

[Retire the key or reorder the queued request](fault-campaign.md#how-long-must-the-destination-remember-a-review)

A late request created another approval after dismissal when the destination forgot the key or keyed raw bytes and saw reordered fields. A retained key blocked the write. A replayed success still described a dismissed approval as approved. All stale reads reported one publication until refresh.

## 2026-12-31 · Can one more token displace a component?

[Repeat the port-move search](#2026-12-31--did-separate-searches-improve-the-plan) with [a token ceiling](../internal/runtime/testdata/retrieval_budget.py). Use a checkout containing both pinned commits and a cached o200k_base vocabulary. With uv and the pinned package cached, run from the repository root

```sh
uv run --offline internal/runtime/testdata/retrieval_budget.py
RESEARCH_INTEGRATION=1 go test -race -count=3 ./internal/runtime -run '^TestResearchRetrieval$'
```

Keep entire Git matches including path, line number and newline. Count each line independently with tiktoken 0.12.0, excluding the common revision prefix. Take each line that fits and skip the others. Sweep every integer ceiling from zero to the cost of all candidates. “First” is the lowest ceiling with all four components. “Stable” is the lowest ceiling with full coverage at every larger budget. Losses count one-token increases that drop any previously complete component.

| Revision | Order | At 384 tokens, used / relevant lines / complete components | First | Stable | Losses |
| --- | --- | --- | ---: | ---: | ---: |
| 07f36a77 | Git order | 373 / 8 / 3 | 475 | 614 | 3 |
| 07f36a77 | Alternate ports starting with 5173 | 373 / 8 / 3 | 354 | 614 | 9 |
| 07f36a77 | Shortest first | 379 / 7 / 2 | 614 | 614 | 0 |
| 67e667a8 | Git order | 381 / 5 / 2 | 635 | 774 | 3 |
| 67e667a8 | Alternate ports starting with 5173 | 369 / 6 / 2 | 514 | 774 | 11 |
| 67e667a8 | Shortest first | 379 / 7 / 2 | 774 | 774 | 0 |
| Both | Git order excluding Go tests | 321 / 9 / 4 | 321 | 321 | 1 |

The nine required lines were byte-identical after removing the revision prefix. Three additional Go test matches increased the candidate count from 16 to 19. At 384 tokens the unfiltered combined search lost the server component. Alternating independent queries reached full coverage sooner on both revisions, but a single successful budget overstated how reliably it covered the plan.

Even the filtered set lost Studio at 281. At 280 only the origin check on server line 384 was missing. The next token admitted that line ahead of the two Vite matches and displaced both. The complete component count stayed at three while the missing work changed. The script prints component names to expose this tradeoff.

The two time zone and locale settings produced identical reports. These are static excerpt costs. They exclude model overhead, prompts, repeated reads and generated text. The rubric covers runtime and documentation only. Excluding tests would be inappropriate for a complete port migration. No model or human rated the plan.

## 2026-12-31 · Two questions sharing an ID

[ResearchBatch](../internal/runtime/research_batch_test.go) now distinguishes a retransmission from two source requests named worker. One asks for the worker command. The other asks for the Studio command under the same ID. Both use real README quotes with links to the exact lines at the pinned head. The normal Studio question remains in the batch.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestResearchBatch$'
```

Run the same requests through one script and through foreach. Compare retaining the first request per ID with comparing prefix, quote and source link before dispatch and setting aside IDs that disagree. Count a citation when its quote and link occur together in the source catalog. Count plan coverage only when they also answer the intended question at the current head.

| Input and admission | Cited findings | Questions covered | Single script calls | Foreach calls |
| --- | ---: | ---: | ---: | ---: |
| Identical worker request twice | 3 | 3 | 1 | 3 |
| Worker first, keep first | 3 | 3 | 1 | 3 |
| Studio first under worker ID, keep first | 3 | 2 | 1 | 3 |
| Either order, isolate conflict | 2 | 2 | 1 | 2 |

The misleading result contains the Studio citation twice under different IDs. Counting valid quote/link pairs alone scored it as highly as the complete plan. Keeping the first request also reported full coverage in one order despite the unresolved disagreement. Both graph shapes agreed. Filtering the disputed ID kept the other two findings and made that omission explicit in the fixture's conflict set.

This is a pre-dispatch comparison with a complete, bounded list. A conflicting request arriving after work begins would need its own handling. The source catalog supplies a known mapping between questions and citations. This trial measures neither model reasoning nor the correctness of unrelated citations outside that catalog.

## 2026-12-31 · Same Git head, different research question

Keep the [research batch](../internal/runtime/research_batch_test.go) fixed at dispatch. After the script extracts the worker command but before its Activity returns, change what the worker slot asks for. The single script has all three findings at that point. Foreach has at least the worker finding. Use the [same command as the duplicate trial](#2026-12-31--two-questions-sharing-an-id).

| Request delivered mid-flight | Final question version | Original mapping and head check | Compare current quote | Require same question version |
| --- | ---: | ---: | ---: | ---: |
| Repeat worker | 1 | 3 | 3 | 3 |
| Switch to server | 2 | 3 | 2 | 2 |
| Switch to server then back to worker | 3 | 3 | 3 | 2 |

Counts are accepted findings out of three. The submitted source links and quotes remained correct for the original questions. The current server question needed a different command at the very same README revision. Comparing only against the submitted catalog and Git head therefore kept an answer to a superseded question.

After reversal the worker quote again met the literal request. Binding each finding to the original question version still dropped it. This distinguishes reuse of unchanged evidence from a requirement to perform a new investigation for every changed request. Exact redelivery kept version 1. Both checks preserved the two unrelated answers.

The fixture advances an in-memory version on content change. It compares outcomes at collection and assumes a stable catalog after the edit. No durable edit API, concurrent transaction guarantee or product decision about reuse is implied.

## 2026-12-31 · A refreshed list could still hide a duplicate

[Expire local and destination receipts independently](fault-campaign.md#lose-the-publisher-receipt-and-destination-key-separately)

When both records disappeared, a retry against stale reads created approval 2. A refresh exposed both publications only while approval 1 remained active. Searching dismissed matches found a second candidate, but the final list and dismissal payload were identical after three different original verdicts. The submission event distinguished them.

## 2026-12-31 · Restore an approval receipt before or after reservation

[Replay a retained submission delivery](fault-campaign.md#restore-a-receipt-from-the-submission-event)

Restoring ID 1 before reservation prevented another write. Restoring it during dispatch reported a conflict but allowed the write. Restoring it after the caller saw posted/2 left the rebuilt index with 2 as its first receipt and both IDs as evidence. Dismissing 1 changed active counts only.

## 2026-12-31 · Two stale writers waited on receipt recovery

[Commit or roll back the same receipt](fault-campaign.md#race-two-publishers-against-an-uncommitted-restore)

Both writers waited. Commit returned the original approval twice without another write. Rollback preserved the protection of a preexisting pending reservation. With no reservation or with one retry grant, the writers produced one additional approval and a conflict on refresh.

## 2026-12-31 · Both callers can miss the final conflict

[Enumerate 162 restore orders](fault-campaign.md#every-restore-order-after-two-empty-reads)

With two stale readers and one restored publication, 120 schedules created another review. In 24 of these neither caller reported the conflict that SQL eventually retained. A pending reservation without retry permission suppressed every send. The counts describe the finite schedule set only.

## 2026-12-31 · A conflict notice with the evidence

[Persist each distinct conflicting review set](fault-campaign.md#which-conflict-should-an-operator-see)

A private SQL trigger retained the 24 conflicts missed by both callers and kept repeats to one notice per set. Blocking the notice write also blocked the evidence update. A repeated ID from overlapping pages produced a false conflict on the first publisher insert and no notice. The identical read on retry cleared the conflict.

## 2026-12-31 · A replay acknowledged an unseen review

[Acknowledge a notice before and after ID 3 arrives](fault-campaign.md#acknowledge-the-conflict-an-operator-saw)

An intent-wide acknowledgement replay cleared a new notice after the original command had succeeded. A delayed first application could do the same. Comparing the observed ID set prevented both. Exact and subset matching differed when the operator saw a larger set than an earlier notice.

## 2026-12-31 · Unchanged IDs hid a changed approval

[Compare acknowledgement coverage after dismissal](fault-campaign.md#same-review-ids-different-approval-state)

All 24 delivery orders kept the review IDs fixed. Comparing the active set and remembering dismissal per ID exposed the change in every final view. Eight commands arrived before either dismissal observation, so later evidence still had to reopen the issue.

## 2026-12-31 · One successful command cleared two notices

[Block an acknowledgement while another writer commits](fault-campaign.md#an-acknowledgement-blocked-behind-a-row-lock)

A transactionally recorded command ID protected a later notice after commit and lost reply. After rollback the retry was the first successful application and it cleared both notices. Matching the observed review IDs preserved the unseen notice in both schedules.

## 2026-12-31 · A successful rerun still cost a repair

[Swap signed CI attempts and follow the owner to the next head](afakt-pull.md#a-successful-rerun-and-an-exhausted-repair-budget)

The first matching lookup set the historical receipt. Swapping attempt labels left the normalized jobs identical. Delivering an old failure after success kept the green receipt, consumed the second fixture repair and sent the next head's failure to an operator. Dropping that old failure left room for the next repair.

## 2026-12-31 · A new objection attached to a retired repair

[Stop preparation after a successful rerun, then reopen the reservation](afakt-pull.md#retiring-a-repair-before-preparation)

The test-only retirement left no pending work when a later review requested changes. Reopening the reservation prepared the original failed job despite its invalidation. Two reservations exhausted the budget even with one prepared result.

## 2026-12-31 · Delivery checked the job at claim

[Withdraw a job before claim, build, review or publication](afakt-pull.md#when-does-delivery-need-the-failed-job)

Hiding the failed job before claim left a review objection but no delivery proposal. Hiding it after claim still allowed SQL publication intent with fixture approvals. A changed owner generation stopped that transition. No external action was attempted.

## 2026-12-31 · Recover a receipt while approval is blocked

[Open a finding after the resend grant](fault-campaign.md#a-new-finding-after-the-resend-grant)

Binding the old intent with a live retry grant let the publisher send a first approval or a duplicate while Pull refused to record approval. Checking the current request first also prevented receipt discovery. A read-only pass recovered visible evidence and spent no grant.

## 2026-12-31 · The resend grant outlived a finding

[Close a finding before dispatch and vary revocation timing](fault-campaign.md#when-can-a-finding-revoke-a-resend)

Clearing an unconsumed grant after the retry GET stopped a duplicate. Doing so after reservation affected zero rows even before the POST. Withdrawing the grant also left an interrupted first send unresolved when no review existed.

## 2026-12-31 · A valid destination under a misspelled event

[Change the expiry label while holding the destination fixed](../authoring/README.md#who-defines-the-expiry-event)

CUE and Pkl rejected a misspelled assignment against a fixed declaration. Editing the declaration itself allowed both waits to lose their expired route. All exported variants passed the fixture checker that inspected only edges present.

## 2026-12-31 · Both outcomes covered, both routes reversed

[Pair each event with its required destination](verification.md#both-ends-covered-with-both-events-reversed)

Swapping timeout for answered in one select guard preserved both terminal counts and the returned events. Checking allowed ends passed exhaustively. Separate expectations for answer and timer rejected both paths. The Temporal SDK test clock reproduced both misroutes.

## 2026-12-31 · One selection channel and two waits

[Buffer a future answer on either side of the current answer](durability.md#two-waits-sharing-the-selection-channel)

Studio rejected an early second answer and the workflow discarded an extra first answer. A direct step 2 signal queued before step 1 was discarded, while one queued immediately after step 1 was already available when the next wait opened. The latter and an ordinary response had identical signal steps and final output.

## 2026-12-31 · One SQL step showed two different questions

[Choose the other branch after resetting an active wait](durability.md#different-prompts-at-the-same-step-after-reset)

The selecting row named left and the advanced row named right. Studio admitted the left-only response and refused the right-only response. A shared yes completed right. The fixture needed a direct signal to get past a stale first step. Rerunning BeginV2 instead allocated fresh steps and kept both views aligned.

## 2026-12-31 · An old answer matched a new prompt byte for byte

[Resubmit the exact old choice after losing event rows](durability.md#reusing-step-numbers-after-losing-the-event-projection)

Rerunning BeginV2 rejected an old step 2 yes with one or two prior steps retained. With none retained, the new prompt reused step 2. The body matched a fresh yes byte for byte. Studio accepted it and the replacement completed the other branch, even though every projection agreed on the active prompt.

## 2026-12-31 · Same scheduled prompt, different admission

[Hold a selecting activity before and after the store call](durability.md#what-history-can-recover-about-a-prompt)

The replacement's history named right before the store exposed it. Studio changed from 409 to 200 for the same yes while the selecting activity was still missing a completion in both snapshots. The original history named left.

## 2026-12-31 · A precise CUE location still needed an edit preview

[Apply the same correction to two equal exports](../authoring/locations/README.md#can-the-editor-fix-just-the-primary-location)

The same primary token fixed both generated waits against an imported default but conflicted with an imported fixed value. Editing only the default left the error intact. Expr exposed both source fields. Rebuilding the edited inputs distinguished their roles.

## 2026-12-31 · A pinned entry file produced two different wait trees

[Change the import base or reuse an evaluator](../authoring/locations/README.md#which-policy-did-the-go-binding-read)

Dhall's Go file decoder selected a working-directory policy. Passing the entry path to the import loader selected its sibling instead. Pkl kept the previous import across an edit and a fresh entry filename. A new evaluator saw the change. Both bindings named the imported file on a separate malformed edit.

## 2026-12-31 · An imported file stayed missing after creation

[Replace the Jsonnet VM or the importer](../authoring/locations/README.md#jsonnet-also-remembers-a-missing-file)

A new VM with the old FileImporter still reported a missing file after creation and an old route after an edit. The original VM picked up both changes with a fresh importer. The same displayed filename on an anonymous snippet did not establish a relative import base.

## 2026-12-31 · A leading underscore hid one wait

[Rename retry and locate its shared route](../authoring/locations/README.md#a-wait-disappears-after-a-rename)

The unquoted CUE label _retry disappeared on export without a workflow diagnostic. Quoting preserved the tree. A dotted lookup still returned an error with Exists true. Explicit string selectors recovered the shared literal. The other five formats preserved the renamed tree.

## 2026-12-31 · Reusing a wait name redirected an answer

[Keep a typed reference while renaming its producer](studio.md#when-a-renamed-wait-still-typechecks)

The compiler rejected a missing producer. Assigning its old name to another compatible wait made the reference valid and selectable again. The recorded source moved from step 1 to step 2 even when both supplied identical answers.

## 2026-12-31 · A late answer and silence produced the same capture

[Change a deadline after capturing two waits](studio.md#what-survives-a-captured-wait)

A five-second wait hid the difference between no signal and a signal at six seconds across the full verifier trace. At eight seconds their original scenarios diverged. Replaying the capture still timed out. All four node IDs matched in order even when the final result changed.

## 2026-12-31 · Two workers delivered a smaller review set last

[Follow conflict notices through commit and rollback](fault-campaign.md#dispatch-notices-across-a-commit-gap)

A sequence cursor missed a late commit. Polling pending rows recovered it. A rollback after delivery put {1,2} back in flight while {1,2,5} passed it. Keeping one receipt per intent hid review 5. Keeping one per intent and evidence set preserved both observations and suppressed the replay.

## 2026-12-31 · One retry grant left zero to two reviews

[Race two publishers through two dropped connections](fault-campaign.md#what-a-spent-retry-proves)

Both POSTs ended in EOF and all four commit combinations left identical publication state while reads lagged. The losing writer and a replay of the decision added no sends. Fresh reads found zero, one or two IDs. Zero remained unresolved. The stored verdict avoided all new launches.

## 2026-12-31 · A minute limit belongs before conversion

[Compare the source edit with the select compiler](../authoring/README.md#validate-minutes-before-converting-to-seconds)

All six examples accepted 1,441 minutes. With a tighter template, CUE and Pkl identified the edit and constraint. Jsonnet identified the assertion and field. A deliberately unchecked Go conversion wrapped oversized integers to 300 seconds, which compiled successfully. The interpreter has no such adapter.

## 2026-12-31 · A default bypassed its alternative’s bound

[Change an imported default for generated CUE waits](../authoring/locations/README.md#which-deadline-does-the-bound-constrain)

Bounding only the alternative exported 1,441 minutes. Bounding the whole choice blocked inheritance but explicit overrides still worked. Independently checking the named default located both the bad literal and its bound.

## 2026-12-31 · A reviewer completed approved while Pull refused approval

[Reopen a completed reviewer on a different worker](durability.md#a-different-reviewer-worker-reads-the-stored-verdict)

One launch supplied two runs. A new finding and a different scripted reply exposed disagreement between the fixture’s sleep check and the stored decision. Pull declined a blocked approval and could reserve a fix even while the reviewer slept. Checking the stored verdict under the same lock agreed with Pull in all four combinations.

## 2026-12-31 · One stored launch concealed two generations

[Count provider calls outside the verdict transaction](fault-campaign.md#one-recorded-launch-can-hide-two-model-calls)

The same retry before or after commit produced six activity schedules, two attempts and one stored launch. Only rollback consumed a second SimLLM reply. Opposite replies reversed the publication decision. Identical approvals produced one SimHub post either way.

## 2026-12-31 · Three approving runners left a panel waiting

[Reject reservation or vote persistence in PostgreSQL](durability.md#when-saving-a-panel-vote-fails)

A failed final save left the seat pending. Redelivery settled it unavailable without another runner call. Two saved approvals did not satisfy the majority panel’s completeness rule. Rejecting the reservation instead let redelivery run the missing seat once and finish.

## 2026-12-31 · The same seat retry returned stale and then approved

[Retire a panel while its reviewer is running](durability.md#retire-a-reserved-panel-seat)

Version 8 invalidated the sequence of a pending version 7 seat. A retry failed until the original approval arrived, then returned that approval. Canceling the first caller left the seat pending through two retries. Every review remained Outdated, uncounted and eligible for wake.

## 2026-12-31 · A failed panel kept a wake that the sweep skipped

[Compare a lost save with a lost activity reply after retirement](durability.md#a-dirty-review-that-the-sweep-skips)

Both faults took two seat attempts and one callback. The failed save left a pending seat and a dirty review under a failed run. The sweep excluded it. A fresh run completed Outdated and cleared the wake without revisiting the seat. The lost reply recovered automatically.

## 2026-12-31 · A version event crossed the retry transaction

[Move retirement across the retry transaction](durability.md#move-retirement-across-the-retry-transaction)

After the same failed approval save, retirement just before the retry left a failed workflow and a pending seat. Retirement just after the retry left an unavailable seat and a completed Outdated result. Neither schedule repeated the turn.

## 2026-12-31 · An approval and a retired ballot shared a captured scenario

[Capture a panel with and without a version change](studio.md#captured-ballots-and-version-changes)

The expected paths distinguished the runs. The captured effects alone counted the old approval. Starting at version 8 counted the same votes there too. Restoring version 8 at tally reproduced the retired trace exactly.

## 2026-12-31 · A restarted panel still had an incomplete capture

[Read actual Temporal run events through Studio’s API](studio.md#capture-from-the-run-api)

The verifier returned HTTP 200 and incomplete for a missing ballot, even after a new run completed retirement. With a complete ballot, replay diverged to finished or sleep. Adding version 8 at tally restored the original retired path. Isolating the replacement run still required the version observed on its initial read.

## 2026-12-31 · A valid reference failed inside a template

[Rename a wait in six sources and two v2 bindings](../authoring/locations/README.md#a-wait-name-that-fails-only-inside-a-template)

All six examples could preserve in, true, false and null as wait names. Direct references delivered the selected event. CEL templates rejected all four at the use site. Quoting a declaration fixed some export errors without changing the downstream name.

## 2026-12-31 · Identical CEL errors needed three different edit ranges

[Move the live interpolation across a literal copy](../authoring/locations/README.md#same-compiler-diagnostic-three-different-edits)

An extra dollar sign moved the correct edit without changing the diagnostic or file size. Escaping the keyword changed its width too. Of two candidate edits in each graph, only the live interpolation compiled after renaming its producer.

## 2026-12-31 · Which partial port moves stay consistent?

Run `uv run --offline internal/runtime/testdata/retrieval_budget.py` with the [same pinned revisions and vocabulary](#2026-12-31--can-one-more-token-displace-a-component). Take a deliberately simple plan. Replace 5173 with 5174 and 8090 with 8091 everywhere on the selected lines. Apply the substitutions in memory and read the resulting ports. No listener starts.

The [extra checks](../internal/runtime/testdata/retrieval_budget.py) model four relationships. The CLI target must agree with the server listener and accepted host. Studio’s proxy target must agree with those same ports and its configured port must match the expected browser origin. The README link must name the Studio port. Both rows of the guide’s port table must agree with the configured listeners.

Of 512 subsets of the nine runtime and guide lines, exactly four kept every relationship consistent on each revision. Those were the empty plan, the four Studio-port lines, the five API-port lines and all nine. Only the last completed the requested move. Among subsets with seven relevant lines and two complete components the number of failed checks ranged from one through four.

| Filtered retrieval | Ceiling | Excerpt tokens used | Lines | Failed checks | Ports moved everywhere |
| --- | ---: | ---: | ---: | --- | --- |
| Git order by line | 280 | 263 | 8 | Studio | API |
| Git order by line | 281 | 281 | 7 | Studio, link, table | None |
| Whole Studio query first | 280 or 281 | 183 | 4 | None | Studio |
| Whole API query first | 280 or 281 | 138 | 5 | None | API |
| Either whole query first | 321 | 321 | 9 | None | Both |

For the whole-query trial, exclude Go tests as in the earlier control. Take all matches of a port if they fit. Otherwise try the other port. Both orders kept the four relationships consistent at every integer budget from 0 through 321. With Studio first, increasing 182 to 183 switched the selected work from API to Studio. A consistent plan can still change scope when the budget changes.

Here the two queries happened to separate the two independent edits perfectly. A shared line, tests in scope, computed ports or a requirement to deploy both changes together could remove that advantage. The checks model agreement of configuration values. They do not measure connectivity, implementation success or agent judgment. Both locale and time zone runs produced identical output.

## 2026-12-31 · One citation carried two independent edits

Repeat the [partial port move](#2026-12-31--which-partial-port-moves-stay-consistent) with one controlled change in memory. Append an API link to the existing Studio guide link on README line 19. Run `uv run --offline internal/runtime/testdata/retrieval_budget.py` with the cached inputs. The two original revisions have identical filtered lines. The added link is synthetic.

The Studio query now costs 198 excerpt tokens and the API query 233. They share one 95-token line. A single copy of each distinct line costs 336 tokens. Charging both queries separately costs 431. At 384 tokens the union fits only when the shared line is counted once.

| Selection and edit rule | Result in both query orders |
| --- | --- |
| Keep one query, update every port on its lines | The guide also moves the other link while its listener stays put |
| Keep one query, update only its own matches | One coherent port move |
| Keep both, assign every line to the first query that cites it | The second port moves everywhere except the shared link |
| Keep both, retain both matches on the shared line | Both moves complete |

Two independent whole-line replacements prepared from the original each discarded the other change when applied last. Combining the disjoint replacements preserved both. All nine distinct citations were present even in the first-owner failure. Sharing source text saves space in a combined input. A synthesizer still needs both reasons for selecting that text. Separate workers reading their own excerpts would still read the shared line twice.

The [script](../internal/runtime/testdata/retrieval_budget.py) checks the actual edited strings and both orders. No model, working-tree port change or live request was involved. Both locale runs agreed.

## 2026-12-31 · Follow a review from generation through reconciliation

[Six questions and a combined regression run](fault-campaign.md#did-we-already-review-this-change)

Ran the review suite at ecc9f05 with shuffle seed 8631, Node v26.13.1, the race detector and local Compose. All ten selected server tests passed, including 54 named subtests. The IR and verifier packages passed with Studio capture enabled. Independent schemas and queues isolate the cases. Shuffling the tests checks for interference across fixtures and gives no estimate of how often a race occurs.

## 2026-12-31 · A formatted approval disappeared from an exact lookup

[Roll back to a plain-body publisher](fault-campaign.md#a-summary-changed-the-publication-key)

A current list contained the right approval. A summary before the marker split both lookup and receipt identity, producing a duplicate that still looked like one success after refresh. A compatible reader recovered the ID on current reads. A stable local key also prevented duplication while reads lagged.

## 2026-12-31 · Two successful posts left a pending reservation

[Switch publication keys between reservation and POST](fault-campaign.md#a-reservation-made-before-the-format-switch)

When a summary writer reserved first, mapping future inserts to the plain key let the other publisher send. The first writer’s receipt went to the new key too. Both IDs appeared together beside an empty old reservation. Moving the existing row during the pause preserved the single send.

## 2026-12-31 · A publisher queued during a key change

[Confirm the writer is blocked before releasing the SQL transaction](fault-campaign.md#queue-a-second-writer-during-the-switch)

Committing the mapping and row move together kept one review in both writer orders. Rolling back let both post. The corrected probe required a waiting publication table lock and a matching blocking PID before proceeding.

## 2026-12-31 · One pending row still allowed two posts

[Switch keys after both publishers reserve](fault-campaign.md#switch-after-both-reservations)

Both current reads were empty. Combining the two pending records before either POST left both writers able to send. One row ultimately held both IDs. The earlier control blocked the second reservation and left only one review.

## 2026-12-31 · A counted tally before acknowledgement

[Move a version delivery across the tally commit](durability.md#a-lost-tally-reply-across-a-version-change)

With the first reply lost, a completed tally rejected version 8 before Temporal learned the verdict on 7. An incomplete tally accepted the change and replayed Asking. The next sequence check stopped an obsolete Question. Each panel ran three fixture turns.

## 2026-12-31 · An escalation already committed

[Lose the AskOperator reply and vary the wake](durability.md#lose-the-reply-after-opening-the-question)

A wake sent during the first activity and one sent after TimerStarted both returned the review to a fresh read. After the parent finished Outdated, the old Question still appeared in the dispatch scan in all six trials.

## 2026-12-31 · A replacement after the pull moved on

[Detach a Question with a first or replacement answer pending](afakt-pull.md#replacement-answers-after-detaching-a-question)

Changing the head withdrew the first pending answer. A correction submitted even after detachment could still commit. A matching search found nothing on B and retrieved the replacement when A returned in generation 3. Only the lookup probes enabled suggestions.

## 2026-12-31 · One sleep record across a timer lifetime

[Compare the full Studio run response against Temporal history](studio.md#one-sleeping-response-for-three-timer-states)

The API returned identical bytes before timer creation, while outstanding and after cancellation. The panel's buffered wake started and canceled its timer in a single workflow task. A later wake used two tasks. Both recorded one sleep and one resume.

## 2026-12-31 · A timer fired before an answer

[Lose a reminder reply and the answer wake](durability.md#the-answer-after-timerfired)

An answer before the reminder transaction superseded both attempts even after TimerFired. After commit the cached reminder put the graph back to sleep. Repeating the answer through HTTP acknowledged a duplicate. The dirty row still needed dispatch.

## 2026-12-31 · Losing the first successful reply

### A destructive read can change the winner

Run [TestRaceReceipt](../internal/runtime/race_receipt_test.go) with local Temporal. Reuse the [expanded graph](../internal/runtime/testdata/race/expanded.json) from [the first-success comparison](#first-success-on-a-live-temporal-queue). StartA and StartB immediately append successful replies in that order. ReadNext removes the front item and the graph stops the other branch. Lose the first reply from ReadNext or StopB after its effect. Keep the other operations at one attempt.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestRaceReceipt$'
```

Each cell lists the workflow result, remaining queue and stop writes in order. A failed workflow returns no winner. The reset cases let the original execution fail, then reset to the workflow task that scheduled the affected activity. The service retains its queue and receipts across executions.

| Recovery | ReadNext reply lost | StopB reply lost |
| --- | --- | --- |
| Original one attempt | failed, B, none | failed, B, B |
| Two attempts, no receipt | B, empty, A | A, B, BB |
| Two attempts, invocation token | A, B, B | A, B, B |
| Reset, invocation token | B, empty, A | A, B, BB |
| Reset, workflow ID and node ID | A, B, B | A, B, B |

The first read removed A in all cases. Repeating that read consumed B and directed the stop at A. Repeating the stop retained the right winner but wrote twice. The activity token stayed equal across an infrastructure retry and changed across reset. The same receipt table therefore protected one recovery path and missed the other.

Three runs per cell. Each node executes once on this straight path, so a workflow and node pair names one logical operation here. Repeated visits or changed inputs need separate treatment. The fixture serializes the effect and receipt in memory under one lock, injects a retryable error and keeps the worker alive. It tests neither process loss nor atomicity across two services. Stops are recorded requests. Neither branch performs real work or demonstrates cleanup.

## 2026-12-31 · Two reads with identical input

### A second visit and a second request

The [reset experiment](#a-destructive-read-can-change-the-winner) used a single visit to ReadNext. Give a single workflow a FIFO containing A, B, C, D. A and C are stale. Read at most twice to find a usable receipt. The loop passes the original empty input each time. Run the first request, repeat it in a new scope, then issue a new request. We want B, B, D with nothing left.

Run [TestRaceReadVisit](../internal/runtime/race_visit_test.go) with `go test -race -count=1 -v ./internal/runtime -run '^TestRaceReadVisit$'`. Each row uses a fresh queue per schedule. The first and last scans use offsets 0 and 2. Vary only the middle offset. Each entry shows the three results followed by any unread items.

| Receipt key within the workflow | Repeat at offset 0 | Repeat at offset 2 |
| --- | --- | --- |
| Node ID | limit, limit, limit · BCD | limit, limit, limit · BCD |
| Invocation token | B, D, empty | B, D, empty |
| Step | B, B, D | B, D, D |
| Visit at this node | B, B, B · CD | B, B, B · CD |
| Request and visit at this node | B, B, D | B, B, D |

Using one receipt per node kept returning stale A. A fresh scope changed the token and consumed the next batch. The step key worked until the second scope started at the same offset as the third. The visit ordinal distinguished the two reads, then restarted with each request. Only the supplied request ID plus visit handled both schedules.

This is a deterministic IR probe. Offsets are supplied to Program.Start, including deliberate overlap. It makes no claim about which offsets a live reset chooses. The test stops at an exhausted call or an empty queue. It assumes a stable request, ordering and filter throughout recovery. Generating that request ID, binding changed intent and persisting a receipt with a dequeue remain service responsibilities.

## 2026-12-31 · Competing readers of the same request

### One receipt for two dequeues

The [first-success retry](#a-destructive-read-can-change-the-winner) protected the FIFO with a single lock around the effect and receipt. Can a unique SQL key replace that lock? Run [TestQueueReceipt](../cmd/server/queue_receipt_test.go) with PostgreSQL and the local lab.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestQueueReceipt$'
```

Two read committed transactions both see no result for R. The queue contains A then B. In the first four schedules both transactions delete the earliest unlocked reply before either saves a receipt. The first reader holds A, the second holds B through `FOR UPDATE SKIP LOCKED`. Commit one receipt. The other insert with `ON CONFLICT DO NOTHING` affects zero rows. Either commit that transaction or roll it back.

| Operation order | Receipt for R | Remaining |
| --- | --- | --- |
| Take first, A wins, both commit | A | empty |
| Take first, B wins, both commit | B | empty |
| Take first, A wins, loser rolls back | A | B |
| Take first, B wins, loser rolls back | B | A |
| Reserve R first, original commits | A | B |
| Reserve R first, original rolls back | A | B |

In the last two schedules the first transaction inserts the request key, removes A and fills the reply before commit. Confirm with pg_blocking_pids that the second reader is blocked inserting the same request key. After commit the second reader gets no claim and leaves the queue alone. After rollback it acquires the claim and takes the restored A.

Five repetitions each. Rolling back the losing deletion conserved both items but did not enforce FIFO order. Reserving first handled both failure cuts **for the same request**. This test gives no ordering between different keys. Both tables belong to one database in a disposable schema. A remote dequeue would have a different transaction boundary.

### Two requests sharing the queue

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestQueue(Receipt|Head)$'`. [TestQueueHead](../cmd/server/queue_receipt_test.go) keeps the reservation inside each read committed transaction but changes the request keys to R1 and R2. Both can reserve immediately. R1 removes A and holds its transaction open. R2 selects the earliest item by position with one of two locking clauses.

| R2 lock | R1 outcome | R2 received | Remaining | Could R2 commit before R1 resolved? |
| --- | --- | --- | --- | --- |
| FOR UPDATE SKIP LOCKED | commit | B | empty | yes |
| FOR UPDATE | commit | B | empty | no |
| FOR UPDATE SKIP LOCKED | rollback | B | A | yes |
| FOR UPDATE | rollback | A | B | no |

Five repetitions per case. In the skip cases R2 committed before resolving R1. In the wait cases the test observed the blocking backend before releasing R1. Both commit cases left identical request assignments despite different visibility to callers. After rollback, skipping let the only successful caller receive B with A still available.

The request key handles duplicate readers of one result. A distinct caller can still pass a locked item. Whether concurrency is worth that reordering depends on the queue contract. A and B were both committed before this test started. A [late insert with a lower sequence](fault-campaign.md#dispatch-notices-across-a-commit-gap) raises a separate visibility problem.

### Can a blocked reader see the earlier insert?

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestQueueVisibility$'`. In [the visibility probe](../cmd/server/queue_receipt_test.go), B at position 2 is committed. The producer locks a separate gate row with ID 1 and inserts A at position 1. Start a reader, observe it blocked by the producer through pg_blocking_pids, then commit the producer.

The combined statement selects the earliest reply whose position is at least the ID returned by `SELECT id FROM gate FOR UPDATE` in a scalar subquery. The split version first locks the gate and then passes the returned ID into a second statement. Both lock the selected reply. Leave both items in place and read the head again.

| Isolation | How the reader locks and selects | First result | Next statement | Fresh transaction |
| --- | --- | --- | --- | --- |
| Read committed | combined | B | A | A |
| Read committed | split | A | A | A |
| Repeatable read | split | B | B | A |

All five repetitions per case agreed. The combined statement waited for the producer and still returned B. Moving the lookup into a later statement let the read committed reader see A. The repeatable read transaction retained its earlier view even across statements. The gate itself was locked without updating its contents. No dequeue or receipt insert occurred in this probe.

This matters when checking eligibility after acquiring ownership. Confirming a wait gives evidence of contention. Visibility of facts on other rows depends on the read that follows. This probe covers a committed insert during a known wait. It cannot detect a producer that has yet to reach the gate.

## 2026-12-31 · Approve twice while a publisher waits

[Compare four publication checks under the same lock](durability.md#reserving-publication-from-a-mixed-read)

A mixed locking read let a local permit commit after approval became changes. Comparing the text caught that case and missed a second approval. Comparing answer versions or reading the wake again stopped both accepted replacements and preserved the permit after rejection.

## 2026-12-31 · An approval arrived after replacement

[Delay the original HTTP request across a changed answer](durability.md#a-replacement-after-dispatch)

The caller saw EOF with no visible review. Without a resend the original request could still commit an obsolete approval. A second check caught an earlier correction but missed one committed between the check and release.

## 2026-12-31 · Follow an approval through a change

[Read the review guide and rerun the expanded regression set](fault-campaign.md#follow-an-approval-through-a-change)

At 4dc6302 the server command with shuffle seed 8631 passed 18 top-level tests and 93 direct subtests with no skips in 142.918 seconds. The IR and verifier commands passed too. This local run used GOMAXPROCS=2 and one package at a time. The set combines stale reads, competing writers, key changes, tally and escalation retries, replacement answers and delayed approval delivery. It preserves separate fixtures for the individual observations.

## 2026-12-31 · When complete searches cannot be applied independently

Run `uv run --offline internal/runtime/testdata/retrieval_budget.py` with the [pinned inputs](#2026-12-31--can-one-more-token-displace-a-component). The same nine filtered lines cost 321 excerpt tokens in each case. Keep the connection checks and require different listener ports. Both [Studio](https://github.com/tbhb-dev/temporal-interpreter/blob/07f36a7733bfb14abdbbad7b6e5676596d979ca2/web/vite.config.ts#L7-L9) and [the API](https://github.com/tbhb-dev/temporal-interpreter/blob/07f36a7733bfb14abdbbad7b6e5676596d979ca2/cmd/server/main.go#L68) use 127.0.0.1. Test all 512 subsets of original lines for each target pair. Separately try both orders of global text substitution on the synthetic guide line that mentions both ports.

| New Studio / API ports | Consistent nonempty edits short of all nine lines | Correct sequential substitutions on the shared line |
| --- | --- | --- |
| 5174 / 8091 | Studio alone or API alone | either order |
| 8090 / 8091 | API alone | API first |
| 8090 / 5173 | none | neither order |

In the middle case, applying the four Studio lines first pointed both listeners at 8090. In the swap, each complete query on its own caused a collision. Either sequential substitution on the shared line also rewrote the first replacement. Applying both replacements to their original matches produced both intended URLs in every case.

The retrieval results and token cost stayed fixed. A synthesis step needed the proposed values to decide which changes could stand alone. These checks model final configuration and exclude temporary ports, startup sequencing, live listeners and model calls. The script produced identical output under the two locale and timezone settings.

## 2026-12-31 · Two intended edits at one CUE literal

[Fix two expiry routes with a shared source](../authoring/locations/README.md#two-suggested-fixes-at-the-same-location)

Either shared substitution removed both diagnostics and left one wrong destination. Two conditional edits produced identical JSON but disagreed on the next generated wait. The defaulted value's position pointed at the imported string constraint.

## 2026-12-31 · Two prompt deliveries at one step

[Pause a prompt between object upload and SQL insertion](durability.md#two-executions-writing-the-same-prompt-slot)

The first SQL event and last notification disagreed in both successful delivery orders. A rejected SQL write still replaced the object named by the earlier event. All three outcomes repeated five times.

## 2026-12-31 · The successor recorded its prompt early

[Separate execution history from ownership](durability.md#choose-the-active-execution-separately)

An execution-specific key kept both prompt objects. When R recorded its prompt before activation, switching owners and repeating the insert left the detail on L. Promoting the matching stored event repaired that case. A suppressed duplicate still could not restore a missed notification.

## 2026-12-31 · A completed panel displayed an earlier state

[Reorder the Studio list and detail responses](studio.md#can-a-poll-undo-a-completion)

Four of six detail orders regressed while the list remained completed. A quiet poll repaired each. With independent read and response ordering, the latest issued request also missed the completed view in 24 of 36 schedules. The test observes setter calls without rendering the browser.

## 2026-12-31 · Three panel responses at sequence zero

[Compare run responses before, during and after a panel vote](studio.md#can-the-review-sequence-order-responses)

Only the vote map changed. The ordinary response had no other field distinguishing pending from approved. A private counter updated with review state advanced twice and stayed fixed when the seat was replayed.

## 2026-12-31 · One response counter blocked two seats

[Hold the run row while two panel callbacks return](studio.md#what-does-the-response-counter-block)

With the counter on the parent, one writer waited for the parent and its sibling waited for the review. Both stayed pending. With the counter on the review, both settled and the counter reached four before releasing the parent. That column is local to the test and absent from the API.

## 2026-12-31 · One stream and 600 refresh calls

[Count three Studio panels during an unrelated event burst](studio.md#one-shared-stream-and-three-panels)

One hundred hints triggered 300 list and 300 detail calls. Sharing outstanding reads alone left a simulated completion invisible until the next poll. One follow-up per path restored it before polling. Neither adapter reduced the number of setter calls.

## 2026-12-31 · A refreshed draft used a new answer version

[Deliver the panel's draft through the Question handler](studio.md#a-draft-that-crosses-an-answer-replacement)

A refresh moved a retained approval draft from base 1 to 2 and it replaced changes. A failed GET after submission preserved the draft. After polling, sending again advanced approve to version 4. Replaying the original event left version 3 intact.

## 2026-12-31 · An edit during an answer POST

[Change approve to changes before the first reply arrives](studio.md#editing-during-submission)

Successful refresh cleared the unsent edit after either an accepted or duplicate reply. Conflict and refresh failure kept the draft. All four posted events still contained approve.

## 2026-12-31 · Combined regression run

[Replay reviews, publication, answers, queue interleavings and runtime races](#replaying-the-review-and-runtime-trials)

Both shuffled selections passed without skips at `bbbd51b`. The standalone modules passed offline. A passing counterexample reproduces the behavior described in its trial.

## 2026-12-31 · Can a conflicted answer become fresh?

[Submit two answers at base zero](studio.md#two-tabs-and-one-pending-answer)

Pending and stale submissions returned identical 409 bodies. After the pending answer failed presence validation, the other ID could submit either its original text or a different answer. Replaying the recorded candidate still returned duplicate.

## 2026-12-31 · Two writers behind one pending decision

[Block both submitters before the preceding answer commits](studio.md#two-writers-blocked-behind-settlement)

After rejection, the first waiting submission became fresh. The second could be a pending conflict, duplicate or payload conflict. When the earlier answer applied, both writers were stale. Each order left one durable answer wake.

## 2026-12-31 · Can a late reviewer still win after takeover?

[Save opposite replies in both orders](fault-campaign.md#two-generations-before-the-first-save) and [return the slot to the original reviewer](fault-campaign.md#when-the-same-reviewer-owns-the-slot-again).

Two generations and one stored launch led to either one published approval or zero reviews. After A → B → A, checking the owner's name admitted A's original approval. Checking the generation admitted A's latest changes instead. Three provider calls occurred either way.

[Isolate the publisher's own script](fault-campaign.md#a-publisher-that-can-supply-its-own-verdict) before counting approvals. It filled an empty verdict while the only provider reply, changes, was awaiting storage.

## 2026-12-31 · A deletion missing from either review

[Compare two best merge bases with the integrated tree](simulators.md#two-merge-bases-and-a-missing-deletion)

Each candidate comparison omitted one of two deletions. The three-dot comparison missed left in four of the final five runs and right in the fifth.

## 2026-12-31 · Same tips and different local merge trees

[Hide one ancestry edge at a time](simulators.md#a-shallow-comparison-agrees-with-a-shallow-merge)

Each shallow comparison had a unique merge base and agreed with its local merge preview. One retained left and one retained right. Full history deleted both.

## 2026-12-31 · Commit times and parent order

[Control the two candidate bases independently](simulators.md#which-extra-file-did-git-show)

Across 30 local comparisons, parent order changed the review paths when committer times tied. Moving only author dates left those paths unchanged. Every comparison produced the same integrated tree.

## 2026-12-31 · Navigation during a deadline edit

[Check two destinations after three incomplete expressions](../authoring/locations/README.md#can-i-still-jump-to-the-expiry-target)

The retry declaration survived every edit. Moving the HCL assignment to its own line recovered both later labels and their byte ranges after a missing expression or trailing plus. An opening parenthesis lost both. CUE lost both declarations for all three incomplete expressions.

## 2026-12-31 · Same read after a different queue was selected

### Reset before selecting the stream

The [earlier reset](#a-destructive-read-can-change-the-winner) repeated the read with unchanged input. Move the reset point back to the workflow task scheduling StartB. It starts B once, but returns the current stream name on each execution. ReadNext now receives that name in its typed input. Stream X contains A then B. Y contains B then A. Remove A from X and save its receipt before losing the reply. Reset the failed execution, keeping its workflow ID and graph. The new execution receives a new invocation token.

Run [TestRaceReceipt](../internal/runtime/race_receipt_test.go) on local Temporal. The command also repeats the original ten cases.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestRaceReceipt$'
```

| Inputs on the two reads | How the receipt is used | Winner | X left | Y left | Stop sent |
| --- | --- | --- | --- | --- | --- |
| X → X | Workflow and node | A | B | BA | B |
| X → Y | Workflow and node | A | B | BA | B |
| X → Y | Add stream to key | B | B | A | A |
| X → Y | Match stored stream before returning | Failed | B | BA | None |

The unchanged control and blind replay had the same effects despite different inputs. Adding the stream to the key let a second dequeue proceed under the same logical request. Comparing the stored input surfaced the conflict before another effect. It did not restore A or decide whether a new request should continue on Y.

All four schedules repeated three times. This is one visit per execution with a scripted stream selector, an in-memory receipt retained under the worker lock and a recorded stop request. The check initially returned before the harness recorded the second token. Moving the comparison to receipt lookup allowed the test to verify that both attempts occurred under distinct tokens even on conflict.

### A receipt hidden from its competing writer

[The PostgreSQL control](../cmd/server/queue_receipt_test.go) runs separately from Temporal. Give X one item A and Y one item B. In one transaction claim R for X, remove A and save its reply. Before commit, submit R for either X or Y on a second connection. Observe the lock wait, then commit or roll back the first transaction.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestQueueConflict$'
```

| First transaction | Second connection at read committed | R for X | R for Y | Effect on committed receipt |
| --- | --- | --- | --- | --- |
| Commit | INSERT ON CONFLICT DO NOTHING RETURNING, union existing row | Empty | Empty | Unchanged |
| Commit | Same query then separate SELECT | Duplicate | Conflict | Unchanged |
| Commit | ON CONFLICT DO UPDATE assigning existing stream to itself | Duplicate | Conflict | New row version |
| Rollback | Original combined query | Fresh X | Fresh Y | Second writer created receipt |

After commit the insert respected the competing claim while the fallback SELECT in that statement could not see it. The next statement saw X and A. The update returned the same data immediately after waiting, but changed the receipt's PostgreSQL xmin. In all committed cases B remained. After rollback the second claimant consumed only its chosen item. Three repetitions agreed. This tests one unique key with no intervening deletion or retention policy. No caller treats an empty result as permission to consume.

## 2026-12-31 · One model call and three reviews

[Combine competing writers with a lost POST reply and stale reads](fault-campaign.md#two-publishers-and-a-lost-reply-on-one-request)

With one stored launch and three workflow completions in every case, SimLLM saw one or two calls and SimHub committed one or three reviews. A final scan retaining all IDs distinguished two reported successes hiding three reviews from two unresolved results hiding one.

## 2026-12-31 · Two missing source ranges, two different edits

[Apply one HCL deadline change to five equivalent definitions](../authoring/locations/README.md#does-an-unmapped-deadline-need-an-insertion)

The host applied its default for both omission and explicit null. Only omission permitted insertion. Consulting the current syntax let the editor replace null and avoid a second assignment.

## 2026-12-31 · What does clearing the deadline mean?

[Supply an absent value to retry](../authoring/README.md#clearing-the-short-deadline)

Four fixtures refused to export. JSON preserved null and the workflow checker reported the deadline. The HCL host expanded the five-minute wait to 30 minutes with no issue.

## 2026-12-31 · Combined regression with the competing reviewers

[Replay the expanded selections](#replaying-the-review-and-runtime-trials) at `585553f` with seed 5841. All 64 server tests and 12 runtime tests passed with the race detector, including 376 immediate subtests. All 13 Node tests passed. The authoring module passed separately with the null and omission trials at `aa67add`. A passing trial can confirm a counterexample.

## 2027-01-01 · Answer receipts in Studio

[Inspect the original command after settlement](studio.md#reading-recovery-evidence). Reversing identical candidates swapped which ID showed rejection and withdrawal. Two applied answers kept versions 1 and 2 across redelivery. Unknown historical outcomes stay unknown. A headless Chrome check with a synthetic sleeping run showed both receipt labels and the wait without horizontal overflow. The server test used PostgreSQL and the real run handler separately.

## 2027-01-01 · Does independent retrieval improve the plan?

**Group related edits before spending the excerpt budget.** In the [scripted comparison](../internal/runtime/testdata/plan_quality.py), grouping one filtered search produced the same proposals as grouping two independent searches. Splitting retrieval alone helped one task. It did nothing for the second.

Run `uv run --python 3.13 internal/runtime/testdata/plan_quality.py` from the repository root. Repeat with `--offline` after caching the dependencies and the o200k_base vocabulary. Python 3.15 exceeded the supported version of the pinned tokenizer's build dependency. Python 3.13 ran successfully. UTC/C and New York/en_US.UTF-8 produced byte-identical reports.

Compare two narrow requests against 07f36a7, 67e667a and 6444a3d. Move the Studio and API ports to 5174 and 8091 in the runtime and README. Separately rename SendQuestion and AcceptAnswer in the example, registry and dispatch cases. The registry line needs both substitutions. A proposal cites file, line and old and new spelling. The independent queries search one literal each. The combined query uses alternation. Filtering excludes Go tests because these requests explicitly exclude test edits.

Sweep every integer excerpt budget from one token through the cost of all filtered lines. Greedy extraction admits a line if it fits, alternating sources for independent retrieval. Synthesis admits all matches for a literal together or defers that change. Shared lines cost once. The score compares proposed sites to a separately enumerated rubric after selection. Each budget allows two complete changes. Mixed means at least one change has some but not all required sites. Empty means no proposal. Counts below are per revision. Input and output are mean selected excerpt and serialized proposal tokens per budget.

| Task and budgets | Strategy | Complete changes | Mixed plans | Empty plans | Input / output |
| --- | --- | ---: | ---: | ---: | ---: |
| Ports, 321 | Filtered | 45 / 642 | 306 | 14 | 153.9 / 54.8 |
| Ports, 321 | Independent | 71 / 642 | 306 | 14 | 154.2 / 53.2 |
| Ports, 321 | Grouped, either retrieval | 185 / 642 | 0 | 137 | 99.0 / 33.0 |
| Activities, 127 | Filtered or independent | 14 / 254 | 115 | 11 | 58.5 / 28.8 |
| Activities, 127 | Grouped, either retrieval | 47 / 254 | 0 | 81 | 31.6 / 13.0 |

All filtered plans had zero out-of-scope edits. At 6444a3d unfiltered extraction proposed 220 out-of-scope port edits and 348 activity edits summed across budgets. It completed zero groups. Independent retrieval read six activity matches versus five for combined retrieval. Reversing group priority preserved completion counts but changed mean port proposal cost to 40.3 tokens. At full budget every filtered strategy covered the entire rubric.

The benefit comes with more abstentions. The planner can enumerate all hits before selecting excerpts, and these tasks deliberately align a change with a searchable literal. The three revisions reuse the same essential sites and vary distractors. This does not assess open-ended model synthesis, migration compatibility, unseen aliases or whether a rename should ship. Token counts exclude search execution, prompts and model reasoning. No agent or provider ran. For this scope a single filtered search plus grouping is the simpler baseline.

## 2027-01-01 · One attributed review and a required check

All twelve [Reviews App schedules](simulators.md#reviews-app-on-loopback) reproduced three times under the race detector. Count committed reviews separately from check results. A push between preflight and POST left one stale review and a failed check. A lost reply left one review whose ID the signed submission recovered before listing. Two matching IDs failed the check.

A remembered dismissal survived reordered delivery and a frozen listing. A fresh listing recovered a dropped dismissal. Drop the dismissal and freeze the listing together and reconciliation writes success again until the listing catches up. A check consumer needs a freshness policy if that interval matters. This was a loopback experiment with synthetic identities and in-memory check state. No live review was submitted.

## 2027-01-01 · Crash after POST, before recording the review

[Exit a worker after decoding the destination's response](durability.md#a-worker-exits-before-saving-the-review-id). One approved verdict survived all four exits. When two writers observed an empty frozen listing after restart, unguarded publication produced three reviews. Sharing a durable reservation produced one. Both schedules completed three workflows including reconciliation. The original approval required zero new reviewer launches. Count the IDs at the destination separately from successful workflow completions.

## 2027-01-01 · Check expiry under frozen reads

[Five policies over five virtual schedules](durability.md#how-long-can-dismissal-stay-green) exposed a distinction between recent reads and recent evidence. A five-second poll renewed a ten-second lease indefinitely against a frozen list. In a 60-second window with dismissal at second one and no event, this allowed 59 seconds of stale success. A deadline anchored to the original approval reduced that to nine but blocked a valid approval for 50 seconds without fresh evidence. Early invalidation helped only when the event arrived.

## 2027-01-01 · Recovering a publication from Studio

[Chrome drove the run inspector](studio.md#recovering-a-review-after-worker-loss) after a real worker exit. A frozen listing left publication unconfirmed. After sync, the next lookup recorded the original review ID. Two clicks and one replay made three forge GETs and no additional POST. A stale intent failed before lookup. The disposable adapter used real run data and simulated forge state. Explicit rejection was a separate UI control.

## 2027-01-01 · When PostgreSQL remembers less than Temporal

[Six partial restores](durability.md#restoring-publication-state-behind-temporal) left the destination and completed workflows ahead of the pull and publication tables. Redispatch from an empty index and frozen listing created a second review. Preserving the reservation left recovery unresolved until visibility returned. With a retained execution-to-intent binding the original ID could be restored even while listings stayed frozen. A newer request on the same head produced a different ID. Taking the newest result would have attached it to the wrong request.

## 2027-01-01 · Can repeated reads establish freshness?

[Compare the complete modeled observations](durability.md#what-the-consumer-can-actually-observe). A valid approval and a silently dismissed approval produced identical listings and events across twelve polls, including the same signed submission at second 20. A delivered dismissal distinguished them at second 10. Remembering that dismissal kept the later submission from undoing it. When both channels hid the change, the consumer had no evidence to distinguish the histories.

## 2027-01-01 · Two operators recover the same review

[Hold two approved reads across dismissal](studio.md#two-operators-and-a-delayed-receipt) and deliver the original submission late. Two Chrome processes retained a single dismissed review after both lookups, a replay and reloads. The recovery commands made three forge reads and no publication attempts. The simulator alone changed review state.

## 2027-01-01 · Who produced a skipped value?

[Isolated skip fixtures](../internal/runtime/skip_output_test.go) compare a pure substitute at a skipped step with a fallback chosen later by a consumer. No language or runtime change. With local Temporal running, reproduce with

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^Test(SkipRollover|SkipOutputs|PriorOnFailure|SelectiveDispatch)$'
```

**Existing interpreter controls.** In TestPriorOnFailure the same node succeeds on key A at step 1, then fails on B. The failure edge reads current input B and `nodes.read.previous.output` returns A with source step 1. History establishes provenance. It does not establish that the result applies to B. [TestSelectiveDispatch](../internal/runtime/control_test.go) counts actual invocations for excluded branches. Those existing branch outcomes do not implement a false step guard.

**Candidate semantics.** The fixture interprets one node. Bypass produces no visit. A false guard consumes one visit, dispatches zero attempts and records skipped even when it supplies a value. Success replaces the single success slot. Failure and skip leave it untouched. The pure prior expression requires equality of both key and input text. Missing prior produces no output here. A reader can supply a fallback only for an existing skipped visit without an output. This choice keeps failure and bypass visible.

| Producer or substitution | What a reader gets | What the trace retains |
| --- | --- | --- |
| Operation success | Operation result, including explicit null | Successful run and visit |
| Literal or input on skip | One shared substitute | Skipped visit and expression kind |
| Prior success on skip | Prior value if the last success matches | Current skipped visit and original successful run and visit |
| Consumer fallback | Each reader can choose differently | No output added to the visit, reader origin only |
| No visit or failed visit | No value from this fallback rule | Absence or failed visit respectively |

**Counterexamples.** All five value sources can yield the string `same`. Dropping the outcome or origin loses information. Two consumers of the first skip chose `left` and `right` without changing its missing output. An explicit null, whether supplied on skip or returned successfully and reused, suppressed fallback. The fixture distinguishes missing output from a present record with a null payload. Flattening both to null loses that distinction.

A failure followed by two prior substitutions retained the first success as producer. An intervening equal literal could not replace it. Changing just the key or just the text blocked reuse. After A and B both succeeded, a skip for A had no prior match in the one-slot model. A per-key lookup would need a different retention policy.

**Rollover.** A test-only Temporal workflow scheduled two activities with one attempt each, success then failure. It passed visit count, matched input and successful output explicitly through Continue-As-New. The next run scheduled zero activities for four skips. Visits 3 and 4 cited run one's visit 1. Visits 5 and 6 preserved explicit null and absence separately. Both histories replayed without registering activity implementations. The final replay result matched every returned field.

This is a single-node scalar model. Ordinary v2 starts fresh output slots each pass. The model does not trace the upstream source of an input or name a fallback reader. It does not test nested scopes, a durable per-key cache, operation version changes or a general expression evaluator. Equal inputs alone cannot prove an external result is still valid.

## 2027-01-01 · Does collection spend a build attempt?

[Eight worker schedules](../internal/runtime/collection_retry_test.go) run with
`DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestCollectionRetry$'`.
A single scripted visit stages one Go source file, compiles it with `go tool compile` and POSTs the object to a loopback destination. The destination severs the first connection either side of commit. The first process exits on the lost reply. The supervisor changes the source from Value=1 to Value=2. A second process, when allowed, gets a fresh directory. Rebuilds stage the original pinned source. Collection recovery gets only a digest and optionally the saved object.

| Recovery after loss | Bytes retained | Attempts / builds | Uploads | Commits | Observed outcome | ms |
| --- | --- | ---: | ---: | ---: | --- | ---: |
| Combined budget exhausted | Yes | 1 / 1 | 1 | 1 | Unknown | 109 |
| Combined, one retry | Yes | 2 / 2 | 2 | 1 | Confirmed | 268 |
| Combined, one retry | No | 2 / 2 | 2 | 1 | Confirmed | 344 |
| Split, reply lost after commit | Yes | 1 / 1 | 2 | 1 | Confirmed | 197 |
| Split, reply lost before commit | Yes | 1 / 1 | 2 | 1 | Confirmed | 158 |
| Split, reply lost after commit | No | 1 / 1 | 1 | 1 | Unknown | 161 |
| Split, reply lost before commit | No | 1 / 1 | 1 | 0 | Unknown | 170 |
| Split, matching receipt visible | No | 1 / 1 | 1 | 1 | Confirmed | 191 |

All rows consumed one visit. Attempts count executions of the build operation. Uploads count deliveries including the lost reply. Each split case also makes one receipt GET. Other than the final row the receipt is hidden. Times are one local repetition including process startup, not throughput estimates. The destination accepts identical retries under one identity and records at most one commit. Without that guarantee a second upload may duplicate effects.

A preliminary rebuild with a relative trim path produced different object bytes across temporary directories and the destination returned 409. Trimming the absolute working directory gave identical bytes with this compiler. Pinning source alone does not establish reproducibility across environments.

Separate collection recovery preserved the last build attempt. Without retained bytes or positive receipt evidence, zero and one commit gave the worker the same observations. Report uncertainty and keep any rebuild explicit. This is a process and HTTP fixture with a scripted supervisor. It models loss by withholding the first directory from recovery. It does not simulate Temporal retry timing or durable staging infrastructure.

## 2027-01-01 · Changing the storage threshold across rollover

Run [TestReportStorage](../internal/runtime/report_storage_test.go) with local Temporal and RustFS via
`DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./internal/runtime -run '^TestReportStorage$'`.
The starter serializes a 32,769-byte string. A worker tests both ends of the report, sends the route and entire report as one activity argument, and continues as new once with the original report. The same worker threshold applies to activity arguments and the rollover payload. A plain client reads the two stored histories without hydration. Each replay uses the opposite worker threshold and checks the actual outgoing argument before scheduling.

| Starter → worker threshold (KiB) | Raw history bytes, runs 1 / 2 | Live stores / fetches | Replay fetches, runs 1 / 2 | Replay ms, runs 1 / 2 | Replay after object removal |
| --- | ---: | ---: | ---: | ---: | --- |
| 64 → 64 | 99,705 / 66,971 | 0 / 0 | 0 / 0 | 8.91 / 9.80 | Both pass |
| 4 → 4 | 2,588 / 2,222 | 4 / 7 | 3 / 2 | 24.68 / 14.18 | Both blocked |
| 64 → 4 | 34,956 / 2,229 | 3 / 6 | 2 / 2 | 17.27 / 13.41 | Both blocked |
| 4 → 64 | 67,334 / 66,980 | 1 / 1 | 1 / 0 | 15.72 / 5.70 | First blocked, second passes |

Every intact run selected release and carried identical argument bytes through live execution and replay. Threshold changes affected future representations. Existing external claims still required their objects even with a higher replay threshold. After removing just the test prefix's objects, every history with a claim failed retrieval. No missing value became null or silently took the reject route. Even an inline initial input could leave run one dependent on external activity and rollover payloads.

This uses the Go SDK's external storage with the existing test driver. Counts are payloads stored or successfully retrieved, including repeated reads. History sizes are protobuf sizes. Timings include cloning the history and are single local samples. This exercises one passing scalar report, no policy for retention, driver migration, eventual consistency or live recovery from missing objects. See the [collection trial](#2027-01-01--does-collection-spend-a-build-attempt) for the changed source file during retry.

## 2027-01-01 · When does an execution argument resolve?

[Visit binding fixture](../internal/runtime/visit_binding_test.go). Run `go test -race -count=3 -v ./internal/runtime -run '^TestVisitBinding$'`. Each row has one visit. The guard is already known and the path is needed only by the operation. A real temporary file is either absent or contains `one`. After the first invocation the upstream subject changes from A to B, the file changes to `two`, and feedback becomes `fix`.

A false guard with eager resolution read the missing path and failed. With the file present it staged a copy before skipping. Split binding did zero reads, stages and attempts in both false cases. With a true guard and missing file it still failed before dispatch. Deferring a read does not make a required file optional.

| True guard, file present | Reads / stages | First argument | Retry argument |
| --- | ---: | --- | --- |
| Freeze everything eagerly | 1 / 1 | A/one/initial | A/one/initial |
| Rebind everything | 2 / 2 | A/one/initial | B/two/fix |
| Fix subject and path only | 2 / 2 | A/one/initial | A/two/fix |
| Fix subject, stage after guard, bind feedback per attempt | 1 / 1 | A/one/initial | A/one/fix |

Only the last row changed feedback while preserving both the visit subject and staged bytes. This assumes retries are meant to address the same subject and a new visit would be needed for B. The fixture uses filesystem operations and scripted arguments, no language extension. It does not show how to snapshot a directory atomically, or how to handle a missing input needed by the guard itself.

## 2027-01-01 · What can a notification retry reopen?

[Phase observer fixture](../internal/runtime/phase_observer_test.go). Run `go test -race -count=3 -v ./internal/runtime -run '^TestPhaseObserver$'`. A Temporal SDK test workflow asks an activity to write. The first write commits as ID 1 but returns zero, violating a positive-ID contract. The first notification that reaches its receiver is applied before the reply is lost. Each SDK activity has one infrastructure attempt. The workflow explicitly chooses the next operation.

| Recovery rule | Writes | Settlement IDs | Notification attempts | Applied IDs |
| --- | ---: | --- | ---: | --- |
| Restart operation after either error | 3 | 2, 3 | 2 | 2, 3 |
| Read receipt, retry observer separately | 1 | 1 | 2 | 1, 1 |
| Also deduplicate by settlement ID | 1 | 1 | 2 | 1 |
| Receipt unavailable | 1 | None | 0 | None |
| Observer offline | 1 | 1 | 3 | None |

The whole-operation retry abandoned the first commit, settled the second and reopened the visit after a lost notification reply. Separating notification kept the settlement stable but still let an ordinary receiver apply it twice. An unavailable receipt left validation unresolved. An offline observer left notification pending with the settlement intact. A local validator, a lookup for ambiguous effects and an independently delivered observation have different recovery requirements.

This models a single writer with an authoritative receipt and in-memory effects in the SDK test environment. A receipt can repair the deliberately malformed reply here. It cannot make an invalid committed object valid. No durability or atomic outbox guarantee follows from this test.

## 2027-01-01 · Routing witnesses before execution

[Enumerate finite event guards and check exhausted cycles](verification.md#static-witnesses-for-event-routing). Two overlapping rows both matched answered. Reordering them changed the destination. A fallback absorbed a cancelled event with no dedicated route. The existing compiler already rejected a pair of exhausted routes pointing at each other. A guard depending on a job score was reported as unknown by the event-only checker.

## 2027-01-01 · Open Workflow 1.1.0 on Temporal

[Isolated runner](../ows/README.md) · [All 27 expanded cases](../ows/matrix.md) · [Requirements outside the kit](../ows/requirements.md).

All twelve release features ran unchanged. The SDK test environment and 54 live local Temporal executions reproduced the same matrix. Strict delimiters yielded 17 passes and ten failures. Admitting bare jq in expression fields yielded 27 passes. Both had zero pending and unsupported scenarios. The release schema admitted all definitions. Neither score proves full runtime conformance. The two try scenarios only discriminate a simulated 404 from a 503 filter. Supplemental cases cover raw guards, bound input and actual retry. All service effects are local doubles.

## 2027-01-01 · Replay, rollover and destination evidence

[Six local Temporal fault probes](../ows/durability.md) plus both CTK modes yielded 62 replayed histories. All 60 completed runs reproduced the recorded result including the visit trace. The two runs that continued as new replayed through handoff. The schema check admitted the six supplemental definitions as well as the 27 released ones.

With replacement workers the same listen returned the original answer only when the checkpoint carried the buffered event. Omitting it required a replacement answer. A losing branch wrote after workflow completion. After a simulated lost reply one logical emit produced one write with a fault, two writes with blind retry or one write with keyed retry. Each policy scheduled one activity. The run used local doubles and a graceful worker stop. The behavior of a real destination and an abrupt machine failure remain open.

## 2027-01-01 · Can replay and guard analysis catch expression mistakes?

[Supplemental verification](../ows/verification.md) killed two interpreter mutations. Eager binding broke false-guard passthrough. Reading one jq value hid a later error. A finite Boolean oracle agreed on 256 evaluations under a fixed input shape. Local jq and gojq differed on large-integer arithmetic and keys_unsorted. Unknown guards remain a separate category from proved type or cardinality errors.

Changing the emitted data projection from .state to .other passed replay with identical terminal traces. Fresh destination writes changed from ok to different. A deployment check relying solely on replay would have missed that change. The upstream CTK matrix is unchanged.

## 2027-01-01 · Does the retry clock reset?

[Two readings of the Open Workflow 1.1.0 retry limit](../ows/verification.md#retry-duration-ambiguity) produced identical visit and attempt counts. With a five-second attempt window and twenty seconds overall, two four-second retries succeeded at eight seconds under the schema reading. With a shared five-second attempt window the host requested cancellation at five seconds. The difference requires an in-flight cutoff. An admission-only check would allow the second retry under both readings. This is supplemental SDK simulation.
