# Interpreter durability experiments

The five experiments for the night of December 30–31, 2026 use the current checkout and local Compose services. Start with [the design questions](temporal-roadmap.md). Preserve user data, external services and the Studio worker. Use a fresh test schema and Temporal queue per live run. Never point the crash tests at a user process. No provider calls or GitHub writes.

## Work log

- [x] Compare an interpreter upgrade with a replay marker and a pinned deployment while Question sleeps. Check old and new behavior on the identical graph.
- [ ] Roll the execution at a quiet pass boundary while commands and timers race. Preserve graph, deadline, generation, budget and trace across children and restarts. Show the run chain in Studio.
- [x] Reconcile a committed start with an uncertain Temporal response. Stop and recover around a counted fixture turn. Reuse committed results and surface ambiguity without another launch.
- [ ] Exercise typed RustFS references for patch and test evidence. Check missing and corrupt objects, rollover and history costs.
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

The live run finished Withdrawn with 12 contiguous steps across two Temporal run IDs, one absolute deadline and one completed child. The worker records the Temporal run ID on events. Studio groups those IDs under one execution and links the histories. Old rows have no invented run ID. New v2 starts honor the history suggestion or 40 passes at a quiet boundary. Older inputs keep their previous behavior. Test limits belong to the host. This is not a general command inbox. The pull-specific generation and repair budget test and a timer actually firing at rollover remain separate checks.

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

### Single-reviewer Judge

The review row now carries the pending invocation token before the provider can see a prompt. A second delivery first looks up the committed result. If only a reservation exists it opens an operator Question and retires the stale pass. The old turn cannot publish into the new state. The second infrastructure delivery is for recovery. It does not authorize a second launch.

| [Stopped fixture](../internal/runtime/turn_recovery_test.go) | ACP prompts | Redelivery |
| --- | ---: | --- |
| Immediately after reservation | 0 | Operator Question |
| Prompt accepted | 1 | Operator Question |
| Output seen before commit | 1 | Operator Question |
| Result committed before reply | 1 | Saved verdict |

A reservation alone cannot distinguish the first two cases. This deliberately costs an occasional manual decision. The fixture runs the ACP protocol against a local transcript. No subscription or live provider is involved. Multi-seat and builder operations have separate reservation logic and still need their own recovery checks. No in-flight native session is resumed.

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
