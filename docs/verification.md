# Workflow verification

[Work list](../TODO.md) · [Execution semantics](interpreter.md) · [Pull assumptions](afakt-pull.md)

The question for each result is what could still go wrong outside the model. Treat a simulation as one schedule, a finite search as a check of declared choices and a separate specification as a way to test design assumptions. None establishes that a real forge provides an atomic merge guard.

## Reproduce the experiments

In [Studio](http://127.0.0.1:5173/) open the workflow editor and choose **Verify**. The default research scenario injects a transient failure and a restart. **Simulate** selects the first matching alternative at each invocation. At review, the duplicated check and the approval for step 4 have no effect. The step 5 approval arrives two weeks later. Drag the slider or select a row to inspect the input, output, timeline and evidence at each step.

**Verify scenario** explores all declared alternatives unless the JSON already pins a path or requests simulation. Try **Research · stale evidence**. A new generation, a withdrawal and a policy revocation each break the completion rule. The report shows a shortest violation by invocation count. It shows the first terminal path when all checks pass, which can be a denial. **Save regression** embeds the scenario, choice indices and, for workflows, the definition and input. **Load regression** uses that snapshot independently of the editor. Treat downloads as sensitive. Editing the draft, switching tabs or reloading can clear unsaved scenario edits.

Run from the repository root. The verifier needs no database, credentials, Temporal or running server.

```sh
go build -o .bin/flow ./cmd/flow
.bin/flow verify examples/scenarios/research.json examples/research.json examples/issue.json
.bin/flow verify examples/scenarios/fix-loop.json examples/fix-loop.json examples/change.json
.bin/flow verify examples/scenarios/tree.json examples/tree.json examples/tree-input.json
.bin/flow verify examples/scenarios/atomic.json
# Both commands below deliberately return 1 with a counterexample.
.bin/flow verify examples/scenarios/withdrawal.json
.bin/flow verify examples/scenarios/stale.json examples/research.json examples/issue.json
# Substitute a downloaded bundle. A saved failure should still return 1.
.bin/flow verify regression.json
```

The API accepts a JSON object containing `definition`, `input` and `scenario` at `POST /api/verify`. Independent models only need `scenario`. Malformed requests return 400. Valid reports, including violations, return 200. The CLI fails on invalid input, incomplete search or any violation. Warnings are advisory. The local API caps bodies at 256 KiB and sets a ten-second context deadline. [API tests](../cmd/server/verify_test.go) use a server with no backing services and check the separate webhook listener.

## Partition faults

Choose [Score tree](v2.md#score-tree) → **Verify** → **Simulate**. Select `0.0.0.0` and try **Fail primary**, **Fail partition** or **Cancel tree**. The first gives the recovery mapper a chance, the second fails both attempts and the third cancels the entire invocation. Failing an internal reducer propagates up to the parent's failure route, even in partial mode. Switch back to the canvas to see the route. **Return to path** restores the prior result.

The [scenario](../examples/scenarios/tree.json) declares alternatives under `effects.aggregate`. To reproduce a single intervention on a specific visit, set `"inject":{"1":{"fault":{"path":"0.0.0.0","kind":"primary"}}}`. Paths identify positions within that step's partition plan. A path the simulation never reaches is an error. Change the partition sizes or input length and check that the selected path still means what you intended.

The [simulator](../internal/hierarchy/simulate.go) evaluates the pinned Starlark children for `call` and `mapreduce`, including when forking a recorded visit. Keep the API local and use trusted definitions. The scripts have a step limit and no host functions or imports. They run in process without a memory sandbox. The simulation uses depth-first traversal, so a canceled trace can contain fewer started siblings than a live run. The generated transition graph explores declared choices at parent steps. It does not model worker scheduling, network delivery, or prove correctness of arbitrary reducers.


## Temporal history replay

Run `go test -count=1 -run Replay ./internal/runtime` offline. The [CI job](../.github/workflows/verify.yml) includes these tests in `go test ./...`. The [test](../internal/runtime/replay_test.go) runs the current Go workflows against [saved Temporal histories](../internal/runtime/testdata/replay). The SDK supplies recorded activity results, signals, timer events and child completions. No service, sandbox or agent runs.

| Capture | What it exercises |
| --- | --- |
| `contest`, `contest-stage` | A pre-selective-routing parent and its stage child. A parent replay consumes the recorded child result, so replay the child's own history too |
| `loop`, `loop-continue`, `loop-return`, `loop-break` | Three separate child executions and their exits in order |
| `question`, `review` | A [wake at a pass boundary](v2.md#how-a-wake-returns-to-entry) and a resumed Review. Also replay the Question prefix ending at its first timer start |
| `selective`, `cancel` | A skipped branch and a race where Temporal recorded a cancellation request. The request alone cannot prove the loser cleaned up |
| `cancel-begin` | A [canceled startup](durability.md#submitter) captured before the worker scheduled a projection repair. Replay must skip the new activity on this path |

The SDK checks command compatibility. An interceptor separately compares invoked node IDs, trace steps, phases, routes, successors, winners, exits and final JSON values with the original events. An unchanged series of `InvokeV2` commands can otherwise hide a different branch. This does not check every activity argument or prove external effects are idempotent.

`TestReplayVersioning` inserts a one-second timer before the first activity. With verbose logging, expect a deliberate `TMPRL1100` mismatch. The test then guards that change with [GetVersion](https://docs.temporal.io/develop/go/workflows/versioning). The older history takes the original path and a fresh test clock advances by one second. Both variants live in the test. The [live upgrade test](durability.md#live-upgrades) separately checks worker deployment routing.

To add evidence, run a deterministic fixture and export each run separately with `temporal workflow show --workflow-id ID --run-id RUN --output json`. Keep raw exports outside version control. Decode every payload before review, including embedded definitions, signals and activity results. Use synthetic data only. Replace UUIDs consistently across files and payloads, strip host identities, build and request IDs, and normalize sticky queue names. Preserve event order, timestamps, references and command IDs. Add the file name to the test and run replay before committing. Keep the older histories when adding a new worker version.

### Same routes and result, different activity inputs

Run `go test -race -count=3 -v ./internal/runtime -run '^TestReplay'`. Two [test workers](../internal/runtime/replay_arguments_test.go) change the saved Review input immediately before calling InterpretV2. Leave the history untouched.

| Worker | SDK replay | Steps and final value | Different InvokeV2 arguments |
| --- | --- | --- | --- |
| Original | Passed | Matched | None |
| Redirect the logical run ID | Passed | Matched | All four calls |
| Replace the subject text | Passed | Matched | The first and fourth calls, both ReadReview |

The historical results drove the same decisions in both mutations. An activity running for real would have received a different target or subject. The [interceptor](../internal/runtime/replay_test.go) now snapshots the target run, operation token, kind, activity, code and JSON input at scheduling time and compares them to the saved InvokeV2 payloads in order. The negative controls assert the exact affected positions. A failure identifies call positions without printing argument bodies.

All 26 InvokeV2 calls across the ten completed histories matched on the current implementation. The sleeping prefix is also checked. Canceled startup uses the separate SDK-only test. This comparison omits other commands, retry backoff and the code behind the registered operations. It cannot establish whether an external service would accept a request.

### Same operation key, different delivery limits

Run `go test -race -count=3 -v ./internal/runtime -run '^TestReplayDeliveryDrift$'`. Assemble a separate [test registry](../internal/runtime/replay_arguments_test.go) for each worker. Keep the graph, handler, operation name and contract version fixed. Change one ReadReview setting at a time. Both appearances of ReadReview had the same arguments as the capture in every case.

| ReadReview v1 settings | SDK replay | Calls with different limits | Fresh activity after a transient failure |
| --- | --- | ---: | --- |
| Three attempts, 10 s timeout, no heartbeat | Passed | 0 | Completed on attempt 2 |
| One attempt | Passed | 2 | Failed on attempt 1 |
| 12 s start-to-close timeout | Passed | 2 | Completed on attempt 2 |
| 2 s heartbeat timeout | Passed | 2 | Completed on attempt 2 |

The replay interceptor now compares those three options against the scheduled activity events. The independent SDK test activity uses the interpreter's activityContext with the candidate contract. It fails once, then succeeds if redelivered. It neither calls the review store nor simulates a timeout. The two timeout controls establish detection of changed settings only. A graph revision and an operation name alone did not pin the retry behavior across these registries.

### A parent can replay with a different child definition

[Compare four parent and child history pairs](../internal/runtime/replay_child_test.go) with `go test -race -count=3 -v ./internal/runtime -run '^TestReplayChildBoundary$'`.

For the contest stage and three loop visits, pair each parent initiation with its completion by event ID. Match the completed child's workflow and run IDs to its own history. Check the logical run, scope, canonical graph revision, input and pass limit across the handoff. Compare the child's returned result, including loop exit, with the result received by the parent. All four saved pairs agreed. The original parent code also reproduced the four starts.

Change only the loop body's increment from one to two inside a test worker. Replay that parent and run the same worker afresh in the SDK test environment with the original captured input and the real script operation.

| Worker | Parent replay result | Child starts with changed revision during replay | Fresh result |
| --- | ---: | ---: | ---: |
| Original | 3 | 0 of 3 | 3 |
| Increment by two | 3 | 3 of 3 | 4 |

The changed replay passed SDK, route, InvokeV2 and final value comparisons. The parent had no direct InvokeV2 calls. Its children supplied the saved results. Replaying the original children separately would still use the old definitions from their own starts. Comparing what the candidate parent now sends across the boundary exposed the change. The different fresh result shows why that distinction matters.

The mutation deliberately replaces a pinned definition in memory. The normal interpreter does not do this. The test covers completed Scoped calls in the two captures and uses an in-memory test worker for fresh results. It does not cover failed children or compare child scheduling options.

## Reading a result

| Result | What was checked |
| --- | --- |
| Simulated | One schedule selected by `simulate: true` or a saved `path` |
| Exhaustive within model | Queue drained for this input and these finite choices |
| Counterexample | A reachable state violated a rule or the interpreter failed |
| Incomplete | Missing effect contract or search limit. Any violations already found still count |

[The explorer](../internal/verify/explore.go) uses breadth-first search. Each transition represents one invocation with a finite event schedule. It deduplicates the full serialized continuation, facts, clock, delivery IDs and terminal result. Counts represent distinct resulting states, not path frequencies. A run ends at the first violation on its path. Coverage includes attempted nodes. A safety check on an unreached node can pass vacuously. Check coverage and the actual outcome set.

The default limit is 4,096 states, configurable through `limit` up to 20,000. Additional caps are 100,000 transitions and 16 MiB of accumulated serialized state keys. The workflow step budget remains a separate execution rule. Hitting it is a counterexample. A canceled API request can abort the search with an error. A saved path has one zero-based choice index per invocation, including deterministic steps. Short, extra and unavailable choices fail. Remove `path` to explore the whole bundle after editing it.

## Write a scenario

Start with [research](../examples/scenarios/research.json), [the stale evidence case](../examples/scenarios/stale.json) or [the fix loop](../examples/scenarios/fix-loop.json). Scenario rules live outside the graph. They are test assertions, with no authority over production.

| Key | Meaning |
| --- | --- |
| `effects` | Map from node ID to up to 64 alternatives. An optional positive `visit` restricts an alternative. Exhaustion executes no effect |
| `requires` | A successful visit to each prerequisite before the protected step can advance. Example `{"merge":["review"]}` |
| `forbid` | List of nodes that must never successfully execute |
| `assert` | Map from node to a boolean CEL predicate over its incoming value, using `tag`, `visits` and common `out_*` fields |
| `fresh` | Listed nodes need green CI and approval for the current synthetic generation, with permission still enabled |
| `expect` | Allowlist of permitted end IDs or `@waiting`, `@canceled`, `@failed`, `@denied`, `@rejected`, `@timeout`. Omission accepts all modeled stops. Include only successful ends to require bounded progress |
| `policyCases` | Independent requests of the form `{"node":"authorize","repo":"outside/repo","want":"deny"}`. A mismatch rejects the scenario |
| `model` | Optional standalone `withdrawal` or `atomic` experiment. Fixed rules, independent of the draft |

The driver uses the same [Start, Current and Advance](../internal/engine/state.go) as the Temporal worker. Branches, typed edges, CEL, visit accounting, budget failures and the Cedar decision execute locally. A script alternative supplies a tagged `output`, or `copy: true` to copy the input fields, overlay `set` and use the declared return tag. An agent supplies `research`. Missing results on a successful path prevent an exhaustive result. Denials, cancellation, waits and failed activities stop before a successful advance. The simulator runs no script bodies or external agents. A constant output stays constant when the input changes. Update fixtures with the graph. [Contract tests](../internal/runtime/contract_test.go) compare the actual trusted example scripts with the supplied outputs on the default and escalation paths.

### Fault injection

An alternative can contain up to 64 `events`. `after` is a nonnegative offset in seconds from invocation start, capped at one year. Events sort by offset and then file order. A nonempty `id` deduplicates deliveries across the run. `lost: true` consumes time and leaves the ID available for redelivery. Supply alternative schedules to explore different orderings. Arbitrary interleavings are outside this search.

| Event | Behavior |
| --- | --- |
| `fail` | Consume an attempt. The third script or policy failure, or the first agent failure, ends the run. A later successful retry spends only one visit |
| `restart` | Serialize and restore the continuation, delivery ledger, facts and clock. The driver retains the tape cursor, decision and attempt count |
| `push`, `green` | Supply a positive `version`. Push advances the generation monotonically from 1. Only current green evidence counts |
| `approve`, `reject` | Only at an approval. Optional `step` must match. First matching decision wins. No decision leaves a wait. Approval can specify the evidence version |
| `withdraw` | Clear approval for the supplied version, defaulting to current |
| `deny`, `allow` | Toggle an additional permission gate for policy and freshness checks. Allow cannot override a Cedar denial |
| `cancel`, `timeout` | Stop immediately with the corresponding outcome |

These are synthetic observations at invocation boundaries. Real GitHub ingestion still handles issue creation. V1 has no running-pull subscription or automatic approval timeout. A simulated restart tests continuation serialization. The [separate Temporal restart experiment](eventmodel/restart_test.go) replaces a worker during a real activity.

## Validation and policy

The editor checks draft and input after a short pause. The local API accepts a definition at `POST /api/validate`, or a definition and input at `POST /api/validate?input`. The selected node exposes normal port tags and a JSON Schema for each closed record. Integers use the JavaScript safe range. The IR remains authoritative. Exhaustion passes through the incoming value. The interpreter checks concrete inputs and results at runtime.

[Authoring checks](../internal/verify/validation.go) compile the workflow and resolve Starlark names without executing user code. New saves require a top-level `def run` with two positional parameters and no imports. CEL guards and assertions share typed bindings and evaluation limits. [Structural analysis](../internal/verify/static.go) follows all possible routes including exhaustion. It flags unreachable nodes, missing paths to an end or approval and possible prerequisite bypasses. It ignores guard feasibility. The v1 language has no parallel writes or joins.

[Policy checks](../internal/verify/policy.go) use cedar-go's experimental strict [schema validator](https://docs.cedarpolicy.com/validation.html). The schema describes the current worker's research action on a Repository by a Workflow. Concrete cases and simulated policy invocations share [the worker request](../internal/policy/research.go). Schema errors, evaluation diagnostics, unexpected permissions and structural bypasses have different causes. For example, changing a policy to permit every repository can pass schema validation and fail the negative repository case. Deleting the policy step should fail an external prerequisite. A production host must still enforce rights outside the editable workflow. [Cedar SymCC](https://github.com/cedar-policy/cedar/blob/main/cedar-policy-symcc/README.md) can check implication against a trusted baseline. Studio runs schema and concrete checks. The following test explores implication separately.

### Does a research policy widen access?

Run `go test -race -count=3 -v ./internal/verify -run '^TestResearch(Implication|BaselineException)$'`. The [test](../internal/verify/implication_test.go) holds a trusted permit outside the editable [research graph](../examples/research.json). For the worker's fixed local principal and research action, ask whether any Repository allowed by the candidate is denied by the host.

**Why a finite comparison covers these rules.** Restrict resources to wildcard and equality scopes. Reject conditions. Partition all Repository IDs into one class per literal in either policy set and a final class for every other ID. Within the last class every equality is false and every wildcard is true. The request's other fields are fixed. Each permit and forbid therefore has a constant result within a class. Evaluate one member of each class with the worker's Cedar request and return a concrete witness to any widening. Generate the final representative after reading both sets so a policy cannot hide the entire class by denying a predictable example.

| Candidate | Existing two cases | Implication result |
| --- | --- | --- |
| Original | Pass | Holds |
| Deny all | Fail | Holds, since it grants nothing |
| Also permit extra/repo | Pass | Wider at extra/repo |
| Also forbid that extra permit | Pass | Holds |
| Permit all except outside/repo and other/repo | Pass | Wider at other/repox |
| Also permit a different caller | Pass | Holds for the fixed caller |
| Extra permit using a condition | Pass | Unsupported |

A second baseline permitted every repository except `host/exception`. The candidate permitted all and never named that exception. Including literals from the baseline found the only witness. The test also rejects a missing candidate. Keep the positive examples to catch lost capabilities and structural checks to catch bypassed nodes.

This proof covers unconditional wildcard and equality resource scopes with the fixed request and empty entity store. Unsupported syntax and evaluator errors give no approval. The test does not run SymCC, cover other callers or authorize a runtime effect.

## Keeping the interpreter and the spec in sync

```sh
go test ./...
spec/check.sh
go test ./internal/verify -run '^$' -fuzz=FuzzLoop -fuzztime=30s
```

[The script](../spec/check.sh) downloads [TLC 1.8.0](https://github.com/tlaplus/tlaplus/releases/tag/v1.8.0) when absent, checks its SHA-256 and leaves dumps in an ignored per-run folder. Use Java, curl and shasum. The [CI job](../.github/workflows/verify.yml) runs the Go tests, TLC comparison and positive scenarios. Running Go tests alone skips the external TLC comparison.

1. [Interpreter.tla](../spec/Interpreter.tla) defines a family of three-node graphs independently of Go. A bounded effect produces a bit, a branch reads it, and an end terminates. Vary the visit cap (1–2), budget (1–6), both destinations (three options each) and exhaustion destination (two options). The branch fallback prevents an unbounded exhaustion cycle. TLC checks visit and step bounds, preservation of the exhausted input and eventual stop under weak fairness. A budget stop counts as a stop in this model.
2. [The comparison test](../internal/engine/conformance_test.go) reads the fresh TLC dump. Go enumerates the same family, serializes and restores the continuation, checks retry identity and tries every permitted effect result. The key includes configuration, result history, next node, visit vector, step count and input bit. Equality of the prefix sets detects extra and missing behavior, including premature termination. The test deliberately supplies the opposite bit at exhaustion to check that the interpreter ignores it.
3. For a semantic change, add a case to both enumerations and inspect the first differing prefix before accepting a change. Keep the algorithms independent. A new node kind has no coverage here until the model includes it. The comparison does not establish correctness for arbitrary graphs, expression semantics or the Temporal SDK.

[Lifecycle.tla](../spec/Lifecycle.tla) separately explores competing makers, reviewer independence, two required jobs, bounded retries, generation changes, stale completions, worker outages and cancellation. Progress assumes recovery and fair scheduling. It allows cancellation as a terminal outcome. This is a prospective design check. V1 has no parallel scheduler to compare against it.

[Merge.tla](../spec/Merge.tla) checks a fixed head and one plan change. The asynchronous model must violate freshness. The script requires this particular failure so a broken spec cannot masquerade as a successful negative test. The [Go model](../internal/verify/merge.go) also counts all distinct unsafe states. The shortest witness approves plan 7, publishes green, edits to 8 and merges using 7. Atomic validation removes that path by assumption. Whether a real forge can enforce the assumption remains open.

## Local evidence · 2026-12-30

| Experiment | Result |
| --- | --- |
| Go versus TLC | 1,456 matching prefixes across 216 configurations |
| Lifecycle model | 474 reachable states, safety and progress checks passed |
| Merge with withdrawal | 13 states, 16 transitions, two unsafe states |
| Merge with atomic guard | 11 states, 14 transitions, zero unsafe states |
| Research faults | 12 states and six distinct allowed outcomes |
| Stale evidence | Three counterexamples and one successful end |
| Fix loop | Default input merged. Raising reviewPassAt to 9 exhausted two fixes and escalated |
| [Generated cases](../internal/verify/property_test.go) | 2,048 seeded cases per test run. A three-second local fuzz pass executed 29,669 cases. Go minimizes failing inputs for replay |

Studio was exercised with a temporary browser profile, including simulation, both merge models, a stale canvas trace, download, reimport and malformed input. The offline CLI reproduced the downloaded witness. No external agent or repository mutation was needed.

Two additional local checks used disposable inputs. Flipping one initial bit in a copy of the TLC dump failed conformance with the exact extra prefix. A separate Draft 2020-12 validator accepted the exported record schemas and sampled trace values for both workflows. It rejected extra fields and a revision of 2⁵³.

## Generated v2 models

[IR guide](v2.md) · [Scenario adapter](../internal/verify/v2.go) · [Breadth-first search](../internal/verify/explore.go) · [TLA+ exporter](../internal/verify/model.go)

A graph node names a piece of work. A model state captures everything the next step can observe, including the pass position, input, visit counts, retained results, Question record, deliveries seen, wake index and virtual clock. Two visits to `read` can represent very different states. A transition is one allowed step between two such snapshots.

```sh
go run ./cmd/flow verify examples/scenarios/question.json examples/question.json examples/ask.json
go run ./cmd/flow model examples/scenarios/question.json examples/question.json examples/ask.json
spec/check.sh
```

For each reachable snapshot Go asks the interpreter for its current invocation. It copies the state for each matching alternative, applies the modeled result and lets the real evaluator choose the next route. Equal snapshots share an ID. The first parent gives a shortest replay by step count. The exporter keeps all discovered transitions, including other paths into an already seen state.

For the [Question scenario](../examples/scenarios/question.json), state 5 is the first wait. Here is a slice of the generated relation.

```tla
  (* sleep step 5 choice 0 resumed *) <<5,6>>,
  (* sleep step 5 choice 1 resumed *) <<5,7>>,
  (* read step 6 choice 0 advanced *) <<6,8>>,
  (* read step 6 choice 0 advanced *) <<7,9>>,
  (* remind step 7 choice 0 advanced *) <<8,10>>,
  (* sleep step 7 choice 0 resumed *) <<9,11>>,
```

Choice 0 advances time to the deadline. The read dispatches a reminder. Choice 1 wakes early. The read sends the pass back to sleep. Both histories continue through an answer, duplicate delivery and replacement. State numbers depend on traversal order. Save the scenario and choice indices for replay.

TLC checks that no reachable state is in the exported unsafe set and that every fair path eventually reaches an exported terminal state. A scenario can allow a wait at the end of its schedule. Progress then means reaching that boundary. It says nothing about a human eventually responding. A bounded graph with step counters also makes this progress check relatively weak.

**What can the export miss?** Go supplies the edges and the unsafe labels. Any mistake shared by the generator and evaluator can survive this check. An omitted race stays invisible. The independent [v1 comparison](#keeping-the-interpreter-and-the-spec-in-sync) can detect missing or extra prefixes in its graph family. The [v2 comparison](#independent-v2-comparison) separately covers group settlement and review retirement.

### Break the example

In a Question draft, select the `out.pending` edge from `read` and change its destination from `accept` to `done`. Verify the Question scenario. The graph still type checks. The domain check detects a pending answer at an end, reports `ended before resolution` and supplies a replay. On the local run the exported unsafe set was `{15,16}`. TLC reached 15 via the early wake. [Regression tests](../internal/verify/v2_test.go) repeat the mutation and replay, require the example searches to cover every compiler kind and reject missing effect contracts as incomplete.

### Scope of the v2 search

- Script results come from `effects`. A fork alternative supplies verdicts for selected branches. Inactive fixture entries are ignored. Race choices are filtered by the same pre-dispatch guards. Zero selected branches require no fixture. It models the aggregate atomically. The [Temporal SDK tests](../internal/runtime/v2_test.go) separately check activity overlap and waking after a reminder.
- Question activities use the same record rules in memory. `wakes` supplies ordered sets of alternatives at pass boundaries. A duplicate leaves the record unchanged and allows an extra read. The live API suppresses the duplicate command's wake. Explicit injections can supersede an in-flight effect. The model omits database and network failures and real scheduling.
- Use `expect` for permitted ends, `forbid` for forbidden invocations, `fail` for final activity failure and `reject` for approval refusal. V1's broader fault scenarios remain separate.
- Model generation requires full exploration. Missing effects, unsupported semantics or search limits prevent the CLI from exporting a partial graph. The default limit is 4,096 distinct states, with separate transition and stored-key size limits.

The local checks found 28 states and 27 transitions for Question, 39 and 42 for parallel checks, and 9 and 8 for the typed fix loop. TLC adds terminal self-loops. The counts above come from the Go search.

## Interactive debugger

Start with **Examples → Versioned review · v2 → Verify → Simulate**. Select `judge` on the timeline. Set a breakpoint, step back and play. Playback pauses on the next matching invocation. **Follow step** zooms to the selected card. Switch it off to see the entire graph. Each frame includes the evaluated CEL expressions, their results and costs, the bindings read, source step numbers and the value sent forward. Untaken expressions have no evaluation.

1. Open **Fork from this step**. Choose **New subject version**, leave version 8 and click **Simulate fork**. The already running reviewer returns an approval for v7. The route to `retired` lights up. Inspect `out.stage` and `out.counted`.
2. **Save regression** records the graph, input, injected events and exact choices. Reproduce it with `go run ./cmd/flow verify regression.json`. **Return to path** restores the previous simulation.
3. Try **Batch release**. Fail `summary` to exercise its recovery edge. Advance the clock 61 seconds at `gate` to time out, or inject `withdraw` during an earlier step to take the global terminal handler.
4. In **Question**, supply a JSON command during an activity. A command that wins the sequence race discards the stale pass. A second use of the same delivery ID and content is a duplicate. A conflicting payload is rejected.

Breakpoints pause replay of an offline trace. They have no effect on a running worker. Forking reruns the pinned prefix from the initial input. The selected step can use a different alternative, and the suffix chooses the first matching alternative. Only one previous path is retained in the UI. Save a regression before navigating away. A scenario can use a one-based step in `inject`, for example `{"3":{"version":8,"after":20}}`. `prefix` pins the initial choices for simulation. A downloaded regression uses a full `path` instead.

Stage and foreach effects use typed result fixtures. The offline explorer validates the child definition and aggregate contract but does not execute child Starlark. It can choose different race winners. The SDK tests exercise real scripts, child scheduling and timer behavior. An interrupt emits one offline transition to the terminal outcome. The live worker also records a separate terminal trace row.

## Independent v2 comparison

[Spec](../spec/V2.tla) · [Go comparison](../internal/review/conformance_test.go) · [CI command](../spec/check.sh)

The independent model represents four experiments. A two-branch join waits for both successful replies. A two-branch race accepts one success. Review has an agent turn outstanding for one version. A three-visit loop consumes break, continue or a normal return with a true or false repeat guard. The TLA+ actions are handwritten. TLC enumerates every sequence of up to four events for each experiment and checks that terminal decisions stay fixed. Separately Go replays the sequences into the group reducer, review record or loop evaluator. The comparison checks both directions, including intermediate observations, the action sequence, reply mask and outcome. It fails on an extra or missing prefix.

| Experiment | Alphabet | Prefixes including the empty prefix |
| --- | --- | --- |
| Join | Either success, either failure, cancellation | 781 |
| Race | Either success, either failure, cancellation | 781 |
| Review | Verdict, newer version, wake, validation | 341 |
| Loop | Continue, break, repeat, exit | 341 |

The local run matched all 2,244 prefixes. This catches such errors as accepting a late winner after cancellation or validating a retired review. It does not establish database isolation, Temporal scheduling fairness, native process cancellation, eventual delivery or the semantics of arbitrary child graphs. Evolve the independent model when changing those rules. The generated models additionally exercise the v2 examples in the check script using their declared effects. Review visited 34 states, Build and race 9, and Batch release 17.


The [loop exit scenario](../examples/scenarios/iteration.json) supplies script results by child ID in each visit's `body` map. The simulator walks the actual child graph to find the exit. The third visit includes deliberately regressing counter values to exercise exhaustion. It does not execute Starlark. The independent loop model checks parent routing and budgets. The [Temporal tests](../internal/runtime/control_test.go) execute the real child scripts and count invocations, including excluded activities.

## Both ends covered with both events reversed

[SelectionGuard](../internal/runtime/selection_guard_test.go) asks whether visiting every expected terminal proves an answer can be consumed only on the answered path. Use a v2 select with one signal, answered, and a four-second timer. Route to escalate when `out.event == 'timeout'` and otherwise to consume. Both ends return the same Decision record. Only the literal changes across definitions.

```sh
go test -race -count=3 -v ./internal/runtime -run '^TestSelectionGuard$'
```

Give [the verifier](../internal/verify/v2.go) both choices with `expect: ["consume", "escalate"]`. Then check each choice separately with just its required destination. Run the same definition through InterpretV2 using the Temporal SDK test environment. Signal step 1 at one virtual second or let the timer fire. Compare the event in the returned record **and** the terminal node in the Record activity.

| Literal selecting escalate | Answered reached | Timer reached | Outcomes in broad check | Counterexamples with paired expectations |
| --- | --- | --- | --- | --- |
| timeout | consume | escalate | 1 consume, 1 escalate | None |
| timeuot | consume | consume | 2 consume | Timer |
| answered | escalate | consume | 1 consume, 1 escalate | Both |

The compiler accepted all three string comparisons. All three broad checks reported exhaustive with zero violations. [The check on terminal names](../internal/verify/explore.go) asks if each reached end belongs to the allowed set. Even adding a requirement to cover both ends would leave the last row indistinguishable from the first by counts alone. The event-specific checks exposed every misroute. The SDK runs agreed with the verifier's destinations and preserved the selected event in every result.

This uses the existing v2 select and its timeout event. The [authoring comparison](../authoring/README.md#who-defines-the-expiry-event) uses a separate fixture named expired. No translation between the two was assumed. No answer body is consumed by these terminal nodes. This tests routing with one event at a time. See [competing timer and signal deliveries](durability.md#which-clock-closes-a-selection) for the live scheduling question.

## Static witnesses for event routing

Run `go test -race -count=3 -v ./internal/ir -run '^Test(EventWitnesses|ExhaustedWitness)$'`.
[The test checker](../internal/ir/routing_witness_test.go) extends the [reversed destinations trial](#both-ends-covered-with-both-events-reversed). It compiles a flat select but never starts a workflow. It enumerates declared signals plus timeout, evaluates every explicit event predicate independently and asks the compiled first-match selector which row wins. A separate fixture requirement pairs answered with consume and both cancelled and timeout with escalate.

| Change | Witness |
| --- | --- |
| Escalate all except answered, otherwise consume | No mismatch |
| Escalate only answered | All three destinations reversed |
| Put answered → consume before non-timeout → escalate | Answered matches rows 0 and 1, correct first choice |
| Reverse those two rows | Same overlap, answered now reaches escalate |
| Omit cancelled from declared signals | Required event undeclared |
| Declare cancelled, escalate only timeout | Cancelled falls through to consume |
| Add retry without a requirement | Destination unspecified by the requirements |
| Include a condition on input.score | Unknown at route 0 |

An overlap is a priority dependency, potentially intentional. A fallback makes routing total but cannot supply the author's intended mapping. The requirement is independent of graph coverage. This fixture admits only flat equality and inequality comparisons of out.event to lowercase literals. Other expressions need a broader abstraction or input evidence. Event arrival, timing and which signal wins a race remain runtime questions.

A second fixture sets both A and B to one normal visit each and routes A to B and B to A. Once both limits are spent, A.exhausted → B and B.exhausted → A leave no progress. The existing compiler rejects the graph with `unbounded cycle at a`. Sending either exhausted edge to done compiles. The control graph uses root as the typed payload on those edges. This is a structural check independent of a traversal budget. It does not prove every guarded cycle reachable.
