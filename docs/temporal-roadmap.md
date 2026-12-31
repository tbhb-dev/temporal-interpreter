# Temporal experiments for the interpreter

Review of [Design Patterns](https://docs.temporal.io/design-patterns), the [AI Cookbook](https://docs.temporal.io/ai/cookbook) and the [Encyclopedia](https://docs.temporal.io/encyclopedia), 2026-12-30. These are proposed experiments. Afakt's [workflow designs](afakt-gaps.md) are hypotheses too. The [work list](../TODO.md) tracks delivery.

**First result.** The [offline replay suite](verification.md#temporal-history-replay) checks eleven captured histories and a sleeping prefix. We pin the graph, but the worker still supplies the compiler, expression semantics, activity registry and scheduler. A change to any of those can change the commands a running execution produces.

[Durability tests and results](durability.md) cover the local upgrade, start, turn, rollover, child delivery and artifact experiments.

## Before the next paid run

### 1. Replay real histories across interpreter upgrades

[Workflow replay](https://docs.temporal.io/workflows) · [Go replay testing](https://docs.temporal.io/develop/go/best-practices/testing-suite) · [Go versioning](https://docs.temporal.io/develop/go/workflows/versioning)

[InterpretV2](../internal/runtime/v2.go) and [Scoped](../internal/runtime/scope.go) compile the pinned definition with the worker's current registry. Studio replay explores declared outcomes. TLC compares bounded models. Neither runs a candidate worker against the command history a previous worker already committed.

- Capture sanitized Temporal histories from deterministic fixtures for a sleeping Question, a race with a canceled loser, a fork with skipped branches, a loop child and a resumed Review. Keep separate parent and child histories. Include at least one execution from before selective routing.
- Register both workflow implementations with the Go SDK's WorkflowReplayer. Run the corpus in CI without a live broker, database or model. Prove the test catches drift by changing a scheduled command in a test-only workflow. Also assert selected routes and final typed values separately. Command compatibility alone can miss a changed business decision.
- Keep graph revision and interpreter semantics version separate. Try a narrow GetVersion patch against pinned worker deployments. Verify an old wait resumes under the old semantics while a fresh start uses the new ones. Record which builds and payload readers must stay available.

### 2. Close the two ambiguous handoffs

[Signal with Start](https://docs.temporal.io/design-patterns/signal-with-start) · [Activity failure detection](https://docs.temporal.io/encyclopedia/detecting-activity-failures) · [Resumable activity](https://docs.temporal.io/design-patterns/resumable-activity)

| Boundary today | Failure to inject | Required observation |
| --- | --- | --- |
| [startV2](../cmd/server/v2.go) commits PostgreSQL before asking Temporal to start. Its sweeper handles dirty records. | Kill after commit, then separately drop the acknowledgment of an accepted start. Include a graph with no Review or Question record. | A transactional start intent reconciles under the same workflow ID. Exactly one logical run is visible. Neither a completed run nor an explicitly canceled run restarts. |
| [The review store](../internal/review/store.go) reserves a seat or patch operation before releasing its lock. [The agent](../internal/runtime/agent.go) heartbeats the step. | Kill before launch, after the provider accepts, after output and after result commit. Use a counting ACP fixture. | Store a stable operation ID, attempt and recoverable session or result handle where available. Reuse known results. Surface an ambiguous call as an operator decision. No automatic second paid launch. |

Keep logical operation identity stable across a retry or run rollover. Include subject generation and invocation so a deliberate new repair gets a new identity. A heartbeat proves liveness at a point in time. It cannot prove an external operation did or did not happen.

### 3. Move patch evidence behind typed references

[Claim check](https://docs.temporal.io/ai/cookbook/claim-check-pattern-python) · [Go external storage](https://docs.temporal.io/develop/go/data-handling/external-storage) · [Storage lifecycle](https://docs.temporal.io/external-storage#lifecycle-management-for-external-storage)

[Record](../internal/runtime/store.go) archives event copies in RustFS. [FactoryState](../internal/review/factory.go) now offers [typed references](durability.md#rustfs-patch-evidence) alongside the original inline schema. Put immutable bytes in RustFS once, then use the existing artifact type for the reference, digest, byte count, media type and schema. Resolve content in activities. Keep workflow guards on typed facts such as the digest and test result.

[Measured transport costs](durability.md#four-readers-and-a-shared-patch) and [Go SDK compatibility](durability.md#go-sdk-external-storage) now cover a tester and three review seats at several patch sizes. Measure serialized history bytes, replay time, object reads and retained copies. Reject a missing or corrupt object before review. Test a reference held across Continue-As-New and replay after completion. Retain objects for the whole consuming chain plus its replay window. A deleted SDK claim blocked completed replay in the RustFS experiment. Keep the domain digest even if transport offload works.

## Validate one long-lived pull

### 4. Invalidate immediately and batch expensive work

[Entity workflow](https://docs.temporal.io/design-patterns/entity-workflow) · [Event accumulator](https://docs.temporal.io/design-patterns/event-accumulator) · [Updatable timer](https://docs.temporal.io/design-patterns/updatable-timer) · [Polling](https://docs.temporal.io/design-patterns/polling)

Extend the [two-adapter pull experiment](afakt-pull.md). For each repository ID and pull number, persist observations and deduplicate deliveries. Immediately invalidate old evidence on a push, intent change or withdrawal. Debounce only costly reads and model calls. Use a quiet period and a maximum delay so continuous pushes cannot postpone reconciliation forever. Reconcile periodically against GitHub to catch a missing webhook.

Inject A → B → A, an event during a flush, duplicate deliveries and a missing close. Each generation must remain distinct. Measure reads and agent launches per burst. A stale verdict must never grant eligibility, even during the quiet period. Keep the actual forge freshness check outside the editable graph.

### 5. Make rollover safe under load

[Event history](https://docs.temporal.io/encyclopedia/event-history) · [Go Continue-As-New](https://docs.temporal.io/develop/go/workflows/continue-as-new) · [Child workflow lifecycle](https://docs.temporal.io/child-workflows)

New v2 runs [roll over at a quiet boundary](durability.md#rollover) after 40 passes or on the SDK history suggestion. A pass can be one read or a large fan-out. Compare the SDK's history suggestion and a host safety bound at a quiet pass boundary. Before rolling, finish handlers, account for buffered commands, and resolve child ownership. A bare wake is recoverable from a dirty row. A command with business data needs a durable receipt.

Force rollover after two passes. Race it against a wake, a deadline, an approval and an outstanding child. Restart both hosts. Assert monotone trace steps, unchanged graph and generation, preserved absolute deadlines and remaining repair budget, no duplicated effect and no orphan child. Show the Temporal run chain under a single Studio execution.

### Reusable child workflows

[Scoped](../internal/runtime/scope.go) already runs the embedded bodies of stages, loop iterations, `try` and `foreach` items as [Temporal child workflows](https://docs.temporal.io/child-workflows). [Score tree](v2.md#score-tree) adds independent, digest-pinned v2 graphs. The linker checks input and return schemas. Studio links each invocation to its Temporal history. These children can run scripts and branch. Cancellation propagates through attached children, with termination on unexpected parent close. [Two revisions](experiments.md#score-tree) produced different rounded results on identical input.

Run a parent pinned to child v1, publish v2 during a wait, then resume. The old parent must still call v1. A newly pinned parent can call v2. Reject an incompatible result type before starting. Exercise cancellation and rollover during that call and compare the outcome with offline simulation. A PR that owns its own lifetime can stay independent even when another workflow happens to discover it.

### MapReduce tree

The [Temporal example](https://docs.temporal.io/design-patterns/mapreduce-tree) splits a large collection into chunks. Each internal workflow starts more workflows. The leaves execute activities and signal results up a bounded-depth tree. A parent can finish before its children close, so the example uses an abandon parent-close policy.

Our [Batch release](v2.md#batch-release) is a flat map followed by a reduction. [The compiler](../internal/ir/scope.go) allows at most 64 records, 1–16 concurrent children and only script, branch and end nodes within a child. Embedding a second foreach or a recursive stage fails validation. Drawing a group in Studio does not remove those constraints.

[Score tree](v2.md#score-tree) implements bounded recursion with attached child workflows. Each join consumes one completion per child in partition order. The [first comparison](experiments.md#score-tree) found a smaller parent history and a larger total history. The scheduler preflights total descendants and depth, divides concurrency across siblings and bounds child return bytes. Failure and cancellation propagate across levels.

The [attached child comparison](durability.md#child-result-delivery) exercised duplicate, stale and lost signals, measured peak open workflows and checked cancellation lag. The default remains completion futures. Try immutable artifact references for large inputs.

### 6. Give commands a business acknowledgment

[Queries, Signals and Updates](https://docs.temporal.io/encyclopedia/workflow-message-passing) · [Request and response via Updates](https://docs.temporal.io/design-patterns/request-response-via-updates) · [Visibility](https://docs.temporal.io/visibility)

Compare a tracked Update with a durable PostgreSQL command plus wake for one Studio approval. Use the same command ID, invocation, generation, digest and expiry. Distinguish received, accepted, applied, already applied, stale and rejected. Query the active wait for diagnosis. Keep list views on the read model. Try low-cardinality Search Attributes for execution type and wait category. Keep issue bodies, credentials and prompts out of indexes.

Double-click approve, disconnect before the reply, replay the command after rollover and advance the head while waiting. Only one decision may count. A stale UI should explain which evidence replaced it. Pick one authority for each command after comparing worker downtime and caller latency.

## Extend agent work without widening permissions

### 7. Persist a typed turn and verify each tool effect

[Agentic loop](https://docs.temporal.io/ai/cookbook/agentic-loop-tool-call-claude-python) · [Structured output](https://docs.temporal.io/ai/cookbook/structured-output-openai-responses-python) · [Hard-rule overrides](https://docs.temporal.io/ai/cookbook/guardrails-hard-rules-python) · [Human approval](https://docs.temporal.io/ai/cookbook/human-in-the-loop-python)

Use the Python recipes as design references for Go and ACP. The existing generic ACP loop can send several prompts within an activity. Review disables steering. Start with a fixture returning Final, ToolRequest or Invalid. Store a turn before executing any requested operation. Resolve the tool and its input schema through a pinned host registry. Use Cedar at the effect boundary, preserve the model proposal, policy revision, deciding rule, evidence digest and override reason. Tie approval to those facts and recheck them at dispatch.

Delete the graph's policy node, duplicate the tool request, change intent after approval and interrupt the host after the effect. Verify that the operation stays denied or reconciles once. Limit turns, wall time and spend per run. Keep streaming chunks transient. Reconnecting Studio should recover the durable turn and final result. Leave native tool permissions disabled for this experiment.

### 8. Give Research a measurable output

[Deep research](https://docs.temporal.io/ai/cookbook/basic-openai-python) · [Sliding window](https://docs.temporal.io/design-patterns/sliding-window)

For a test issue, validate a bounded list of research questions against a typed contract. Use the existing bounded foreach to gather source-linked findings at one pinned commit. Feed Plan only current evidence and make missing coverage explicit. Inject a duplicate question, an unavailable source and a push mid-research. Compare completeness, cost and time with a single-turn baseline before adding another orchestration primitive.

## Operational experiments

| Experiment | First test and acceptance criterion |
| --- | --- |
| [Provider-directed delay](https://docs.temporal.io/ai/cookbook/http-retry-enhancement-python) and [retry metrics](https://docs.temporal.io/design-patterns/retry-metrics) | The [broker](../cmd/broker/main.go) currently drops rate-limit hints. Validate and bound Retry-After, return a typed Deferred deadline, and wait durably. Restart mid-wait, cancel, supersede the pull and try a malformed hint. Check freshness before retry. Count Temporal delivery attempts, Failsafe requests and graph visits separately. Keep short transient retries inside Failsafe-go. |
| [Downstream rate limiting](https://docs.temporal.io/design-patterns/downstream-rate-limiting) and [worker affinity](https://docs.temporal.io/design-patterns/worker-specific-taskqueue) | Flood a provider queue while answering a Question. Measure queue latency, actual requests including Failsafe retries, concurrent sessions and approval latency. Test host loss with an active sandbox. Assign capabilities and limits in the host registry. |
| [Race cleanup](https://docs.temporal.io/design-patterns/pick-first) and [parallel execution](https://docs.temporal.io/design-patterns/parallel-execution) | Distinguish never started, cancellation requested, cleanup acknowledged and late completion. Keep the winner immutable. Block exclusive workspace reuse until cleanup is confirmed. Explore opt-in settled results with distinct Failed, Completed and Skipped variants for independent diagnostics only. |
| [Saga compensation](https://docs.temporal.io/design-patterns/saga-pattern) | Register cleanup before creating a disposable workspace. Cancel before and after the write, lose its acknowledgment and fail cleanup itself. Retain both errors and retry cleanup idempotently in reverse order. A forge merge requires reconciliation and a separately authorized corrective action. |

Keep rollout, queue placement, object storage and service backoff in the host. Add IR surface only where authors need to express a decision or consume an outcome. Defer recursive fan-out and latency optimizations until measurements on the pull or research workload justify them.
