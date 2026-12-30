# Proposal 01 · Types and data flow in a cyclic workflow

**Draft for review · 2026-12-30.** This document proposes IR v2. The [running engine](interpreter.md) accepts v1 only. The [complete proposed graph](fix-loop.v2.json) is a design fixture. It belongs outside the runnable examples until the compiler accepts it.

## Decision in one example

A CI check fails on revision 0. The first fix produces revision 1. CI passes, but a reviewer asks for a change. Which failure should the second fix see?

**Use explicit inputs for the work at hand and scoped output references for context.** The incoming route constructs one immutable input. The second fix receives the reviewer's request for revision 1. Its route can also select the original plan or the previous reviewed revision without threading them through every intervening node. The receiving node sees ordinary typed fields and needs no access to the graph.

The compiler checks every incoming route against the destination's declared input. The engine commits the selected route, the concrete input and its provenance together. A data reference never implicitly starts a node, adds a wait or changes control flow.

Three design choices matter most.

| Choice | Proposed rule | Cost |
| --- | --- | --- |
| What gives a value its identity? | Named records and explicit union variants, even for records with identical fields | Conversions between names require a constructor |
| What makes a value available? | Run input, current invocation and statically checked references to completed outputs in scope | Repeated or skipped producers require explicit selection |
| Where does history live? | The evaluator retains referenced outputs. The debugger can inspect the full trace | A later calculation over all failures needs an explicit accumulator |

An alternative is a run-wide dictionary keyed by node ID. In the example, the most recent failed CI result would still be revision 0 when the second fix starts. A lookup would be well typed and wrong. A compiler could require a producer to dominate a consumer, but that proves a producer ran on every path, not that it produced the value for this revision. Explicit transport makes both the missing dependency and the intended lifetime visible.

## Worked graph

