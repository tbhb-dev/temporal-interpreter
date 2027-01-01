# Supplemental verification for Open Workflow 1.1.0

The [released CTK matrix](matrix.md) scores upstream assertions alone. Everything below is separate. The first runner predates the mutation checks. Its results and the [gaps](requirements.md) remain visible. For new increments, state the rule, derive the smallest observable invariant, then choose an edit or schedule that could falsify it. A replay check and a destination check answer different questions.

## Rules and witnesses

| Rule or assumption | Expected independently of the runner | Falsifier and outcome |
| --- | --- | --- |
| [Task if](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L284) evaluates first on raw input | Given only enabled=false, output must equal the input. The host should show one skip, zero attempts and no binding. | Moving input.from before if produced expression 400 at /do/0/bind, title error: missing. TestRawGuard killed the mutation. |
| [Data flow](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl.md#L251-L277) transforms before operation | With enabled=true, only payload.key reaches the result. An expression-shaped key stays data. | Removing payload faults before the operation. The same removal on false must be harmless. |
| [Expression streams](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl.md#L386-L402) must be drained | Empty and one null both normalize to null. Two booleans preserve order. Any late error dominates the prefix. | Breaking after the first yield returned true for true followed by error. TestStreamOracle killed the mutation. |
| [Try and catch](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#try) with one **retry** under the schema reading | One 503 then success gives two calls with petId=1, one wrapper visit and two child visits. | Two 503s give a terminal 503. Counting the initial attempt against one would preclude the successful retry. The count interpretation remains open. |
| [Fork compete](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L754) returns one winner | A slow branch held past close cannot contribute the winning result. The rule says nothing here about undoing writes. | [One forced overlap](durability.md) had two destination commits. Other interleavings remain open. |
| Host event continuity and delivery, outside the DSL | With one buffered answer, an identical wait should consume that answer. One publish should leave one receipt if deduplicated. | Omitting the buffer required a new answer. Blind delivery wrote twice. These are fault controls, not CTK failures. |
| Host upgrade equivalence | Equal outward behavior requires equal fresh payloads, even if replay accepts both implementations. | TestProjectionDrift changed only the projection and preserved the recorded trace but changed the payload. |

[mutations.py](mutations.py) verifies baseline success then uses two temporary Go build overlays. It checks each failing test name and witness. Build failures or missing tests cannot count as kills. Only the two identified edits were executed as source mutations.

## Guard analysis

[The analyzer](guard_test.go) walks gojq v0.12.17 syntax trees. The optional host policy requires one boolean. The upstream stream mapping itself allows other results. The assumed input is an object with required boolean enabled and string state. A schema checker would have to establish this independently. A future optional field cannot simply be assumed present.

* Prove scalar types for the two fields, booleans, null and non-interpolated strings. Parentheses preserve the proof. Equality, inequality, and/or on singleton operands return one boolean. The read set is a conservative union, including possibly short-circuited operands.
* Empty contributes zero values. Comma adds known stream counts. Thus `empty, true` is valid. Bare `.state`, `empty`, `null` and `true,false` are provably invalid **as guards under this policy**.
* Unknown includes optional indexing, unrestricted iteration, undeclared fields, calls such as now, variables, late errors and inputs over 256 source bytes. Unknown has no dependency certificate. Even `true or .missing` stays unknown. Syntax errors are distinct. YAML points to the enclosing scalar at line 1 column 5 in `if: '${ .state }'`. No token spans through escaping or expansion were recovered.

The finite oracle constructs 4 × 4 operand pairs and four operators over both booleans and two state classes. It computes truth directly in Go, removes undeclared dependencies and compares 256 evaluations. The fuzz target generates only finite expressions from six atoms and up to five more operations. It checks inferred counts and types against raw gojq emissions and lets Go minimize failing byte strings. The five-second single-worker trial reported 6,000 executions and no failure to shrink. That count includes discarded inputs. Unknown expressions are excluded from that property. Neither test proves the general jq language sound.

## Differential and resource witnesses

[TestReference](streams_test.go) compares raw output before normalization using fixed inputs and local jq 1.8.2. Empty, null, two booleans, a value followed by an error and the sample predicate agreed. Both tools emitted true before reporting the late error. Two differences matter for portability.

| Filter | gojq v0.12.17 | Local jq 1.8.2 |
| --- | --- | --- |
| `9007199254740993 + 1` | 9007199254740994 | 9007199254740992 |
| `keys_unsorted` on state then enabled | undefined function | ["state","enabled"] |

The arithmetic witness uses a filter literal. Numbers decoded through another JSON library can lose precision earlier. These results characterize this binary pair only.

TestBudgets instruments a fixed generator with a test function. Four calls are allowed. The fifth faults even when the filter emits nothing. An output cap of three detects a fourth value. A single array of four digits occupies nine serialized bytes and exceeds eight only after construction. Collecting ten elements hits the work limit before yielding an array. These probes discard partial results. A prefix cannot stand in for successful evaluation.

The counter measures explicit ticks only. It cannot limit arbitrary VM instructions, builtins or intermediate allocation. A one millisecond context deadline on a finite million-element generator interrupted evaluation even without an output. One race-enabled run returned after 3.72 ms. Elapsed time is scheduling dependent. Keep wall-clock cancellation outside deterministic workflow decisions. A production limit would need a proved cost envelope including input size or an isolated execution boundary with a recorded result. No such general facility was added.

## Temporal comparison

[TestProjectionDrift](durability_test.go) runs a guard and emits `.state`, then projects the final result to true. Replay the original history as written and again substituting `.other` for the outgoing data. Both passed, including the serialized trace comparison. A fresh execution of each definition delivered **ok** then **different** to the local destination. Each fresh history scheduled one activity. All three replays together added zero writes. This is a controlled definition substitution on the same SDK, not a worker version rollout.

## Cost and reproduction

Three 300 ms benchmark samples on darwin/arm64, Go 1.27.3, GOMAXPROCS=2. Medians for `.enabled and (.state == "ok")` exclude editor transport, Temporal, I/O and schema construction.

| Path | ns/op | bytes/op | allocations/op |
| --- | ---: | ---: | ---: |
| Author parse, infer and sort dependencies | 3111 | 2624 | 21 |
| Runtime parse, compile, evaluate and normalize | 10955 | 7208 | 100 |
| Precompiled runtime iteration and singleton check | 1063 | 1096 | 9 |

The last path is a comparison only. The runner still compiles each expression. From this directory with the [local setup](README.md) and Python 3, run the following.

```sh
python3 mutations.py
go test -race -count=1 .
go test -run '^$' -fuzz '^FuzzGuardProof$' -fuzztime=5s -parallel=1 .
GOMAXPROCS=2 go test -run '^$' -bench Guard -benchmem -benchtime=300ms -count=3 .
OWS_LIVE=1 OWS_REFERENCE=1 OWS_SCHEMA=/tmp/ows-release/schema/workflow.yaml go test -race -count=1 -v .
```
