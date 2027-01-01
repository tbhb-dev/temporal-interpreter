# Inspect, fork and edit a workflow

[Studio](http://127.0.0.1:5173/) · [V2 examples](v2.md) · [Verifier](verification.md) · [Design research](workflow-builders.md)

## Try it in five minutes

1. **Explain a decision.** Load **Selective checks · v2**, use its default input and run. Pick step 1 in the visit strip. Browser and Service match the shared Ready guard. Docs is a local fallback, so it stays idle. Click its verdict to open the wire. Switch the draft to first match and repeat. Service now loses on priority. Its input can still be true. A skipped expression has no recorded evaluation.
2. **Follow the data.** Load **CI and review · v2**. Select the Test → Fix wire and look for the Change field. The server offers assignable references such as `out` and `input`. Try changing the source and undoing it. In an execution, expand **Values read** and follow a step number to its producer. Root inputs and an absent optional value both have source zero, with separate labels.
3. **Change history offline.** Run CI and review with the default input. At step 2 select **Fork simulation from here**. In **Pin or override output**, change the Revision number from 1 to 2 and press **Pin and simulate**. The first repair now meets both thresholds. Compare the five-step simulation with the original eight-step path. **Save regression** captures the choices. **Return to path** restores the previous simulation. **Return to run** leaves the original evidence intact. The URL ending in `#run/<id>/step/2` opens the same recorded visit after a reload.
4. **Find a GitHub event.** Open **GitHub deliveries**. Search for a job, SHA, delivery ID, disposition or pull owner. Compare the observed commit and the head in that pass. Open its first step, then follow the decision through to the disposition. For a pull owner, a fork extracts the selected pass with its actual entry input. Simulation steps start at one within that pass.
5. **Change structure.** In **Batch release · v2**, click the wire from Normalize to Summary, insert a script and choose **Validate and apply**. Repeat on the first wire. The two pass-through scripts form a straight line. Select the first, preview extraction, apply and expand the stage. Try undo and redo. To reconnect, change Destination on an ordinary wire or drag a source handle onto another target. The preview names the replaced destination.

## What the controls guarantee

- The visit strip collapses multiple phases for a step to the latest phase. The trace preserves every phase. Scrubbing limits the highlighted path to that point. **Latest** follows incoming visits again. The run inspector shows current records, while visit evidence comes from the selected step. Live commands stay on the latest visit.
- The [picker](../internal/ir/picker.go) uses the compiler's type and prior-publication rules. It offers compatible whole values and fields on existing record constructors for ordinary v2 routes. It explores three field levels and limits work to 1,024 candidate paths. Use JSON for deeper constructors, new mappings, templates and special ports. An invalid draft needs repair before it can yield suggestions.
- [Captured fixtures](../web/src/fixtures.ts) carry outputs by node and visit. The verifier reevaluates branch eligibility, typed joins, bindings and guards. Loop captures preserve the declared control exit at the child boundary. A recorded child exit is allowed only in simulation or path replay. It cannot stand in for body exploration during exhaustive verification.
- Pinning appends an offline alternative at the selected visit. A changed input does **not** regenerate downstream external work. Downstream results remain fixtures, and a new branch without a fixture may need a scenario edit. A fork is an in-memory copy. A downloaded regression contains input, definition and scenario values. Review those values before sharing.
- The captured path comparison checks node order. The factory model uses simulated activity state, test outcomes and votes. It does not rebuild a patch or invoke a model. Question wakes and histories with interruptions or restarted passes need explicit scenarios. V1 retains its own Verify presets. Use the [Temporal history harness](verification.md#temporal-history-replay) for worker compatibility.
- The [delivery history](../cmd/server/deliveries.go) displays up to 200 recent target rows and refreshes every five seconds. Signed filtered events and issue outcomes are best-effort receipts. Accepted pull observations use the durable inbox. Repeated delivery IDs increment counters, including conflicts. A new ID for the same observation can link back to an earlier inbox item. There is no stored raw webhook body. Unsigned traffic never enters the history. Earlier receipts lack timestamps and step links. The original run is still accessible.
- Structural previews compile before changing the draft. Insertions preserve the original wire's guard and mapping and add one step per visit. Stage extraction groups contiguous unguarded scripts and branches with a single entry and simple forwarding. The child gets a private budget, bindings and history. This changes the execution boundary. Test the result before using it. The canvas keeps up to 40 local edits. Loading another example or revision starts a new undo history.

## Checks

Run `node --test web/test/fixtures.test.mjs`, `pnpm --dir web check`, `pnpm --dir web build` and `go test ./...`. With the local Compose stack, `PULL_INTEGRATION=1 go test -race -count=1 ./cmd/server -run TestPullPipeline` uses a fresh schema and fake GitHub lookup. Check a saved path with `go run ./cmd/flow verify regression.json`.

## When a renamed wait still typechecks

[WaitRename](../internal/ir/wait_rename_test.go) uses two consecutive v2 selects with the same Decision type. A read node sends one earlier output to the end. Keep the intended producer at step 1. Rename it, optionally reuse its old ID at step 2 and check the compiler, binding picker and recorded source step.

```sh
go test -race -count=5 -v ./internal/ir -run '^TestWaitRename$'
```

| Step 1 | Step 2 | Reference on read | Source | Step 2 answers | Step 2 times out |
| --- | --- | --- | --- | --- | --- |
| review | retry | nodes.review.output | 1 | answered | answered |
| _retry | retry | nodes.review.output | Compile error | — | — |
| _retry | retry | nodes._retry.output | 1 | answered | answered |
| _retry | review | nodes.review.output | 2 | answered | timeout |
| _retry | review | nodes._retry.output | 1 | answered | answered |

Step 1 always answers. The dangling reference failed at /nodes/2/routes/0 under send with unknown producer review. Once another wait used that ID, the picker offered the old reference again. Every valid graph followed the same four roles. With equal events the end value could not distinguish a changed source. With different events the stale name delivered timeout instead of answered.

A before-and-after comparison of the producer step catches both edits in this fixed linear graph. Structural edits can move steps, so this is no general identity scheme. These are hand-edited definitions run through the IR state machine, with explicit selection values and no timers or UI automation. The [source rename comparison](../authoring/locations/README.md#a-wait-disappears-after-a-rename) tests a separate risk before compilation.

## What survives a captured wait

Run with Node supporting TypeScript directly (tested with v26.13.1).

```sh
STUDIO_CAPTURE=1 go test -race -count=3 -v ./internal/verify -run '^TestCaptureWait$'
```

The test feeds a Go verifier trace through Studio’s [capture function](../web/src/fixtures.ts) and submits the resulting effects against edited definitions. The four visits are review, retry, read and done. Review answers immediately. Retry initially has five seconds. Read forwards retry’s output in the timing trials.

| Answer delay in seconds | Original choice | New limit | Replay captured choice | Replay original delay |
| --- | --- | --- | --- | --- |
| 4 | answered | 3 | answered at +0 | timeout at +3 |
| 5 | timeout | 8 | timeout at +8 | answered at +5 |
| 6 | timeout | 8 | timeout at +8 | answered at +6 |
| No signal | timeout | 8 | timeout at +8 | timeout at +8 |

Times are relative to retry opening. Equality goes to timeout in this simulator. At five seconds the complete trace and captured scenario for an absent answer were identical to those for arrivals at the limit and one second late. After extending the wait, the original input schedules gave different outcomes. Saving the timeout timestamp alone would still lose that distinction. Keep the offered signal and its delay separately to test deadline edits. A captured choice remains useful for forcing a branch.

In the binding trials, read initially forwarded review. Redirecting it to retry preserved every node ID in order. The producer changed from step 1 to 2 even when both answered. When retry timed out the end value changed too. Swapping the two waits instead changed the order comparison and kept the answer attached to review. Removing retry left an unknown effect and verification rejected the scenario.

The test checks the same node sequence criterion as Studio and inspects sources and values separately. It exercises no browser actions, real timers or Temporal replay.

## Captured ballots and version changes

[CapturePanel](../internal/verify/capture_panel_test.go) takes the unanimous approval from the [example scenario](../examples/scenarios/panel.json) and runs the verifier twice. Both runs start at version 7. The second injects version 8 at tally. Feed each trace to the same Studio capture function used in the [wait trial](#what-survives-a-captured-wait).

```sh
STUDIO_CAPTURE=1 go test -race -count=3 -v ./internal/verify -run '^TestCapturePanel$'
```

The captured scenario strings were byte-identical. Both pinned the three branch replies. The expected paths differed after tally.

| Scenario and starting input | Last visits after tally | Final version | Counted |
| --- | --- | ---: | --- |
| Original, 7 | finished | 7 | yes |
| Version change, 7 | readPanel → retired | 8 | no |
| Effects captured from retired trace, 7 | finished | 7 | yes |
| Same effects, edit input to 8 | finished | 8 | yes |
| Restore the version change at tally, 7 | readPanel → retired | 8 | no |

The path comparison catches the missing retirement. Editing the starting version changes what the votes apply to and leaves the approval path intact. Restoring the timed version event reproduced the full original retired trace. A pinned vote can drive a simulation on a different input. It carries no evidence that a reviewer judged that input.

The test uses verifier frames directly and changes the input programmatically. It exercises neither a browser nor a stored workflow history.

### Capture from the run API

Repeat with [actual panel executions](durability.md#a-dirty-review-that-the-sweep-skips) on the local Compose stack. The [test helper](../cmd/server/review_seat_capture_test.go) reads the run through the GET handler, keeps the last event per step in first-seen step order as Studio does, calls the TypeScript capture function and posts the bundle to the verify handler. Both HTTP calls use in-process recorders. Node v26.13.1 runs the capture. No browser participates.

```sh
DURABILITY_INTEGRATION=1 STUDIO_CAPTURE=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewSeatWorkflow$'
```

Every completed original path went through tally, readPanel and retired. Sibling timing can change which votes were available before version 8. Compare the exported effects with a control that adds version 8 at tally.

| Observed output at fork | Captured effects alone | Restore version at tally |
| --- | --- | --- |
| Three approvals | finished | original retired path |
| Ballot containing unavailable | ask → sleep | original retired path |
| No ballot after failed fork | incomplete at panel | no ballot to supply |
| Same failure plus completed restart | incomplete at panel | no ballot to supply |

The verifier returned HTTP 200 even for incomplete runs. For both incomplete rows it reported missing branch outputs for panel and emitted only readPanel. The explicit restart appended readPanel and retired to the earlier readPanel and panel. It did not fill the earlier gap. A successful latest pass can coexist with an incomplete capture over the accumulated visits.

Adding the event to completed ballots recreated the node sequence. The test does not reconstruct the original transaction ordering, attempts or which seat saw the version change first. The version placement is a deliberate simulation input chosen from the test schedule.

**Isolate the restart.** Filter the visits by the replacement’s Temporal run ID before capture. Its only two nodes were readPanel and retired. Verification still reported missing branch outputs. With the original version 7 input, the verifier starts a new judging pass. Nothing in the captured scenario tells it the first read already observed version 8. Supplying the current version from that recorded read as an effect on readPanel reproduced the two-node path in all six restart trials. This is a control for this particular transition. It neither recovers the earlier ballot nor reconstructs general persisted state.

## One sleeping response for three timer states

Can the current run API tell Studio whether a timer is outstanding? Run [TestWaitProjection](../cmd/server/wait_projection_test.go) and the [panel retry](durability.md#lose-the-reply-after-opening-the-question) with Compose up.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^Test(WaitProjection|ReviewAskDelivery)$'
```

Start an operator Question on its private Temporal queue. Pause Record after saving sleeping and again before saving resumed. Between those pauses wait for TimerStarted in the same execution, then send a wake without changing the Question. Query the complete body of `GET /api/runs/{id}` in process at each boundary. Count timer events in that execution's history.

| Observation | Started | Canceled | Fired | Status | Body compared with first |
| --- | ---: | ---: | ---: | --- | --- |
| Sleeping saved, activity reply held | 0 | 0 | 0 | sleeping | baseline |
| Timer recorded, no wake yet | 1 | 0 | 0 | sleeping | identical |
| Wake processed, resumed save held | 1 | 1 | 0 | sleeping | identical |

In all three runs the entire response stayed byte-for-byte equal across all three reads within the run. After the last read the fixture submitted a withdrawal, released Record and confirmed that the workflow finished Withdrawn.

The panel test adds a second distinction. With an early buffered wake the signal preceded TimerStarted and TimerCanceled. Both timer events referenced the same workflow task completion. With the late wake the signal came between those events and their task completion IDs differed. Both cases recorded one sleep and one resume in SQL in every repetition. Neither timer fired.

A display can say the last recorded step was sleeping and show its intended deadline. To claim a timer is still outstanding, it needs additional evidence. Even TimerStarted in isolation would include the buffered case. These probes use one timer per execution and inspect history at controlled boundaries. They do not measure production delays or implement a continuously current wait display.

## Can a poll undo a completion?

[The refresh trial](../web/test/refresh.test.mjs) runs the JavaScript body of the [Studio run effect](../web/src/routes/index.tsx) in Node with controlled promises. The fixture extracts the effect by its source delimiters. A source change may require updating those delimiters. Run `node --test web/test/*.test.mjs` with local Node (26.13.1 here).

Mount one panel, deliver an event hint and tick the five-second poll. This issues three list requests and three detail requests. Assign snapshots in request order, selecting → running → completed. Resolve the lists in order and try all six arrival orders for detail. The list ended completed in every case. Four detail sequences ended on an earlier state. In each, a subsequent poll with no competing response restored completed. Cleanup before either response suppressed both state updates.

Now separate the order in which three requests start, observe the state and return. Trigger the second refresh by reconnecting. Hold issue order fixed and permute both reads and arrivals. Assume each request sees one distinct snapshot. Compare the actual callback with two modeled filters.

| Rule | Stale final detail across 36 schedules |
| --- | ---: |
| Actual effect, last arrival | 24 |
| Keep highest request number | 24 |
| Keep highest supplied observation revision | 0 |

For example, let the third request read selecting before the first request reads running. Let the second request read completed. Rejecting every response older than request three discards the only completed snapshot. The issue number orders requests at the client. The supplied revision orders observations by construction and is absent from the current API.

These are schedule counts, not observed production frequencies. The test exercises the callback and its state setter calls without rendering React or opening a network stream. It assumes coherent snapshots. [Two prompt deliveries](durability.md#two-executions-writing-the-same-prompt-slot) can also leave inconsistent evidence inside a single response.

### Can the review sequence order responses?

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestReviewRefresh$'`. [The API probe](../cmd/server/review_refresh_test.go) seeds a running version 7 review. Call PanelVote twice for one seat. Read the panel through the run handler before the first call, inside its callback after reservation, after the vote commits and after redelivery.

| Observation | Seat | Review sequence | Private counter in control |
| --- | --- | ---: | ---: |
| Initial | absent | 0 | 0 |
| Runner entered | pending | 0 | 1 |
| Runner returned | approve | 0 | 2 |
| Duplicate delivery | approve | 0 | 2 |

All five runs on the ordinary schema had identical decoded responses after removing review.votes. The run stayed running. The two snapshots on either side of settlement also had the same seat count. A check based on the workflow revision, event count or review sequence could not distinguish those responses. The [panel store](../internal/review/store.go) deliberately lets sibling seats share the pass sequence.

A private control increments a column on the run in the same transaction as each distinct review state update. The run handler selects the run columns, so the test sees that field without changing the handler. The counter ordered all three distinct snapshots in every repetition and stayed fixed for the cached result.

The probe uses PostgreSQL and the actual HTTP handler in process. Calls to the store run directly with one fixture callback, without Temporal events. The control observes only review state updates. It covers neither other writers of run data nor contention from taking another row lock. It adds no migration.

### What does the response counter block?

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestReviewRefresh(Lock)?$'`. The [two-seat control](../cmd/server/review_refresh_test.go) reserves agy and claude, pauses both callbacks, locks the run row in another transaction and lets the callbacks return approvals. Compare the ordinary schema, the parent counter above and a private counter on the review row itself.

| Counter | While the run lock is held | Counter then | Final counter |
| --- | --- | ---: | ---: |
| None | both approvals committed | absent | absent |
| Run row | both pending | 2 | 4 |
| Review row | both approvals committed | 4 | 4 |

The parent case releases the first callback and confirms via pg_blocking_pids that its writer is waiting on the run lock. Release the second callback and confirm its writer waits on the first. The first writer still owns the review row. Only after releasing the run lock can both approvals commit. In the other two cases both callbacks are released together and both writers return before the lock is released.

Five repetitions per case. The local trigger increments a column during the existing review update. It counts both reservations and both settlements without acquiring the extra parent lock. The current handler returns only the review state from that table, so the local column would require explicit projection. Neither counter orders other sources of data in the run response. This measures an induced lock dependency without estimating its frequency or duration in a live system.

### One shared stream and three panels

Run `node --test web/test/*.test.mjs`. [The fixture](../web/test/refresh.test.mjs) also executes the [shared worker](../web/src/events.worker.ts) with fake ports and an EventSource stub. Node 26.13.1 reports its TypeScript stripping API as experimental. Connect three panels while the feed reports open. Count calls to the injected API before resolving any request.

| Intervention | Extra list calls across tabs | Extra detail calls across tabs |
| --- | ---: | ---: |
| Mount and initial open report | 6 | 6 |
| 100 event hints about a different run | 300 | 300 |
| Disconnect one tab, send an output chunk | 0 | 0 |
| Send a panel event | 2 | 2 |
| Report a disconnect and reconnect | 2 | 2 |

The worker created one stream. Each tab still refreshed its list and detail for every event hint, including events about another run. Output chunks took a separate path. These are API invocations, without browser scheduling, caching or completed HTTP traffic.

**Sharing reads under load.** In one panel hold both initial responses at selecting. Deliver 100 hints about that panel after a simulated completion. Compare two test-only wrappers around the injected API. The first shares each pending promise. The second remembers the demand for a fresh read and shares one additional request per path after the first settles.

| Wrapper | Calls before next poll, list + detail | Detail setter calls | Last detail |
| --- | ---: | ---: | --- |
| Share pending | 2 | 101 | selecting |
| Share and follow up | 4 | 101 | completed |

Both showed completed after a quiet poll. Sharing requests saved work but still ran the response handlers. A follow-up read mattered when the first snapshot predated the last hint. The test schedules one finite burst and successful reads. It measures neither React renders nor sustained throughput.

## A draft that crosses an answer replacement

Can refreshing a Question change the meaning of an unsent draft? Run [TestQuestionDraft](../cmd/server/question_draft_test.go) with Compose and Node 26.13.1.

```sh
STUDIO_CAPTURE=1 DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestQuestionDraft$'
```

Start with a reserved Question at subject version 1 and answer version 1, undecided. A draft says approve with simulated presence checked. Another submission settles changes at answer version 2. Keep the draft fixed. Supply either the first or the refreshed snapshot to [the panel](../web/src/question.tsx). Its parent keys the panel by run and **subject** version. Both snapshots have the same key. The send closure reads **answer** version from the visible Question at submission.

| Snapshot and action | Submitted base | HTTP | Final answer | New signals |
| --- | ---: | ---: | --- | ---: |
| Original snapshot | 1 | 409 | changes v2 | 0 |
| Refreshed | 2 | 200 | approve v3 | 1 |
| Refreshed, pin draft's original base | 1 | 409 | changes v2 | 0 |
| Refreshed, lose follow-up GET, poll, send again | 2 then 3 | 200 twice | approve v4 | 2 |
| Same loss, replay original submission | 2 twice | 200 twice | approve v3 | 1 |

**What failed in the last two rows?** The [submit callback](../web/src/routes/index.tsx) awaits both POST and GET. If the follow-up GET fails, the panel reports the error and skips clearing the text and presence. Once a later poll returns settled v3, a fresh click can use a new delivery ID and base 3. Replaying the original ID and body returned accepted=false. The two paths left identical answer text and different versions.

Pinning a draft's base asks for reconsideration when the decision changes underneath it. Preserving the original submission across uncertain delivery addresses a different problem. A retry and an intentional repeat of the same answer cannot be distinguished by text alone.

**Scope.** [The Node fixture](../web/test/draft.mjs) extracts the checked-in send and submit callbacks. It supplies deterministic IDs and simulated local presence, stubs the POST response to capture the event and injects the GET failure. The Go test separately delivers those captured events to the real HTTP handler, counts signals with a test client, and drives acceptance directly in PostgreSQL. It uses actual run responses for the visible snapshots. These are scripted closures with retained draft state. No browser rendering, user attention, live agent or Temporal worker is measured. Node's TypeScript stripping API is experimental.

### Editing during submission

Run `node --test web/test/draft.test.mjs`. The [test](../web/test/draft.test.mjs) pauses the POST promise after the [panel callbacks](../web/test/panel.mjs) have captured approve. While busy is true, change the simulated text state to changes. Resolve or reject the original request, then inspect the posted event and final draft.

| POST result | Follow-up GET | Posted text | Final draft |
| --- | --- | --- | --- |
| accepted | success | approve | empty |
| duplicate | success | approve | empty |
| conflict | skipped | approve | changes |
| accepted | failure | approve | changes |

The busy flag disables the submit button. The text area has no matching busy check. A successful refresh cleared the newer text even though the submitted event contained only the original answer. A duplicate response took the same path. An error preserved the edit but left the user to distinguish a failed submission from a failed refresh.

This test supplies setter functions and a simulated edit. It does not send a second event or render the form. A draft revision at send time would let an editor distinguish clearing the submitted text from discarding an intervening edit. The persisted answer version alone cannot identify local keystrokes.

### Two tabs and one pending answer

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestAnswerConflict$'` against the local stack. [The handler trial](../cmd/server/answer_conflict_test.go) sends A (changes) and B (approve) at subject version 1 and answer base 0. A gets HTTP 200 with `accepted=true`. B gets 409 while A is pending. Hold B's ID and base fixed, settle A, then submit B again.

| Fate of A | Second B | HTTP for B | Final answer | Stored deliveries / signal attempts |
| --- | --- | --- | --- | --- |
| Applied | approve | 409 | changes v1 | 1 / 1 |
| Rejected for missing presence | approve | 200 fresh | approve v1 | 2 / 2 |
| Rejected for missing presence | abstain | 200 fresh | abstain v1 | 2 / 2 |
| Edit withdrew the Question | approve | 409 | none v0 | 2 / 2 including edit |

The pending and stale conflicts in the first row had identical bodies. The first 409 left no delivery for B. A delayed retry could become the first recorded use of B, even with changed text. By contrast an exact replay of A returned 200 with `accepted=false` in all four rows, and changing A's text returned 409. The [store](../internal/question/store.go) binds the ID when it records a candidate. Later rejection leaves that binding intact.

A client deciding whether to resend needs both the latest Question state and the operator's current intent. Retrying every 409 can submit a draft after the operator has moved on. Three runs agreed. These are ordered HTTP handler calls with real PostgreSQL transactions, manual activity execution and counted signal attempts. Presence is a fixture flag. The trial does not exercise browser retry policy or worker delivery.

### Two writers blocked behind settlement

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestAnswer(Waiters|Conflict)$'`. [TestAnswerWaiters](../cmd/server/answer_conflict_test.go) holds a share lock on the effects table. A's AcceptAnswer updates the Question and stalls inserting its effect. Start B (approve), then C, both with base zero. Observe the chain of blocked backends from the barrier through A and B to C before committing the barrier. Neither submitter has returned. Settle B only after both calls return.

| A | C relative to B | B | C | Final answer | Delivery rows |
| --- | --- | --- | --- | --- | ---: |
| Applied hold | Separate ID, changes | Stale | Stale | hold | 1 |
| Rejected | Separate ID, changes | Fresh | Pending conflict | approve | 2 |
| Rejected | Identical replay | Fresh | Duplicate | approve | 2 |
| Rejected | Same ID, changes | Fresh | ID conflict | approve | 2 |

Every row produced one durable answer wake. When A failed validation, B could arrive while the decision was uncommitted and still claim base zero on its first call. C then saw B's delivery even though it started before B committed. The store reads delivery identity after acquiring the Question lock. It can distinguish the duplicate and payload conflict before applying the pending check.

All three repetitions agreed for this forced order. The trial uses the PostgreSQL store directly. It says nothing about fairness between callers or arrival order at an HTTP endpoint. The first harness timed out looking for a new backend in a transaction's activity snapshot. The working barrier polls live ungranted locks and follows the blocking PIDs.

## Reading recovery evidence

Apply migration 010 through normal server startup. Open the run inspector, then compare the live command receipts with the recorded wait. The inspector shows the current snapshot even while the visit strip is on an earlier step. Use the full delivery ID to distinguish retries with identical text. Entries are sorted by ID, not by time.

* A pending answer has been received. A subject change while it waits is flagged separately. Applied answers name the version they produced. A later replacement leaves that version visible. Rejection and withdrawal are distinct terminal outcomes for a candidate.
* Older deliveries without settlement evidence say “Outcome unknown”. A matching answer or wake cannot identify the original command. Only a candidate still present in the current record is shown as pending. The API omits submitted text from receipts.
* A Review version command older than the current revision is superseded. A mismatch between the Review input and the current revision flags a stale review. The inspector does not infer the fate of unrecorded commands, including a 409 or a direct Temporal signal.
* Approval, selection and timer waits show the last recorded node and step. A conflicting trace suppresses the approval or event controls. A matching projection cannot prove a timer is still live. Check the latest visit before acting.
* A repair in publishing, or a blocked or superseded delivery with a candidate commit, needs a branch and CI check. The commit is recorded before dispatch. It does not establish that the remote ref advanced. These are repair pushes. The simulated Reviews App uses separate fixture storage.

[Answer settlement](../internal/question/store.go) updates the delivery inside the transaction recording the decision. [TestQuestionReceipt](../cmd/server/question_receipt_test.go) compares the run API with a separate trigger, reverses two identical answers, rolls back a decision and replays its token. Run `DURABILITY_INTEGRATION=1 go test -race -count=1 ./cmd/server -run '^TestQuestionReceipt$'` with Compose and `node --test web/test/recovery.test.mjs`.

## Recovering a review after worker loss

The [browser trial](../web/test/publication.cjs) runs inside the [reserved crash schedule](durability.md#a-worker-exits-before-saving-the-review-id). With local Compose running, start Vite from web with `pnpm dev --port 5198`. In another terminal at the repository root, with Chrome installed and Playwright resolvable by Node (for example via NODE_PATH), run

```sh
DURABILITY_INTEGRATION=1 STUDIO_PUBLICATION=1 go test -race -count=1 -v ./cmd/server -run '^TestPublicationCrash$/^reserved$'
```

After both workflows complete unresolved, the run inspector displays the publication intent and recorded IDs. A synthetic rejected-request control displays failure with no action. Reloading the real crashed run shows an unconfirmed publication. **Check again without posting** makes a listing request. With frozen reads the panel still says unconfirmed and explains that no matching review was visible. After simulator sync, the same button records ID 1 and disappears. Replaying the command and reloading preserves one ID. A mismatched intent receives 409 before consulting the forge.

The [test adapter](../cmd/server/publication_studio_test.go) augments the real run detail with the one publication in the disposable database. It matches the fixed pull, actor, head and intent and merges IDs without invoking the dispatcher. Two clicks and a replay issued three GETs and zero writes to SimHub. The browser test checked the panel fit at 1440 × 960. The rejection control checks wording and available actions only. No user study was conducted.

The ordinary API does not serve this fixture table or enable the action. The adapter holds the last lookup flag in memory. IDs persist in PostgreSQL. A receipt confirms publication only. It says nothing about [current approval](durability.md#how-long-can-dismissal-stay-green), and a missing receipt cannot establish failure.

## Two operators and a delayed receipt

Use the [browser prerequisites above](#recovering-a-review-after-worker-loss) and run
`DURABILITY_INTEGRATION=1 STUDIO_PUBLICATION=1 go test -race -count=1 -v ./cmd/server -run '^TestStudioOperators$'`.

[The fixture](../cmd/server/publication_studio_test.go) loses the response to a committed POST and freezes the listing. The reserved workflow finishes unresolved. After the listing catches up, two independent Chrome processes open the same run without a local receipt. Both click **Check again without posting**. Each handler captures an approved listing and pauses before updating the database.

The supervisor dismisses ID 1. It validates the signed dismissal before processing the older signed submission. The dismissal is recorded separately by ID and the late submission supplies the missing receipt. Only then can both older lookups merge their IDs. Neither can clear the dismissal. Both panels show **Review published · dismissed** and remove the lookup action. Replaying the lookup and reloading both browsers preserves exactly one ID and the dismissed label. The two clicks and replay caused three forge GETs, zero forge POSTs. A stale intent returned 409 before any listing.

The test scopes evidence to one fixed pull, actor, intent and head. The fixture supplies the dismissal table and action. The normal server does not enable either. The browser harness disables SharedWorker inside the test pages so the page-level event stub covers all subscriptions. This exercises command responses and reloads without live event fanout. The schedule orders the evidence writes before the stale handlers resume. It does not order arbitrary browser responses or test an operator authorized to force another POST.