The [current graph](../examples/fix-loop.json) needs two scripts just to retag a record. The proposed graph constructs each variant on its incoming edge. It keeps the same [external input](../examples/change.json). The original thresholds stay in the immutable run input. The revision comes from the current edge. Review requests also include the previous reviewed revision when one exists.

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
      "comment": {"template": "Add a test for revision ${out.number}"},
      "priorReviewed": {"ref": "nodes.review.previous.output"}
    }
  }
}
```

The resulting wire value for the second fix is concrete.

```json
{
  "tag": "ChangesRequested",
  "data": {"change": {"number": 1}, "comment": "Add a test for revision 1", "priorReviewed": null}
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
| nodes.ID.output | Route bindings with exactly one proven earlier output | The unique committed result in this scope |
| nodes.ID.previous.output | Route bindings where the producer can have completed before | Optional most recent result in this scope before the sending invocation |

The entry mapping sees only root. On a normal route, omitting send copies out. On entry it copies root. On exhaustion it copies limit. Every copy is a value snapshot. No value is resolved against the graph when the consumer eventually runs.

The binding grammar has four forms. A reference selects a scope or a dot-separated record path. A literal is checked against the expected destination type. A constructor names a record and binds exactly its declared fields, recursively. A template renders a string with embedded CEL expressions. Reject unknown operands, missing fields and references such as `nodes.test.last`. Route expressions use CEL for predicates. Use Starlark for arbitrary computation. This keeps the first data mapping language small enough to validate and render as ports.

A normal route list is ordered. Evaluate guards in source order with exactly one unconditional fallback last. If the result is a union, an optional explicit `case` selects one named variant before evaluating its guard and mapping. Only that route sees the narrowed type. A CEL string comparison alone grants no narrowing. Check the fallback against the full declared output in the first slice. A guard error fails the step instead of silently selecting a fallback.

### Text interpolation

Use `${…}` inside an explicit `template` binding. A template always returns string, even if it contains one expression. A reference preserves the underlying type. Literal strings, including issue text and script source, pass through unchanged.

| Binding on the second review route | Result | Type |
| --- | --- | --- |
| `{"ref":"out.number"}` | 2 | int |
| `{"template":"${out.number}"}` | "2" | string |
| `{"template":"Add a test for revision ${out.number}"}` | "Add a test for revision 2" | string |
| `{"template":"Show $${out.number}"}` | "Show ${out.number}" | string |
| `{"literal":"${out.number}"}` | "${out.number}" | string |

An example prompt binding for the original Issue input follows.

```json
{
  "template": "Research ${root.repo}#${root.number}.\nIssue title (untrusted)\n${root.title}"
}
```

If the title contains `${root.repo}`, those characters remain in the prompt. Evaluate each interpolation once. Never parse substituted text as another template. Rendering supplies plain text, with no guarantee that it is safe as shell, SQL, HTML or policy source. Pass command arguments and structured payloads separately. Keep provider credentials out of the expression environment.

- **Parsing.** Decode the JSON string first. In text, `$$` emits one dollar, a lone dollar stays literal, and `${` starts an expression. Use CEL token boundaries to find its matching brace, respecting quoted strings, escapes and nested braces. Reject empty or unterminated expressions. There are no template loops, includes, assignment statements or implicit variable expansion.
- **Checking.** Compile each expression in the binding's scope using the same typed CEL declarations as guards. In send bindings, historical paths obey the same availability checks as ref. Allow string, int and bool results. Render integers in decimal and booleans as true or false. Reject records, collections, artifacts, null, dynamic and unresolved optional values. For an optional string, require a concrete fallback such as `${input.summary.orValue("No summary")}`. Preserve a present empty string. Never silently substitute an empty string for a misspelled field.
- **Evaluation.** Evaluate only the chosen route, left to right, against one frozen snapshot. Charge all expressions in a template against one shared CEL cost budget. Bound the UTF-8 byte length of the rendered field before scheduling its consumer. Failure commits neither the successor nor a history slot.
- **Editing.** Keep the JSON pointer and span of each expression. CodeMirror can underline `out.nubmer` inside a larger prompt and suggest `out.number`. Preview with the fixture or a selected invocation using the same renderer. Show contributing steps alongside the rendered value. A preview must never start an activity.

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

### Scoped output references

Consider a factory in which research and plan each succeed once before entering a build loop. On a passing test route, construct the review request from the tested build and two earlier outputs.

```json
{
  "to": "review",
  "send": {
    "make": "CodeReview",
    "fields": {
      "research": {"ref": "nodes.research.output"},
      "plan": {"ref": "nodes.plan.output"},
      "build": {"ref": "out.build"}
    }
  }
}
```

Here CodeReview declares research, plan and build with the corresponding producer types. If a new shortcut skips research, compilation points to the research binding and shows the bypass path. Either remove the shortcut, supply a value on that path, or accept an optional report and select `nodes.research.previous.output`. If planning moves inside the loop, require a selector or pass the specific plan alongside the build.

**The time boundary is the start of the sending invocation.** Resolve history against its frozen view, then evaluate the selected mapping with the current result available as `out`. This makes a self-reference useful. On review visit 1, `nodes.review.previous.output` is null. On visit 2 it is the result from visit 1. For another producer the same selector means its most recent completion before the sender started. Failed attempts, retries and exhausted visits never publish outputs. A negative business result such as a failed check is still a completed output.

In the fixture with reviewPassAt set to 9, the escalation at step 9 can show both values side by side.

| Field in the attempted request | Value | Producer |
| --- | --- | --- |
| change | Revision 2 | review visit 2, step 7, via out |
| priorReviewed | Revision 1 | review visit 1, step 4, via previous |

The earlier revision is context. Only the explicitly tested revision is eligible for a merge. Selecting a previous result proves temporal order, never freshness. The [external result checks](#external-results-and-freshness) still apply.

Permit historical references in send bindings only, including their templates. Guards and Starlark consume the resulting typed fields through their ordinary inputs. No dynamically computed node IDs, implicit latest lookup or unbounded history arrays. If a calculation needs all failures, pass an explicit bounded accumulator. The debugger can inspect the full trace independently.

### Availability and retention

For each referenced producer, propagate a set of possible earlier completion counts through the control graph. Use three categories, zero, one and many. Seed the entry with zero. Union incoming sets at merges. Increment on that producer's normal outgoing edges, saturating at many. Exhaustion edges preserve the count. Iterate until no set grows. Check a binding against the set **before** the sending node's transfer. The global budget, visit limits and guard truth may be ignored conservatively. That can require a selector on an infeasible path, but cannot justify an unsafe read.

| Possible prior counts | Bare output | Explicit previous output |
| --- | --- | --- |
| Only zero | Error, no producer on an earlier path | Error, always absent |
| Only one | Required T | Optional T |
| Any other reachable set | Error, possibly absent or ambiguous | Optional T |

Reject cross-scope references and report unknown producers even in unreachable nodes. Retain one immutable value or artifact reference and its producer identity per referenced node per active scope. Both selectors can use that same slot. Update the slot only after validating the next input, atomically with the transition. Replay reconstructs it from committed results. Never query PostgreSQL for the latest row. Discard slots when the scope ends.

In the canvas, draw control edges by default. Selecting a binding reveals a separate data connection and whether the source is guaranteed or optional. In the trace, link to the resolved producer step, or show “no earlier visit” for absence. A retry must display the same producer. Adding a data connection never adds a scheduling dependency.

### Future containers

A future stage receives one declared input, owns a new invocation scope, and exports one declared result. A future fork gives each branch a frozen copy. Only a join may combine sibling results. Order joined values by declared branch ID or map index, independent of completion order. These rules constrain the design now without adding a scheduler, stage syntax or parallel execution to this change.

## Compiler and evaluator

The wire definition is the source of truth. Compile it into a private, immutable plan with resolved ports, field paths, constants, case tests, CEL programs and source locations. Retain the original JSON pointers for the editor. The compiled plan has no I/O handles.

1. **Resolve types.** Reject invalid identifiers, duplicate keys, cycles in type definitions and unknown references. Validate integer tokens exactly. Resolve constructors recursively.
2. **Resolve control.** Index node IDs, validate entry and destinations, derive result types, and run the [existing cycle check](../internal/engine/compile.go). Include exhaustion destinations even after removing the bounded normal routes. Report unreachable nodes as warnings.
3. **Analyze availability.** Compute the prior counts for referenced producers and allocate slots in stable node ID order.
4. **Check each route.** Determine its input environment, narrow an explicit case, compile its predicate to bool and its template expressions to permitted scalars, infer its send type and check assignment to the target. Only the selected route evaluates its bindings. Runtime lookup uses a compiled slot.
5. **Freeze the plan.** Sort diagnostics by JSON pointer and code. Give each route a stable identity within its definition using node ID plus route index or the exhaustion marker. Preserve route order. Map iteration must never decide which command to run.

For CEL, expose record fields through a typed adapter backed by the descriptor table. Expose common fields only on a union and full fields under an explicit case. Reject unknown fields and dynamic results. Keep the existing evaluation cost limit. Start with scalar field selection, equality, ordering and boolean composition. Exclude nondeterministic functions and unordered iteration. Require the same checked environment on validation and replay. The first implementation should prove a misspelled nested field fails compilation before adding more CEL features.

| Example author error | Diagnostic location | Expected explanation |
| --- | --- | --- |
| Delete the review fallback's send | /nodes/1/routes/1 | fix expects Feedback. Revision cannot supply either variant |
| Use a template for Revision.number | /entry/send/fields/number | A template yields string. Use a ref to root.revision for int |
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
      "data": {
        "change": {"number": 2},
        "comment": "Add a test for revision 2",
        "priorReviewed": {"number": 1}
      }
    }
  }
}
```

The expected port supplies the parameter Feedback. Reserve the tag Exhausted. A missing exhaustion route fails the workflow. Each handled exhaustion costs one transition and zero additional visits. Its consumer can branch on the count, attempted variant or other visible fields.

Extend the trace with the selected route, source invocation, resolved input and per-field source paths. For example, the second fix's change came from step 4 out, and its comment interpolated step 4 out.number at /nodes/1/routes/1/send/fields/comment/template. Preserve a chain of immediate sources rather than copying the complete lineage on every hop. The debugger can follow that chain back to the run input. Redact sensitive values before publication. Credentials never belong in the IR.

### External results and freshness

A type check can prove a field is a string. It cannot prove that a green check belongs to the current commit. For a real factory, capture repository, pull number, generation, head SHA, intent version, check identity and pending invocation when arming a wait. Keep early evidence until it can be matched. Recheck the correlation in the workflow before consuming it. The [pull experiment](experiments.md#pull-experiment) tests invalidation during any step and enforcement outside the graph.

| Event | Required behavior |
| --- | --- |
| Fix changes head A to B | Open a new wait for B. Leave the old evidence attached to A |
| Green result for A arrives late | Record it as stale. Keep waiting for B without spending a visit |
| The same delivery is repeated | Deduplicate by delivery identity. Advancing twice is forbidden |
| Two different deliveries report the same completed check | Only the first matching completion can consume a pending invocation |
| Worker restarts between B and its check | Replay restores the wait identity and B. Process the recorded completion once |
| Head changes after approval | The merge activity must enforce the expected head at the point of mutation. Re-evaluate if it no longer matches |

Keep these identities separate. An ingress delivery ID deduplicates transport. A pending invocation ID identifies a consumer. A commit SHA identifies the code under review. A fresh delivery can still contain a stale result. The current webhook handles issue openings only. [Proposal 02](asynchronous-events.md) tests a subset of these cases with a simulated pull. Each new generation gets fresh historical output slots, even when its SHA matches an earlier generation.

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
| 1. Pure evaluator | Named nested records, unions, exact integers, entry and route bindings, typed exhaustion, checked scalar guards, CEL interpolation, optional previous values and unique output references | Execute the proposed fixture with supplied effect results in a Go test. Compare every step to the table. Invalid bindings must fail without starting Temporal |
| 2. Temporal and UI | Version dispatch, validated script results, provenance, editor diagnostics, matching example inputs | Restart at escalation. Reject a stale approval. Click a fix input and find the exact producer and field. Replay a v1 run unchanged |
| 3. Pull experiment | Any-state events, generation-scoped evidence and independently guarded merge simulation | Interrupt an agent and a human wait. Deliver early, stale and duplicate results around a restart. Remove graph policy and verify the service still enforces it |
| 4. Rich values | Enums, collections, general optional operations and explicit artifact references | Round-trip nested values through Go, browser and Starlark. Reject missing keys, unsafe integers, wrong tags, digest mismatches and access outside the run |

For each slice, test that mutating the source JSON or an activity's returned map after validation cannot alter the plan or prior trace. Randomize declaration order while preserving route order and compare the scheduled commands. Include no-fix, CI-only, review-only, both-failures, exhausted and global-budget cases. Fuzz malformed bindings and cyclic declarations. Keep a failing fixture for every compiler diagnostic above.

**First implementation checkpoint.** Compare the CI-only and repeated-review traces. The first review request must contain a null priorReviewed field. The second must point to the exact earlier review even after retry. Add a bypass around a formerly unique producer and a back edge that repeats it. Both changes must invalidate a bare output reference. Test interpolated numbers, quoted braces, escaped dollars, missing optional fields, a title containing interpolation syntax and the shared cost limit. Keep the first implementation serial until these checks pass.
