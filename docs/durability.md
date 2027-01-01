# Interpreter durability experiments

The five experiments for the night of December 30–31, 2026 use the current checkout and local Compose services. Start with [the design questions](temporal-roadmap.md). Preserve user data, external services and the Studio worker. Use a fresh test schema and Temporal queue per live run. Never point the crash tests at a user process. No provider calls or GitHub writes.

## Work log

- [x] Compare an interpreter upgrade with a replay marker and a pinned deployment while Question sleeps. Check old and new behavior on the identical graph.
- [x] Roll the execution at a quiet pass boundary while commands and timers race. Preserve graph, deadline, generation, budget and trace across children and restarts. Show the run chain in Studio.
- [x] Reconcile a committed start with an uncertain Temporal response. Stop and recover around a counted fixture turn. Reuse committed results and surface ambiguity without another launch.
- [x] Exercise typed RustFS references for patch and test evidence. Check missing and corrupt objects, rollover and history costs.
- [x] Compare attached children with signal delivery. Inject duplicates, stale attempts, loss and cancellation and measure cleanup.

Use the next unfinished item for each subsequent pass. Add concrete command lines, measured observations, limitations and commit references below. Keep repository-wide status in [TODO](../TODO.md) honest about unfinished parts.

## Live upgrades

Run `DURABILITY_INTEGRATION=1 go test -count=1 -v ./cmd/server -run '^TestQuestionUpgrade$'` with Compose running. The [test](../cmd/server/upgrades_test.go) starts two worker implementations under the same workflow type. Both run the real Question graph. Build two inserts a timer before the first activity. The test withdraws each fixture after it sleeps, asserting both the worker build and the command path used at completion.

| Experiment | Already asleep at upgrade | Started after upgrade |
| --- | --- | --- |
| Marker, first worker stopped | Build two, old semantics | Build two, new semantics |
| Temporal pinned deployment, both workers available | Build one, old semantics | Build two, new semantics |

Both passed against the local Temporal dev server in 23.38 seconds. The marker appears before the changed command. Old histories still need compatible code and decoders. Pinning lets the builds diverge but requires keeping the old poller available until its work drains. The two workers here run in the same test binary on separate queues per experiment. No production fleet rollout was attempted.

## Rollover

`DURABILITY_INTEGRATION=1 go test -count=1 -v ./cmd/server -run '^TestQuestionRollover$'` uses a [Question variant](../cmd/server/rollover_test.go) with a fixture approval and pinned identity child. The first worker stops at the sleep. The second receives a wake, rejects a stale decision, and accepts the matching one. While its child is blocked, two deliveries of one withdrawal arrive and the wake is duplicated. A forced two-pass bound rolls the parent after the child joins. The next read consumes the command from PostgreSQL.

The live run finished Withdrawn with 12 contiguous steps across two Temporal run IDs, one absolute deadline and one completed child. The worker records the Temporal run ID on events. Studio groups those IDs under one execution and links the histories. Old rows have no invented run ID. New v2 starts honor the history suggestion or 40 passes at a quiet boundary. Older inputs keep their previous behavior. Test limits belong to the host. This is not a general command inbox.

Repeat the deadline and pull checks with the same Compose services.

```sh
DURABILITY_INTEGRATION=1 go test -count=1 -v -run '^Test(DeadlineAcrossWorkerLoss|PullRollover)$' ./cmd/server
```

[Deadline recovery](../cmd/server/deadline_test.go) forced a new run after a wake, checked the absolute deadline and waited for Temporal to record TimerStarted. We stopped the only worker on that queue. Temporal recorded TimerFired with the worker offline. The replacement worker issued one reminder. We then committed a withdrawal without sending a wake. Reading the sweeper query and dispatching its pending row recovered the command. Four runs ended Withdrawn with no pending row. The short case used a 20-second deadline.

[Pull rollover](../cmd/server/pull_rollover_test.go) reserved a repair on observation 40. The next run launched the fixture child for A. A failure for B arrived while A was blocked, without a wake. B superseded A. Returning to A created generation three and escalated to one Question after the two allowed repairs. Closure left the inbox drained. We observed 43 inputs, 89 contiguous steps and two Temporal run IDs on one pinned revision. Pull commits now include the Temporal run ID in Studio traces. The owner carries a durable reservation across the boundary. It does not transfer an executing child between parents.

Live tests drop their disposable database schema. Their Temporal histories and per-event objects have unique IDs and remain available for inspection under the local service retention policies.

### How far past a history suggestion?

[History count trial](../cmd/server/history_suggestion_test.go) on a disposable in-memory Temporal CLI 1.9.1 server (1.32.0). Lower only this server's history count suggestion to 55 events. Run the actual InterpretV2 and Question graph with scripted activities and expired deadlines. All schedules answer on the fifth ReadQuestion. The short pass reads and waits. The longer pass also finds answers, branches and sends. The measurement counts scheduled ReadQuestion operations and workflow task suggestion flags in each run history.

```sh
VISIBILITY_INTEGRATION=1 mise x aqua:temporalio/cli@1.9.1 -- go test -race -count=3 -v ./cmd/server -run '^TestHistorySuggestion$'
```

| Pass shape and input | Passes per run | Recorded event counts | First flagged task in rolling runs |
| --- | --- | --- | --- |
| Short, host bound 40 | 2, 2, 1 | 71, 71, 41 | 57 |
| Longer, host bound 40 | 1, 1, 1, 1, 1 | 89, 89, 89, 89, 41 | 57 |
| Short, legacy zero | 5 | 161 | Flag at 57, no rollover |
| Short, host bound 1 | 1, 1, 1, 1, 1 | 41, 41, 41, 41, 41 | None |

The first flagged task preceded the end of its run by 14 or 32 events depending on the work in progress. The legacy input retained the old 40-pass rule. The one-pass host bound rolled before the server suggested it. This is a quiet-boundary check. A suggestion cannot guarantee the current pass will fit in the remaining history budget.

The fixture counts work and history shape. BeginV2 returns zero, Record is a no-op and the scripted activities hold only an in-memory read counter. The separate rollover tests cover stored offsets, deadlines and recovery. Event counts are observations on this binary, not a portable threshold.

### A suggestion inside one fan-out

Run [TestFanoutHistory](../cmd/server/fanout_history_test.go) on the same temporary server configuration with `VISIBILITY_INTEGRATION=1 mise x aqua:temporalio/cli@1.9.1 -- go test -race -count=3 -v ./cmd/server -run '^TestFanoutHistory$'`.

Keep the Batch example's normalization foreach and end immediately after the join. Set the host bound to one pass. Send scores 0 through N−1 to real Scoped children on the local worker. Count parent history events and sum their encoded protobuf sizes. Count child start arguments separately by summing payload data bytes, including the scope name. Check that each child carries one exact copy of the compact parent definition and that every output is doubled in input order.

| Items / concurrency | Parent events | First flagged task | Starts after flag | Definition / argument bytes | Parent event bytes |
| --- | ---: | ---: | ---: | ---: | ---: |
| 1 / 1 | 44 | None | 0 | 637 / 732 | 7,045 |
| 16 / 1 | 179 | 56 | 11 | 10,192 / 11,718 | 38,362–38,379 |
| 16 / 16 | 89–95 | 60–69 | 0 | 10,208 / 11,702 | 29,228–29,853 |
| 64 / 16 | 251–272 | 64–69 | 48 | 40,832 / 46,838 | 102,737–104,917 |

Three runs per row. The single pass completed all children and ended without rolling over. At width 16 all sixteen starts could precede the suggestion. At 64 items the parent still scheduled 48 after it. Different batching changed event counts, while 87% of child argument bytes in the last row were copies of the graph.

This counts parent initiation events, including their payloads. Do not add the argument column to the parent total. These measurements exclude child histories, storage overhead and compression. The low threshold is a suggestion, and this trial deliberately never approaches a hard service limit.

### Does a script child need the entire parent?

Run `go test -race -count=3 -v ./internal/runtime -run '^TestScopedPayload$'`. [The fixture](../internal/runtime/scoped_payload_test.go) encodes 64 Scoped inputs with scores 0 through 63 using the SDK payload converter. The child runs in the SDK test environment. Compare the compact Batch example to a small graph retaining its types, the original normalization body and a terminal route. The child still receives a complete compilable definition.

| Definition | Bytes per graph | Total argument data | Child result |
| --- | ---: | ---: | --- |
| Batch | 1,974 | 132,342 | All 64 scores doubled |
| Normalization and end | 636 | 46,710 | All 64 doubled |
| Small graph plus parent CheckBatch, matching catalog | 743 | 53,558 | All 64 doubled |
| Same graph, child lacks CheckBatch | 743 | 53,558 | First child failed compiling the parent |

The smaller graph saved 85,632 argument bytes. Unlike the live run above, this test preserves the example's width of two. The size comparison uses the same logical ID, scope name, pass limit and inputs. It excludes history metadata. The missing-catalog case encodes all 64 requests but stops executing after the first expected failure.

The original Batch graph has a withdrawal interrupt. The compiler rejects a registered activity alongside that interrupt, so the catalog comparison adds a preflight only to the smaller parent. [Scoped](../internal/runtime/scope.go) compiles the supplied graph before selecting the child body. Even a parent operation the child never invokes must resolve. Shipping a smaller definition can remove that dependency for this isolated script. It also changes the graph revision. A real adapter would need to preserve the parent revision and verify the child definition against it. This test neither executes a reduced parent as a replacement for Batch nor implements a general graph transformation.

### Where does the pinned definition live?

Run `VISIBILITY_INTEGRATION=1 mise x aqua:temporalio/cli@1.9.1 -- go test -race -count=3 -v ./cmd/server -run '^TestScopedReference$'` with [the reference fixture](../cmd/server/scoped_reference_test.go). Start a wrapper around Scoped directly on a disposable server. Pass the canonical Batch revision and a Job with score 7. Resolve the full definition from start arguments, immutable worker data or an Activity. Check the revision before compiling. All three returned 14 and replayed on matching workers.

| Source | Start input bytes | Events | History bytes | Replay with source missing or changed |
| --- | ---: | ---: | ---: | --- |
| Inline | 2,167 | 11 | 3,780–3,792 | Passed |
| Worker preload | 195 | 11 | 1,825 | Schedule mismatch |
| Fetch Activity | 195 | 17 | 4,518 | Passed |

Three repetitions. Sizes use protobuf serialization of the start input and the complete workflow history including that input. Worker and queue metadata vary. These are standalone runs, excluding any parent, persistence overhead and compression. Both reference variants encode an empty definition as null.

Replace doubling with a compilable tripling script under the old pin, or return no definition. Fresh inline starts still used their own copy. Both reference paths refused to schedule InvokeV2. Replay of the original preload history failed at the recorded Activity schedule (TMPRL1100) because the revision guard now returned early. Replay of Fetch recovered the original definition from the recorded result. Missing means an empty response here, without a network outage or retries.

The preload saved history bytes at the cost of keeping matching worker data for replay. Fetch saved start bytes while adding six events and a full definition to each history. The check trusts the supplied pin. It does not establish which revision a caller may choose.

## Recovering starts and review turns

The first two live upgrade and rollover checks landed in `e06d43e`. With local Compose running, repeat the four boundary tests together.

```sh
DURABILITY_INTEGRATION=1 go test -count=1 -v ./internal/runtime ./cmd/server \
  -run 'TestJudgeCrashRecovery|TestStartRecovery|TestQuestion(Rollover|Upgrade)'
```

All four passed together. The combined run took about 35 seconds on this host. The crash fixtures launch disposable copies of the test binary. They exit without running deferred cleanup, leaving the supervising test to reconnect and inspect the committed state.

### Submitter

[Migration 009](../migrations/009_start_intent.sql) opts new v2 submissions into start recovery. Run the migrating server before upgrading a worker against that database. No historical requests are reissued by the migration. After commit the API returns the run ID, including when the initial RPC has an uncertain result. Treat it as a receipt. The server's sweep retries under the same workflow ID with reuse rejected. A successful dispatch or the first worker activity acknowledges the intent. A dirty business record can request a subsequent pass under its existing rules.

[TestStartRecovery](../cmd/server/starts_test.go) killed the submitter before the start RPC and after Temporal accepted it. A one-step graph without any Question or Review row completed once in each case. The lost acknowledgment case retained its original Temporal run ID. Repeating the sweep after completion did nothing. This covers an already committed request. Retrying the HTTP POST itself with no request ID can still produce a new logical run.

[TestCancelStart](../cmd/server/starts_test.go) reproduced a 400 "workflow not found" after a crash before dispatch. That response left a recoverable start. Cancellation now updates a starting v2 row before asking Temporal to cancel. The row lock orders that update against BeginV2. A delayed RPC may still create a Temporal history. BeginV2 refuses to execute the graph and the workflow closes canceled. We canceled twice on both sides of dispatch, swept after each request and delivered a deliberately late start. Both executions ended canceled with zero graph events. A cancellation error from an activity alone retried three times in the first experiment. A non-retryable activity error translated to workflow cancellation stopped on attempt one. Running workflows retain their usual Temporal cancellation behavior.

The [in-flight test](../cmd/server/starts_test.go) paused BeginV2 after the database commit and before activity completion. The original workflow closed canceled with the projection stuck at running and zero steps. A version marker now gates a disconnected activity that settles the receipt without adding a fictional graph step. The [original canceled history](../internal/runtime/testdata/replay/cancel-begin.json) still replays. If all cleanup attempts fail, Temporal still closes canceled and the worker logs the projection error. The worker must register CancelBeginV2 before handling new executions.

Two concurrent sweepers also raced deliberately on the same pending record, both before dispatch and after an accepted start lost its response. We held both RPCs until both readers had seen the intent. Both got the same run ID and one completion. Two passes of the start and cancellation cases under the race detector succeeded.

### Single-reviewer Judge

The review row now carries the pending invocation token before the provider can see a prompt. A second delivery first looks up the committed result. If only a reservation exists it opens an operator Question and retires the stale pass. The old turn cannot publish into the new state. The second infrastructure delivery is for recovery. It does not authorize a second launch.

| [Stopped fixture](../internal/runtime/turn_recovery_test.go) | ACP prompts | Redelivery |
| --- | ---: | --- |
| Immediately after reservation | 0 | Operator Question |
| Prompt accepted | 1 | Operator Question |
| Output seen before commit | 1 | Operator Question |
| Result committed before reply | 1 | Saved verdict |

A reservation alone cannot distinguish the first two cases. This deliberately costs an occasional manual decision. The fixture runs the ACP protocol against a local transcript. No subscription or live provider is involved. No in-flight native session is resumed.

### Panel and builder recovery

```sh
DURABILITY_INTEGRATION=1 go test -count=1 -v ./internal/runtime ./cmd/server \
  -run '^Test(JudgeCrashRecovery|FactoryAndPanelCrashRecovery|TurnHeartbeatLoss)$'
```

The [subprocess matrix](../internal/runtime/turn_recovery_test.go) now stops each of five operations at all four boundaries above. All 20 cases passed. Two redeliveries per case produced zero extra ACP prompts. Both committed votes and committed candidate digests survived a lost reply.

| Operation | Reservation exists, no result | How the graph responds |
| --- | --- | --- |
| Judge | Hand off to the operator | Retire the stale pass and read again |
| PanelVote or ReviewPatch | Persist an unavailable vote for the seat | Join the ballot and apply its existing independence rules |
| BuildPatch or FixPatch | Commit a failed operation for the same token, clear pending and preserve earlier rounds | Take the Asking route without inventing a patch |

The [heartbeat test](../cmd/server/turn_timeout_test.go) ran two complete fixture graphs on the local Temporal service. We stalled one builder and one required reviewer after reservation. Each missed its 15-second heartbeat. Temporal dispatched attempt two for each. Both graphs created an operator Question. Only then did we release the first attempts with a patch and an approval. Neither landed. The database retained zero candidates for the interrupted build and an unavailable Claude vote for the other factory. Temporal also refused both stale activity completions. The two target operations recorded two launches total across four deliveries. The test took 31 seconds.

These five v2 activities permit one infrastructure redelivery. A crash before reservation may still launch the first prompt on redelivery. A crash after reservation can leave paid work unusable. Two failed deliveries can exhaust recovery. An existing scheduled activity keeps the retry policy recorded when it was scheduled. The separate PR delivery child retains its own claims and one-attempt policy.

## Independent work after parent loss

[Release graph](../cmd/server/testdata/release.json) · [Publication graph](../cmd/server/testdata/publication.json) · [Fault injection](../cmd/server/release_boundary_test.go)

