# Exercising the real clients offline

Use [simhub](../simhub/README.md) for GitHub and [simllm](../simllm/README.md) for the model APIs. Each directory is a self-contained Go module with no external package dependencies. The interpreter's tests import them through local replacements. Either directory can be copied out alone. The production worker and server still use their existing endpoints. Starting a simulator does not redirect a live run.

From the repository root, run each command in a separate terminal.

```sh
(cd simhub && go run ./cmd/simhub)
(cd simllm && go run ./cmd/simllm)
```

Use the [GitHub timeline](http://127.0.0.1:9393/) to inspect deliveries and the [model call ledger](http://127.0.0.1:9394/_sim/calls) to see which scripted turns were consumed. The integration tests below start fresh ephemeral servers. They do not consume either interactive session.

## What the pull owner did

With the [local Compose services](../README.md) up, run the [pull integration test](../cmd/server/simhub_test.go).

```sh
DURABILITY_INTEGRATION=1 go test -count=1 -race -v -run '^TestSimHubPull$' ./cmd/server
```

The test sends signed HTTP deliveries to the webhook receiver and points the Go GitHub client at a simulated repo. It uses the real lookup, NATS subscription, PostgreSQL inbox, Temporal workflow and repair reservation in an isolated schema and queue. The repair is a fixture. No GitHub App credentials, public tunnel or model calls are needed.

1. Open PR #7 at A and fail the first REST lookup with a 503. Assert a pending retry. Bring its deadline forward in SQL to avoid sleeping for the backoff.
2. Hold a green job for A for five virtual seconds. Move to B without delivering its push. Deliver B's failed job twice and release A's success.
3. Check for one repeat, exactly one prepared repair on generation two at B, and `archiveStale` for A. Close the PR and wait for the owner to finish.

That sequence passed under the race detector. It exercises a lost push with a fresh lookup. The browser scenario also freezes reads. A consumer cannot infer B from an API still returning A and a webhook that never arrived. A write precondition or an authoritative reconciliation is essential there.

The browser's seed search found a stale success at seed 5 and reduced 16 steps to four. Opening a pull, delaying a green check, pushing another head and advancing time suffice. That search runs a small example observer. It does not run Temporal. For the interpreter's generation fence across A → B → A, keep running [TestPullRollover](../cmd/server/pull_rollover_test.go) independently.

## What the clients did

On a Mac with the three CLIs, Node and sandbox-exec installed, install the pinned ACP adapters once. Then run the [provider integration test](../internal/runtime/simllm_darwin_test.go).

```sh
pnpm --dir agents install --frozen-lockfile
SIMLLM_INTEGRATION=1 go test -count=1 -race -v -run '^TestSimulatedProvider$' ./internal/runtime
```

Each case creates a new temporary home, work directory and provider. The child process gets explicit fixture credentials and a sandbox that permits outbound TCP only to that provider. ACP uses the worker's stdio client. The prompt asks for “pineapple” and the API sends `MODEL_` and `SIM_37_OK`. The test requires the exact joined marker and a recorded provider call. No provider credits are involved.

| Client | Headless | ACP | API |
| --- | --- | --- | --- |
| Codex CLI 0.180.0 | Passed | codex-acp 2.18.0 passed | Responses |
| Claude Code 2.1.358 | Passed | claude-agent-acp 0.120.1 passed | Messages |
| agy 1.6.6 | Passed | Native ACP passed | Gemini |

All six streamed text cases passed repeatedly, including under the race detector. A few details mattered in practice.

* Without a local model catalog, Codex ACP could mix a fallback warning into structured output. The test uses the same synthetic catalog shipped in the [configuration example](../simllm/examples/models.json).
* Claude and agy ACP made background requests. A single global response queue can hand the review verdict to an auxiliary request. Match specific inputs or models before a repeating fallback. [The retry example](../simllm/examples/retry.json) tests this separation.
* agy needed explicit Gemini provider selection in its disposable settings. Closing adapter stdin alone could leave a Claude subprocess running. The test cancels the process group.

## Tool calls and interrupted reviews

**A valid JSON approval can arrive without the provider completing its response.** We reproduced this with the real agy ACP client against a local Gemini endpoint. The installed harness reported `end_turn` and the worker's [verdict decoder](../internal/runtime/review.go) accepted the object. This was a simulated vote. No real change was approved or published.

On the same Mac, use the setup above and run the [24 cases](../internal/runtime/simllm_darwin_test.go) twice. Each client gets the two text controls above, three headless tool cases and three ACP review cases.

```sh
SIMLLM_INTEGRATION=1 go test -race -count=2 -v ./internal/runtime \
  -run '^Test(SimulatedProvider|GeminiCompletion|SimulatedRepair)$'
```

The [wire tests](../simllm/server_test.go) distinguish two failures after HTTP 200. Both send text and omit the terminal event. `truncate` ends the HTTP body normally. `abort-stream` flushes the prefix and breaks the connection. Always check the body read error as well as the HTTP status.

### Tool experiment

A temporary [stdio MCP server](../internal/runtime/testdata/receipt.mjs) appends a line to a scratch ledger on each invocation. The simulator requests the receipt once, then requires the returned value in the tool-result envelope. We cut the *next* response. Across all nine tool cases, the ledger had exactly one entry per case, even when the provider saw the tool result twice. This says nothing about a crash during tool execution or restarting the entire turn.

| Client | Tool name seen by the model | Clean early EOF | Broken connection |
| --- | --- | --- | --- |
| Codex | `receipt` in namespace `mcp__probe` | Retried, returned final text | Retried, returned final text |
| Claude | `mcp__probe__receipt` | Retried, returned final text | Retried, returned final text |
| agy | `call_mcp_tool` with server and tool arguments | Returned the prefix, exit zero | Retried, sometimes exposed the prefix before the final text |

Codex gets one stream retry and zero request retries in this test. agy gets only `mcp(probe/receipt)` in its temporary permission list. Claude has no built-in tools enabled. None of this changes the production sandbox.

### Review experiment

The interrupted attempt emits an entire `approve` object. If the harness retries, it gets a different `changes` object. The healthy control emits only the latter. Each attempt can look locally valid. We check the actual ACP output and the worker's strict JSON decoder.

| ACP client | Clean early EOF | Broken connection |
| --- | --- | --- |
| Codex | Observed both objects together, rejected | Observed both objects together, rejected |
| Claude | Returned the retry, requested changes | Returned the retry, requested changes |
| agy | **Accepted the early approval** | Observed both objects together, rejected |

The timing of a transport abort can affect which prefix escapes. The tests allow a clean final verdict or a rejected mixed response on retry. They never salvage the last object from a mixed stream. The agy clean EOF case explicitly characterizes the current bug so an upgrade prompts rechecking it.

A [test-only observer](../internal/runtime/gemini_receipt_test.go) reads the outgoing foreground Gemini SSE stream independently of the fault script. For this isolated review, require exactly one completed answer with `finishReason: STOP` and text matching the trimmed ACP verdict. This rejected the early approval and mixed output and confirmed the clean control. The observer handles the simulator's single-candidate text subset. The live worker has no equivalent provider evidence. A production design would need to bind completion to the correct launch, turn, subject and response attempt without confusing auxiliary calls for reviews.

Two false leads mattered. The agy background model also received the review prompt. Cutting that call left the foreground request healthy. The fixture pins the foreground model to `gemini-4-neon`. Claude sent a summary request containing the case ID. Matching just the ID exhausted the rule and caused repeated 409s until the test deadline. Matching the beginning of the actual review message isolated the right request.

### What afakt's workload output can prove

[The agy regression](../internal/runtime/simllm_darwin_test.go) tests the headless input and output formats used in afakt checkout `28e39b25c0`. It uses the spike's isolated Mac sandbox, local Gemini endpoint, plan mode and `--no-server`. It does not run afakt, a VM or a real review. Run it with agy 1.6.6 and Node on the Mac.

```sh
SIMLLM_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestAgyStreamJSONCompletion$'
```

Each pair sends the **same approval text** through the real agy binary. The control ends with Gemini `STOP`. The other stream ends cleanly after the text, without a finish reason. Both exit successfully. The last `result` events have identical `SUCCESS` status and response text, including a trailing newline. The observer removes that newline for comparison and confirms only the control. Both satisfy the success predicate in `internal/app/agent/output.go` at the checkout above.

Read these draft pages under afakt's `docs/src/content/docs/knowledge/engineering/architecture/`. They address different failure modes.

| Source | What the design establishes |
| --- | --- |
| `workloads/launchers.md` and `agents/spec/rendering.md` | Whether the stored harness stream is complete enough to extract an answer. Even a complete copy can faithfully capture the misleading success above. |
| `workloads/input-output.md` | The server collects a numbered output for each turn, clears the prior result markers before the next turn and distinguishes output status from process exit. Require a schema and fresh `results.json` for a draft. Older files may persist. |
| `agents/tasks-and-conversations.md` and `agents/execution.md` | A launch can span messages. Wait for the output attached to the intended message. The agent's answer and its structured output are separate. |
| `work-management/workflows/review/activities.md` | `CheckVerdict` validates a draft. `StoreVerdict` rechecks currency when accepting it. An outdated review can remain in history without counting. |

**Proposed experiment.** Keep gateway evidence outside the guest's output. Bind a receipt to the launch, message, output number, review subject version, provider request attempt and digest of the decision it carried. Check it alongside the draft in `CheckVerdict` and preserve its immutable reference when `StoreVerdict` checks currency. Missing or mismatched evidence leaves the draft unconfirmed. Pass only identifiers and the decision to the interpreter.

### When success loses the end of the prompt

The [input experiment](../internal/runtime/agy_input_darwin_test.go) runs agy 1.6.7 on macOS in stream-json mode against simllm. A fresh sandbox sends a synthetic patch with markers, a turn number, an attempt and a digest. The [observer](../internal/runtime/gemini_receipt_test.go) compares the marked user text in the foreground Gemini request with the bytes we supplied. It pairs that input with the terminal response from the very same HTTP exchange.

```sh
SIMLLM_INTEGRATION=1 go test -race -count=2 -v ./internal/runtime -run '^Test(AgyReviewInput|AgyStreamJSONCompletion|AgyToolDecision|DecisionThenSummary|ToolDecision)$'
```

Every case below reported `SUCCESS` with the same valid approval and a Gemini `STOP`. Two runs agreed on the following counts.

| Input bytes | Filler | Bytes matching from the start | Verdict accepted by the test |
| ---: | --- | ---: | --- |
| 1,024 | ASCII | 1,024 | Yes |
| 191,000 | ASCII | 191,000 | Yes |
| 191,500 | ASCII | 191,500 | Yes |
| 192,000 | ASCII | 191,979 | No |
| 220,000 | ASCII | 191,979 | No |
| 220,000 | three-byte UTF-8 | 191,978 | No |

The longest identical prefix is more informative than the total request length. At 192,000 bytes the observed text was slightly longer than the original, yet the end differed. Treat these as observations about this harness and input shape. The test checks the acceptance rule and a small control so a future harness that preserves the whole prompt can pass. No universal size limit follows.

### Which call wrote the verdict?

The [tool case](../internal/runtime/agy_input_darwin_test.go) gives the real agy harness a scripted Gemini tool invocation followed by a separate “done” summary. A [fixture MCP server](../internal/runtime/testdata/receipt.mjs) creates `results.2.json` once in the disposable home. The observer requires a completed foreground decision carrying those exact bytes and checks the prompt digest, expected attempt, numbered output and patch digest. Altering any of these identifiers or the file failed verification. A separate synthetic stream test holds the file and successful summary constant and removes the decision's finish event. Only the complete decision counts.

This is a test observer for a single tool call in one SSE frame. It establishes what crossed a local provider boundary. It cannot show that a model considered every byte, that the judgment was correct or that the reviewer was eligible. Live workers still lack these receipts. No provider account or network outside the loopback fixture is needed.


### Can a complete response certify a pending vote?

On macOS with agy and local Compose PostgreSQL, run the [two receipt tests](../internal/runtime/review_receipt_darwin_test.go) with `SIMLLM_INTEGRATION=1 DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./internal/runtime -run '^Test(AgyReviewReceipt|ReservedReviewReceipt)$'`. The client runs in the existing sandbox against loopback simllm. Each launch has a private listener. The [observer](../internal/runtime/gemini_receipt_test.go) counts foreground requests before forwarding, including requests whose response aborts. It requires exactly one request and a terminal response matching the decoded ACP answer. It compares the marked input bytes against the host's launch, turn, patch digest and patch.

Each of five schedules returned ACP `end_turn` and included a background request scripted to return the same approval. Results repeated twice.

| Foreground exchange | Requests / completions | Strict JSON decoded | Accepted |
| --- | --- | --- | --- |
| Complete approval | 1 / 1 | Yes | Yes |
| Approval then EOF before STOP | 1 / 0 | Yes | No |
| Abort then completed changes request | 2 / 1 | No | No |
| Abort then identical completed approval | 2 / 1 | No | No |
| Complete approval on changed patch bytes with unchanged header | 1 / 1 | Yes | No |

Reusing the healthy receipt with a different launch, turn, patch or decision failed. Both retries produced mixed output in these runs. The earlier input/output comparison accepted the isolated final bytes on both retries. The stricter check rejected even those bytes because ACP lacks request attribution here. It can discard a genuine successful retry. A separate test for terminal stream integrity alone cannot decide which attempted response the client used.

#### What the review store kept

The second test drives `ReviewPatch` through [the real reservation and vote transactions](../internal/review/store.go) with a temporary reviews table. It supplies a test runner and hashes the reserved patch. In two repetitions each schedule sent one prompt, then read back the seat through redelivery.

| Before saving | Redelivered verdict | First caller |
| --- | --- | --- |
| Complete, checked | approve | approve |
| Early EOF, decoder alone | approve | approve |
| Same EOF with receipt required | unavailable | unavailable |
| Complete and checked, duplicate delivery settles pending seat first | unavailable | seat already settled |

The unchecked path persisted the early approval. Requiring the receipt converted it into the existing unavailable outcome. Even a valid receipt could not reopen a settled seat. The launch identifier is generated by the fixture for the isolated listener. Production still lacks this observer and a durable association between session, request and receipt. This experiment assumes one foreground model, synthetic marked input and a single reviewer. It does not establish author independence, policy eligibility or model judgment.

## Simulated repair and uncertain publication

[TestSimulatedRepair](../internal/runtime/simulated_repair_darwin_test.go) combines both simulators. It uses an in-process driver, a disposable Git repository and three real ACP clients with scripted model outputs.

1. Parse the failed slugify job from the simulator. Read PR #7 through the GitHub Go client. The [pull graph](../examples/pull-events.json) routes the current required failure to `startFix`.
2. Decode the source returned through Codex ACP. Run all ten host acceptance checks against the Git patch in a fresh sandbox. Check that the committed diff equals the tested patch.
3. Pass that diff and commit to Claude and agy. Require both scripted approvals and match the agy response to independent completion evidence.
4. Freeze reads, change the simulated branch ref and drop the acknowledgement after commit. The client sees an error. The old ref is inconclusive. After releasing the read view, the exact candidate is visible. The ledger records one committed write and one synchronize webhook.

This checks how to resolve uncertainty without another write. The driver knows when to release the read view. Real recovery still needs bounded reconciliation and an escalation path for a stale or conflicting ref. The test uses simulated HTTP ref updates. Production uses a leased Git push, operator grants and attribution checks. This experiment does not change production publication, CI or merge authority. The separate pull-owner test above covers the real database, NATS and Temporal path.

### Green observations after a lost push

Run `go test -race -count=3 -v ./internal/runtime -run '^Test(PublicationEvidence|MergeAuthority)$'`. The [read-only decision probe](../internal/runtime/publication_gate_test.go) makes one simulated ref update from A to B. simhub commits it and drops the response. Every first read still sees A. The driver records publication as unconfirmed and never sends another write. The call log contained exactly one committed PATCH per schedule.

After releasing reads, the Go GitHub client checks the exact ref, a pinned workflow ID and run ID on B, a completed successful summary, and the latest jobs for that run. Both lint and test must appear exactly once with success on B and the summary's attempt. A final read checks PR #7 is open at B on the expected branch. A separate local handler supplies the run summary so it can disagree with the jobs endpoint.

| Schedule | Result across three repetitions |
| --- | --- |
| All current and successful | Observed green |
| Keep reading A or expose a competing C | Unconfirmed |
| Different workflow, earlier SHA or running summary | Rejected at run |
| New attempt already failing or a job on A | Rejected at job identity |
| Missing, duplicate, skipped or failed required job | Rejected at required jobs |
| Pull closed | Rejected at final read |
| Freeze green B and then push C | Observed green until sync, then unconfirmed |
| Freeze green B and then fail attempt two | Observed green until sync, then rejected at job identity |

The last two traces refute the assumption that agreeing reads prove currency. All the endpoints can agree on the same obsolete facts. A destination head condition could catch C while still accepting B after a rerun. Any actual merge would also need current check enforcement at the destination.

**Authority.** A separate Cedar dry run evaluated a graph deny, an edit allowing everyone and deletion of the graph check. The latter two let the graph request a merge. The host's independent policy denied the workflow and allowed its fixture operator control. Identity is supplied by the host in this model. There is no merge call, operator grant, workflow discovery, base validation or approval check here. The run ID, workflow ID and job set are fixture inputs. A production policy would need trusted sources for them and a way to handle replacement runs.

## Portability check

The root Go test pattern stops at nested module boundaries. CI runs the modules separately. For a stronger check, copy them out and disable dependency downloads.

```sh
scratch=$(mktemp -d)
for module in simhub simllm; do
  cp -R "$module" "$scratch/"
  (
    set -e
    cd "$scratch/$module"
    export GOWORK=off GOPROXY=off GOSUMDB=off
    go list -m all
    go test -race -count=1 ./...
    go vet ./...
    go build -o "$scratch/$module-cli" "./cmd/$module"
  ) || exit 1
done
```

Both builds passed this check. Each module listed only itself. The browser checks also covered stepping back to stale reads, generating and shrinking a replay, injecting a 503 and editing a scenario at desktop and mobile widths.

## When a delayed failure still starts a repair

[Signed delivery tests](../cmd/server/simhub_test.go) · [Observation parser](../internal/pull/event.go) · [Current dispatcher](../cmd/server/pulls.go) · [Pull graph](../examples/pull-events.json)

Run with local Compose. Each case has its own schema, NATS subject, simulated repository and Temporal queue. The production webhook receiver, lookup, dispatcher and pull owner run unchanged. A prepared repair means a fixture child reached PrepareRepair. No builder or model runs.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^Test(SimHubPull|PullFreshness)$'
```

Open pull 7 at A. Delay one failed slugify job for run 80 attempt 1 by 100 virtual milliseconds. Alternatively delay a request for changes. Change the forge before releasing the old delivery. In the rerun and dismissal cases wait until the owner has processed the newer delivery first. Expect an old failure to prompt a check of whether work remains.

| Before releasing the old delivery | Owner generation | Forge generation | Route | Prepared repairs |
| --- | ---: | ---: | --- | ---: |
| No change | 1 | 1 | startFix | 1 |
| Attempt 2 of the same run passed | 1 | 1 | startFix | 1 |
| Review dismissed | 1 | 1 | startFix | 1 |
| Push B | 2 | 2 | archiveStale | 0 |
| Push B and return to A | 3 | 3 | startFix | 1 |
| Same two pushes, both deliveries dropped | 1 | 3 | startFix | 1 |
| Empty association response once, then replay delivery | 1 | 1 | No inbox entry | 0 |

**Why the two stale repairs?** Lookup reads the current head and closure state. A job retains its ID as the observation key but the graph receives the name, commit and failure flags without run or attempt. The review route receives the state at submission. Processing a success or dismissal first does not change that old input. A new check of the latest attempt or the specific review could change both decisions.

**Why generation 3?** The inbox assigns the current generation at dispatch. The delayed job arrived for the first time after the return to A. Comparing commits alone could not distinguish the two occurrences. Reusing a still-applicable CI result for A may be intentional. Binding the original invocation to the new occurrence would need stronger evidence. With both pushes dropped the local owner never saw the intervening head. The forge generation is a simulator oracle and is absent from the API.

**Why no repair?** A successful empty association lookup clears the pending timestamp and records no targets. Replaying the exact signed delivery after the fault increments the repeat count without rearming the lookup. An independent call through the same lookup then found pull 7. By contrast the existing 503 test observes a durable pending retry. A bounded recheck for empty results must also handle jobs that genuinely have no associated pull.

## Can another read recover the right work?

[Two test adapters](../cmd/server/pull_recheck_test.go) · [Original delivery behavior](#when-a-delayed-failure-still-starts-a-repair)

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^Test(AssociationRecheck|ReasonRecheck)$'
```

### Budget two more association lookups

Deliver the same failing job twice. In an isolated schema add a counter to the delivery. Run two scanner goroutines before each dispatch. Each tries one conditional update that increments the counter and rearms a settled job with an empty target list. A pending row, a nonempty result or two consumed rechecks stops the update. The test makes three passes without sleeping. It checks the combined affected row count, the actual HTTP calls and the repair rows. There is no production scheduler or migration.

| Initial empty responses | Association GETs | Inbox entries | Prepared repairs | Pulls found by a later probe |
| --- | ---: | ---: | ---: | ---: |
| None | 1 | 1 | 1 | 1 |
| One | 2 | 1 | 1 | 1 |
| Two | 3 | 1 | 1 | 1 |
| Three | 3 | 0 | 0 | 1 |
| Unrelated commit | 3 | 0 | 0 | 0 |

Every case counted one repeat. Only one scanner could rearm each pass. The independent final probe is excluded from the GET count and never sent to the owner. With three empty replies a real association appeared on the very next read after exhaustion. The budget limits cost and cannot establish that no pull exists. This experiment bounds attempts per delivery ID. A new delivery ID for the same observation could spend another budget.

### Check the reason before dispatch

A separate fixture wraps the existing signed delivery lookup. For an old failed job it fetches that job by ID and checks membership in the latest job list for its run. For a request for changes it finds the specific review on the pull and checks commit and state. These fixtures fit on one page. An obsolete reason returns no targets. The regular inbox and Temporal worker receive only the surviving reasons.

| Change before old event arrives | Additional GETs | Prepared with current reads | Prepared with reads held before change |
| --- | ---: | ---: | ---: |
| Attempt 2 passed | 2 | 0 | 1 |
| Review dismissed | 1 | 0 | 1 |

With no change, both positive controls prepared one repair. The held cases delivered and processed the newer webhook before releasing the old one. Reads stayed frozen through dispatch and synced afterward. The extra reads still returned the old evidence and the owner prepared work. All six cases finished dispatch with no pending deliveries. A lookup error would follow the existing retry path. This test does not cover a change between lookup and reservation.

**Do not combine these adapters blindly.** An intentionally filtered old job and an empty commit association both leave a settled delivery with zero targets. A scanner using that field alone would rearm both. Distinguish the reason for an empty result before attaching a retry policy. The test also suggests checking what a signed newer observation can invalidate while REST reads lag, and what happens if that observation never arrives.

## When the webhook is newer than the read

[Signed invalidation fixture](../cmd/server/pull_invalidation_test.go) · [REST comparison](#can-another-read-recover-the-right-work)

```sh
DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./cmd/server -run '^TestSignedInvalidation$'
```

Delay the failure of job 31 or the submission of review 31. Freeze reads. Process the newer signed delivery through the real receiver and owner first, then release the older one. Require the REST check to still support the old repair reason. Only an accepted delivery can veto it.

The regular normalized records lack the run and attempt pair and the dismissed review ID. A test hook adds those fields to each accepted delivery in an isolated schema before dispatch. It uses the receiver's HTTP 202 and stores no review prose. The additional update is separate from acceptance. We do not crash between them. The comparison uses the same repository and either a higher attempt of the same run or the dismissal of that review on that pull. Arrival order alone cannot make an event newer.

| Newer fact while reads lag | Prepared repairs for the delayed event |
| --- | ---: |
| Attempt 2 of run 80 passed | 0 |
| Attempt 2 of a different run passed | 1 |
| Another job in the same attempt passed | 1 |
| Only lint reported in attempt 2 of run 80 | 0 |
| Newer run 80 attempt delivery dropped | 1 |
| Review 31 dismissed | 0 |
| Review 32 dismissed | 1 |
| Dismissal of 31 dropped | 1 |

Every stale REST check would have admitted the old reason. Retaining signed evidence suppressed both known obsolete reasons without vetoing a different run or review. The lint case exposes a policy choice. Treating the whole attempt as replaced invalidates the old failure even though no new slugify result has arrived. It does not establish that slugify passed. Missed deliveries still allowed both stale repairs. No test here binds an acceptance check to a later reservation transaction.

## Can a retired failure still reserve work?

**Yes, in the overlap case.** A test transaction retired the pending reason and committed. The waiting worker still overwrote that disposition with startFix and prepared a repair. Both paths took the owner lock. The timing of the worker's read mattered.

[Deterministic barrier](../cmd/server/pull_reservation_test.go) · [CommitPull](../internal/runtime/pull.go) · [Signed invalidation](#when-the-webhook-is-newer-than-the-read)

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReservationBoundary$'
```

Open at A and deliver a required failure from attempt 1. Pause the second CommitPull activity after the router selected startFix. Deliver a successful attempt 2 for the same run. Verify its accepted evidence supersedes the failure. Compare an ordinary later dispatch with an experimental update that marks the pending reason superseded. The last case pauses after the handler has already committed, before Temporal gets the result.

| Timing | Rows retired | Final old disposition | Prepared repairs | Graph events | Commit retries |
| --- | ---: | --- | ---: | ---: | ---: |
| Only deliver the newer job | 0 | startFix | 1 | 7 | 0 |
| Retire before the worker starts its SELECT | 1 | superseded | 0 | 4 | 0 |
| Retire while that SELECT waits | 1 | startFix | 1 | 7 | 0 |
| Same overlap, reject the overwrite | 1 | superseded | 0 | 4 | 1 |
| Retire after reservation commit | 0 | startFix | 1 | 7 | 0 |

In the overlap, lock the owner in a second transaction. Release the worker and wait for PostgreSQL to identify the test transaction as a blocker. Only then mark the pending inbox row superseded and commit. The worker's joined SELECT checks that the inbox disposition is null but locks only the owner. The test changes the inbox row and leaves the owner unchanged. The later UPDATE names the run and sequence without checking that the reason is still pending.

A test-only trigger rejects the overwrite with SQLSTATE 40001. The transaction rolls back its repair and three graph events together. The activity retry sees the settled row and returns without reserving work. Both non-repair paths recorded the four events for opening and processing the successful rerun. A conditional write should check its affected row count and roll back the whole decision on a lost comparison. Merely skipping the disposition update could leave the repair behind.

This is a counterexample to adding a separate retirement writer without also changing the reservation contract. The shipped dispatcher does not perform that retirement. The trigger protects only this one transition in an isolated schema. It neither retracts an existing repair nor tests a paid launch. The newer delivery and retirement are separate fixture steps.

## Which reasons survive until launch?

[Two-reason experiment](../cmd/server/repair_launch_test.go) · [Invalidation facts](../cmd/server/pull_invalidation_test.go)

```sh
DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./cmd/server -run '^TestRepairLaunch$'
```

A failed job J prepared a repair. A request for changes R attached to that existing repair. Both are signed fixture deliveries, with real routing, a Temporal child and one repair row. Retain the original reasons in the inbox. Select only reasons on the current open generation whose job attempt or review has not been invalidated by a later fact. A simulated launch writes one row per policy and repair. Two callers race to insert it.

Compare spending the frozen claim with requiring an exact match between the claim and the surviving reasons at launch. If the checked policy did not launch, allow a separate fresh decision on the current inputs, preserving the original claim. No provider, delivery grant or git operation is involved.

| Change | Initial claim | Active at launch | Frozen launch | Checked launch | Checked result after fresh decision |
| --- | --- | --- | --- | --- | --- |
| None | J R | J R | J R | J R | J R |
| Green before claim | R | R | R | R | R |
| Dismiss before claim | J | J | J | J | J |
| Both resolved or head moved before claim | — | — | — | — | — |
| Green after claim | J R | R | J R | — | R |
| Dismiss after claim | J R | J | J R | — | J |
| Both resolved or head moved after claim | J R | — | J R | — | — |
| Add review S after claim | J R | J R S | J R | — | J R S |

The original repair row survives all ten cases, including retirement. An attached reason can outlive the reason that started the repair. Launching only from the child's original input would miss it. A frozen claim launched in all five changed-after-claim cases, including two with no surviving work. The exact comparison withheld all five. Three still needed a new decision. The checked policy's final launch used only the current reasons and never spent the same repair twice.

The experiment joins sorted fixture identifiers. It assumes immutable reason contents, all relevant deliveries observed, and no changes during the final SQL statement. An actual launch would need to bind the full inputs and authority, then handle loss between recording intent and starting work. This does not establish that old permission transfers to a new claim.

## The review diff and the integrated tree

Run [TestReviewBase](../internal/runtime/review_base_test.go) with `go test -race -count=3 -v ./internal/runtime -run '^TestReviewBase$'`. It creates a disposable Git repository, then uses its commit IDs in simhub. The Go GitHub client talks only to a loopback server.

Start at B. Add a shared file in S and a topic file in H on top of S. Separately add another file in P on top of B. Review H against B. Keep H throughout. Compare Git's merge base, the actual three-dot diff and the tree from `git merge-tree --write-tree` after a second pull advances main.

| Main at publication | Merge base with H | Reviewed diff now | Integrated tree now | Approval IDs observed for fresh / frozen / late change |
| --- | --- | --- | --- | --- |
| B, no competitor | B | Same | Same | 1 / 1 / 1 |
| P, parallel file | B | Same | Different | None / 1 / 1 |
| S, shared commit absorbed | S | Different | Same | None / 1 / 1 |

Each cell uses a new forge. A fresh read of a changed base stopped the fixture before POST. Freezing the old view or moving main between GET and POST yielded an approval in all four changed cases. After synchronizing reads, ListReviews returned the same ID, APPROVED state and H as the receipt. That establishes publication on H. It cannot establish which base the review covered.

For this input, pinning the three-dot diff alone would miss a changed integration result. Pinning only the integrated tree would miss a change to the scope of review. A conservative exact base check stopped both when visible. Whether a particular review can be reused depends on what it certifies. Keep that separate from rerunning integration checks.

**Limits.** The local graph is conflict-free with one merge base. Simhub moves the base ref to the competing head and accepts a review by commit ID. No required check, live App, branch protection or external review participates. The fixture tests a preflight rule, without invoking the delivery CLI or changing its existing base pin.

### Two merge bases and a missing deletion

Run `go test -race -count=5 -v ./internal/runtime -run '^TestReviewBase(CrissCross)?$'`. [The criss-cross fixture](../internal/runtime/review_base_test.go) forks the root. L adds left and R adds right. Independently merge those parents in opposite orders, yielding different commits with the same tree. Use one merge for main. Add topic on top of the other merge, then delete left and right together in a child. For each head, `git merge-base --all` returned L and R.

| Head | Diff from L | Diff from R | Three-dot observed | Main to integrated tree |
| --- | --- | --- | --- | --- |
| Add topic | right, topic | left, topic | left, topic | topic |
| Then delete both | left, topic | right, topic | right, topic | left, right, topic |

The first three-dot comparison included a file that would land unchanged. The second omitted the deletion of left. Selecting the other base would omit the deletion of right. Both times the tip comparison matched the changes from main to the tree produced by `git merge-tree --write-tree`. The integrated tree equaled the head tree.

The initial five repetitions with Git 2.56.0 picked R. In five more runs including the shallow controls, four picked R as shown and one picked L. Each run creates new commits with unpinned timestamps. This variation is across repositories, with no evidence of a changing selection on an identical graph of commit IDs. The test allows either choice and asserts the two explicit lists independently. These fixture names contain no spaces. This compares paths in clean local merges, without rename handling, forge UI or a claim about a remote diff algorithm. For review reuse, record which comparison the reviewer actually saw. An explicit base makes that comparison reproducible while leaving the coverage of the integration result open.

### A shallow comparison agrees with a shallow merge

Continue the [same trial](#two-merge-bases-and-a-missing-deletion). Give main two new parents L′ and R′. L′ has L's tree and parent L. R′ has R's tree and parent R. Keep main's tree and the deletion head from above. First verify that full history still has both best bases and integrates both deletions. Then hold **both tip IDs fixed** and pass Git a temporary `--shallow-file` containing either L′ or R′. Each cut hides one parent edge on the main side. The other side still reaches both original commits.

| History available to Git | Best bases | Three-dot paths observed | Paths changed by local merge | Files remaining after merge |
| --- | --- | --- | --- | --- |
| Full | L and R | right, topic | left, right, topic | root, topic |
| Stop at L′ | R | right, topic | right, topic | left, root, topic |
| Stop at R′ | L | left, topic | left, topic | right, root, topic |

The table shows the four runs where the first cut preserved the observed three-dot list but changed the merge output. In the fifth run full history showed left and topic, so the second cut preserved the list instead. Both cuts returned exactly one best base. Each shallow diff agreed with its own local integration preview and missed a deletion visible in the full merge. A check that only counts bases or compares those two local views would pass both shallow cases.

The test compares tree IDs for the full merge and inspects the two shallow trees with `git ls-tree`. It uses the same object database throughout. This models a history boundary without a network clone, missing blobs or a remote merge service. Before reusing this kind of integration evidence, establish the ancestry used for the calculation or compare against an authoritative integration tree.

### Which extra file did Git show?

Run `go test -race -count=3 -v ./internal/runtime -run '^TestReviewBaseChoice$'`. [The timestamp control](../internal/runtime/review_base_test.go) rebuilds the two independent merges with explicit author and committer dates. Give the topic branch parents L and R in that order and add topic. Reverse only the order of main's parents for each pair. Both candidate bases exist in every run. Diffing from L includes right alongside topic, and vice versa.

| Times on L and R | Main parents L, R | Main parents R, L |
| --- | --- | --- |
| Equal author and committer times across bases | right, topic | left, topic |
| L authored one second later, commits tied | right, topic | left, topic |
| R authored one second later, commits tied | right, topic | left, topic |
| L committed one second later, authors tied | right, topic | right, topic |
| R committed one second later, authors tied | left, topic | left, topic |

Three repetitions on Git 2.56.0 reproduced each row, including the logged commit prefixes. All 30 local merges produced tree `0558a3510d…`. Within a pair, main's commit ID changed and the head ID stayed fixed. With tied committer times, the three-dot paths corresponded to main's first parent. Otherwise they corresponded to the later commit. Moving only author dates changed commit IDs without changing the selected paths.

This gives a controlled way to produce both observations from the earlier unpinned trial. It cannot recover the timestamps of a discarded repository. The test requires two bases, one of the candidate path lists and a shared integrated tree. It logs the selection to avoid treating this Git version's behavior as a portable tie-breaking rule.

## Reviews App on loopback

Run [TestReviewsApp](../internal/runtime/reviews_app_test.go) with
`go test -race -count=3 -v ./internal/runtime -run '^TestReviewsApp$'`.
Each case starts a disposable Git graph and SimHub server. The GitHub Go client
posts the pinned head, decision, review key, base and host-formatted reviewer
trailer. The fixture checks independence against one synthetic builder.
Preflight and reconciliation require an open pull, both pinned tips and one
expected merge base from local Git. Pinning the base tip is deliberately
conservative even when a parallel change leaves the merge base intact.

| Schedule | Stored reviews | Observed conclusion |
| --- | ---: | --- |
| Independent approval | 1 | success |
| Request changes | 1 | failure |
| Builder reviews own work | 0 | failure |
| Head moves before preflight | 0 | failure |
| Base absorbs shared commit, or advances on parallel branch | 0 each | failure |
| Head moves after preflight and before POST | 1 | failure on original head |
| POST commits and loses reply | 1 | success after webhook recovers ID and listing confirms approval |
| Duplicate dismissal arrives before submission, listing frozen | 1 | success then failure |
| Dismissal dropped, listing fresh | 1 | success then failure |
| Dismissal dropped, listing frozen | 1 | still success, then failure after sync |
| Two IDs match the same publication | 2 | failure |

The receiver verifies the fixture signature and checks installation, repository,
pull, actor, head and exact body. It remembers dismissal by review ID even
when a delayed submission or old listing says approved. A lost reply needs
no second POST in this schedule. With both evidence sources stale or missing,
the next reconciliation cannot detect revocation. Sync explicitly advances the
listing here. The trial puts no time bound on stale success.

The check endpoint stores one `conclusion` run in memory and exercises create,
update and readback. The ID map also lives only for the test. This models
the signal a required check would expose. It leaves App authentication,
pagination, branch protection, GitHub's review decision, process restart and
competing check writers outside the fixture. See the separate
[delayed check trial](durability.md#a-delayed-green-check-after-dismissal)
for an older success arriving after a newer failure.
