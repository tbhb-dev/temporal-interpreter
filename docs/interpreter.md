# IR v1 and interpreter semantics

This page describes the running engine. See [Proposal 01](types-and-dataflow.md) for the proposed v2 type system, edge bindings, and acceptance tests.

## What the experiment asks

Can a generic interpreter express a factory's feedback loops with explicit type, control and recovery semantics? The first two graphs exercise different questions. [Issue research](../examples/research.json) crosses process and storage boundaries. [CI and review](../examples/fix-loop.json) exercises two routes back to a shared fix node, a tagged input union, a visit budget and an explicit escalation outcome.

## Compilation

The editor, CLI and API share one JSON source representation. [Definition](../internal/engine/types.go) is the wire type. [Compile](../internal/engine/compile.go) resolves node IDs into an index, checks ports and cycles, and builds checked CEL programs. The Go program contains executable objects that remain process-local.

The API hashes the JSON encoding of the decoded definition with SHA-256 and inserts the revision once. It passes the full pinned definition, input and provider into Temporal. The worker recompiles the same definition on replay. Saving a draft therefore cannot change a running graph. **Interpreter semantics can still change across worker deployments.** Language version 1 and queue interpreter-v1 identify the initial semantics. Before changing those semantics we need history replay tests and a worker versioning strategy.

| Field | Meaning |
| --- | --- |
| version, name | Format version 1 and a human name |
| types | Named, closed records with required string, bool, or safe integer fields |
| entry | ID of the first node |
| budget | Maximum of 1 to 1000 transitions, including exhaustion and terminal nodes |
| nodes | Array of uniquely named nodes. Array order does not schedule execution |
| accept | Nonempty union of allowed record tags |
| returns | Declared output tag of a script |
| routes | Ordered CEL guards followed by one unconditional fallback |
| maxVisits | Positive execution limit across the run. Absent or zero means no node limit |
| exhausted | Optional destination reached when attempting to exceed the limit |

## A dynamic union in Go

The language carries a tag beside the payload. Go's type system describes the envelope. The compiled graph and runtime enforce the author-defined record shapes.

```json
{
  "tag": "FailedCI",
  "data": {"revision": 0, "ciPassAt": 1, "reviewPassAt": 2}
}
```

The fix node accepts either `FailedCI` or `ChangesRequested`. Both have the same fields in the example. Their tags preserve the reason for a fix. A script receives `run(tag, data)` and returns a dictionary. The runtime applies the declared output tag and checks the result before scheduling a successor. A passthrough node must preserve the incoming tag. Unknown fields, missing fields, invalid primitive values and incompatible target ports fail validation.

A guard has access to `tag`, `visits` and `out_FIELD` for each field whose type is shared by every possible output variant. Guards must yield a boolean. The compiler checks every possible output tag against every target. It does not infer narrowing from a guard. For now, use a script to convert to a new declared record.

Control and data follow the same transition in v1. A route chooses the next node and carries the entire output value. There are no implicit lookups of a previous visit and no shared mutable variable store. A future binding language needs to distinguish the triggering input from a selected historical output.

## Why cycles terminate

A visit is one logical execution of a node. The first execution is visit 1. Reading the same invocation again or retrying its activity costs no additional visit. [Current and Advance](../internal/engine/state.go) separate scheduling from committing a transition. A failed output check leaves state unchanged.

When the limit is reached, the next attempt skips the effect, emits an exhaustion event, and forwards the attempted input to the exhaustion destination. A missing destination fails the run. The counter remains at the limit. The destination can branch on the original typed data. The trace carries the exhausted node ID and count. A structured exhaustion value visible to CEL downstream remains open.

The compiler removes the normal outgoing routes of every bounded node **while retaining their exhaustion routes**. It rejects any cycle in what remains. Each removed route can execute only finitely often. An infinite traversal would eventually have to stay in the remaining graph, which is acyclic. The global transition budget limits even a very long finite traversal. This argument concerns completed transitions. A human can still leave an approval pending indefinitely.

For example, `test → fix → test` is allowed with a bounded fix. Setting its exhausted destination to test would create `test → exhausted fix → test` forever, so compilation fails.

## Execution and recovery

The evaluator is serial. [Interpret](../internal/runtime/workflow.go) owns the Temporal loop. The engine has no Temporal imports. A run carries its next node, current value, step number and per-node counts.

1. Resolve the current invocation and visit limit.
2. Record the input and phase through an idempotent activity.
3. Wait for an approval signal or run an effect. Branch and end are local transitions. Approval decisions carry a step number so a stale decision cannot release a later visit.
4. Validate the output and evaluate guards in source order. First true wins.
5. Record output and destination. Repeat until an end node returns its input.

| Kind | Effect |
| --- | --- |
| branch | Select the first matching route |
| script | Starlark computation with a 50,000-step limit and JSON conversion |
| policy | Cedar decision for the local workflow, research action and input repository. Denial fails closed |
| agent | Research provider fills the research field in a record with title and research strings |
| approval | Wait for an exact-step signal. Rejection terminates this run |
| end | Return the final value |

The factory-specific agent and policy contracts are the first node implementations. A general registration interface remains an experiment. Workflow authors control policy nodes, so Cedar here demonstrates a decision point. The broker separately restricts GitHub privileges outside the author's control.

Temporal history drives recovery. PostgreSQL is the query model. RustFS stores per-step JSON under `RUN/STEP-PHASE.json`. The trace includes those keys. Small values are also present inline in Temporal and PostgreSQL. This demonstrates archival and does not yet solve large payloads. An event has a unique (run, step, phase) key. Cross-store writes are separate. Retries can repeat a notification. The UI refreshes from the database on connection and periodically.

The agent activity has one attempt, a five-minute deadline and heartbeats. Automatically retrying an external process could duplicate its effects. Ordinary activities allow three attempts. A red CI check is a typed business outcome in the loop example. It consumes graph visits. A transport failure follows the activity retry policy.

## Limits to test next

- **Events during any step.** The v1 driver waits for a decision at approval and otherwise awaits each activity. A new head, changed intent or dropped item must be able to invalidate a pending invocation while it runs. [Proposal 02](asynchronous-events.md) tests this outside the v1 driver.
- **Authority outside the graph.** An author can delete a policy node. The service that can perform a privileged action must independently enforce mandatory reviews, current intent, permission and expected head, even if a graph skips every check.
- **Parallel execution.** Define token identity, deterministic joins, branch-local state, cancellation and the scope of visit counts before adding fan-out.
- **Stages.** Decide which outputs leave a scope and when counters reset. A container invocation must have its own identity.
- **Types.** Explore nested records, lists, optionals, variant narrowing, and structured exhaustion metadata. Consider compiling the same Go checker to WASM for editor diagnostics.
- **Durability.** Separate large artifacts from history. Test replay across worker changes, partial projection failure and recovery from an ambiguous workflow start.
- **Debugging.** Preserve chosen guard identity and evaluated operands, compare iterations, and map diagnostics to editor ranges. Current edges highlight all traversed source/target pairs.