Run `DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./cmd/server -run '^TestReleaseOwnership$'` against local Compose. The [isolated host](../cmd/server/operations_test.go) binds operations to the real v2 interpreter on a fresh Temporal queue. The tests use a disposable PostgreSQL schema and normal event recording. The build system and destination are fixture records. No real release is touched.

| Interruption | Recovery observed |
| --- | --- |
| Lose a successful start reply, terminate Release and withdraw | The retry and replacement found the same independent Publication by ID. Four start or wake calls reached one execution. A clean read left the unknown write outstanding. Its late arrival triggered one removal. |
| Stop after committing withdrawal before the first start | A single sweep of unsettled records started Release. It found the missing Publication and had it remove the release. |
| Drop while a build runs, terminate Release before confirmation | The proposed settlement rule kept the record visible. Two stop requests targeted the same build. Release finished only after the fixture confirmed termination. |

In a repeat of the lost-start test, a queued wake let Publication remove the late write before Release issued its fourth call. Three calls and one removal were sufficient for that schedule. To test all four calls against the same execution, the fixture now waits for the fourth call while the write is still outstanding. It then delivers the write and signals the original Publication run by ID.

Both workflows use typed registered calls, guarded routes, wait and end. The host starts Publication independently via Signal-With-Start. There is no Temporal parent link to transfer. We terminated a workflow and seeded a crash state, without killing a server process. The fixture models one destination, one in-flight write and a known build key. It omits real permit enforcement, defect creation, operator overrides and concurrent publishers. It cannot establish what an external registry guarantees.


## Pull to Review at an unchanged head

[Pull](../cmd/server/testdata/pull-review.json) · [Review](../cmd/server/testdata/reviewer.json) · [Request and transaction fixture](../cmd/server/review_request_test.go)

