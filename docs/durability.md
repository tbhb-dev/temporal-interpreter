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
  -run '^Test(FactoryEvidenceHistory|EvidenceIntegrity|EvidenceRollover)$'
```

The offline verifier explored 300 states and 299 transitions with no violations. It builds synthetic references locally. The [factory experiment](../cmd/server/evidence_test.go) ran two fixture factories on a temporary repository. Each built a failing patch, tested it, repaired it and collected three fixture votes. Both reached ready after two rounds. Both histories replayed offline.

| Representation | Parent events | Sum of protobuf event bytes | Single replay |
| --- | ---: | ---: | ---: |
| Inline | 185 | 73,073 | 12.84 ms |
| References | 188 | 50,730 | 2.62 ms |

References cut the measured bytes by 30.6%. The second replay benefited from a warm process. A single pair of timings cannot predict the replay speedup. The test checks that the patch and passing test transcript are absent from the reference history.

The [activity adapter](../internal/runtime/evidence.go) uses conditional creation under a kind and SHA-256 digest. It validates an existing object before accepting a duplicate write. An activity reconstructs the expected address from its host-owned review record, validates the size, digest and type and passes only verified content to the consumer. Graph-controlled keys never direct object reads. PostgreSQL still retains one copy per round for the UI, downloads and independent comparison.

The [integrity checks](../internal/runtime/evidence_test.go) rejected a missing object, equal-length corruption and an attempt to overwrite corrupt evidence. A separate 32 KB fixture crossed Continue-As-New by reference. The second run resolved the patch. Both histories replayed after removing only that temporary object, without any activity implementation. This establishes replay of completed reads. A new read still needs the object. Keep objects for the lifetime of all consuming chains and the replay window. There is no automated deletion policy yet.

## Overnight handoff

First pass, 2026-12-31 05:14 UTC. Local commits `e06d43e`, `71ca826` and `1481a1d` cover upgrade and rollover, crash recovery and signal comparison respectively. The RustFS change follows. The Go suite, vet, race checks on the touched packages, web type check and build passed. A local Chrome check supplied two synthetic run IDs to the event view and verified grouping, jumping to step two and a matching Temporal history link. The live Question test separately verified the database trace. The running shared server and worker were left on their existing binaries. Migration 009 ran only in disposable schemas.

Continue with isolated checks. The first pass used this checkout because the runbook path was absent and the peer launcher clones the remote, which lacks the local implementation. Recheck that assumption before sending work to a peer.

1. In `9e26c34` the short deadline, missed wake, pull rollover, existing pull pipeline and replay checks passed. A separate 4h20m deadline test is in progress. Check `.local/durable-soak.log` after 2026-12-31 09:44:43 UTC (04:44 Eastern). Queue `durable1798694682709306000` went offline at 05:24:46 UTC. Do not start another long test. Verify the final assertions before recording a pass.
2. Start cancellation passed in `53b1a4c`. The interrupted builder, fix, panel, review and Judge checks also passed using only counted fixtures.
3. Repeat the integrated checks after a gap, compare observations with this log and document any variance. Use additional time for the artifact payload-size comparison and an inventory of remaining gaps.

Run the thirteen existing integration checks in a single invocation on a local Mac with Compose. The factory uses an isolated Git checkout and the host's sandbox-exec. Preserve the output in an ignored log and extract the evidence here. Exclude opt-in provider tests.

```sh
DURABILITY_INTEGRATION=1 go test -count=1 -v \
  -run '^Test(QuestionUpgrade|QuestionRollover|DeadlineAcrossWorkerLoss|PullRollover|StartRecovery|CancelStart|JudgeCrashRecovery|FactoryAndPanelCrashRecovery|TurnHeartbeatLoss|ContributionTransport|FactoryEvidenceHistory|EvidenceIntegrity|EvidenceRollover)$' \
  ./cmd/server ./internal/runtime
```

All eight checks passed together on 2026-12-31 at 05:14 UTC. The server package took 61.73 seconds and runtime took 18.42 seconds. The local log is `.local/durable-integrated.log`.
