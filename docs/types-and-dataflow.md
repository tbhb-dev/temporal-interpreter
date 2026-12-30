# Proposal 01 · Types and data flow in a cyclic workflow

**Draft for review · 2026-12-30.** This document proposes IR v2. The [running engine](interpreter.md) accepts v1 only. The [complete proposed graph](fix-loop.v2.json) is a design fixture. It belongs outside the runnable examples until the compiler accepts it.

## Decision in one example

A CI check fails on revision 0. The first fix produces revision 1. CI passes, but a reviewer asks for a change. Which failure should the second fix see?

**Give each invocation one immutable input, constructed by the route that selected it.** The second fix receives the reviewer's request for revision 1. It can inspect earlier failures only if the workflow explicitly retained them. The execution trace still shows the entire history.

The compiler checks every incoming route against the destination's declared input. The engine commits the selected route, the concrete input and its provenance together. A data reference never implicitly starts a node, adds a wait or changes control flow.

Three design choices matter most.

| Choice | Proposed rule | Cost |
| --- | --- | --- |
| What gives a value its identity? | Named records and explicit union variants, even for records with identical fields | Conversions between names require a constructor |
| What makes a value available? | The original run input, the current invocation and the selected route | Authors must carry values past intermediate nodes that need to preserve them |
| Where does history live? | The trace serves debugging. The execution carries only explicitly selected values and references | A later calculation over all failures needs an explicit accumulator |

An alternative is a run-wide dictionary keyed by node ID. In the example, the most recent failed CI result would still be revision 0 when the second fix starts. A lookup would be well typed and wrong. A compiler could require a producer to dominate a consumer, but that proves a producer ran on every path, not that it produced the value for this revision. Explicit transport makes both the missing dependency and the intended lifetime visible.

## Worked graph

The [current graph](../examples/fix-loop.json) needs two scripts just to retag a record. The proposed graph constructs each variant on its incoming edge. It keeps the same [external input](../examples/change.json). The original thresholds stay in the immutable run input. Only the current revision travels around the loop.

```mermaid
flowchart LR
    S[Change] -->|Revision| T[Test]
    T -->|pass| R[Review]
    T -->|FailedCI| F[Fix · limit 2]
    R -->|ChangesRequested| F
    F -->|Revision| T
    R -->|approve| M[Merge]
    F -->|Exhausted of Feedback| H[Escalate]
    H -->|human acknowledges| A[Abandoned]
```

The review fallback constructs its input as follows.

```json
{
  "to": "fix",
  "send": {
    "make": "ChangesRequested",
    "fields": {
      "change": {"ref": "out"},
      "comment": {"literal": "Add a test"}
    }
  }
}
```

The resulting wire value for the second fix is concrete.

```json
{
  "tag": "ChangesRequested",
  "data": {"change": {"number": 1}, "comment": "Add a test"}
}
```

The tag tells the script which fields exist. The trace records that step 4 produced the input for step 5. The selected route index is zero-based within the pinned node. The compiler can therefore map a routing decision back to a particular JSON location even when two routes have identical endpoints.

| Step | Node and visit | Input | Outcome and next input |
| --- | --- | --- | --- |
| 1 | test 1 | Revision 0 | CI failed → FailedCI for 0 |
| 2 | fix 1 | FailedCI for 0 | Revision 1 |
| 3 | test 2 | Revision 1 | Passed → Revision 1 |
| 4 | review 1 | Revision 1 | ChangesRequested for 1 |
| 5 | fix 2 | ChangesRequested for 1 | Revision 2 |
| 6 | test 3 | Revision 2 | Passed → Revision 2 |
| 7 | review 2 | Revision 2 | Approved → Revision 2 |
| 8 | merge 1 | Revision 2 | End with Revision 2 |

A retried activity at step 5 has the same input, invocation ID and visit. With `reviewPassAt = 9`, step 7 sends another request. Step 8 observes the limit, emits exhaustion with the attempted request for revision 2, and runs no script. Step 9 waits for a human. Acknowledgement ends at abandoned, rejection terminates the run. Neither outcome permits merge.

### Design fixture checks

I walked the JSON routes with an independent local check, starting at revision 0, substituting the specified revision increment for the script, and checking each destination's record shape. These are expected traces for future engine tests. They do not exercise Temporal, CEL or Starlark.

| CI passes at | Review passes at | Inputs to executed fixes, in order | First end or wait |
| --- | --- | --- | --- |
| 0 | 0 | None | Merge at step 3 |
| 1 | 1 | FailedCI | Merge at step 5 |
| 0 | 1 | ChangesRequested | Merge at step 6 |
| 1 | 2 | FailedCI, ChangesRequested | Merge at step 8 |
| 1 | 9 | FailedCI, ChangesRequested | Escalate at step 9 with ChangesRequested |
| 9 | 9 | FailedCI, FailedCI | Escalate at step 7 with FailedCI |

