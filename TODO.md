# Interpreter work list

## Verification spike

Track evidence and reproduction steps in [Verification](docs/verification.md). Keep simulations offline and feed the same Go interpreter that drives Temporal.

- [x] Validate Cedar schemas and concrete permissions, CEL routes, Starlark entry points and generated JSON Schema contracts.
- [x] Static graph diagnostics and independent prerequisites, including exhaustion routes.
- [x] Run finite effect contracts against the v1 evaluator. Check safety and permitted outcomes. Report incomplete searches.
- [x] Inject faults on virtual time. Exercise loss, duplicates, reordering, crash recovery, retries, timeouts, policy changes, withdrawal and cancellation.
- [x] Explore the stale approval race with and without an atomic merge guard.
- [x] Check independent TLA+ models for merge safety, scheduling, retry, join, cancellation and progress.
- [x] Generate and minimize regression cases against the evaluator.
- [x] Run scenarios from the CLI and wire the same checks into CI.
- [x] Add Studio Verify with canvas replay and portable regression files.
- [x] Exercise the UI, publish results and record assumptions.

## Design questions and follow-ups

- [ ] Prototype [grouped routes](docs/v2.md#grouped-routes-planned) with nested AND, OR and NOT, shared guards and explicit first-match or all-matches selection. Show the group tree in the edge inspector and trace. Verify typed joins when some branches are skipped.
- [ ] Add typed [break and continue](docs/v2.md#loop-exits-planned) inside sequential loop bodies. Preserve visit limits, reject out-of-scope exits and check skipped steps on replay.
- [x] Build [a patch from a GitHub issue](docs/v2.md#software-factory), execute trusted checks, collect two independent approvals and exercise a bounded repair.
- [x] Separate [service resilience](docs/v2.md#resilience-boundaries) from Temporal infrastructure retries. Exercise Failsafe-go on the issue read and inject recovered, exhausted and denied reads in Verify.

- [x] Try [Question](docs/v2.md#question) first. Register a typed activity, wait for a wake or a timer, reread records, and bound one pass. Test duplicate delivery against a replacement answer.
- [x] Fan out to the [parallel review panel](docs/v2.md#parallel-review-panel), join named votes and resolve a split through a durable Question.
- [x] Run [sandboxed ACP reviews](docs/agents.md#tested-macos-sandbox-permissions) with Codex, Claude and agy. Recheck native sessions after adapter upgrades.
- [x] Try [Review](docs/v2.md#versioned-review). Exercise retirement of an outstanding verdict, independent reviewers and a late agent result.
- [ ] Test [the pull design](docs/afakt-pull.md) against real forge observations. Find an enforceable freshness boundary.
- [x] Handle record changes during Review and graph-wide terminal interrupts in Batch release.
- [x] Add typed child stages, bounded foreach, race, select, explicit loops and failure routes.
- [x] Step, pause, inspect CEL, inject events, fork and save a replay in Studio.
- [ ] Exercise [asynchronous events](docs/asynchronous-events.md) across a full host restart with an outstanding agent and an undelivered wake.
- [ ] Check real provider identity against trusted authorship history and reconcile an interrupted turn without paying for a duplicate.
- [x] Validate [typed references and interpolation](docs/types-and-dataflow.md) in the v2 factory fix loop.
- [x] Generate finite TLA+ models from the typed IR and declared effect contracts. Flag unsupported semantics as incomplete and fail the CI coverage check when a new node kind lacks a model. Keep the [independent interpreter spec and Go comparison](docs/verification.md#keeping-the-interpreter-and-the-spec-in-sync).
- [x] Run [parallel checks](docs/v2.md#parallel-checks) as isolated named scripts with an exclusive typed join.
- [x] Compare v2 with an [independent transition model](spec/V2.tla). Include activity completion order, duplicate wake hints and commands arriving mid-pass.
- [x] Deliver Question wake records to a real waiter and exercise supersession during an in-flight effect.
- [x] Review [the 15 candidate workflows](docs/afakt-gaps.md) and identify the first shared gaps.
- [ ] Compare a candidate Cedar policy with a trusted baseline using symbolic implication. Keep the trusted check outside editable graphs.