Run `DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^Test(ReviewRequestBoundary|RequestIdentity)$'`. This exercises the [claim counterexample](experiments.md#when-can-two-reasons-share-a-pull-review) with two actual interpreted workflows. The fixture stores a single pull aggregate in PostgreSQL. The transactions run without holding the lock over a Temporal call.

1. R7 already finished with changes requested. Pull decides to reserve a fix. Change the item to v8 before reservation, keeping head A. The operation locks the record, rejects the old snapshot and charges nothing. A fresh pass waits for readiness.
2. Approve the prerequisites and wake twice. Close a blocker after the read, before claim. Comparing the pending request revision forces another pass even though the subject is unchanged. R8 freezes both causes and the open finding F1. Lose the claim activity reply after dispatch. A retry finds the same independent review run.
3. In the approval case Review waits until the fixture records a reviewer disposition. Pull records the approval or reserves the fix. Lose the activity reply after commit. The retry finds the prior decision by request ID.

Both repetitions observed two conflicts per run, R7 preserved, one R8 with both causes and F1, zero fixes for approval and exactly one for the current request for changes. The identity unit test also checks duplicate old causes after a later request opens.

These are new host operations on a private test queue. The verdict and reviewer disposition are scripted. The test models one item and plan, injects wakes directly and reserves without launching a build. The GitHub PullOwner is unchanged. Isolation across independently edited records remains open.

## Recovering a claimed review

Can a replacement start a review if both the claiming worker and the Pull execution disappear? With the claim implementation from [c7dba9a](https://github.com/tbhb-dev/temporal-interpreter/blob/c7dba9aa59469b0a125102f56bec452c8e95de1d/cmd/server/review_request_test.go), killing the worker before the start call left R8 claimed with both causes and F1. A new pass would wait because R8 was already claimed. The server's pending scan had nothing to submit.

The [claim operation](../cmd/server/review_request_test.go) now freezes the request and inserts a run with its pinned revision, typed input and `start_pending=true` in **one PostgreSQL transaction**. Only a first claim inserts the row. The worker calls [dispatchStart](../cmd/server/v2.go) after commit. If it never gets there, the same row is visible to the existing sweep. The review ID names the request, so concurrent submissions use the same key with duplicate reuse rejected. Activity retries cannot rearm an acknowledged start.

Run against local Compose with disposable workers and schemas.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^Test(ReviewDispatchRecovery|ReviewRequestBoundary|StartRecovery|CancelStart)$'
```

`TestReviewDispatchRecovery` runs Pull in a separate process. The worker exits abruptly at the selected boundary. The test then terminates the original Pull in Temporal to exclude recovery by activity retry. Review has a separate queue with no poller until the [two concurrent submissions](../cmd/server/starts_test.go) return. This keeps the first reviewer task from clearing the pending flag before inspection.

| Worker exit | What survived | Recovery |
| --- | --- | --- |
| After inserting the run, before committing | R8 remained unclaimed. PostgreSQL discarded the run. | No orphan to dispatch. A new Pull pass would still need to claim R8. |
| After commit, before the start RPC | Frozen R8 and a pending run. Temporal had no execution. | The scan found R8. Both submissions returned the same new run ID. |
| After Temporal accepted the start, before recording its reply | Frozen R8, pending run and an accepted execution. | Both submissions returned the original run ID. |

In both committed cases the recovered Review stored one scripted changes-requested verdict. Both causes and F1 survived. The run cleared its pending flag, recorded one completion and retained the same Temporal run ID after a late wake. Pull stayed terminated, so no fix was reserved.

The operation owns the transaction. The host owns delivery. Neither graph nor the interpreter changed. This checks the pending query and wake handler directly, without waiting for a periodic tick. The test keeps PostgreSQL and Temporal available and assumes the same request stays current during recovery. The [next experiment](#when-a-review-becomes-outdated-during-recovery) changes the request during the outage and starts a replacement Pull.


## When a review becomes outdated during recovery

**A pending start is evidence that the host owes delivery.** Permission to spend a reviewer turn depends on which request is current when Review handles that delivery. Suppressing a pending start in PostgreSQL alone would miss a start that Temporal already accepted.

[Pull graph](../cmd/server/testdata/pull-review.json) · [Review graph](../cmd/server/testdata/reviewer.json) · [Operations and crash tests](../cmd/server/review_request_test.go)

Run against local Compose. The tests use disposable schemas and private queues.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^Test(ReviewAdmission|RequestIdentity|SupersededReviewRecovery|ReviewRequestBoundary|ReviewDispatchRecovery)$'
```

The old check returned `wait` on a stale request. A wake could never make R8 into R9. Promptly retrying would have the same problem. The two workflows need different outcomes from the same observation.

| Workflow | What remains valid | Response to stale data |
| --- | --- | --- |
| Pull | The pull record ID | Return `ir.Result.Superseded` on a stale claim or reservation. The interpreter starts a fresh pass with a new read. |
| Review | One frozen request ID | Return the typed action `outdated` for that request. The existing end route completes Review without a verdict. |

`CheckVerdict` matches the execution key to its frozen request and compares both the current request ID and the full subject under the pull record lock. `TestReviewAdmission` isolates the two comparisons. Answers can replace a request without changing the subject. A plan change can invalidate the subject even if the request ID has yet to change. In both cases the old request ends. A current request missing prerequisites can still wait.

### Two delivery orders

`TestSupersededReviewRecovery` crashes the first worker, terminates its Pull execution and changes the item from v8 to v9 at head A. Two concurrent recovery attempts submit R8 from the pending record. Controlling when its isolated worker starts gives two schedules.

| Worker crash | First task for R8 | R8 launches and fixes | R9 launches and fixes |
| --- | --- | --- | --- |
| Before the start RPC | Before the replacement Pull starts | 0 and 0 | 1 and 1 |
| After Temporal accepted the start | After R9 has returned changes requested | 0 and 0 | 1 and 1 |

The replacement uses the stored Pull definition and input, the same workflow ID, a fresh Temporal run ID and the same reviewer revision. It waits for v9 readiness before claiming R9. R8 keeps its original subject and open finding F1, with no verdict. R9 carries F1 forward. The fixture loses both the R9 claim reply and the fix reservation reply. The stored lists of scripted launches and fix reservations each contain only `[9]`.

**Limits.** The test explicitly starts the replacement Pull and signals it after the verdict. The [lost wake experiment](#recovering-a-verdict-after-a-lost-wake) tests how to discover an unconsumed verdict after the owner dies. The scripted launch and verdict commit in one PostgreSQL transaction. A real provider can receive a request after the database check, charge for it and lose the reply. This test cannot establish exactly-once billing. No paid agent runs, builds or GitHub writes occur. The operation contract and test graphs changed. The interpreter and Studio are unchanged.

## Recovering a verdict after a lost wake

**Keep a verdict discoverable until Pull records what it did with it.** A successful signal can reach a workflow that dies before its first task. A completed workflow can also leave a record that looks unfinished. The first test run reproduced the second problem for approvals. Pull returned `approved` and the next scan still found work. Changes requested already had a durable fix reservation.

[Crash and delivery tests](../cmd/server/verdict_wake_test.go) · [Pull operations](../cmd/server/review_request_test.go) · [Pull graph](../cmd/server/testdata/pull-review.json)

Run against local Compose.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^Test(PendingVerdict|LostVerdictWake)$'
```

The fixture links the pull record to its stored workflow ID. A scan reads the aggregate, pinned graph and input from PostgreSQL without a caller-supplied pull ID. It checks the same conditions as `ReadPull`. The current claimed request must match the full subject and prerequisites must be ready. An approval also requires no open findings. A request remains pending until its ID appears in the corresponding approval or fix records.

The graph now routes an approval through `RecordApproval`. That operation and `ReserveFix` lock the record, compare the request and revision, recheck eligibility and commit the matching decision once. A retry can return the existing result. The approval records that Pull consumed a verdict. Merge authority remains separate.

### Failure sequence

1. Review finishes request 8. Omit the entire verdict wake and terminate the sleeping Pull before its timer fires.
2. Scan twice. Both calls to Signal-With-Start reach one replacement. Hold its queue idle and terminate that replacement before it reads anything.
3. Capture a delayed scan. Run another scan and start the worker. The next replacement records its decision, loses the activity reply and retries. A new scan finds nothing pending.
4. Deliver the delayed scan after completion. Temporal starts another execution under the same workflow ID. It returns the recorded outcome. The next scan still finds nothing pending.

| Verdict | Scripted reviewer launches | Approval records | Fix reservations |
| --- | ---: | ---: | ---: |
| Approved | 1 | 1 | 0 |
| Changes requested | 1 | 0 | 1 |

The late execution is why the test counts decisions by request ID separately from Temporal runs. A scan made before settlement can still arrive after settlement. A separate test adds a blocker or changes the plan after an approval becomes visible and checks that the operation refuses it.

**Limits.** This is a single-pull fixture with manually stepped scans and real Temporal terminations. It shares the worker bindings and services across executions. It does not poll the production GitHub owner, exercise a process outage, launch a paid reviewer, run a fix or merge a pull. The scan recovers actionable verdicts only. It cannot discover every other reason a pull might need attention.

## When stale scans arrive in a burst

[Executable test](../cmd/server/stale_scan_test.go) · Run `DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^TestStaleScanFlood$'` with local Compose.

Capture a scan for R8's changes-requested verdict, then terminate Pull. Answers open R9 on the **same head, item and plan**. Keep its prerequisites unapproved. A delayed scan can wake the owner, but the payload carries only the pinned graph and pull key. Its first pass must reread R9. The test queues 32 copies before polling, verifies no claim or decision, then grants readiness. Review waits for the disposition of F1 before approving R9.

| Delivery order | Pull runs | Activity schedules | History events |
| --- | ---: | ---: | ---: |
| 32 queued stale signals and two current wakes | 1 | 22 | 181 |
| Four old scans sent serially, each after the previous completion | 4 extra | 36 | 240 |

Both repetitions gave these counts. History belongs to Pull only. The first row includes useful work, including claim and approval. The second row measures avoidable work after settlement. Each serial late submission cost nine scheduled activities and 60 history events here. Counts depend on the graph, runtime and when signals arrive. The test requires distinct executions in the serial case and one shared owner for the queued burst. It reports the costs without making those exact event totals a compatibility promise.

R8 retained its original verdict. The launch ledger contained `[8,9]`, the approvals contained `[9]` and there were zero fix reservations. Fresh scans saw nothing pending before each serial delivery. A practical next comparison is to recheck the request ID and unsettled state immediately before sending a delayed wake. Keep the transactional checks because state can still change after that read.

## Child result delivery

Run `DURABILITY_INTEGRATION=1 go test -count=1 -v ./internal/runtime -run '^TestContributionTransport$'`. The [comparison](../internal/runtime/contribution_test.go) isolates one join with two attached leaves from Score tree. Both modes use the same six records, mapped in activities and reduced in partition order. The signal version targets an exact parent run and waits for signal acceptance before child close. The parent can then drain buffered contributions, filtering by path and attempt. Both transports wait for child cleanup.

| Case | Parent events | Sum of protobuf event bytes | Observation |
| --- | ---: | ---: | --- |
| Completion futures | 26 | 12,800 | Sum 21 |
| Signals | 31 | 13,614 | Sum 21 |
| Stale and duplicate signals | 39 | 14,755 | One stale attempt and one duplicate ignored, sum 21 |
| Missing signal | 24 | 11,684 | Missing result reported at join |
| Cancel two blocked leaves | 24 | 11,472 | Both children closed, 248 ms from first cancellation request to last close |

All five peaked at two open children. Counts and timings vary with workflow task batching. Prefer completion futures for this attached topology. Early parent completion with detached children would need a different ownership and timeout model.

## RustFS patch evidence

The [host contract](../internal/review/factory.go) supports two complete shapes. The original factory keeps its inline string fields for previously saved workflows. To try the reference version, change both `patch` and `tests` on `FactoryState` to `{"optional":{"artifact":"string"}}`. Both are absent before their producer runs. A mixed contract fails compilation. The following reproduces the opt-in version without modifying the example.

```sh
jq '.types.FactoryState.record |= (.patch = {"optional":{"artifact":"string"}} | .tests = .patch)' \
  examples/factory.json > .local/factory-refs.json
go run ./cmd/flow verify examples/scenarios/factory.json .local/factory-refs.json examples/factory-input.json
DURABILITY_INTEGRATION=1 go test -count=1 -v ./cmd/server ./internal/runtime \
  -run '^Test(FactoryEvidenceHistory|EvidenceIntegrity|EvidenceRollover|EvidenceCost|SDKStorage)$'
```

The offline verifier explored 300 states and 299 transitions with no violations. It builds synthetic references locally. The [factory experiment](../cmd/server/evidence_test.go) ran two fixture factories on a temporary repository. Each built a failing patch, tested it, repaired it and collected three fixture votes. Both reached ready after two rounds. Both histories replayed offline.

| Representation | Parent events | Sum of protobuf event bytes | Single replay |
| --- | ---: | ---: | ---: |
| Inline | 185 | 73,073 | 12.84 ms |
| References | 188 | 50,730 | 2.62 ms |

References cut the measured bytes by 30.6%. The second replay benefited from a warm process. A single pair of timings cannot predict the replay speedup. The test checks that the patch and passing test transcript are absent from the reference history.

The [activity adapter](../internal/runtime/evidence.go) uses conditional creation under a kind and SHA-256 digest. It validates an existing object before accepting a duplicate write. An activity reconstructs the expected address from its host-owned review record, validates the size, digest and type and passes only verified content to the consumer. Graph-controlled keys never direct object reads. PostgreSQL still retains one copy per round for the UI, downloads and independent comparison.

The [integrity checks](../internal/runtime/evidence_test.go) rejected a missing object, equal-length corruption and an attempt to overwrite corrupt evidence. A separate 32 KB fixture crossed Continue-As-New by reference. The second run resolved the patch. Both histories replayed after removing only that temporary object, without any activity implementation. This establishes replay of completed reads. A new read still needs the object. Keep objects for the lifetime of all consuming chains and the replay window. There is no automated deletion policy yet.

### Four readers and a shared patch

The [transport probe](../internal/runtime/evidence_cost_test.go) sends one synthetic patch to a tester and then three concurrent reviewers. Only digests come back. The inline history contains the body five times, once in the workflow input and once per scheduled activity. The reference history contains zero bodies. The four verified reads happen in activities. Fetched bytes exclude protocol overhead.

| Patch bytes | Inline history | Reference history | Bytes fetched by reference | Inline replay µs | Reference replay µs |
| ---: | ---: | ---: | ---: | ---: | ---: |
| 64 | 3,574 | 4,399 | 256 | 104 | 141 |
| 256 | 4,530 | 4,400 | 1,024 | 311 | 118 |
| 1,024 | 8,390 | 4,395 | 4,096 | 99 | 173 |
| 8,192 | 44,232 | 4,396 | 32,768 | 106 | 66 |
| 32,768 | 167,138 | 4,719 | 131,072 | 170 | 75 |

History sizes use the serialized protobuf History including its framing. Replay times are medians of five warm in-process trials after one discarded run. They exclude cloning and activity I/O. Scheduling and task batching vary. In another trial the 32 KiB reference history measured 4,414 bytes. The tiny payload cost more to reference than to inline. There is no universal threshold or consistent timing advantage here.

The full two-round factory repeated at 73,071 inline versus 50,386 reference event bytes. Both retained the two patches in the review record. Inline bodies also appeared in five effect rows and twelve event rows, which have corresponding RustFS event objects. With references those counts were both zero. These are logical rows containing patch text, not physical storage estimates.

### Go SDK external storage

The [test driver](../internal/runtime/sdk_storage_test.go) implements the [Go SDK storage interface](https://docs.temporal.io/develop/go/data-handling/external-storage) for SDK 1.53.0. It serializes protobuf envelopes into a unique RustFS prefix and uses a 4 KiB threshold. The same four readers received a 32 KiB inline argument transparently. All returned the expected domain digest. Driver calls are distinct from the underlying S3 requests, including reads to check duplicate writes.

| Transport | History bytes | Live reads | Reads on completed replay | Replay after object removal |
| --- | ---: | ---: | ---: | --- |
| Explicit artifact | 4,719 | 4 | 0 | Passed in the rollover test |
| SDK claim | 5,189 | 9 | 5 | Failed during claim retrieval |

The SDK made five store calls for a single distinct object. The client, activities and replay worker need access to the driver for their respective payloads. The original workflow sees an ordinary string. Keep the explicit artifact type where graph authors need a digest, schema and size or where completed histories must replay offline. The driver is a compatibility test only. The API and worker have no transport offload enabled.

### Retention decision

Follow [Temporal's lifecycle guidance](https://docs.temporal.io/external-storage#lifecycle-management-for-external-storage) for SDK claims. Explicit digests may be shared across unrelated chains and can survive rollover unchanged. Object age alone cannot prove that the last reader has finished.

1. Treat a reference as live while any consuming chain is open, including pending starts, pending children, retries and unanswered Questions. Preserve any separate download or audit hold.
2. After the last consuming chain closes, retain through the longest applicable namespace retention, replay or manual recovery window. A new consumer extends that deadline.
3. Before implementing automatic cleanup, track references and in-flight uploads durably. Mark candidates, wait through a grace period, then recheck under the same exclusion used by writers. Keep objects with unknown ownership. Include an orphan pass for a crash after upload but before recording the reference.

No background deletion is enabled. Only fixtures with exclusive, generated keys remove their own temporary objects. An initial cleanup experiment should report candidates without removing shared evidence.

## Picking up the local changes

For a coordinated restart, pause new submissions and stop the old poller. Start the rebuilt server so goose applies migration 009 before the new worker queries `start_pending`. Start the rebuilt worker with `CancelBeginV2` registered, then resume submissions. Avoid overlapping a worker that predates the cancellation guard with the new server. An old poller can accept a delayed start after the new server has canceled it. The isolated tests do not upgrade the running Studio binaries or migrate its shared database.

## Overnight handoff

First pass, 2026-12-31 05:14 UTC. Local commits `e06d43e`, `71ca826` and `1481a1d` cover upgrade and rollover, crash recovery and signal comparison respectively. The initial RustFS change landed in `90b04d7`. The Go suite, vet, race checks on the touched packages, web type check and build passed. A local Chrome check supplied two synthetic run IDs to the event view and verified grouping, jumping to step two and a matching Temporal history link. The live Question test separately verified the database trace. The running shared server and worker were left on their existing binaries. Migration 009 ran only in disposable schemas.

Continue with isolated checks. The first pass used this checkout because the runbook path was absent and the peer launcher clones the remote, which lacks the local implementation. Recheck that assumption before sending work to a peer.

1. In `9e26c34` the short deadline, missed wake, pull rollover, existing pull pipeline and replay checks passed. The separate 4h20m deadline test also passed. See the overnight result below.
2. Start cancellation passed in `53b1a4c`. The interrupted builder, fix, panel, review and Judge checks passed using only counted fixtures in `b726a03`.
3. Repeat the integrated checks after a gap, compare observations with this log and document any variance. Remaining checks worth doing with fixtures include a lost command wake after approval and an interrupted recovery delivery. Also check cancellation when the projection store is offline. Keep focus on durable semantics. Avoid adding production infrastructure for hypothetical failure modes.

Run the sixteen existing integration checks in a single invocation on a local Mac with Compose. The factory uses an isolated Git checkout and the host's sandbox-exec. Preserve the output in an ignored log and extract the evidence here. Exclude opt-in provider tests.

```sh
DURABILITY_INTEGRATION=1 go test -count=1 -v \
  -run '^Test(QuestionUpgrade|QuestionRollover|DeadlineAcrossWorkerLoss|PullRollover|StartRecovery|CancelStart|CancelDuringBegin|JudgeCrashRecovery|FactoryAndPanelCrashRecovery|TurnHeartbeatLoss|ContributionTransport|FactoryEvidenceHistory|EvidenceIntegrity|EvidenceRollover|EvidenceCost|SDKStorage)$' \
  ./cmd/server ./internal/runtime
```

All eight checks passed together on 2026-12-31 at 05:14 UTC. The server package took 61.73 seconds and runtime took 18.42 seconds. The local log is `.local/durable-integrated.log`.

The 05:37 UTC repeat in `.local/durable-expanded.log` passed 14 checks together (149.71 s server, 43.05 s runtime). The separate size and SDK comparison passed in `.local/durable-sizes.log` (`7f881eb`). The future join took 23 events this time, down from 26. Signal delivery still took 31 events. Cancellation lag increased from 248 ms to 1.43 s, with both blocked children closed. The Go suite, vet and race checks on review, runtime and server passed following the reservation changes.

At 05:44 UTC all sixteen checks passed together in `.local/durable-sixteen.log` (121.16 s server, 24.14 s runtime). The pull repeated at 89 steps, two repairs and one Question. The short timer produced one reminder and the missed withdrawal left no pending command. The SDK repeated at five stores, one object, nine live retrieves and five replay retrieves. The child cancellation lag was 542 ms. Offline replay includes the historical startup cancellation. Startup races passed twice under `-race`. The heartbeat and both storage probes passed separately under `-race`. Full Go tests and vet passed.

### Overnight result

On December 31 the worker for queue `durable1798694682709306000` stopped at 05:24:46 UTC. The test observed TimerFired before restarting the worker at 09:44:43 UTC. The replacement issued exactly one reminder. The sweep recovered a withdrawal committed without a wake. The Question ended Withdrawn across four Temporal runs with zero pending commands. `TestDeadlineAcrossWorkerLoss` passed in 15,603.68 seconds (`.local/durable-soak.log`). This exercised worker loss while the test supervisor, Temporal and PostgreSQL stayed available.

The scheduled follow-up ran once in a workspace without this checkout and paused. It made no changes. The local outage test ran independently. The additional checks in item 3 above remain open.

### Read-only evidence report

[Query and integration test](../internal/runtime/retention_report_test.go)

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./internal/runtime -run '^TestRetentionReport$'
```

Four exclusive fixture objects in RustFS, two initial Temporal chains sharing a patch, a late third chain and ten read-only PostgreSQL snapshots. Each chain registers the reference before submitting its start. Its queue waits for a worker, then rolls over once and verifies the same patch from an activity. The harness records closure only after seeing the new run ID and expected digest. The clock and retention windows are synthetic.

For each consumer compute its close tick plus the longest of its namespace, replay and recovery windows. Keep the largest deadline across consumers. An open reference, hold or upload takes precedence. Unknown ownership never makes an object a candidate. For a known abandoned upload with no references, wait three ticks from confirmed abandonment. That confirmation is injected. A missing reference alone does not prove abandonment.

| Tick | Shared patch | Reason |
| --- | --- | --- |
| 0 | live | A and B registered before either worker starts |
| 4 and 5 | live | A closed at 1, B still open |
| 11 and 14 | window | B closed at 7 with four ticks to retain. A's fourteen-tick replay window still applies |
| 15 | candidate | A's deadline reached |
| 16 | live | C arrived after the candidate report |
| 23 | window | C closed at 17 with seven ticks for recovery |
| 24 | hold | An independent hold remains |
| 24 again | candidate | Hold released |

The orphan fixture began as an upload, was marked abandoned at tick 2, stayed in grace at 4 and appeared as an orphan at 5. A separate in-flight upload and an object of unknown ownership stayed protected in all ten reports. The test verified all four bodies after the final report. Only teardown removes the keys created exclusively for that run.

The query sees only an explicit inventory and temporary reference records. It neither scans the shared bucket nor discovers all consumers. It tests explicit patch references, not SDK storage claims. The late reader demonstrates why a report is insufficient authority for deletion. A separate candidate grace period, writer coordination and recovery from a crash between storage and metadata changes still need testing.

### A late reader at the cleanup boundary

[PostgreSQL schedules](../cmd/server/retention_lock_test.go) · [Related repair reservation race](simulators.md#can-a-retired-failure-still-reserve-work)

```sh
DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestRetentionLock$'
```

Suppose the grace period has elapsed. Model the final decision with a boolean on a fixture object, and each consumer with a foreign key to the object. A mark and a registered reader for the same object is the violation. The experiment never deletes an object. Each schedule waits for PostgreSQL to report a blocked transaction before releasing the competing lock.

**Writer first.** Lock the object, insert a reader without committing, then start the collector. All five schedules commit the reader. The collector wants to mark only an unchanged object with no readers.

| Collector | Mark committed | Observation |
| --- | --- | --- |
| Read Committed, UPDATE with NOT EXISTS | Yes | The statement started before the reader committed |
| Read Committed, lock first, then check in a separate statement | No | The second statement saw the reader |
| Repeatable Read, lock first, then check | Yes | The transaction still used the old snapshot |
| Read Committed, writer increments object epoch, compare with original epoch | No | The object row itself changed |
| Repeatable Read, same epoch change | No | Serialization failure 40001. The test rolls back |

**Collector first.** Lock the object and mark it. Before committing, let the writer select an unmarked object for registration. A plain INSERT SELECT waited on the foreign key and still registered a reader. The referenced row existed. Adding FOR UPDATE to the writer's selection made it recheck the mark and register zero readers under the local default isolation.

The two failures coexist with real lock waits. A mark protocol needs cooperation from both paths. In this fixture a separate check after taking the lock under Read Committed protected the collector, and a locking selection protected registration. Comparing an epoch only helps if every relevant writer advances it. A serialization failure needs a new transaction and a fresh decision. No automatic retries, object store mutations or production retention changes are part of these schedules. An unresolved external deletion would still need protection against reusing the same key.

## A durable Retry-After deadline

[Fixture operation and validation](../cmd/server/retry_after_test.go) · [Typed v2 graph](../cmd/server/testdata/retry-after.json) · [Existing factory read](../internal/runtime/factory.go)

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^Test(RetryDeadline|RetryAfter)$'
```

A local service returns HTTP 429 with a delay. The test adapter accepts exactly one header containing a positive decimal delay or a future date accepted by Go's HTTP date parser, at most one minute ahead. This budget is a fixture choice. A delay in seconds is rounded up to a whole Unix second to avoid an early request. The effective wait may be almost one second longer. Missing, duplicate, signed, fractional, zero, overflowing, expired and over-budget values fail closed. The date and numeric boundary cases use a fixed clock.

The operation stores one absolute deadline in PostgreSQL and returns a typed deferred outcome. An ordinary wait node sleeps until a signal or timer. Every pass checks the current head flag and stored deadline before contacting the service. The fixture allows one provider-directed deferral. A second 429 ends the run as exhausted. A separate Failsafe policy retries a transient 503 once inside an activity.

| Intervention | Activity attempts | HTTP requests | Fetch visits | Result |
| --- | ---: | ---: | ---: | --- |
| Stop worker after TimerStarted, restart after TimerFired | 2 | 2 | 2 | done |
| Early wake, one pass per Temporal run | 3 | 2 | 3 | done across three runs with one deadline |
| Cancel after timer starts | 1 | 1 | 1 | canceled |
| Supersede head and wake | 2 | 1 | 2 | superseded |
| Invalid delay of 2s | 1 | 1 | 1 | invalid |
| Second 429 | 2 | 2 | 2 | exhausted |
| 503 then 429 then success | 2 | 3 | 2 | done |
| Lose activity result after recording deadline | 3 | 2 | 2 | done |
| Lose result before recording deadline | 2 | 2 | 1 | done, second request too early |
| Record a pending read first, then lose result before recording deadline | 2 | 1 | 1 | uncertain |

Count attempts on entry to ReadFixture, HTTP calls at the server and fetch visits from the persisted running events for that node. Exclude the end node and bookkeeping activities. The test compares the time of later HTTP requests with the first accepted deadline. The response-loss cases inject retryable activity errors at the two storage boundaries. The original 429 reached the worker in both cases.

**Failure window.** With a 30-second hint lost before persistence, the next activity attempt made an early request inside the same graph visit. Recording pending before that GET stopped the repeat but left the outcome uncertain. A timer can recover only the delay that was recorded. The pending variant demonstrates a tradeoff, with no automatic resolution or concurrent reader protocol.

The broker and production factory are unchanged. This experiment uses one isolated HTTP endpoint and a database flag for supersession. It does not model shared rate limits, clock skew, worker loss during an actual network call or the semantics of retrying a paid request.

## A Question behind provider traffic

With local Compose running, use `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestProviderCapacity$'`. The [capacity fixture](../cmd/server/capacity_test.go) opens a real Question in a disposable schema and waits for it to sleep. A separate load workflow submits four activities to two slots. A loopback server returns 503 on each first call. Failsafe retries once inside the same activity and the server holds the retries open.

1. **Shared.** Submit a fixture answer, signal the Question and wait until Temporal shows a scheduled activity behind the two occupied slots. Hold those slots one more second. This is an injected lower bound.
2. **Isolated.** Give the provider worker its own queue. Keep both calls blocked until the Question returns Answered.
3. **Worker loss.** Exit a disposable provider process with both calls open. Wait for both connections to close. Submit the answer and wait for Answered before starting a replacement provider worker. The two outstanding activities time out after ten seconds. The replacement serves the two queued activities.

Measure database submission through commit, then commit through Question workflow completion including the wake. For each execution take the maximum scheduled-to-started interval from Temporal activity history. The Question measurement includes setup. The provider measurement includes the second pair waiting for capacity.

| Three runs, rounded milliseconds | Submit | Commit to answer | Max Question queue | Max provider queue |
| --- | ---: | ---: | ---: | ---: |
| Shared | 5–36 | 1203–1598 | 1024–1095 | 1099–1260 |
| Isolated | 4–19 | 582–968 | 35–116 | 644–1052 |
| Worker loss | 3–4 | 777–993 | 47–86 | 836–1068 |

All nine executions peaked at two concurrent held requests and counted eight HTTP calls, two per input. Temporal retries were disabled. Each process exit left two timeouts and zero extra requests. In isolation the Question always completed while the calls were still held or the worker was absent. A fast database receipt alone did not predict answer latency.

**Limits.** These are local observations with deliberately different release points and extra slots on the isolated worker. They establish ordering under saturation. They do not estimate throughput or a latency guarantee. Process exit closes local sockets. A remote service could still finish work. The fixture models an active session with HTTP and does not exercise a model sandbox, a machine outage or cross-worker quotas.

## Which approval did the receipt acknowledge?

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestApproval(Update|Inbox)$'` with local Compose. The [test workflows](../cmd/server/approval_update_test.go) share a decision rule for one approval. A command names an invocation, evidence digest, generation and expiry. The waiting invocation is publish. Evidence advances from A at generation 1 to B at generation 2. Expiry at the fixture clock tick is too late.

### Tracked Update

Start without a worker. A 300 ms caller deadline elapsed without an acceptance receipt. Start the worker and send the same Update ID again. Discard the accepted handle, query the active wait and send the duplicate. While the handler was blocked the query still showed A with no decision. Advance to B and release the handler. It reported stale. The current command applied and a fresh handle recovered its result.

The first timeout check was too strict. One run received a service cancellation before the local context reported its own deadline. Check the SDK's typed timeout or cancellation result. It leaves the server outcome unknown.

| Same business ID, different payloads | Reply for B | Reply for A | Stored approval |
| --- | --- | --- | --- |
| Use business ID as Update ID, send B then A | applied | applied | B |
| Continue-As-New carrying B, send A then B | conflict | conflict | B |
| Include a digest of the command in the Update ID, either run | already applied | conflict | B |

The misleading replies came from reusing a transport result. The second payload did not change the decision. The alternate transport ID lets both commands reach the same business check. It still needs a record of the accepted command across rollover. New command IDs with obsolete evidence, expired evidence and a second current approval returned stale, expired and closed respectively.

### PostgreSQL command plus wake

Before starting a worker, commit the old command and send its ID. Change the waiting evidence to B. Submit the current command twice and try a different payload under its ID. Both identical submissions returned received. The conflicting payload returned conflict before execution. Start the worker. A transaction locks the current evidence, checks the command and commits state and receipt together. The old command returned stale. The B command returned applied after two wakes and again after a third wake across rollover. Reusing the ID for A still returned conflict.

**Implication for Studio.** Show received or accepted while waiting for the decision. Resolve a disconnected caller by matching the complete command to its stored receipt. Display the current generation and digest beside stale decisions. For a wait already owned by a database record, the inbox can acknowledge intake during worker downtime and preserve conflicts across executions. An Update can expose progress through a query when the worker is available. Neither path here changes Studio or grants publication authority.

**Limits.** One synthetic invocation, one workflow chain per path and a fixed clock. The Update carries only the applied command across rollover. The inbox keeps every payload and terminal result. These examples use explicit wake delivery and controlled rollover after processing. They do not test lost signals during rollover, inbox recovery scans, retention, authorization or latency under contention.

### A wake buffered behind rollover

The [rollover probe](../cmd/server/inbox_rollover_test.go) isolates delivery from the approval predicate above. Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestInboxRollover$'`. Commit one pending command. Before polling the first workflow task, send the signals in the order below. The test workflow immediately continues as new on roll and deliberately leaves any trailing signals unread. Inspect the closed history, scan the table once and send a fresh wake for a pending row to the current execution.

| Signals in old history | Old activities scheduled | Scan found pending | Activity attempts across both runs | Committed effects |
| --- | ---: | --- | ---: | ---: |
| yes, roll | 1 | No | 1 | 1 |
| roll, yes | 0 | Yes | 1 | 1 |
| roll alone | 0 | Yes | 1 | 1 |
| roll, yes and lose recovery result | 0 | Yes | 2 | 1 |
| Same loss with blind retry | 0 | Yes | 2 | 2 |

Temporal accepted the wake behind roll. The SDK warned about an unhandled signal. To the database scanner that trace looked identical to no wake at all. Retiring the row as soon as signaling succeeds would lose work. Keep it discoverable through application and include the receipt in the local effect's transaction.

Here the effect is one PostgreSQL increment. Guarding it with `applied=0` made the retry harmless after a post-commit error. A local receipt cannot make a separate remote effect atomic. The scanner handles one row at an explicit barrier. This leaves continuous dispatch, competing scanners and destination-side reconciliation outside the test.

## A delayed green check after dismissal

[Five schedules](../cmd/server/conclusion_test.go) with local Compose up. Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestDelayedConclusion$'`.

Publish a stored approval through the Temporal fixture and keep the review ID in PostgreSQL. Delay the associated green check write (revision 1). Dismiss that ID in simhub. Deliver the signed dismissal twice before the submitted event, or drop both dismissal notifications. Validate the fixture signatures and match the ID, commit, author and request marker. The submission is historical evidence. A delivered dismissal sends a negative decision (2). Optionally retain the ID as dismissed before evaluating the next read (3). Now deliver the first green write and inspect the check before a synchronized read (4).

Three PostgreSQL rows model independent destinations for the same check. One accepts any write. One requires the review ID to match. The third also requires the decision revision to increase.

| Dismissal evidence | Read at 3 | Green before delayed write | Green after delayed write |
| --- | --- | --- | --- |
| Retained | Current | None | Blind and ID only |
| Retained | Frozen approved | None | Blind and ID only |
| Delivered then forgotten | Frozen approved | All | All |
| Missing | Current | None | Blind and ID only |
| Missing | Frozen approved | All | All |

Each schedule left exactly one forge review. A synchronized comparison cleared green everywhere. It did not undo the interval of false eligibility.

Two separate obligations follow for this model. First, ensure an earlier check update cannot replace a later one. A dismissal retains the original review ID, so equality does not order those writes. Second, prevent a stale listing from issuing a newer success against an observed dismissal. The fixture assumes dismissal is final for that ID. If the webhook is missing too, neither local rule detects the change until another source reveals it.

The destination comparison is hypothetical. The fixture supplies a trusted sequence and one fixed subject. It makes no assertion that a live Checks API supports conditional writes or orders different runs. Signature verification uses a fixture secret and the GitHub Go library. No App, production webhook listener or real merge participates.

## Which run is waiting for approval?

[Visibility test](../cmd/server/wait_visibility_test.go) using Temporal CLI 1.9.1 and its in-memory server 1.32.0. The SDK starts and stops a separate local server on a free port. Only that process receives two keyword attributes, FixtureKind=release and FixtureWait=approval. No workflow arguments, digests or operator text go in either attribute.

```sh
VISIBILITY_INTEGRATION=1 mise x aqua:temporalio/cli@1.9.1 -- go test -race -count=3 -v ./cmd/server -run '^TestWaitVisibility$'
```

1. Start a run with both attributes before any worker polls. The approval list already found it. A direct wait query reached the 300 ms caller deadline. The label alone cannot confirm a worker is ready.
2. Start the worker and roll from A generation 1 to B generation 2. The new run inherited both attributes. Filtering only by workflow ID, kind and wait returned two rows. Adding Running selected the successor.
3. Query the predecessor by run ID and query the current execution by workflow ID. Submit A against the successor and receive stale. Submit B and receive applied. The current query showed that command. The predecessor never reported the applied command.
4. Leave the workflow running after the decision so closure cannot clean up a stale list entry. Poll for visibility convergence.

| Handoff and index behavior | Old run query | Current query | Running approval rows after application |
| --- | --- | --- | ---: |
| Copy the next state, retain category | A / 1 | B / 2 | 1 |
| Copy the next state, explicitly unset category | A / 1 | B / 2 | 0 |
| Mutate the queried state before rollover, unset category | B / 2 | B / 2 | 0 |

The last row surprised us. The predecessor's query handler read the same variable the workflow changed while preparing its successor. The new value appeared on the old run even though only the successor accepted the command. A query by run ID does not reconstruct an earlier decision point. Preserve historical receipts and their subject separately.

For Studio, use a filtered list to discover candidates and show which run supplied a diagnostic query. Keep a timed-out query distinct from an absent wait. Present the business receipt against the submitted generation even when another run is current. The fixture uses the [approval decision function](../cmd/server/approval_update_test.go), a separate probe workflow and no Studio changes. It waits for known list results and does not measure index propagation latency.

## Can Studio reconstruct a Question receipt?

Run [TestQuestionReceipt](../cmd/server/question_receipt_test.go) with Compose up and `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestQuestionReceipt$'`. This calls the actual Question store directly in a fresh schema. The [HTTP handler](../cmd/server/v2.go) returns the freshness flag from Submit as accepted. A fresh submission can still be rejected by AcceptAnswer.

Open a reserved Question. Two identical answers lack the required local presence. Give them distinct delivery IDs. Process the first to rejection. Receive the second, then withdraw before its AcceptAnswer call can commit. That call returns Superseded. Withdraw removes the pending candidate. Repeat with the IDs exchanged.

| Order | Receipt for a | Receipt for b | Latest state |
| --- | --- | --- | --- |
| a then b | Rejected | Withdrawn | Withdrawn |
| b then a | Withdrawn | Rejected | Withdrawn |
| Valid a then valid replacement b, same text | Applied | Applied | Answered |

The first two cases produced **identical evidence** when comparing the Question state and dirty flag, deliveries by ID, effect results by token and wakes by sequence. The comparison ignores run IDs and clock fields. Delivery rows retain both payloads. Their keys do not establish order. Candidate identity disappears before the store saves the settled state. The effect snapshot omits it too. A viewer cannot reliably assign the rejection to a delivery from those records alone.

A test-only trigger retained the prior candidate ID as it disappeared and recorded the outcome in the same transaction. The two orders now differed. Repeating submissions and replaying the same activity token produced no extra receipt. A forced receipt key collision rolled back acceptance. The candidate remained pending at answer version zero, with no wake or acceptance effect. Removing the injected collision allowed the same activity to succeed and the second valid command to replace the answer.

This covers answer candidates and a withdrawal during validation. A production receipt would need a reason and the relevant subject and answer versions. The experiment adds no migration, listener or UI. It gives no basis for inventing missing historical outcomes.

## Replacing the answer after Review finishes

Run [TestReplacementAnswer](../cmd/server/replacement_test.go) with local Compose up and `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReplacementAnswer$'`.

The fixture maker and provider are the same, so ChooseReviewer selects the operator. The existing Review store opens a reserved Question. Submit a valid answer and then a replacement using the correct answer version. Vary the point where Review reads. Inspect the server's pendingRecords query after the second decision. Finally force ReadReview even if the query found no work.

| Answers in order | First Review read | Listed for another pass | Counted after final read | Consumed / latest wake | Would use approval |
| --- | --- | --- | --- | --- | --- |
| approve → changes | After both | Yes | changes | 6 / 6 | No |
| approve → changes | Between answers | No | approve | 4 / 6 | No |
| approve → changes | Replacement pending | No | approve | 4 / 6 | No |
| approve → approve | Between answers | No | approve | 4 / 6 | No |
| changes → approve | Between answers | No | changes | 4 / 6 | No |
| unclear → approve | Between answers | Yes | approve | 6 / 6 | Yes |
| approve → changes without presence | Between answers | No | approve | 4 / 4 | Yes |

**Observed behavior.** [Review consumes](../internal/review/store.go) the newest unconsumed wake while Asking. An unclear answer leaves it Asking. A valid verdict finishes it. A finished Review keeps its original decision even after a forced read. In the pending case it finished with a counted approval while the replacement was already waiting for validation. The [server scan](../cmd/server/v2.go) considers a later wake for an otherwise clean Review only while Asking.

**Test-only policy.** The last column requires a counted approval, no pending candidate and consumption through the latest settled wake. The repeated approve shows why comparing text misses a new decision. The rejected replacement generated no new wake, preserving the earlier approval under this rule. Wake numbers are Question transition sequences, separate from answer versions.

A product decision remains. If a review is historical, keep its receipt and decide separately whether a later answer requires a new request or stops publication. If replacements must affect pending work, a wake to a finished Review alone is insufficient. The comparison is a read, with no lock covering a later effect. This trial invokes the real stores directly and checks the dispatcher query. It runs no model, workflow worker or merge.

## A new answer beside an old wake

Run [TestAnswerLock](../cmd/server/answer_lock_test.go) with Compose up and `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestAnswerLock$'`.

Suppose Review counted approval at wake 4. Submit a replacement saying changes. Hold a SHARE lock on the isolated schema’s question_effects table so the real AcceptAnswer transaction blocks saving its effect after updating the Question and before inserting wake 6. Start a locking reader. Confirm both waits with pg_blocking_pids, then release the barrier. Establish all three connections before the first pg_stat_activity sample. An earlier harness timed out trying to observe a backend opened after that sample.

| Read | Pending | Answer version | Maximum wake | Would a test for no pending answer and wake 4 pass? |
| --- | --- | ---: | ---: | --- |
| Ordinary read during blocked insert | Yes | 1 | 4 | No |
| SELECT FOR UPDATE with a wake subquery, begun before commit | No | 2 | 4 | Yes |
| Separate statement after acquiring the lock | No | 2 | 6 | No |

All five trials returned the mixed row. The Question transaction committed both changes together. The locking read picked up the updated row after waiting while the sibling lookup still saw its original snapshot. This breaks the [previous comparison](#replacing-the-answer-after-review-finishes) if converted directly into a single locking query.

For this Read Committed fixture, locking the Question and then reading the dependent wake in another statement gave a consistent pair. Comparing an expected answer version to the locked Question itself would also have caught 1 → 2. This trial models a consumer already at 4 and leaves Review and publication untouched. Holding the lock through a local decision cannot order a subsequent external write.

## Which prior answer gets offered?

Run [TestPriorAnswer](../cmd/server/prior_answer_test.go) with Compose up and `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestPriorAnswer$'`.

Settle two reserved Questions with matching subject, prompt and assignee. Call their answers old and new. Seed updated timestamps two hours and one hour ago respectively. A third Question with a live launch searches once, offers the stored result and receives enough. Invoke the store activities directly.

| Intervention | Offered | Source at withdrawal |
| --- | --- | --- |
| None | new | new v1 |
| Fresh ReadQuestion activity on old | old | old v1 |
| Retry original AcceptAnswer token on old | new | new v1 |
| Reject a replacement on old for missing presence | old | old v1 |
| Replacement pending on new before search | old | old v1 |
| Replace new between search and offer | new | revised v2 |
| Replace new after enough but before withdrawal | new | revised v2 |
| Replace new then restore its original text after enough | new | new v3 |

[FindAnswers](../internal/question/store.go) selects the most recently updated eligible record. ReadQuestion with a new token saves state and refreshes updated. Replaying an existing token returns the saved effect first. Rejection also saves state. None of those operations creates a newer accepted answer. A pending candidate excludes its Question, leaving the older match eligible. The read in this trial is a store activity, distinct from viewing a row in Studio.

Every target withdrew with the copied prior text and ID and no new answer of its own. The target's version validated enough, but the source could change independently. The copy is useful for explaining what the operator saw. It cannot identify which revision supplied identical text after a round trip.

If recency means last accepted answer, order by an acceptance fact that reads and rejections cannot change. If acceptance of a prior answer depends on it still being current, retain its source version and check that dependency at the decision boundary. Whether a pending replacement should suppress older matches too remains a separate choice.

## Whose partition result does Studio show?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestPartitionReceipt$'` with local Compose. The [receipt fixture](../cmd/server/partition_receipt_test.go) starts one Score tree map leaf directly with score 7. It leaves the initial running write alone. For terminal RecordPartition deliveries, either return an error before SQL or let SQL succeed and then return the same error. The latter models the caller losing confirmation. Inspect the children handler after closure. Only after Temporal failure, deliberately start a new run of the same workflow ID with identical arguments.

| Eval on first run | Terminal save errors | First Temporal outcome | Children after first run | Children after successful rerun |
| --- | --- | --- | --- | --- |
| Total 7 | One before or after SQL | Total 7 | Completed | No rerun |
| Total 7 | Three before SQL | Save failure | Running | Completed, second run |
| Total 7 | Three after SQL | Save failure | Completed | Completed, first run |
| Nonretryable failure | Three before SQL | Eval failure | Running | Completed, second run |
| Nonretryable failure | Three after SQL | Eval failure | Failed | Failed, first run |

A single lost reply cost a second save and no extra evaluation. Exhaustion produced three terminal attempts. An existing Eval error took precedence over the save error. Every new execution evaluated again and returned 7. The handler still returned one row in each case, even when that row belonged to a failed run.

[RecordPartition](../internal/runtime/hierarchy.go) accepts updates only while the row at logical run, step and path says running. A terminal row silently absorbs the new execution's initial and final writes. The [children query](../cmd/server/children.go) reads that row without consulting Temporal. Compare the recorded Temporal run ID with the execution under diagnosis before treating a terminal row as its result. An operator tool supporting reruns would need an explicit way to select an attempt and report disagreement. This test uses the handler directly and a deliberate standalone restart. It does not show automatic child restarts or a Studio retry action.

### Two closed workflows still marked running

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestPartitionClose$'`. Start the root partition this time and let it launch its attached leaf. Hold Eval after both initial writes. Send one request to the root. Await closure of both exact run IDs before inspecting PostgreSQL.

| Request | Temporal root and leaf | Both partition rows |
| --- | --- | --- |
| Cancel | Canceled | Canceled |
| Terminate | Terminated | Running |

Cancellation allowed each workflow to save its final record. Termination closed the attached child through the parent close policy and left both initial records intact. No lost SQL reply was necessary. A running row alone cannot establish that a child remains alive. A diagnostic reader can check the recorded run directly and report unavailable history separately. The barrier controls script delivery. The test makes no claim about cleanup of external effects.

## Two successful replies for one approval

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestDecisionDelivery$'`. The [two-gate fixture](../cmd/server/decision_delivery_test.go) exercises the existing Studio HTTP routes in process with PostgreSQL, a local Temporal server and InterpretV2. Stop the worker at gate one. POST each vote to the same pending step. Compare GET run detail before and after each submission, restart the worker and decode the actual signal payloads in history. When gate two appears, explicitly approve it.

| Gate one submissions while stopped | HTTP replies | Signals for step one | Result |
| --- | --- | --- | --- |
| Approve, decline | 200, 200 | Approve, decline | Reached gate two, completed |
| Decline, approve | 200, 200 | Decline, approve | Rejected at gate one |
| Approve twice | 200, 200 | Approve twice | Reached gate two, completed |

Each 200 echoed the submitted vote. The complete run detail stayed byte-identical while the worker was stopped. Only the first matching signal decided gate one. A future step before restart, an old step at gate two and a vote after closure returned 409 and added no signal.

**Change just the order of the checks.** Hold the first decline after its SQL check and before its signal. Submit approval, restart the worker and wait for gate two. Release the old decline. It returned 200 and history recorded the step-one decline after the approval. A new step-one request now got 409. The [workflow](../internal/runtime/v2.go) discarded the stale step and completed on the separate step-two approval.

The [HTTP response](../cmd/server/main.go) confirms signal submission. The run view during downtime cannot distinguish no vote, one vote and two opposing votes. Even a correct current-step check at intake leaves a window before delivery. A per-command explanation would need an identity and an outcome recorded where the vote is applied or discarded. Compare the [Update and inbox controls](#which-approval-did-the-receipt-acknowledge). This trial leaves the routes and Studio unchanged.

## Which clock closes a selection?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestSelectionOrder$'`. The [selection fixture](../cmd/server/selection_order_test.go) runs a two-node graph with a four-second select, calls the Studio selection endpoint and reads live history. In the two offline cases, stop the worker after TimerStarted. Observe both TimerFired and the release signal before restarting. Assert their relative order separately from the workflow result.

| Intervention | Release signal event | Timer fired event | HTTP | Output |
| --- | ---: | ---: | ---: | --- |
| Online | 18 | None | 200 | release |
| Signal before timer, both buffered | 18 | 20 | 200 | release |
| Timer before signal, both buffered | 20 | 18 | 200 | timeout |
| Hold Record reply for over five seconds | 12 | None | 200 | release |

The earlier history event won in both buffered orders. In the timer-first case PostgreSQL still reported selecting. The [handler](../cmd/server/v2.go) accepted the choice and Temporal stored it. The workflow timed out and the SDK reported an unhandled selection signal.

The last control holds the Record Activity after its selecting transaction commits. Wait five seconds from observing that row, submit release and observe the signal before allowing Record to return. No timer had started by the signal. [The interpreter](../internal/runtime/scope.go) starts its relative timer only when it enters select after the Activity returns. The displayed duration alone cannot supply an absolute deadline from the row timestamp.

These are local histories with deliberate event separation. They establish neither a simultaneous tie rule nor a wall-clock cutoff for requests. If a business decision expires at an absolute instant, specify where that instant is recorded and which observation of submission time counts.

## Can the same wait record reopen an old step?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestRecordRedelivery$'`. [The fixture](../cmd/server/record_redelivery_test.go) approves step one and waits for release at step two. Read the stored events through the Studio API. Call [Record](../internal/runtime/store.go) directly with a previously returned event. This injects the duplicate at the store boundary. It does not demonstrate Temporal sending an old delivery on this schedule.

| Intervention | Status | Last event | Decline step one | Release step two |
| --- | --- | --- | --- | --- |
| Enter step two | selecting | selecting | 409 | — |
| Repeat step-one waiting | waiting | selecting | 200 | 409 |
| Repeat step-two selecting | selecting | selecting | — | 200 |
| Repeat step-one waiting after completion | completed | completed | 409 | — |

The three-event trace remained identical during both repeats at step two. The workflow returned release. The terminal status guard protected the six-event completed run. Before completion, an insert conflict suppresses the event but the following UPDATE still writes status. The decision route looks for the highest waiting step and the selection route requires selecting status.

A test-only SQL control fed INSERT RETURNING into the status update. A fresh event updated one run and its duplicate updated none. Reapplying the old wait at step two now preserved selecting and the stale decline got 409. After forcing the original regression, the same control also suppressed a duplicate of the current event. Preventing regression and rebuilding an already inconsistent projection require separate handling. This control covers identical event keys only. It excludes object writes, NATS and competing new events.

## Can an older backlog hide a committed start?

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestSweepPage$'`. [The page fixture](../cmd/server/sweep_page_test.go) creates 100 dirty Questions at one old timestamp and one newer pending start. It uses [pendingRecords, wake and dispatchStart](../cmd/server/v2.go) against PostgreSQL. The Question client accepts signals without consuming work. The start client uses real Temporal on a private queue. The fixture drives explicit passes instead of sleeping between ticks.

| Scan | Observed |
| --- | --- |
| Oldest 100, three passes | 300 Question signals, 100 distinct recipients, start still pending |
| Resume by timestamp after eight attempts | Only the start remained ahead, skipping 92 unattempted ties |
| Resume by timestamp and run ID after last attempt | 100 distinct Questions reached and start completed on pass 13 |
| Insert an older Question behind the cursor after pass one | Missed through pass 13, reached on wrap to the beginning |

The production query always starts at the oldest row. Repeating that page cannot reach the newer start while all 100 earlier timestamps remain unchanged. The control limits each pass to eight attempts to model a deadline. It advances past the last attempted row even though the query fetched up to 100. It leaves dirty records eligible for another round. A cursor that only moves forward misses work that becomes visible behind it.

These are bounded schedules, with an in-memory cursor and no concurrent sweepers or restart. No latency threshold was measured. The trial demonstrates a possible backlog when redelivery succeeds but progress stalls. It does not show normally running Question workers leaving all 100 records dirty.

## A late wake changed the next offer

With Compose up, run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestLateQuestion$'`. [TestLateQuestion](../cmd/server/late_question_test.go) takes the [earlier store experiment](#which-prior-answer-gets-offered) through SignalWithStart and a real worker. Both Questions already have a submitted answer. Complete old, then new. The extra attempt to wake old either reads the row after completion or reads it before either run and reaches Temporal after both finish. A third matching Question calls FindAnswers.

| Extra attempt | Completed Temporal runs for old | Old answer version / wake rows | FindAnswers selected | By wake insertion |
| --- | ---: | --- | --- | --- |
| Fresh scan | 1 | 1 / 1 | new | new |
| Delayed signal | 2 | 1 / 1 | old | new |

All five repetitions agreed. The delayed call passed the dirty check before settlement and restarted the completed workflow. Its fresh read updated the row even though the answer stayed the same. Both schedules ended clean. Counting business wakes alone misses the changed recommendation.

The disposable schema adds a sequence to question_wakes. The comparison ranks only eligible current versions in this single matching pair. Their acceptances were serialized here. A sequence records allocation order, so this control leaves concurrent commit order open.

## Two acceptances in opposite commit order

Does the [wake comparison](#a-late-wake-changed-the-next-offer) also pick the last committed version? With Compose up, run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestAnswerOrder$'`.

[TestAnswerOrder](../cmd/server/answer_order_test.go) submits valid answers to two matching Questions. Each has its own row lock. Start AcceptAnswer on A and confirm a PostgreSQL lock wait at a fixture trigger. Start B. In the first two schedules wait for B to return and query committed wakes while A is still blocked. In the third, verify B is blocked by A before releasing A. A third Question searches after both commits.

| Pause A | Visible wakes during pause | Last commit | FindAnswers | Largest wake ordinal |
| --- | --- | --- | --- | --- |
| After saving state, before wake allocation | B | A | B | A |
| After inserting wake | B | A | B | B |
| After inserting wake, both writers lock one matching group before allocation | none | B | B | B |

All five repetitions agreed. [The store](../internal/question/store.go) sets updated with PostgreSQL now(), fixed at transaction start. B starts second in every schedule. The extra sequence in the fixture advances at insertion, even if the transaction then waits. Moving the pause changed the sequence winner without changing commit order.

If the intended rule is last committed acceptance, a shared lock before allocation can make that order explicit. It also made B wait for A, changing the outcome of the race. The control covers one group and two successful writers. It measures neither contention across groups nor the cost of maintaining group identity as prompts change. It does not address source changes after selection.

## Which offer reply survives expiry?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestOffer(Reply|Lock)$'` with Compose up. [The paired fixtures](../cmd/server/offer_reply_test.go) separate HTTP admission, the PostgreSQL row lock and the first workflow read.

Seed a live offer. Call the Question HTTP handler while its private queue has no worker. Each reply with a new ID before expiry returned 200 with accepted=true. Move the stored deadline into the past, replay the first ID, then start a real worker. The identical retry returned 200 with accepted=false. A changed payload under that ID produced a conflict. A fresh enough after expiry returned 409 even when no earlier reply existed.

| Before expiry in commit order | Stored deliveries | Stage after worker resumed |
| --- | ---: | --- |
| enough | 1 | Withdrawn |
| ask | 1 | Open |
| enough, ask | 2 | Open |
| ask, enough | 2 | Withdrawn |
| none | 0 | Open |

[Receive](../internal/question/question.go) replaces the reply while the same offer is live. Retrying the first delivery did not restore it. [The graph](../examples/question.json) checks enough before the elapsed deadline. A stored enough could therefore withdraw the Question after expiry. The no-reply control gets an explicit wake. This schedule moves a clock field and exercises queued signals, without waiting for a ten-minute timer.

The second fixture uses a real deadline. Two submissions for separate Questions both reached verified PostgreSQL waits before expiry and returned after it. Holding the initial Question row lock yielded “offer expired” with no receipt. Holding receipt insertion yielded success and one receipt. [Submit](../internal/question/store.go) checks the clock after acquiring the row and before writing the delivery. Neither arrival time nor commit time alone predicts the response. The test fails if it cannot establish both waits in time.

## Reset a completed review publication

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestPublicationReset$'` against local Compose. [The fixture](../cmd/server/publication_reset_test.go) creates one private Temporal execution per case and waits for review 1 and workflow completion. It identifies the workflow task that scheduled each named Activity from that execution's history. Reset that completed execution to the selected task, wait for the new run ID and read the original SQL completion and the RustFS object it names.

[The publisher](../cmd/server/review_dedup_test.go) starts from a stored verdict. SimHub reads stay empty unless refreshed. Only the reservation case shares a publication receipt across attempts. Counts include both runs.

| Task scheduling | Control | GETs | Reviews | Reset result ID | SQL completions | First SQL ID | Referenced object ID and run |
| --- | --- | ---: | ---: | ---: | ---: | ---: | --- |
| BeginV2 | None | 2 | 2 | 2 | 2 | 1 | 1 original |
| InvokeV2 | None | 2 | 2 | 2 | 1 | 1 | 2 reset |
| First Record after InvokeV2 | None | 1 | 1 | 1 | 1 | 1 | 1 reset |
| InvokeV2 | Refresh list | 2 | 1 | 1 | 1 | 1 | 1 reset |
| InvokeV2 | Retain reservation | 2 | 1 | 1 | 1 | 1 | 1 reset |

**Why the reset point matters.** Running [BeginV2](../internal/runtime/v2.go) again reads the maximum stored step and appends events. The second SQL completion held review 2. Retaining the earlier BeginV2 result reused the original step numbers. Resetting after publication kept the Activity result and skipped the entire reviewer lookup and POST.

**Why the references disagree.** [Record](../internal/runtime/store.go) writes an object keyed by logical run, step and phase before inserting the SQL event with conflict handling. The object took the later bytes. The SQL row kept the earlier payload. Even where review IDs agreed, the temporalRun in the object changed. Comparing only domain results would miss that difference.

An effect receipt and a trace need different identities here. Retaining the logical intent across runs suppressed a second POST. Auditing both executions would also require distinguishing the two attempts at the same step. The test uses simulated reviews and one reset of a completed run per schema. It leaves user workflows and the Studio API unchanged.

## Can an approval cross a reset?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestApprovalReset$'`. [The one-gate fixture](../cmd/server/approval_reset_test.go) approves step 1 through the server and waits for completion. It resets only that completed private execution, subscribes to NATS to identify the new wait and checks decision signals in the new history. The usual reset point is the task scheduling Record for the first wait. The earlier control resets to the task scheduling BeginV2.

| Reset and delivery | New wait | Decision signals in new history | New outcome |
| --- | ---: | --- | --- |
| Default signal handling | 1 | Approve 1 from original | Completed |
| Exclude signals | 1 | Direct decline 1 | Rejected |
| Exclude signals, hold original decline | 1 | Held decline 1 | Rejected |
| Same, target original run explicitly | 1 | Direct approve 1 | Completed |
| Earlier reset, default handling | 3 | Original approve 1, fresh approve 3 | Completed |

**The same step can mean a different execution.** With signals excluded, the wait on NATS identified a new Temporal run. The [decision endpoint](../cmd/server/main.go) still returned 409 for a fresh step-1 reply. The original status remained completed in SQL, including after a rejection in the new execution. Direct signals target the reset run explicitly to settle those test waits.

**Excluding signals did not exclude an in-flight HTTP request.** Start a decline before approving the original run. Hold it between the SQL check and SignalWorkflow. Complete and reset, then release. The handler normally supplies an empty run ID. It returned 200 and the decline rejected the new execution. Pinning that same send to the completed original run returned HTTP 400 through this handler. Only the later direct approval reached the new run.

**Moving the reset point changes the step.** Running BeginV2 again advanced the wait to 3. The [interpreter](../internal/runtime/v2.go) ignored the reapplied decision for step 1. The endpoint returned 409 for 1 and 200 for 3. This control changes step allocation and status handling together. It does not establish that all reset workflows should request a new vote. A product exposing reset would need to specify whether earlier votes remain valid and which run can receive a new vote.

## Which Update did the reset run apply?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestUpdateReset$'`. [TestUpdateReset](../cmd/server/update_reset_test.go) uses the [approval Update handler](../cmd/server/approval_update_test.go) and a private worker. At logical tick 10, approve publish A generation 1 with command ID yes and expiry 11. Complete the workflow and reset to the completed workflow task before the approval. Exclude the finish signal in all three schedules.

The new run receives two submissions with the original command ID and Update ID. Both expiry values are valid. Query state before and after the pair, then give each payload an independent transport ID so both reach the handler. Resolve the original receipt again by its original run ID.

| Reapply Updates | Before | Expiries sent | Same-ID replies | Stored expiry | Independent 11 / 12 |
| --- | --- | --- | --- | ---: | --- |
| Yes | 11 | 12 then 11 | applied, applied | 11 | already applied / conflict |
| No | Empty | 12 then 11 | applied, applied | 12 | conflict / already applied |
| No | Empty | 11 then 12 | applied, applied | 11 | already applied / conflict |

All three original receipts remained applied. Excluding Updates let the reset run bind the same ID to a different payload. Reapplying restored the original payload, yet the changed submission still received applied. The independent transport IDs exposed the disagreement in either direction. A client collecting only the three applied replies could not tell the histories apart.

This fixture changes one still-valid expiry and checks the final workflow result against the query. There is no external write or shared command ledger. Whether an approval is meant to survive reset remains a policy choice. The original run's receipt describes that execution.

## What survives an inbox reset?

Use `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^Test(InboxReset|ApprovalInbox|UpdateReset)$'`. [TestInboxReset](../cmd/server/update_reset_test.go) uses the [original SQL inbox transaction](../cmd/server/approval_update_test.go) with the same expiry change as the [Update trial](#which-update-did-the-reset-run-apply). Submit yes with expiry 11, signal its ID and finish, then confirm applied. Vary which PostgreSQL records survive. Submit yes with expiry 12 and reset the completed execution to the task before either signal. Send no new wake or finish. Read the new workflow result, inspect current state and resubmit the original payload.

| Retained after original completion | Submit 12 | Reapplied wake result | Stored expiry | Submit 11 again |
| --- | --- | --- | --- | --- |
| Receipt and decision | conflict | applied | 11 | applied |
| Receipt only | conflict | applied | absent | applied |
| Decision only | received | conflict | 11 | conflict |
| Neither | received | applied | 12 | conflict |

With both records intact the original wake found its result and left the decision in place. Retaining just the receipt returned applied without reconstructing the decision. Retaining just the decision caught the conflict at application time, after admission had assigned the inbox key to the changed command. Even the original command then conflicted at admission.

The last row demonstrates a distinct risk of recycling keys. The old signal carried only yes and ended up applying expiry 12 without a new wake for that payload. Replaying a key is safe here only while the lookup still identifies the same command.

The fixture manually removes the inbox row or clears the applied decision to model partial restoration. The normal transaction stores both together. Temporal reset itself did not remove any SQL state. This comparison uses an in-database decision, with no external effect to recover.

## Does a reset preserve the operation token?

Run `DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^TestResetToken$'`. [The token trial](../cmd/server/publication_reset_test.go) interrupts the first Activity attempt after saving the publication receipt. Let retry finish the workflow, then [reset to the task scheduling InvokeV2](#reset-a-completed-review-publication). Freeze all simulator GETs empty and use the same PostgreSQL reservation strategy throughout. The operation either still represents R8 or explicitly resolves a new request R9 after reset.

| Reservation key | Still R8 | Now R9 |
| --- | --- | --- |
| Interpreter token | Two reviews, returned 2 | Two reviews, returned 2 |
| Logical workflow ID and step | One review, returned 1 | One review, returned 1 |
| Review request | One review, returned 1 | Two reviews, returned 2 |

The attempt sequence was 1, 2, 1. The first two deliveries shared a token. The third used a different token at the same step. [InterpretV2](../internal/runtime/v2.go) supplies the Temporal run ID as the scope for [the step token](../internal/ir/state.go).

A token distinguished executions even when the review request stayed fixed. Workflow ID and step collapsed the successor into its predecessor. Only the request key distinguished these two schedules as intended. The fixture holds repository, head, verdict and actor fixed, scripts the request number, and assumes one allowed publication per request. This does not decide whether reset should be allowed to resolve a successor. See [the separate delivery binding experiment](fault-campaign.md#can-one-retry-publish-the-next-request).

## Reset with a reserved builder or reviewer

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestFactoryReset$'`. [TestFactoryReset](../cmd/server/factory_reset_test.go) runs the [factory](../examples/factory.json) and [single-reviewer graph](../examples/review.json) with the real [review transactions](../internal/review/store.go). The builder and judge callbacks cancel their store context after the reservation commits. The fixture classifies this interruption as nonretryable to leave a failed execution and a pending token. No model or workspace is involved.

| Operation | Reset to task scheduling | Result in reset run | Original reservation | Operator Question |
| --- | --- | --- | --- | --- |
| BuildPatch | BeginV2 | Completed, Building with ready false | Pending | No |
| BuildPatch | BuildPatch | Failed, factory effect already reserved | Pending | No |
| BuildPatch | BuildPatch with original token supplied | Sleeping, Asking | Cleared | Yes |
| Judge | BeginV2 | Sleeping, Asking | Retained | Yes |
| Judge | Judge | Sleeping, Asking | Retained | Yes |

Each row launched one callback across the two executions. No patch landed and no verdict counted. Sleeping runs were canceled after observing the wait.

The factory read routes Building to the held end. The completed result therefore leaves an unresolved reservation. Returning directly to BuildPatch with [a different token](#does-a-reset-preserve-the-operation-token) fails its ownership check. Supplying the known original token in this one-operation fixture reused the interrupted-turn handling and produced an operator Question. The judge recognized an outstanding turn regardless of the new token. Its read route also handles Judging explicitly.

Resetting a failed execution differs from the [ordinary heartbeat retry](../cmd/server/turn_timeout_test.go). The control substitutes the token captured for this exact action. It does not establish that an arbitrary pending token can be adopted, or that the first attempt can no longer return.

## Can the terminated builder still save a patch?

Run `DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^TestFactoryReset$/^late-'`. Extend [the previous fixture](#reset-with-a-reserved-builder-or-reviewer) by holding the first callback inside the real store operation instead of interrupting it. Reset the active execution after the reservation commits. Let the reset execution finish, fail or reach its operator wait. Cancel the waiting controls for cleanup. Confirm the original Temporal execution is terminated, then allow its callback to return a successful fixture result.

| Reset point | Reset outcome before release | Stored review after release |
| --- | --- | --- |
| BeginV2 before BuildPatch | Completed with Building, ready false | Testing, one late patch |
| BuildPatch | Failed on pending reservation | Testing, one late patch |
| BuildPatch with original token supplied | Operator wait | Asking, no patch |
| Judge | Operator wait | Asking, no counted verdict |

Each callback ran once. The late patch cleared the original reservation despite termination of its Temporal execution. The two ordinary builder paths left the original sequence and token eligible. The original-token control had already recorded the interruption under that token. The judge escalation changed the sequence before the old reply arrived.

This measures the PostgreSQL effect of [review.Execute](../internal/review/store.go). The fixture stops before any test run or merge. No successful candidate was sent to a real checkout. The stub deliberately sends no heartbeat while paused. The experiment demonstrates why an operator needs the outcome of outstanding work even after the reset run reports a terminal result.

## Which late result clears the version wake?

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestLateVersion$'`. [The version fixture](../cmd/server/late_version_test.go) calls [the store](../internal/review/store.go) directly. Deliver version 2 either inside the callback after reservation or after the result commits. Verify the Review is eligible for dispatch immediately after submission. Ignore the operation result, redeliver the same version event and check the [server scan](../cmd/server/v2.go). The escalation case runs a competing Judge delivery before changing versions.

| Order | Old output on record | Review eligible after duplicate |
| --- | --- | --- |
| Build reserved, version 2, patch | No patch, old reservation remains | Yes |
| Judge reserved, version 2, verdict | Agent approval | No |
| Judge reserved, escalation, version 2, verdict | Agent approval with reviewer operator | No |
| Verdict, version 2 | Agent approval | Yes |
| Patch, version 2 | One prior patch | Yes |

Every record ended Outdated at version 2 with counted false. The patch operation returned superseded after invalidation. Judge explicitly allows the old verdict as audit evidence and saves the row with dirty false. This consumed the dispatch flag before a separate read. The duplicate version submission returned false and left the flag unchanged.

In the escalation schedule, the original agent run ID accompanies the verdict, but the reviewer field has already switched to operator. No operator submitted an answer. Do not infer who supplied the verdict from the current reviewer alone. The fixture isolates the scan with a running owner and no worker or signal transport. It establishes a difference in recovery eligibility, without measuring whether a workflow that received the result would have needed another pass.

## The Question that outlived its Review

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestLateVersion$/^escalate$'`. Extend the [competing Judge schedule](#which-late-result-clears-the-version-wake) by starting the Question on a private Temporal queue only after the Review is Outdated. Wait for the Question to sleep, submit a local operator answer of changes and wake it again. Inspect the Review scan, force a ReadReview and run two matching searches.

| Evidence | Observation |
| --- | --- |
| Question after worker completion | Answered, changes, one wake |
| Review before forced read | Absent from pending scan |
| Review after forced read | Consumed sequence 0, Outdated, approve, counted false |
| New lookup with the original subject, operator and exact v1 prompt | changes |
| Same lookup with the prompt changed to v2 | No prior answer |

The human answer and historical agent verdict disagree. The Question accepted a response on its own version. The parent only consumes answers while Asking, so the response did not change the outdated verdict. The later lookup still found it because [FindAnswers](../internal/question/store.go) checks the Question and matching prompt without consulting the original Review.

The searches enable a live launch in the disposable schema and exercise lookup only. The v2 control changes the literal prompt. No answer was automatically accepted for a new version. This is a question about whether to close stale requests and retain suggestions separately.

## Cancel during a reserved build

Run [TestFactoryCancel](../cmd/server/factory_cancel_test.go) with the same [worker and seeded rows](../cmd/server/factory_reset_test.go) as the reset trial.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestFactory(Cancel|Reset)$'
```

The in-process HTTP cancel handler returned 200. Before letting the builder finish we required a canceled Temporal result and a canceled SQL run. We supplied synthetic issue and patch data, with real reservation, version, receipt and wake queries. No repository writes or model calls.

| At cancellation | Action after closure | Review stage | Pending | Patch rounds | Build receipt |
| --- | --- | --- | --- | --- | --- |
| In builder | Return | Testing | No | 1 | Yes |
| In builder | First heartbeat, wait for canceled Activity context, return | Building | Yes | 0 | No |
| In builder | Submit subject v2 directly, return | Outdated | Yes | 0 | No |
| In receipt insert | Allow insert | Testing | No | 1 | Yes |
| In receipt insert | First heartbeat, observe cancellation error, allow insert | Building | Yes | 0 | No |

For the last two rows a SHARE lock on review_effects in the private schema allows the receipt lookup but blocks its insert. We checked pg_blocking_pids before calling cancel. The [writer](../internal/review/store.go) has already updated the review inside that transaction. With the lock held until the canceled call returned, neither update nor receipt persisted. Releasing it without delivering cancellation let both commit.

Only the changed subject left a dirty row. That call returned Superseded and kept the original reservation. None qualified for the [wake scan](../cmd/server/v2.go), which excludes canceled runs. An empty wake scan therefore tells an operator very little about whether a patch exists.

Cancellation of the workflow can precede cancellation of the worker context. The heartbeat controls deliberately wait for delivery and exercise the first heartbeat. They establish neither a maximum delay nor an atomic check against run closure. A policy forbidding post-close commits would need ordering at the write boundary. Even a rolled-back receipt says nothing about external work already done.

## A second heartbeat after closure

Repeat the [cancel trial](../cmd/server/factory_cancel_test.go) with one extra heartbeat just before the builder announces its reservation to the test. The HTTP cancellation still happens after that announcement. The second heartbeat runs after confirmed closure, at the same point as the first heartbeat in the original control.

```sh
DURABILITY_INTEGRATION=1 go test -race -v -count=3 ./cmd/server -run '^TestFactoryCancel$/^(heartbeat|paired|paired-wait)$'
```

| First heartbeat | After the post-close call | Patch receipts in three runs |
| --- | --- | --- |
| After closure | Wait for context | 0 |
| Before cancel | Return immediately | 3 |
| Before cancel | Wait for context | 0 |

On this host the first post-close heartbeat in the unprimed control exposed cancellation within 1.94–2.94 ms. All six repeated calls returned in 23–28 microseconds with no context error. Waiting in the three paired-wait trials exposed cancellation 11.94–11.98 seconds after starting the second call. The test asserts outcomes only. Timing ranges are local observations.

The [build contract](../internal/review/factory.go) sets a 15 second heartbeat timeout. The pinned Go SDK v1.53.0 computes a 12 second throttle interval here (internal/internal_task_handlers.go, getHeartbeatThrottleInterval). The second call can return while the worker still sees a live context. An immediate context check after that call therefore cannot implement a commit guard.

These are controlled callback schedules. Waiting for cancellation on a healthy task would stall useful work. The 15 second wait in the test is a failure bound for a known canceled execution.

## Order a patch against the cancellation record

What if the builder checks run status inside its final transaction? [TestFactoryCancel](../cmd/server/factory_cancel_test.go) installs a trigger on the private review table after reservation. It rejects a canceled run and varies the lock on the status read. The receipt insert pauses after that read, as in the [original cancellation trial](#cancel-during-a-reserved-build).

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestFactoryCancel$/^(snapshot|key-share|share|closed-first|retry-close|lost-close)$'
```

| Status check | Observed order | Durable result |
| --- | --- | --- |
| Plain read | Read active, cancel closes, then receipt | Patch after closure |
| FOR KEY SHARE | Read active, cancel closes, then receipt | Patch after closure |
| FOR SHARE | Read active, HTTP 200, status writer waits, receipt commits, cancel closes | Patch before closure |
| FOR SHARE after closure | Read canceled, trigger raises | Reservation remains, no receipt |

The key stayed constant when the status changed. Protecting the key allowed this update. With FOR SHARE the test checked both PostgreSQL blocking edges before releasing the receipt writer. That order still permits a patch after the cancellation request returns 200. Ordering against the durable cancellation record and stopping work at request acceptance are different requirements.

### Lose the cancellation record

Hold the builder until Temporal closes and retain the FOR SHARE check. A second trigger fails a fixed number of updates to canceled. A private sequence counts calls across rollbacks. The test reads the object by exact step and matches its Temporal run ID.

| SQL failures injected | Update attempts | Temporal | Object | SQL run | Canceled event rows | Patch receipt |
| --- | --- | --- | --- | --- | --- | --- |
| First only | 2 | Canceled | canceled | canceled | 1 | No |
| All three | 3 | Canceled | canceled | running | 0 | Yes |

[Record](../internal/runtime/store.go) writes the object before starting the SQL transaction. Each forced failure rolls back the event insert along with the status change. [InterpretV2](../internal/runtime/v2.go) awaits this detached Activity but discards its final error. When all attempts failed, even the locking read found an active run. The guard only orders successful writes to that row.

### Deliver a new version after failure

Remove both fixture triggers to restore normal writes. POST the same version 2 delivery twice to the review endpoint. The [wake client](../cmd/server/deadline_test.go) redirects starts to the private queue. Check the current Temporal run ID after each response and await any replacement before resending.

| Cancellation record | First accepted / duplicate accepted | Additional executions | Last SQL status | Review dirty |
| --- | --- | --- | --- | --- |
| Recovered on retry | Yes / no | 0 | canceled | Yes |
| Lost | Yes / no | 1 | completed | No |

The replacement read the changed subject and returned Outdated with ready false. It did not launch a new builder or publish the patch. The HTTP acknowledgement only tells us that the change was stored. [wake](../cmd/server/v2.go) uses the SQL status to decide whether it can signal or start. A successful replacement can therefore hide a prior cancellation in the latest status.

All schedules repeated three times against local Temporal and PostgreSQL with synthetic builder output. These triggers test ordering and failure in a disposable schema. They add no runtime policy.

## Can replaying a canceled object hide a replacement?

[CancelRepair](../cmd/server/cancel_repair_test.go) opens a real Question and waits for TimerStarted. A private trigger rejects the canceled event insert through retry exhaustion. The fixture reads the resulting object by step, checks the original Temporal run ID and submits a version 1 answer to the Question. Only the timing and scope of the repair change.

```sh
DURABILITY_INTEGRATION=1 go test -race -v -count=3 ./cmd/server -run '^TestCancelRepair$'
```

Here “replay” means feeding the recovered object to [Store.Record](../internal/runtime/store.go) outside an Activity. The object keeps its original execution ID. The server has no automatic repair process that does this.

The critical interval starts when [BeginV2](../internal/runtime/v2.go) sets the run to running and returns the last trace offset. Hold its reply. Temporal already reports a different execution. The newest SQL step still belongs to the canceled execution because BeginV2 writes no step. A check against that last step admits the stale repair.

| Repair | SQL status | Question | Replacement completion events | Next answer eligible to wake |
| --- | --- | --- | --- | --- |
| Before wake | canceled | Open | 0 | Not tested |
| While Begin reply held | canceled | Answered | 1 | No |
| Same, check latest step first | canceled | Answered | 1 | No |
| Same, insert event only | completed | Answered | 1 | Yes |
| After replacement completes | completed | Answered | 1 | Yes |

Each case retained one canceled event attributed to the original. The during-start repair can make the logical run terminal before the replacement records completion. Subsequent Record calls still append events, but their status update excludes terminal runs. In the reverse order the same exclusion protects completed.

For every answered Question the store accepted a second candidate against answer version 1. The last column tests membership in the actual wake query before dispatch. An operator looking only at delivery receipts would miss the difference. Inserting history alone preserved the current status in this interval. It leaves open how to restore status when there is no replacement, and it bypasses Record's notification.

## Can a queued wake cross repaired cancellation?

Repeat [CancelRepair](../cmd/server/cancel_repair_test.go) with one or three copies of the wake read. The [delayed client](../cmd/server/late_question_test.go) pauses after SQL eligibility and before SignalWithStart. Nest those calls so every read finishes before the original cancellation is restored. Deliver one at a time and await the exact execution between sends.

```sh
DURABILITY_INTEGRATION=1 go test -race -v -count=3 ./cmd/server -run '^TestCancelRepair$/^(before|queued|three-queued)$'
```

| When the wake read runs | Additional Temporal executions | Successful replacement starts in BeginV2 | Additional SQL events |
| --- | --- | --- | --- |
| After repair | 0 | 0 | 0 |
| Once before repair | 1 | 0 | 0 |
| Three times before repair | 3 | 0 | 0 |

All extra executions had distinct run IDs and closed canceled. BeginV2 refused the canceled row before the first graph step. The Question stayed Open with a pending answer and dirty flag. A count of SQL events alone misses these starts. The schedules force serial delivery after closure. Overlapping signals could reach a single running execution.

## Reset a completed child or its parent

Run [PartitionReset](../cmd/server/partition_reset_test.go) on local Temporal with the one-item [Score tree fixture](../cmd/server/partition_receipt_test.go).

```sh
DURABILITY_INTEGRATION=1 go test -race -v -count=3 ./cmd/server -run '^TestPartitionReset$'
```

The input score is 7. The graph and input stay pinned. Except for the stable control, the Activity wrapper deliberately changes a second map result to 8 after evaluating the original script. This marker reveals which response the reducer consumed. It models changed Activity behavior, without claiming the script itself drifted.

Choose reset points from each original history. For the parent use the task that initiated the child or the later task that scheduled the reducer. For a child reset use its own task that scheduled Eval. All counts include the original work. Read the exact reset result and look up the current leaf by workflow ID.

| Reset | Leaf calls | Reductions | Current parent total | Latest leaf total |
| --- | --- | --- | --- | --- |
| Parent before child, stable | 2 | 2 | 7 | 7 |
| Parent before child, changed response | 2 | 2 | 8 | 8 |
| Parent after child result | 1 | 2 | 7 | 7 |
| Leaf after parent closure | 2 | 1 | 7 | 8 |
| Leaf while reducer reply held | 2 | 1 | 7 | 8 |
| Leaf first, then parent after child result | 2 | 2 | 7 | 8 |

Both early parent resets started a new execution under the same child workflow ID. The later parent reset retained the original child result. In the trial with the reducer reply held the reducer had computed 7 but its Activity had yet to return. The second leaf finished before that reply. Changing the latest leaf did not revise the parent's completed child event.

[RecordPartition](../internal/runtime/hierarchy.go) only replaces a running row. All six schedules left **both SQL rows at 7 with the original run IDs**. Following the latest child by workflow ID can disagree with the parent's input. Following the terminal SQL rows can disagree with the reset parent's output. To explain a particular total, inspect that parent's history and follow the exact child execution it consumed.

The paired reset also removes one possible explanation for the mismatch. The second reduction began after the new leaf had finished. It still reduced 7. The test verifies exactly one completed child in the selected parent history and matches its run ID to the original leaf in this schedule.

## Reset while a leaf is evaluating

[ActivePartitionReset](../cmd/server/active_partition_test.go) holds the first map Activity before evaluation. Wait for the parent's workflow task following ChildWorkflowExecutionStarted. Choose between that task and the earlier one that issued the child start. The child ID and the outstanding work are identical in both schedules.

```sh
DURABILITY_INTEGRATION=1 go test -race -v -count=5 ./cmd/server -run '^TestActivePartitionReset$'
```

| Reset task | Replacement parent | Original leaf before release | SQL root / leaf after release |
| --- | --- | --- | --- |
| Issues start | ChildWorkflowExecutionAlreadyStartedError | Running after parent failure | failed / completed |
| Acknowledges start | Completed with total 7 | Running | completed / completed |

The original parent was terminated in both cases. For the earlier reset we waited for replacement failure and checked the original leaf was still running in Temporal and SQL before releasing its Activity. The later reset consumed that same leaf. Each case ended with one evaluation, the original leaf execution still current, and a root row naming the replacement. Unlike the [completed tree trial](#reset-a-completed-child-or-its-parent), both partition rows were still writable at reset.

[Child options](../internal/runtime/hierarchy.go) request termination on parent close and wait for cancellation. In this local reset schedule a failed replacement still left live child work. The experiment checks the interval until explicit release. It does not establish how long an unattended leaf would survive.

## Two waits sharing the selection channel

[SelectionBuffer](../cmd/server/selection_buffer_test.go) asks whether two waits for answered can share a reply. Hold the response from the first selecting Record after its SQL commit. Submit choices in order and release the activity. Verify the recorded steps in Temporal history and count signals before that activity completion. The second wait times out after three seconds without a matching selection.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestSelectionBuffer$'
```

| Choices while the first response is held | Signals recorded before reply | Later submissions | Second result |
| --- | --- | --- | --- |
| Studio 1 then 2 | 1 | None | timeout |
| Studio 1 twice | 1, 1 | None | timeout |
| Direct 2 then Studio 1 | 2, 1 | None | timeout |
| Studio 1 then direct 2 | 1, 2 | None | answered |
| Studio 1 | 1 | Studio 1 then 2 during the second wait | answered |

[Studio](../cmd/server/v2.go) returned 409 for an early step 2 and a late step 1. It returned 200 twice for the duplicate step 1 before advancement. The second wait discarded that extra answer. Matching the event name alone was insufficient to carry a response forward.

The two direct deliveries use the Temporal client in the isolated fixture. With step 2 first, [selectEvent](../internal/runtime/scope.go) reads and discards the mismatched step, then accepts step 1. With step 1 first it returns immediately. The queued step 2 remains available when the next wait begins. Both histories contain a future answer before the first activity reply. Only one uses it.

The last two rows have identical signal steps and results. Only the last row records the second answer after the second wait opened. A trace that needs to prove the answer followed the prompt must retain that ordering or establish admission at the sender. Studio did reject the premature choice here. This experiment does not include reset, rollover or a timer racing a choice.

## Different prompts at the same step after reset

[SelectionReset](../cmd/server/selection_reset_test.go) starts one workflow with a choice of left or right. Each branch opens a second select. Left accepts yes and leftOnly. Right accepts yes and rightOnly. Pick left through Studio and leave the prompt open. Reset this disposable execution with signal reapplication excluded. Pick right in the replacement. The definition never changes.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestSelectionReset$'
```

| Reset before | Replacement steps | Choosing right | Selecting row in PostgreSQL | Selecting event on NATS and in RustFS |
| --- | --- | --- | --- | --- |
| First Record | 1, 2 | Studio returned 409 for step 1. The fixture then sent right directly to the replacement | left at 2 | right at 2 |
| BeginV2 | 3, 4 | Studio returned 200 for step 3 | right at 4 | right at 4 |

The first reset reused the recorded BeginV2 offset. SQL already had a maximum step of 2, so the [selection handler](../cmd/server/v2.go) refused the replacement's first choice. The direct signal is an explicit intervention to reach the next prompt.

With right waiting at step 2, submit three choices through Studio. It rejected rightOnly with 409 and accepted leftOnly with 200. The right select discarded leftOnly. Sending yes for step 2 returned 200 and completed right. With fresh steps, Studio rejected the old step 2 yes and the step 4 leftOnly, then accepted rightOnly for step 4.

[Record](../internal/runtime/store.go) writes the object before inserting the event with conflict suppression. For reused step 2 the object now held right while the original selecting row still held left. Both carry a Temporal run ID. Reading the event by logical run, step and phase alone lost that distinction.

The original left prompt never advanced. Its replacement inserted the first advanced event for that step. All three repetitions therefore produced a SQL trace with selecting on left and advanced on right at step 2, from different Temporal runs. For fresh step 4 both phases identified right and the replacement run.

The shared yes has no prompt identity beyond the step in its HTTP body. The test cannot tell whether a person meant the old or new prompt. Fresh numbering separated these two schedules because the earlier rows survived. The next trial varies which rows survive. Neither trial models an in-flight write from a terminated worker or recovery of a partially executed external operation.

### Reusing step numbers after losing the event projection

Save the exact body `{"step":2,"event":"yes"}` while left is selecting. Hold it at the client. For the BeginV2 reset above, retain all events, only those through step 1 or none. The fixture removes only later events for this run in an isolated schema. Keep the run, definition and Temporal history. Choose right through Studio. When right opens, send the saved bytes to the same logical run URL. No direct signal is needed in these three cases.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestSelectionReset$/(BeginV2|partial|empty)$'
```

| Highest surviving step | New choose → right | Saved yes | Answer used by right |
| --- | --- | --- | --- |
| 2 | 3 → 4 | 409 | Fresh rightOnly |
| 1 | 2 → 3 | 409 | Fresh rightOnly |
| None | 1 → 2 | 200 | Saved yes |

In all three cases SQL, RustFS and the new selecting notification agreed on right. Studio rejected leftOnly at the right prompt. With no surviving steps, a freshly encoded yes for right was byte-for-byte identical to the one saved for left. The replacement advanced right and returned yes. Three repetitions agreed.

Fresh numbering here comes from the highest retained step. Agreement between the current projections cannot identify which prompt produced an old submission. This is selective loss of a test projection, not a full PostgreSQL backup restore. No reset signal was reapplied.

### What history can recover about a prompt

Run the history case in [SelectionReset](../cmd/server/selection_reset_test.go) with the two old steps retained. Confirm the first execution completed the selecting Record for left. Reset before the first Record and choose right as above. Decode the step 2 Record input from each execution's own history. Match its completion by scheduled event ID. Pause the replacement activity on either side of the store call.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestSelectionReset$/^history$'
```

| Replacement at step 2 | Scheduled node | Record completion in history | Saved yes through Studio |
| --- | --- | --- | --- |
| Before calling the store | right | Absent | 409 |
| After NATS notification, before returning | right | Absent | 200 |
| After workflow completion | right | Present | Already used |

The original history still named left. The replacement's scheduled input identified right before the store could publish it. That input and the absence of completion were identical evidence about the activity at both pauses. In between, the store advanced the run status to selecting. SQL still described left in the step 2 selecting row. The replacement consumed yes after the activity returned.

This distinguishes the intended prompt from evidence that the store exposed it. The check assumes a single selecting activity per step per execution. It reads two known histories and does not discover the current execution, rebuild missing signals or establish what a person saw.

## A different reviewer worker reads the stored verdict

[ReviewReentry](../cmd/server/review_reentry_test.go) runs the v2 reviewer workflow to completion on R8.1. Open F2 without changing the subject or request. Signal the same workflow ID on a new queue and check it gets a distinct Temporal run. The second worker has the same graph and activity contract. Its scripted reply can differ. The fixture lets a script stand in for a model launch and stores the result in the same transaction.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewReentry$'
```

| Stored | Later script | Reviewer while F2 open | Pull under lock |
| --- | --- | --- | --- |
| approved | approved | sleeping | declined approval |
| approved | changes | completed approved | declined approval |
| changes | approved | sleeping | reserved fix for R8 |
| changes | changes | completed reserve | reserved fix for R8 |

The crossed rows disagree. [CheckVerdict](../cmd/server/review_request_test.go) consults the supplied script to decide whether an open finding blocks progress, then reads the stored verdict to choose the result. The script controls sleep even though the second run never launched another review. Pull checks the stored verdict and open findings together. A completed approved result therefore did not authorize recording the approval. A sleeping reviewer did not prevent a fix.

As a control, pass the already stored verdict to the same check under the Pull lock. That action agreed with Pull in all four rows. Close F2 and wake any sleeper. Both runs finished with the original verdict’s action. The launch list stayed [8] and the revision stayed 1.

This discrepancy belongs to the scripted reviewer fixture. The test holds each worker’s reply constant within a run. It exercises a later run after completion, with direct calls to the Pull consumer under the database lock. There is no model call, forge publication or change to the runtime. A consumer deciding whether work is allowed should recheck the current record even after a successful workflow result.

## When saving a panel vote fails

[ReviewSeatSave](../cmd/server/review_seat_test.go) exercises the [review store](../internal/review/store.go) directly with the majority policy. Two independent seats have saved approvals. All three test runners always approve. For the last seat install a temporary PostgreSQL constraint in the private schema. Reject the reservation, reject the final answer, or allow both and discard the returned value. Drop the constraint, deliver the same call again and tally the ballot.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewSeatSave$'
```

| First attempt | Stored seat | Runner calls before → after redelivery | Returned vote | Tally |
| --- | --- | --- | --- | --- |
| Reservation failed | absent | 0 → 1 | approve | Finished, counted |
| Answer save failed | pending | 1 → 1 | unavailable | Asking, uncounted |
| Answer saved | approve | 1 → 1 | approve | Finished, counted |

In the middle case all three runners returned approve. Two approvals survived. The store treated the remaining pending seat as interrupted on redelivery and declined to repeat the turn. Majority requires three eligible votes before comparing counts. The result therefore went to Asking despite the two approvals. The fixture stops at that stage, before creating a Question.

Compare the [single-transaction reviewer](fault-campaign.md#one-recorded-launch-can-hide-two-model-calls). That fixture retained no reservation after rollback and generated another answer. Here committing first protected the turn count at the cost of losing a completed answer. These are distinct implementations with different retry rules. This trial uses a callback per seat and real PostgreSQL constraints, without a model, worker or network fault.

## Retire a reserved panel seat

[ReviewSeatRetire](../cmd/server/review_seat_test.go) delivers version 8 to a version 7 panel. Replay the same version event and twice repeat the original PanelVote call with its original sequence. The callback lets the test schedule a duplicate after the store releases the reservation lock.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewSeat(Save|Retire)$'
```

| Order after reserving | Original caller | Seat after two retries | Retry reply |
| --- | --- | --- | --- |
| Save approval, retire | approve | approve | approve |
| Retire, retry, save approval | approve | approve | approve |
| Retire, cancel caller before saving | canceled | pending | stale panel reservation |
| Retry, retire, return approval | seat already settled | unavailable | unavailable |

In the second row the intermediate retry failed with stale panel reservation. The original caller then stored its approval for audit. The identical retry succeeded twice once the seat was settled. In the third row the same stale error persisted through both retries, even though the runner had exited. In the fourth row the duplicate arrived while its sequence was still current and resolved the seat as unavailable before the original reply.

All twelve schedules ran the callback once. Each ended Outdated at version 8 with counted false. The duplicate version event changed nothing and the server scan still selected the review, including after a late approval. Compare the [single Judge result that cleared the flag](#which-late-result-clears-the-version-wake). A returned approval from an old seat can coexist with retirement. A pending marker can outlive its owner.

This test uses the store and server query directly with a running database row. The runner cancels its caller context in the cancellation case. There is no live worker, replacement vote for version 8 or measurement of wake delivery.

## A dirty review that the sweep skips

[ReviewSeatWorkflow](../cmd/server/review_seat_workflow_test.go) runs the [panel graph](../examples/panel.json) on Temporal. Pause the agy callback after reservation. Submit version 8 while it is judging version 7. Release the callback with an approval. Vary whether the database saves that answer and whether the activity returns it. Submit the same version event again after the workflow ends and inspect the [server query](../cmd/server/v2.go).

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewSeatWorkflow$'
```

| Fault | Seat attempts | Stored seat | Run | Dirty | Selected by sweep |
| --- | ---: | --- | --- | --- | --- |
| None | 1 | approve | completed | no | no |
| Return error after commit | 2 | approve | completed | no | no |
| Reject final vote in PostgreSQL | 2 | pending | failed | yes | no |

The target callback ran once in each case. Every review ended Outdated. The first two runs read back version 8 and completed uncounted. When the final save failed, the retry hit [stale panel reservation](#retire-a-reserved-panel-seat). The fork failed. The version event was already recorded and replay returned false. The dirty flag survived, but the query excludes failed runs. A scan with no matches therefore covers two very different outcomes.

**Recovery control.** Remove the temporary constraint and explicitly signal with start on the isolated queue using the same ID, definition and input. A different Temporal run completed Outdated at version 8 and cleared dirty without another seat attempt. The old seat stayed pending. This demonstrates what a fresh read accomplished. It does not establish that every failed workflow should be restarted or that a pending historical seat needs a new turn.

The worker uses test callbacks and the real review store. The save fault is a check constraint on the last seat’s approval. The lost reply is a retryable activity error. The test executes the sweep query directly, without the periodic dispatcher or an operator UI.

### Move retirement across the retry transaction

Hold the SQL rejection constant and let the first save fail while version 7 is still current. On activity attempt two, submit version 8 immediately before calling the store or immediately after the call returns, before sending its result to Temporal. Reproduce just this pair with the same setup.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewSeatWorkflow$/^(before-retry|after-retry)$'
```

| Version 8 commits | Retried store operation | Seat | Initial run | Dirty |
| --- | --- | --- | --- | --- |
| Before retry reads the seat | stale panel reservation | pending | failed | yes |
| After retry commits | returned unavailable | unavailable | completed Outdated | no |

Each order took two attempts and one runner call. In the first order the original sequence no longer matched the retired review. An explicit restart again finished Outdated with the seat still pending. In the second, the retry settled the seat at version 7. By the time the workflow could tally, version 8 had retired the review. The superseded tally allowed a fresh read. Neither outcome counted the old vote. The distinction came from ordering the two database operations, with the same failed first save in both schedules.

## A lost tally reply across a version change

Can a panel finish on version 7 after the system has been told about version 8? [TestReviewTallyDelivery](../cmd/server/review_tally_test.go) runs the [panel graph](../examples/panel.json) on Temporal with PostgreSQL and three fixture callbacks. Two seats approve. The third approves or returns an error. Pause before the first TallyPanel store call or after it returns, submit version 8 directly to the store, then release the activity. Return a retryable error in place of its first reply in every case.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewTallyDelivery$'
```

| Version delivery | Third seat | Delivery accepted | Store replies on attempts 1 and 2 | Next action | Final result |
| --- | --- | --- | --- | --- | --- |
| Before tally | approval | yes | superseded twice | read again | Outdated at 8 |
| Before tally | unavailable | yes | superseded twice | read again | Outdated at 8 |
| After tally | approval | no | Finished twice | end | counted approval at 7 |
| After tally | unavailable | yes | Asking twice | AskOperator superseded, read again | Outdated at 8 |

Three callbacks per run, no repeated seat and no operator Question. The two late deliveries differ because a complete tally closes the review before Temporal receives the reply. The store rejected the newer version with `expected a newer version on an open review` and saved no delivery. A caller that ignores this refusal could mistake the historical approval for coverage of the new version.

The incomplete tally leaves the review open. After retirement, [Execute](../internal/review/store.go) returns the stored Asking result for the original token before checking the current stage. The next operation compares sequence numbers before opening a Question. That second check mattered even though the tally itself ran only once successfully. An early delivery instead supersedes both attempts without a saved tally result.

This orders calls around a transaction with two barriers. No external head lookup, new review creation or periodic dispatcher ran. The accepted cases returned through the graph's own superseded path without a wake signal.

### Lose the reply after opening the Question

Move the same failure to AskOperator on the incomplete panel. Wait for the Question transaction to commit, deliver version 8, then let the original activity return an error. Signal the parent once through the server's pending scan and wake path. The early signal arrives before releasing that first activity. The late one waits for TimerStarted in Temporal history. Only the dispatcher uses the private queue wrapper. Wrapping the worker client too caused the SDK to reject worker construction in the initial harness.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewAskDelivery$'
```

All six runs returned Asking from both store calls, logged one sleep and one resume, and finished Outdated with three seat callbacks. Both parent and Question qualified for dispatch after the change, including at TimerStarted in the late case. Only the Question qualified after the parent finished. An early wake worked even though it preceded the retry. A sleeping event alone says nothing about how long the parent waited.

Here the retry finds a receipt for the Question itself. There is no intervening sequence check before sleep. Reconsidering the parent still leaves a separately dispatchable request for version 7. We deliberately left the Question worker off. See [the later answer experiment](#the-question-that-outlived-its-review) for what can happen when one starts.

## The answer after TimerFired

Run [TestReminderDelivery](../cmd/server/reminder_delivery_test.go) on the local stack.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReminderDelivery$'
```

Seed a reserved operator Question as sent with a deadline five seconds ahead. Observe TimerFired in Temporal history before submitting a valid local answer. Pause the first Remind activity before it enters the store or after its transaction commits. In both cases deliver the answer during the pause, then release the activity and lose its reply through a retryable error.

Compare dispatching the answer wake immediately with omitting it and replaying the identical answer through the HTTP handler. The periodic dispatcher is off. In the last case wait for a second timer and check the pending row before invoking the server's wake path once.

| Answer committed | Wake handling | Superseded reminder attempts | Reminders saved | Sleep records | Recovery |
| --- | --- | ---: | ---: | ---: | --- |
| Before reminder | immediate | 2 | 0 | 1 | reread |
| Before reminder | duplicate HTTP delivery | 2 | 0 | 1 | reread |
| After reminder | immediate | 0 | 1 | 2 | buffered signal |
| After reminder | duplicate HTTP delivery | 0 | 1 | 2 | explicit dispatch |

All twelve runs took two Remind attempts and settled approve once. A fired timer made the reminder eligible. The answer could still invalidate the operation by advancing the sequence. After the reminder committed, the retry found a receipt with the next deadline. The graph entered sleep again even though the answer was already stored.

Both duplicate deliveries returned HTTP 200 with `accepted=false`. In the last case history showed two timer starts and only the startup signal. The Question was dirty with a pending candidate. A dispatch through the pending scan resumed it. This distinguishes acknowledgement of a replay from recovery of the missing wake. We did not wait out the second deadline. The reminder is a recorded state transition with no external notification.

## Reserving publication from a mixed read

Extend [the locking read](#a-new-answer-beside-an-old-wake) to write local publication permits in the reader transaction. Assume an existing counted approval at answer version 1 and wake 4. Give each proposed policy its own slot. All require no pending answer and maximum wake 4. Compare the locking query alone, additional matching on text or answer version, and repeating the lookup in a separate statement under the acquired lock.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestAnswer(Lock|Reservation)$'
```

| Replacement | Locking query alone | Plus same text | Plus same version | Separate read |
| --- | --- | --- | --- | --- |
| changes | reserved | blocked | blocked | blocked |
| approve again | reserved | reserved | blocked | blocked |
| changes rejected for missing presence | reserved | reserved | reserved | reserved |

The test models a policy that treats any accepted replacement as a new decision. The same approval text still advanced the version and produced another wake. On rejection, the version and wake stayed at 1 and 4 and all four checks preserved the original permit.

The original barrier on question_wakes timed out for rejection because that path emits no wake. Blocking the effect insert instead held both writer paths after the Question update. Each result is an actual row in a private permits table or its absence. The test uses the Question store, assumes the earlier Review receipt, and makes no external write. A later replacement can still arrive after this transaction ends.

### A replacement after dispatch

Take the [answer-version check](#reserving-publication-from-a-mixed-read) one step farther. [TestAnswerDispatch](../cmd/server/answer_dispatch_test.go) saves the version of an approved operator answer as a permit. Hold the pull head fixed. Check that version and the pending flag before sending an APPROVE request to the [delayed destination](../cmd/server/publication_recovery_test.go). Its loopback HTTP handler retains the bytes and closes the connection. Verify EOF and zero reviews before releasing anything.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestAnswerDispatch$'
```

| Replacement saying changes | Check before releasing bytes | HTTP attempts | Approvals in SimHub | Permit current at end |
| --- | --- | ---: | ---: | --- |
| Settled before local check | no request | 0 | 0 | no |
| Settled after EOF | none | 1 | 1 | no |
| Settled after EOF | after settlement | 1 | 0 | no |
| Settled after release check, before commit | before settlement | 1 | 1 | no |
| Pending after EOF | while pending | 1 | 0 | no |
| Rejected after EOF | after rejection | 1 | 1 | yes |

Three repeats per row. There was no resend. Even a keyed destination saw a single original request that could become stale before commit. Reading a second time closed one window and left another between that read and the write. The fixture can consult local SQL just before releasing the bytes because it controls the simulator. It makes no assumption that a forge exposes such a check. The test invokes the Question store directly, with a scripted sender and no real publication or reviewer.

## Two executions writing the same prompt slot

The [selection reset](#different-prompts-at-the-same-step-after-reset) produced two prompts at one step. [TestRecordOverlap](../cmd/server/record_overlap_test.go) isolates the persistence order. Call Store.Record directly with the same logical run, step 2 and selecting phase. Label the two synthetic executions, node IDs and detail strings L and R. Subscribe to the run before either call, then read the SQL event, the run detail and the exact RustFS object named by the SQL row.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestRecordOverlap$'
```

| Order | SQL event | Run detail | Referenced object | NATS arrivals |
| --- | --- | --- | --- | --- |
| L returns, then R returns | L | R | R | L, R |
| L blocks before SQL insert, R returns, release L | R | L | R | R, L |
| L returns, SQL rejects R | L | L | R | L |

Five repetitions per schedule. A private trigger holds the L insert after object upload. Confirm the blocking PID via pg_locks before recording R. The rejection case adds a check constraint only after L returns and requires the R call to fail with that constraint name.

The shared object key took the second upload even when its event failed to commit. The SQL row kept the first successful insert. A suppressed duplicate still updated run detail and published to NATS. In the blocked case refetching the run after the final notification would return the L detail alongside the R event. The notification, run summary and object address cannot individually identify the committed prompt.

This injects the calls at the store boundary using a disposable run row. The execution labels are synthetic. No workflow reset or live user selection occurred in this test. The observations cover this subscriber and scheduled ordering only.

### Choose the active execution separately

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestRecordScope$'`. [The control](../cmd/server/record_scope_test.go) changes only a private schema and its test writer. Include execution in the event key and object path. Begin with L active. Store L but delay publishing its NATS hint. An explicit transaction switches the owner to R and attempts to insert R's prompt. Only an inserted event for the active owner updates the detail and qualifies for notification. Repeat L after the switch. Delay L's original notification until the end in all cases.

| Intervention | Owner / detail | SQL rows | Arrivals | Matching final owner |
| --- | --- | ---: | --- | --- |
| Commit switch | R / R | 2 | R, L | R |
| Roll back switch | L / L | 1 | L | L |
| Omit R notification, repeat identical R | R / R | 2 | L | none |
| Store R before switching | R / L | 2 | L | none |
| Same early R, promote matching row | R / R | 2 | R, L | R |

All five repeats per case retained two readable objects, including an unreferenced R after rollback. The additional execution key kept L and R separate. Repeated writes within one execution used identical bytes. The test makes no claim about conflicting writes inside that key.

An early R event entered the history without becoming current. When the owner changed, the duplicate insert returned no row to drive the summary update. The promotion control instead looked up the selected execution, step and phase and required the stored JSON to match before projecting that event inside the switch transaction.

The subscriber comparison uses the final database owner. A delayed L notification could still arrive last, and a missing R notification stayed missing on redelivery. A reader can use any hint to refetch the current state. If all hints are lost, this test provides no recovery mechanism. The ownership choice is scripted and the notification omission is deliberate. No application schema or worker changed.

## A worker exits before saving the review ID

With local Compose running, use
`DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./cmd/server -run '^Test(PublicationCrash|ReviewDedup)$'`.
[The supervisor](../cmd/server/publication_crash_test.go) starts a real Temporal workflow on a disposable queue. The child exits with code 71 inside PostReview after decoding SimHub's successful response and before merging its ID into PostgreSQL. The parent checks for one review at the destination, zero saved IDs and the original stored approval with zero reviewer launches. A fresh worker takes over the same queue. SimHub, Temporal and PostgreSQL survive.

| Listing at restart | Guard and later evidence | Reviews | Completed runs | First results | Final evidence |
| --- | --- | ---: | ---: | ---: | ---: |
| Fresh | Reservation | 1 | 1 | 11.08 s | 11.08 s |
| Frozen | Two writers without reservation, then sync | 3 | 3 | 11.45 s | 11.73 s |
| Frozen | Two writers sharing reservation, then sync | 1 | 3 | 12.03 s | 12.86 s |
| Frozen | Reservation, then signed submission processed twice | 1 | 2 | 11.10 s | 11.28 s |

These are single local wall-clock observations from detecting child exit. First results include the competitor where present. The activity has a ten-second start-to-close timeout and two attempts. Final evidence includes the follow-up workflow where applicable. The harness releases evidence immediately after the first results. Real visibility delay could be indefinite.

In each race the second workflow starts once the original activity has been redelivered. Both read the frozen empty list before either proceeds. Starting the competitor immediately after exit in a preliminary run exhausted its first activity timeout at the barrier, adding an unintended retry. The revised schedule removes that dependency.

Both guarded writers finish unresolved. With no reservation both POST, then the fresh list exposes three IDs and a conflict. In the delayed case the matching webhook alone supplies the ID while reads remain frozen. The fixture uses lowercase `approved` in submissions and uppercase `APPROVED` in listings. A reservation survives this worker loss but cannot prove a POST happened. The earlier pre-send interruption control still leaves zero writes. This trial holds the subject fixed and shares a single database. It does not cover loss of the reservation itself or a writer bypassing it.

## How long can dismissal stay green?

Run `go test -race -count=1 -v ./cmd/server -run '^TestCheckFreshness$'`.
[This model](../cmd/server/check_freshness_test.go) samples SimHub truth for the scoring oracle once per virtual second over [0, 60). An approval starts green at 0. Dismissal, when present, occurs at 1. A delivered event arrives at 3. Listings are frozen until 26 or through the whole window. Polls run every five seconds starting at 0. A ten-second expiry is enforced by the consumer.

| Incorrect seconds | Event only | Poll | Renew on every poll | Expire once | Event + poll + verified freshness |
| --- | ---: | ---: | ---: | ---: | ---: |
| Dismissed, event delivered | 2 | 29 | 29 | 9 | 2 |
| Dismissed, event lost | 59 | 29 | 29 | 9 | 9 |
| Dismissed, event lost, frozen throughout | 59 | 59 | 59 | 9 | 9 |
| Still valid | 0 | 0 | 0 | 50 | 20 |
| Still valid, frozen throughout | 0 | 0 | 0 | 50 | 50 |

The first three rows count stale success. The last two count blocked valid approvals. A 59-second result is censored at the end of the window. Renewing a lease on every successful HTTP response kept a stale approval alive exactly as long as polling alone. A fixed deadline limits that exposure but also blocks good work.

The last column remembers a delivered dismissal and renews only after the scheduler knows the listing is current. That knowledge is an optimistic assumption. Identical responses from a frozen and a current replica offer no such proof. The experiment assumes a consumer that can expire the decision without another successful write. It establishes no GitHub expiry guarantee. Delayed competing check writes are a [separate failure](#a-delayed-green-check-after-dismissal).

## Restoring publication state behind Temporal

Run `DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./cmd/server -run '^TestPublicationRestore$'` with local Compose running. [Six schedules](../cmd/server/publication_restore_test.go) restore PostgreSQL rows for the pull's review requests and publication index in a disposable schema. The original snapshot has a stored approval for request 8. One control also copies the reservation at insert time, before the receipt update. The harness replaces both tables' contents together after workflow completion. Temporal, the run projection and SimHub stay ahead. This is a logical partial restore with quiescent writers. No cluster backup, failover or storage corruption was involved.

| Surviving evidence | First action after restore | Total forge writes | Result after visibility returns |
| --- | --- | ---: | --- |
| Fresh listing | Run publisher | 1 | ID 1 |
| Empty frozen listing, reservation lost | Run publisher | 2 | Conflict between IDs 1 and 2 |
| Empty frozen listing, reservation intact | Publisher returns unresolved | 1 | ID 1 |
| Exact execution and intent retained together | Merge ID from closed execution, run publisher while frozen | 1 | ID 1 |
| No trusted binding | Hold dispatch and wait for an exact match | 1 | Reconstruct ID 1 |
| Same head, later request 9 also published | Hold dispatch and match request 8 only | 2 | ID 1 belongs to request 8, ID 2 to request 9 |

The supervisor reopens each execution by workflow and run ID after restoration. Its result identifies a review ID and phase. The intent pairing in the positive control comes from the supervisor's retained pre-restore evidence. The result by itself does not carry that pairing. In the successor control, using the newest result for the restored request would attach the wrong ID even though actor and head agree. Reconstructing the older receipt does not restore request 9 or establish which request is authoritative.

In the duplicate case the first local receipt after restore was ID 2. A fresh read added ID 1 to the evidence set and forced conflict. The successor case also produced two writes, but for two distinct intents. Count IDs per intent before classifying duplicates. In the two unbound schedules the harness keeps the dispatch path disabled and uses only a listing and local evidence merge. If the listing stays empty, competing IDs appear or the request lineage is unclear, leave recovery unresolved for investigation. The trial grants no automatic permission to publish again.

## What the consumer can actually observe

Run `go test -race -count=1 -v ./cmd/server -run '^TestObservableFreshness$'`.
[The paired histories](../cmd/server/observable_freshness_test.go) compare response status, modeled headers, body bytes and delivered events at twelve five-second intervals starting at zero. The original submission reaches every consumer at second 20. In the dismissed histories revocation precedes the first read. The baseline is a current, valid approval. Only the test oracle reads destination truth to check the scenario. No consumer gets the simulator's frozen flag or sync time.

| History | First difference from valid | Incorrect seconds using listing alone | Incorrect seconds remembering dismissal |
| --- | --- | ---: | ---: |
| Valid throughout | None | 0 | 0 |
| Dismissal lost, listing frozen | None | 60 | 60 |
| Dismissal delivered at 10, listing frozen | 10 | 60 | 10 |
| Dismissal lost, listing refreshed at 30 | 30 | 30 | 30 |

The silent pair has identical observations and opposite correct decisions over the entire window. Any deterministic rule using just these observations must make the same choice in both. Expiry can choose to block both. Repeated successes, elapsed time and a valid signature on an old submission cannot distinguish the pair. The delivered dismissal is sufficient to veto that ID even when a signed approval arrives later. This experiment concerns the modeled channels for one ID. A source that guaranteed an authoritative revision or an atomic decision at use would change the premise.