## Type and wire contracts

Types are scoped to a single immutable definition revision. Use named references and a small set of constructors in JSON. Built-in names are reserved. Reject duplicate declarations, unknown references, empty unions, duplicate variants, recursive definitions and duplicate JSON keys before decoding into maps.

| Type | Declaration or reference | Value rule |
| --- | --- | --- |
| Scalar | `"string"`, `"bool"`, `"int"` | Exact type. Integer tokens in the inclusive range ±9,007,199,254,740,991. Parse before conversion to floating point |
| Record | `{"record":{"number":"int"}}` | Closed set of required fields. Nested records use ordinary JSON objects |
| Enum | `{"enum":["queued","passed","failed"]}` | Exactly one listed string. Distinct enum names remain distinct types |
| Union | `{"union":["FailedCI","ChangesRequested"]}` | Exactly one named record variant. A union value always carries its concrete tag |
| List | `{"list":"Revision"}` | Ordered homogeneous array, possibly empty |
| Map | `{"map":"Revision"}` | String keys, homogeneous values. Order is semantically irrelevant |
| Optional | `{"optional":"Revision"}` | The key is required. JSON null means absent. Disallow nested optionals |
| Artifact | `{"artifact":"Report"}` | Immutable reference to a validated value of the specified type |
| Exhaustion | `{"exhausted":"Feedback"}` | Engine-created record containing the attempted input, node, completed visits and limit |

### Identity and assignability

- Use a tagged envelope at the workflow and node boundaries. The first slice permits only named records, unions of records and the engine's exhaustion record as top-level ports. Inside a record, the schema supplies the concrete type unless a union needs its own envelope.
- A record is assignable to itself or a union that contains it. A union is assignable to another union if all its variants are accepted. A subset check cannot drop a possible variant. Projecting a field common to every variant requires the same type on all of them.
- A value of T can fill an optional T. Reading a member through a possibly absent parent is a compile error. Require an explicit presence branch or default before projecting. Empty string, false and zero remain present values.
- Keep collections, artifacts and exhaustion invariant in their parameter. Explicit constructors allow intentional record conversion. Reject implicit string/number conversions, structural record coercions and untyped escape hatches.
- Built-in parameterized types cover the first cases for generics. A later reusable node can declare a type variable, bind it once per node at compilation and check all its uses against that binding. Reject ambiguity. Defer user-defined generic declarations until a second real use case needs them.

For a Go implementation, resolve named types to stable IDs in sorted name order. Keep a private type descriptor table and use validated values with unexported storage and read-only accessors. A union's runtime discriminator is its concrete record ID. Encode the name at the wire boundary. Avoid a generated Go struct per author-defined type. Copy mutable data when entering or leaving Starlark or an activity. A caller mutating a map after Start must never rewrite earlier inputs.

## Bindings and scope

Every node declares `input`. The node kind supplies its result contract. Branch and approval preserve the input, scripts declare `returns`, and end returns its input. External activity contracts must be checked against the registered implementation. In the research workflow, a policy requires a repository and a research agent needs a title and produces research. A workflow cannot invent a provider's output type by declaring it.

| Name | Available where | Lifetime |
| --- | --- | --- |
| root | Entry mapping and every route | Original run input for this definition revision |
| input | Current node's outgoing routes | Frozen input of this invocation |
| out | Normal routes after a successful result check | Result of this invocation |
| visits | Normal route guards | Current node's one-based visit number |
| limit | Exhaustion route only | Typed exhaustion record for this attempt |

The entry mapping sees only root. On a normal route, omitting send copies out. On entry it copies root. On exhaustion it copies limit. Every copy is a value snapshot. No value is resolved against the graph when the consumer eventually runs.

The initial binding grammar has three forms. A reference selects a scope or a dot-separated record path. A literal is checked against the expected destination type. A constructor names a record and binds exactly its declared fields, recursively. Reject unknown operands, missing fields and references such as `nodes.test.last`. Route expressions use CEL for predicates. Use Starlark for arbitrary computation. This keeps the first data mapping language small enough to validate and render as ports.

A normal route list is ordered. Evaluate guards in source order with exactly one unconditional fallback last. If the result is a union, an optional explicit `case` selects one named variant before evaluating its guard and mapping. Only that route sees the narrowed type. A CEL string comparison alone grants no narrowing. Check the fallback against the full declared output in the first slice. A guard error fails the step instead of silently selecting a fallback.

### Example from issue research

