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

- [ ] Try Question first. Register a typed activity, wait for a wake or a timer, reread records, and bound one pass. Test duplicate delivery against a replacement answer.
- [ ] Try Review next. Exercise retirement of an outstanding verdict, independent reviewers and a late agent result.
- [ ] Test [the pull design](docs/afakt-pull.md) against real forge observations. Find an enforceable freshness boundary.
- [ ] Promote [asynchronous events](docs/asynchronous-events.md) from experiments into the interpreter. Include generation changes and durable correlation across restarts.
- [ ] Validate [typed references and interpolation](docs/types-and-dataflow.md) against the factory before adopting v2.
- [ ] Specify fork scopes, skipped branches, conflicting writes and join semantics before implementing parallel execution.
- [x] Review [the 15 candidate workflows](docs/afakt-gaps.md) and identify the first shared gaps.
- [ ] Compare a candidate Cedar policy with a trusted baseline using symbolic implication. Keep the trusted check outside editable graphs.
