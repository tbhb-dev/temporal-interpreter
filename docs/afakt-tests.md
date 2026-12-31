# A candidate conformance suite for afakt

The experiments here can supply test cases before afakt has an engine. A case becomes a conformance test once afakt chooses the behavior it promises. Until then, keep the measured result and competing interpretations visible. This is a proposal from the spike.

## What to carry over

| Piece | Example in the spike | Candidate home in afakt |
| --- | --- | --- |
| Simulator and its own protocol tests | [GitHub](../simhub/README.md) separates repository state, API reads and delivery order. [Model APIs](../simllm/README.md) script provider streams, tool calls and failures. | Independent packages under `test/sim/`. Give each its own fixtures and tests. |
| Scenario and expected observations | [Late CI result](simulators.md#what-the-pull-owner-did), [interrupted verdict](simulators.md#which-call-wrote-the-verdict), [lost wake](durability.md#recovering-a-verdict-after-a-lost-wake) | Put each case beside the test for the guarantee it checks. Keep minimized inputs with it. |
| Fault schedules and shrinking | [faultlab](../faultlab/README.md) exports independently. [The Temporal adapter](../cmd/server/campaign_test.go) owns worker exits and observes retries. | Carry the standalone module into tests. Bind the adapter to afakt's own activities. |
| Application setup and fault injection | [Disposable database and Temporal queue](../cmd/server/operations_test.go), [process exit at a submission boundary](../cmd/server/starts_test.go) | afakt integration tests under `test/integration/`. Bind to afakt's actual hosts and storage. |
| Interpreter semantics | [Go and TLC comparisons](verification.md), [Temporal replay](verification.md#temporal-history-replay) | Keep comparisons close to the interpreter. Capture histories from afakt for its compatibility suite. |

The directory names follow the current checkout's singular `test/` convention. Only the separation matters here. Both simulator directories passed `GOWORK=off GOPROXY=off GOTOOLCHAIN=local go test -race -count=1 ./...` when exported individually from this repository. The root module consumes them through local replacements. Neither simulator imports the interpreter. Preserve that dependency direction even if the build changes.

## Example case to port first

**Can Pull recover a committed verdict without a notification?** [Executable case](../cmd/server/verdict_wake_test.go) · [Reproduction and observations](durability.md#recovering-a-verdict-after-a-lost-wake)

1. Start with a current, eligible request and one finished reviewer. Run once for approval and once for changes requested.
2. After the verdict commits, omit its wake. Stop the owner. Let two scans find the same work, then stop their replacement before its first read.
3. Hold one more scan result. Let another scan finish the work, losing the first reply after the decision commits. Deliver the held result after completion.
4. Check durable decisions by request ID and count launches at the reviewer boundary. Expect one launch, one matching decision, zero decisions of the other kind and no pending verdict. Require eventual consumption as well as absence of duplicates. A system that drops every wake could pass a duplicate check alone.
5. Record execution IDs separately. This spike observed another execution after the delayed submission. An implementation that suppresses the extra run can still satisfy the proposed guarantee.

The test controls the order through observable events such as commit, start acceptance and completion. An afakt version can replace the tables, graph, scheduler and test hooks. Preserve those ordering points and the observations. This particular test needs neither simulator. Add a model API when the question becomes whether a real harness issued another provider request.

## A negative control for the suite

[One completion, two reviews](fault-campaign.md) gives the suite a known failure. Lose the result after a successful review POST. A blind retry must violate the single-review rule even though the workflow completes once. Reuse the same schedule with reconciliation and compare the simulator's stored reviews. The fixture assumes one writer and fresh reads.

## How to add evidence

For each case, record the design question, starting records, ordered faults, expected and actual observations, revision, exact reproduction command and limits. Save the smallest replayable input alongside a failing test. A random seed alone can change meaning when a generator changes. Keep provider requests, harness turns, workflow runs and durable domain decisions as distinct counts.

Run deterministic checks first. Put service-backed recovery tests in a separate job. Put real harnesses against simulated providers in a job that pins the harness versions and checks isolation. A simulator returning a scripted failure only proves the setup worked. Verify the consumer's response independently from its records and the simulator's call log.

The first three useful cases span different boundaries. The lost wake checks ownership, stale green CI checks which version can authorize work, and the interrupted verdict checks what evidence a harness completion can support. These can start as ordinary tests. Revisit a shared scenario format when multiple implementations need to execute the same cases.