Replace the placeholder empty research string in [Issue research](../examples/research.json) with a request and a separate result. The agent receives a ResearchRequest and returns a Report. This route constructs the approval input from two sources.

```json
{
  "to": "review",
  "send": {
    "make": "ReviewRequest",
    "fields": {
      "issue": {"ref": "root"},
      "report": {"ref": "out"}
    }
  }
}
```

Here ReviewRequest declares issue of type Issue and report of type Report. A skipped research branch cannot manufacture that Report by reading a previous visit. If the report is large, change both the agent result's report field and the review input's report field to Artifact of Report and bind `out.report`. The human decision must identify the exact pending invocation and the reviewed artifact digest.

### Explicit history and future containers

To compare two attempts, carry the previous report reference in the next request. For a bounded history, pass a list of references and append inside a script. Each loop declares its initial value, such as an empty list. A debugging query can inspect any persisted visit without expanding what the workflow may read during replay.

A future stage receives one declared input, owns a new invocation scope, and exports one declared result. A future fork gives each branch a frozen copy. Only a join may combine sibling results. Order joined values by declared branch ID or map index, independent of completion order. These rules constrain the design now without adding a scheduler, stage syntax or parallel execution to this change.

## Compiler and evaluator

The wire definition is the source of truth. Compile it into a private, immutable plan with resolved ports, field paths, constants, case tests, CEL programs and source locations. Retain the original JSON pointers for the editor. The compiled plan has no I/O handles.

1. **Resolve types.** Reject invalid identifiers, duplicate keys, cycles in type definitions and unknown references. Validate integer tokens exactly. Resolve constructors recursively.
2. **Resolve control.** Index node IDs, validate entry and destinations, derive result types, and run the [existing cycle check](../internal/engine/compile.go). Include exhaustion destinations even after removing the bounded normal routes. Report unreachable nodes as warnings.
3. **Check each route independently.** Determine its input environment, narrow an explicit case, compile its predicate to bool, infer its send type and check assignment to the target. Only the selected route evaluates its bindings. No graph traversal is needed to discover a value.
4. **Freeze the plan.** Sort diagnostics by JSON pointer and code. Give each route a stable identity within its definition using node ID plus route index or the exhaustion marker. Preserve route order. Map iteration must never decide which command to run.

For CEL, expose record fields through a typed adapter backed by the descriptor table. Expose common fields only on a union and full fields under an explicit case. Reject unknown fields and dynamic results. Keep the existing evaluation cost limit. Start with scalar field selection, equality, ordering and boolean composition. Exclude nondeterministic functions and unordered iteration. Require the same checked environment on validation and replay. The first implementation should prove a misspelled nested field fails compilation before adding more CEL features.

| Example author error | Diagnostic location | Expected explanation |
| --- | --- | --- |
| Delete the review fallback's send | /nodes/1/routes/1 | fix expects Feedback. Revision cannot supply either variant |
| Bind comment to out.number | /nodes/1/routes/1/send/fields/comment | ChangesRequested.comment expects string, received int |
| Use out.comment without narrowing Feedback | Offending guard or reference | FailedCI has no comment. Select ChangesRequested first |
| Bind out on exhaustion | /nodes/2/exhausted/send | No effect ran. Use limit.attempted |
| Route exhausted fix back to test | /nodes/2/exhausted | Incompatible port. Even a conversion must pass the remaining-cycle check |

### Commit one transition at a time

Keep [the current separation](../internal/engine/state.go) between reading a pending invocation and committing its result. Add an invocation identity to the completion. A logical invocation is identified by workflow execution, scope path and step. The node ID and visit are trace attributes. An activity attempt number is never part of the logical identity.

```text
prepare(state) → pending invocation with frozen input and source bindings
complete(state, invocation ID, result) → next state and trace event, or error
```

On completion, verify the pending ID, validate the effect result, select a route, construct the destination input and check its type. Only then advance the step, visit count and continuation together. Failure leaves the previous state unchanged. An invalid output after a real external write requires reconciliation by effect ID. A type error must never cause an automatic second write.

On exhaustion there is no external command and no out. Preparation supplies an engine-owned value. For the third attempt after the review threshold is raised, the send defaults to this envelope.

```json
{
  "tag": "Exhausted",
  "data": {
    "node": "fix",
    "visits": 2,
    "maxVisits": 2,
    "attempted": {
      "tag": "ChangesRequested",
      "data": {"change": {"number": 2}, "comment": "Add a test"}
    }
  }
}
```

The expected port supplies the parameter Feedback. Reserve the tag Exhausted. A missing exhaustion route fails the workflow. Each handled exhaustion costs one transition and zero additional visits. Its consumer can branch on the count, attempted variant or other visible fields.

Extend the trace with the selected route, source invocation, resolved input and per-field source paths. For example, the second fix's change came from step 4 out, and its comment came from the literal at /nodes/1/routes/1/send/fields/comment. Preserve a chain of immediate sources rather than copying the complete lineage on every hop. The debugger can follow that chain back to the run input. Redact sensitive values before publication. Credentials never belong in the IR.

### External results and freshness

A type check can prove a field is a string. It cannot prove that a green check belongs to the current commit. For a real factory, capture repository, pull number, head SHA, check identity and pending invocation when arming a wait. A provider adapter must correlate an incoming delivery to that wait. Recheck the correlation in the workflow before consuming it.

| Event | Required behavior |
| --- | --- |
| Fix changes head A to B | Open a new wait for B. Leave the old evidence attached to A |
| Green result for A arrives late | Record it as stale. Keep waiting for B without spending a visit |
| The same delivery is repeated | Deduplicate by delivery identity. Advancing twice is forbidden |
| Two different deliveries report the same completed check | Only the first matching completion can consume a pending invocation |
| Worker restarts between B and its check | Replay restores the wait identity and B. Process the recorded completion once |
| Head changes after approval | The merge activity must enforce the expected head at the point of mutation. Re-evaluate if it no longer matches |

Keep these identities separate. An ingress delivery ID deduplicates transport. A pending invocation ID identifies a consumer. A commit SHA identifies the code under review. A fresh delivery can still contain a stale result. The current webhook handles issue openings only. This table specifies the next experiment.

## Storage and replay

| Store | Proposed responsibility |
| --- | --- |
| Temporal | Pinned source and language version, run input, decisions, activity results and pending commands |
| PostgreSQL | Queryable revisions and trace projection keyed by execution, scope, step and phase |
| RustFS | Immutable large payloads, addressed by content digest within an authorized namespace |
| NATS | Live notifications and agent output. Lost notifications must not change a decision |

An artifact reference carries an opaque object ID, content digest, byte length, media type and the type's schema identity. The declared type determines whether a port accepts a reference. Avoid automatic conversion based on size, which would change a port's type depending on its value.

A producer activity validates the payload, writes it under an immutable key, and returns a small reference. If it crashes after writing, a retry verifies and reuses identical bytes. Consumers check authorization, digest, length and schema before decoding inside an activity. Missing or corrupt content fails explicitly. CEL can inspect approved metadata. Reading bytes requires a declared activity. Never fetch object data or query the dashboard in the evaluator.

Keep references alive while a retained run can still resume or be inspected. Start with no garbage collection in the spike. Measure duplicated inline data, history size and orphan counts before choosing retention or payload limits. Reference storage alone cannot repair an oversized activity result already sent to Temporal.

Use a separate v2 dispatch path for new definitions. Existing v1 executions must replay under their original semantics. Pin the evaluator and expression environment with the workflow implementation. Before routing v2 traffic, replay recorded histories against candidate workers and compare commands, result tags, selected routes and invocation IDs. A graph revision alone cannot pin the meaning of the interpreter.

## Delivery plan and acceptance criteria

| Slice | Build | Evidence required before moving on |
| --- | --- | --- |
| 1. Pure evaluator | Named nested records, unions, exact integers, entry and route bindings, typed exhaustion, checked scalar guards | Execute the proposed fixture with supplied effect results in a Go test. Compare every step to the table. Invalid bindings must fail without starting Temporal |
| 2. Temporal and UI | Version dispatch, validated script results, provenance, editor diagnostics, matching example inputs | Restart at escalation. Reject a stale approval. Click a fix input and find the exact producer and field. Replay a v1 run unchanged |
| 3. Rich values | Enums, collections, optionals and explicit artifact references | Round-trip nested values through Go, browser and Starlark. Reject missing keys, unsafe integers, wrong tags, digest mismatches and access outside the run |
| 4. Real event correlation | Revision-bound waits, check delivery adapter and guarded merge simulation | Deliver old, duplicate and out-of-order results around a restart. Only the current head can reach the simulated merge |

For each slice, test that mutating the source JSON or an activity's returned map after validation cannot alter the plan or prior trace. Randomize declaration order while preserving route order and compare the scheduled commands. Include no-fix, CI-only, review-only, both-failures, exhausted and global-budget cases. Fuzz malformed bindings and cyclic declarations. Keep a failing fixture for every compiler diagnostic above.

**Recommended first implementation boundary.** Stop after slice 1 and review the trace against both examples. The decision to revisit then is whether explicit forwarding is too verbose in the research graph. If a value must cross many unrelated nodes, try a scoped, immutable binding with a definite-assignment check. Keep implicit latest-value reads out of the language.
