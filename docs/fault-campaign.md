# One completion, two reviews

A successful workflow can leave a duplicate review. We lost the activity result just after the simulated GitHub server committed the review. Temporal delivered the activity again. The workflow completed once in both runs.

| On redelivery | HTTP calls across both attempts | Reviews committed | PostgreSQL completion events | Temporal history events |
| --- | --- | ---: | ---: | ---: |
| Post again | POST, POST | 2 | 1 | 42 |
| Look for the review first | GET, POST, GET | 1 | 1 | 42 |

[Paired reports](review-retry.json) · [Smallest failing schedule](../cmd/server/testdata/lost-review-reply.json) · [Graph](../cmd/server/testdata/post-review.json) · [Test adapter](../cmd/server/campaign_test.go)

The decisive observation came from [simhub](../simhub/README.md). The adapter checks both its call log and the reviews stored on the pull. It separately checks the returned review ID, the workflow result and the completion event in PostgreSQL. Counting workflow completions alone would have missed the duplicate.

## Did we already review this change?

Start with the logical request. In this fixture the head can stay fixed while a new finding, plan revision or explicit follow-up changes what the reviewer must consider. Compare the [subject and request fields](#what-counts-as-the-same-review-here) before counting retries. In the R8 → R9 control two reviews were intentional.

[Run the combined trial](#two-publishers-and-a-lost-reply-on-one-request) to see one generation produce three reviews and two generations produce one.

For a single request, track these observations separately. A workflow history alone cannot answer all six questions.

| Question | Evidence to inspect | Observed result |
| --- | --- | --- |
| Did the workflow run again? | Workflow ID and distinct Temporal run IDs | [Two runs reused one verdict](durability.md#a-different-reviewer-worker-reads-the-stored-verdict). |
| Did the provider do more work? | Provider calls tied to the request, including attempts that lost their reply | [One run with two activity attempts](#one-recorded-launch-can-hide-two-model-calls) made one or two generations. [Overlapping reviewers](#two-generations-before-the-first-save) also generated twice without any retry. |
| Is there a durable decision? | Committed outcome for this request and revision, plus any reserved seats | [Three approving callbacks](durability.md#when-saving-a-panel-vote-fails) left only two saved approvals and an incomplete panel. |
| Did a publication commit? | Every distinct matching destination ID and the local reservation or receipt | [The same two disconnects](#what-a-spent-retry-proves) hid zero, one or two commits. |
| Is the approval still usable? | Current review status, subject and blocking findings at the action boundary | [A cached success survived dismissal](#how-long-must-the-destination-remember-a-review). |
| Did someone see a conflict? | Committed evidence set, notice delivery and the exact acknowledgement | [Both publishers missed the duplicate](#every-restore-order-after-two-empty-reads) in 24 schedules. [A replayed notice](#dispatch-notices-across-a-commit-gap) arrived after a larger set. |

**Recovery choices in the fixture.** Reuse a valid stored verdict when only publication needs attention. If the intent already has a matching receipt, inspect its current status before acting. If the outcome is unknown, an empty list can coexist with a delayed write. Waiting can strand an unsent approval. A deliberate retry can duplicate a committed one. A [destination that remembers the logical request](#can-an-operator-safely-authorize-a-resend) changes this tradeoff only while the key survives and every writer uses it. Multiple distinct matching IDs are evidence worth retaining even if one is later dismissed.

### Follow an approval through a change

Suppose R8 was approved on A. A publisher lost its reply. Before a retry, an operator corrected the answer, the pull moved to B and then returned to A. Check the boundaries below independently. The trials vary one boundary at a time.

| Boundary | What can still look unchanged? | What changed in the fixture? |
| --- | --- | --- |
| Count the verdict | Temporal still awaits a tally reply | A [complete tally](durability.md#a-lost-tally-reply-across-a-version-change) closed the review and refused the newer version. An incomplete tally accepted it. |
| Ask for help | The parent completed Outdated | A [saved Question](durability.md#lose-the-reply-after-opening-the-question) remained dispatchable. A [detached Pull Question](afakt-pull.md#replacement-answers-after-detaching-a-question) accepted a correction that a matching search could find when A returned. |
| Authorize the send | The latest visible wake still matches the counted approval | A [locking query](durability.md#reserving-publication-from-a-mixed-read) returned the replacement answer beside that old wake. Matching text also missed a second approval. |
| Reconcile the send | No review is visible after EOF | The [delayed original](durability.md#a-replacement-after-dispatch) committed after correction even without a retry. |
| Merge duplicate records | A single SQL row remains | [Two earlier reservations](#switch-after-both-reservations) let both writers send. The merged record ultimately contained both review IDs. |

**A useful diagnostic question** is which fact justifies the next action. A saved verdict can spare a model turn. An answer version can identify the decision a caller observed. Neither establishes whether a delayed POST can still land. Separate the decision to review again from the decision to send again.

These are experiments across separate fixtures. They do not establish a single end-to-end guarantee. For a combined regression run use the local Compose services and Node with TypeScript support. The fixed shuffle seed varies test order relative to declaration order. Barriers inside each trial control the critical interleavings.

```sh
DURABILITY_INTEGRATION=1 STUDIO_CAPTURE=1 go test -race -count=1 -shuffle=8631 -v ./cmd/server \
  -run '^Test(Review(Dedup|Spent|NoticeDispatch|Reentry|TurnLoss|SeatSave|SeatRetire|SeatWorkflow|GrantWindow|RenderingCutover|TallyDelivery|AskDelivery)|PublicationRecovery|PullQuestionWithdrawal|Answer(Lock|Reservation|Dispatch)|ReplacementAnswer)$'
STUDIO_CAPTURE=1 go test -race -count=1 -shuffle=8631 ./internal/ir ./internal/verify
```

## Reproduce

Use the local Compose services from the [setup guide](../README.md). Run from the repository root. The test provisions a fresh schema, task queue and simulated pull for each trial. Only disposable worker subprocesses exit. No live GitHub or model calls are involved.

```sh
DURABILITY_INTEGRATION=1 go test -race -parallel 3 -count=1 -v ./cmd/server -run '^Test(ActivityCampaign|ShrinkPublication)$' > campaign.log
sed -n 's/^.*FAULTLAB //p' campaign.log > reports.jsonl
```

The full run took 102 seconds here. Each JSON line contains one schedule, trace, counts and any violations. The shrink test deliberately produces failures of the `one-review` rule. It passes only if it isolates the duplicate and the guarded version passes the same schedule. Keep raw process logs local.

Replay just the guarded case in about four seconds. The path is relative to the Go package under test.

```sh
DURABILITY_INTEGRATION=1 FAULTLAB_REPLAY=testdata/lost-review-reply.json go test -race -count=1 -v ./cmd/server -run '^TestActivityCampaign$'
```

## How the campaign found the boundaries

The v2 graph calls one registered activity, `PostReview`, then ends. A test interceptor observes each activity before dispatch to its handler and after success, before Temporal receives the result. The baseline recorded two hits per scheduled activity, in this order.

1. `BeginV2`
2. `Record/1/running`
3. `InvokeV2/1/PostReview`
4. `Record/1/advanced`
5. `Record/2/running`
6. `Record/2/completed`

[Faultlab](../faultlab/README.md) generated a separate trial per eligible point and fault. Seed 17 orders the plans. Up to three run concurrently, so completion order varies. Each injection targets the first attempt. The supervisor records hits outside the worker and checks for a successful later attempt after every crash or lost reply.

| Fault | How it was injected | Guarded trials passed |
| --- | --- | ---: |
| Worker exit | Exit the process before or after each handler, start a replacement and wait for redelivery | 12/12 |
| Lost reply | Return a retryable error after each successful handler to model result loss | 6/6 |
| Delay | Wait 25 ms before or after each handler | 12/12 |

All 30 guarded trials returned review ID 1, committed one review and recorded one completion. Two needed a second GET after posting, the crash and the lost reply just after `PostReview`. All 30 had six scheduled activities and 42 history events. Timing and history sizes are observations.

For the negative control, we removed the lookup and added a 20 ms delay before `BeginV2` and another before `Record/2/completed` around the lost reply. The shrinker reran subsets against fresh state. It removed both delays while preserving the duplicate. The saved schedule contains only the lost reply.

## Limits

One writer intends one comment on an initially empty pull. The lookup matches actor, commit and review state, and reads are current. A stale read can hide a successful write. Two writers can both see an empty list. The observed result gives no exactly-once guarantee for GitHub. The campaign covers activity boundaries on one successful path. Other branches, workflow task failures, packet loss and arbitrary combinations need separate experiments.

## Does a valid review prevent another turn and another post?

One stored verdict prevented a second scripted reviewer launch in every retry and race. **A lookup still posted twice** when the read was stale or another writer read the same empty list. A shared PostgreSQL reservation suppressed both duplicates. It also left an unsent review unresolved when the owner stopped before sending.

[Ten executable cases and expected traces](../cmd/server/review_dedup_test.go) · [Claim and verdict rules](../cmd/server/review_request_test.go) · [Unchanged v2 graph](../cmd/server/testdata/post-review.json)

Run from the repository root with the local Compose services. To replay just the two duplicate traces, use `-run '^TestReviewDedup$/^(stale|writers)$'`.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewDedup$'
(cd simhub && GOWORK=off GOPROXY=off go test -race -count=1 ./...)
```

### What counts as the same review here?

One ready pull has a claimed R8 at revision 1, item 8, plan 1 and a fixed head. Each workflow asks for the current request. The existing fixture locks the pull, checks eligibility and records a scripted launch only when the claimed request lacks a verdict. Launch and approval share a transaction. We count launch entries and stored approvals separately. No model runs. This cannot measure the risk of losing a real reviewer reply before storage.

The publisher matches the pull endpoint, actor, head, APPROVED state and an exact body marker containing repository, pull number, head, item and plan versions, request number and revision, reviewer and verdict. A new cause after claim opens R9 even on the same subject. These are fixture choices. The marker correlates evidence and cannot enforce uniqueness. We assume one trusted actor, no dismissal or edits, and no change to eligibility during a dispatch. A receipt proves a past post. A later decision still needs a validity check.

### Observations

Each row starts fresh. H means a GET held at the empty snapshot. L means a POST that committed and then lost its HTTP reply. G and P are ordinary GET and POST. The last G in the stale and writer cases is a separate reconciliation workflow. Counts include setup calls and reconciliation. Completions count PostgreSQL completed events, including explicit unresolved outcomes. Writes come from committed HTTP calls. Reviews come from simhub's independent repository snapshot.

| Case | HTTP order | Launches | Verdicts | Writes | Reviews | Completions |
| --- | --- | ---: | ---: | ---: | ---: | ---: |
| Current read after lost reply | G L G | 1 | 1 | 1 | 1 | 1 |
| Stale lookup | H L H P G | 1 | 1 | 2 | 2 | 2 |
| Stale with reservation | H L H G | 1 | 1 | 1 | 1 | 2 |
| Two writers using lookup | G G P P G | 1 | 1 | 2 | 2 | 3 |
| Two writers sharing reservations | G G P G | 1 | 1 | 1 | 1 | 3 |
| Interrupted after reservation, before send | G G G | 1 | 1 | 0 | 0 | 2 |
| Stored approval awaiting publication | G P | 0 | 1 | 1 | 1 | 1 |
| Published, then local index lost under stale reads | H P H P G | 0 | 1 | 2 | 2 | 3 |
| Published with receipt, then rediscovered | H P H G | 0 | 1 | 1 | 1 | 3 |
| Answered finding opens R9 on the same head | G P G P | 1 | 2 | 2 | 2 | 2 |

**Stale read.** Freeze before dispatch. simhub commits the first POST and closes the connection. Temporal retries the activity. The second empty list causes another POST under lookup alone. With a reservation the retry returns unresolved with receipt zero. The test verifies a pending row before releasing reads. After sync the new workflow finds the first approval and stores its ID. In the duplicate case discovery leaves both copies in place.

**Competing writers.** Two distinct workflow IDs share the same request. A barrier after decoding both GETs guarantees neither writer can post early. Only one insert of the intent can win. The other writer can observe a pending row or the completed receipt depending on timing. The final pass must return posted. There is no lock held over HTTP.

**Already published.** Start from a stored verdict. The first pass publishes it. A second pass sees an empty list but reuses the receipt. Drop the publication index after sync and a third pass recovers the ID from the matching review. Move that deletion before the second pass and even the reservation strategy duplicates the approval. The final index has one receipt for two stored reviews. In the successor control the second POST is legitimate and the two markers differ.

### Where recovery stops

Interrupt immediately after the reservation commits. The activity retry and a separate workflow both see an empty list and an unresolved intent. Neither sends. The fixture knows no POST happened because it injected the interruption. A recovering writer cannot infer that from an empty list and an unconfirmed reservation. A stalled sender could still commit later, even after a current read. See [the expiry counterexample](experiments.md#can-a-publication-permit-expire-safely).

The experiment favors suppressing duplicates while retaining visible uncertainty. It depends on all writers sharing durable state. It does not establish eventual publication or exactly-once effects. The [operator resend trial](#can-an-operator-safely-authorize-a-resend) compares an explicit decision with destination-enforced uniqueness. The [retention trial](#how-long-must-the-destination-remember-a-review) then removes the key while a request remains in transit. Reconciliation here is started by the test. No background repair service, real GitHub write or interpreter change is involved.

## Can an operator safely authorize a resend?

**A single authorized resend duplicated a review even with current reads.** The first request was still in transit. The replacement committed, returned a receipt and completed its workflow. Then the original committed too. The next lookup found the first stored approval and reported success with both copies still present.

[Recovery cases](../cmd/server/publication_recovery_test.go) · [Shared publisher and reservation](../cmd/server/review_dedup_test.go) · [Graph](../cmd/server/testdata/post-review.json)

Run with local Compose. The second command isolates the late arrival.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^Test(PublicationRecovery|ReviewDedup)$'
DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./cmd/server -run '^TestPublicationRecovery$/^late$'
```

### Same evidence at the decision

Start from the stored R8 approval above. Reserve, POST, lose the connection, then read an empty list on activity retry. The client has no receipt. The fixture controls what happened outside the client.

- **Dropped.** Discard the request before it reaches storage.
- **Hidden.** Commit and lose the acknowledgment. Freeze GETs at the empty snapshot until after recovery.
- **Late.** Save the original bytes without committing. Keep GETs current. Release the original only after the recovery workflow has returned.

With an ordinary destination the first workflow returns unresolved. Script an operator decision on the single pending PostgreSQL row, run recovery and deliver the decision again. Only the first answer updates the row. A retry grant is consumed atomically before sending. Waiting permits reads only. The test scripts the decision directly and exercises no UI or operator authentication.

For comparison a hypothetical destination serializes all writes to this pull, including delayed arrivals. Inside that critical section it compares the intent marker against committed reviews and returns the original ID on a match. This lets the publisher resend automatically on activity retry. A normal client cannot see that state or take that lock. The test uses one immutable payload per key and one actor. It assumes markers survive, all writers participate, and the destination retains its state. It makes no claim about GitHub capabilities.

### Stored reviews before and after release

Each cell shows the count after the recovery choice and again after synchronizing reads or releasing the original. A fresh workflow then checks the destination. Each test independently counts HTTP submissions, committed writes, stored approvals, workflow completions, receipt IDs and launch records.

| First request | Wait | Authorize one resend | Automatic retry with destination uniqueness |
| --- | --- | --- | --- |
| Dropped | 0 → 0, unresolved | 1 → 1 | 1 → 1 |
| Hidden | 1 → 1 | 2 → 2 | 1 → 1 |
| Late | 0 → 1 | 1 → 2 | 1 → 1 |

Waiting used four GETs, one POST and three completed workflows. Authorizing a resend used four GETs, two POSTs and three completions. Automatic retry used three GETs, two POSTs and two completions. The destination reused one receipt in the hidden and late cases. In the dropped case only the retry reached storage. All cases used zero new reviewer launches.

**Receipt drift.** With a hidden first write and an authorized resend the successful POST returned ID 2. After sync the lookup picked ID 1 and overwrote the receipt. In the late case ID 1 stayed unchanged while a second copy appeared. Neither a stable ID nor a successful completion establishes uniqueness.

**Lose both replies.** Keep reads frozen and drop both acknowledgments after commit. Redeliver the consumed operator answer and start another workflow before sync. The grant stayed spent. Six GETs, two POSTs, two commits, four completions and zero new launches. The receipt stayed zero until sync, then became 1. Suppressing a third POST still left two reviews.

A recovery screen could distinguish one observed match, multiple observed matches and an unknown outcome. A retry decision can knowingly accept duplicate risk. It cannot establish that the first request failed. Even a single observed match may later acquire a duplicate. The next experiment should preserve conflicting receipt evidence through reconciliation and test what a consumer can safely conclude when a late copy appears.

## What survives a late duplicate?

A successful lookup found review 1. A second workflow read the same list, but its HTTP response stalled. The original POST arrived late and created review 2. A fresh workflow read both IDs and completed before we released the old response. Can the old observation undo the new one?

[Executable schedule and merge](../cmd/server/receipt_conflict_test.go) · [Publisher](../cmd/server/review_dedup_test.go) · [Simulated destination](../cmd/server/publication_recovery_test.go)

Run with local Compose from the repository root.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./cmd/server -run '^TestReceiptConflict$'
DURABILITY_INTEGRATION=1 go test -race -count=1 -v ./cmd/server -run '^Test(ReceiptConflict|PublicationRecovery|ReviewDedup)$'
```

### Compare the same reads

Repeat the one-use resend from the previous experiment with a stored R8 verdict. Complete a separate lookup after the resend, then hold one fully rendered GET response. After the fresh lookup finishes, release the old response and run one more lookup. The barrier orders observations independently of worker timing.

The original adapter picks the first match. The alternative keeps the first observed receipt for audit and atomically unions matching IDs into a PostgreSQL array on the intent row. It records both successful POST replies and IDs from GETs. Repeated IDs count once. A pending reservation with no evidence returns unresolved. A single observed ID returns posted. Two different IDs return conflict with review ID zero so the caller cannot mistake either copy for a selection.

| Case | Held GET | First receipt | Fresh lookup | Delayed response | Final stored evidence |
| --- | --- | ---: | --- | --- | --- |
| First match, late original | 1 | 1 | posted 1 | posted 1 | Only receipt 1 despite two reviews |
| Retain IDs, late original | 1 | 1 | conflict | conflict | 1 and 2 |
| Retain IDs, hidden first commit | Empty | 2 | conflict | conflict | 1 and 2, original receipt still 2 |
| Retain IDs, destination enforces uniqueness | 1 | 1 | posted 1 | posted 1 | 1 |

Each row used six completed workflows, seven GETs including one activity retry, two POST attempts and zero new reviewer launches. The first three committed two reviews. The last committed one. The final repeated lookup agreed with the delayed workflow in every row. The hidden case starts with reads frozen before either POST. Its first successful lookup reuses the local receipt while the list is empty. Sync exposes both IDs.

In the late case with both IDs retained, open R9 on the same head after an answered finding. One scripted launch produced review 3. A further lookup returned 3 again. The two rows held separate sets, R8 with 1 and 2 and R9 with 3.

### What a consumer knows

The conflict describes observed publication history. It does not count currently valid approvals. An earlier successful result remains in Temporal history and a consumer could have acted before the second copy arrived. The experiment explicitly starts each lookup. It cannot guarantee discovery without later reads, retract a downstream action, or establish what to do after dismissal. No duplicate is edited or removed. The array assumes small sets and retained state. The graph and normal worker are unchanged.

## Does dismissal restore eligibility?

[Downstream consumer](../cmd/server/approval_consumer_test.go) · [Receipt history](../cmd/server/receipt_conflict_test.go)

A record of publication survives dismissal. In the single-review case the publisher still said posted while the consumer counted zero active approvals. Neither result contradicts the other. They answer different questions.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^TestApprovalConsumer$'
```

Each case starts from a stored verdict, a v2 fixture publication on A and one successful POST. A separate test consumer reads the simulated reviews, records matching IDs in PostgreSQL and can issue a simulated merge PUT conditioned on A. It never posts a replacement. A copy is a second fixture event with the same intent. The test inspects committed state independently just before the PUT and again after syncing reads.

Compare two candidate rules. The first needs exactly one active matching approval. The second also vetoes a known publication conflict. Both assume a fixed reviewer and request. Neither checks CI or any other merge prerequisite. The test grants no actual merge authority.

| Schedule | Active at read | History at read | Decision |
| --- | ---: | --- | --- |
| One approval | 1 | posted | Merge |
| Two approvals | 2 | conflict | Hold |
| Observe both, then dismiss either | 1 | conflict | Merge under active count |
| Observe both, dismiss second, apply veto | 1 | conflict | Hold |
| Dismiss both after observing them | 0 | conflict | Hold |
| Dismiss the only review | 0 | posted | Hold |
| Second copy already dismissed at first scan, apply veto | 1 | posted | Merge if recording only active IDs |
| Same list, include dismissed IDs in history | 1 | conflict | Hold |

The last pair exposes a limit of retaining observations. The union cannot preserve an ID the reader discards. Counting a dismissed copy as evidence of publication while excluding it from current approvals changed the decision. That assumes a trusted matching marker survives dismissal. A dismissed record alone need not establish its earlier verdict.

### What changed between the read and the write?

All four cases use the historical veto and read one matching approval without a known conflict. Only the head is checked by simhub at commit.

| Fault | Active on current head at PUT | HTTP | Merged |
| --- | ---: | ---: | --- |
| Hold reads before dismissal | 0 | 200 | Yes |
| Dismiss after a current GET | 0 | 200 | Yes |
| Duplicate after a current GET | 2 | 200 | Yes |
| Push B after a current GET | 0 | 409 | No |

A later read found the late duplicate and recorded the conflict after the merge. In the push case the final scan still found an approval on A, which says nothing about B. A rule about current eligibility needs a check covering the relevant state at the destination if it must hold at commit. These results characterize the simulator's SHA precondition and two proposed consumers. They make no claim about GitHub branch protections or afakt policy.

## Can one retry publish the next request?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestPublicationSuccessor$'` with Compose. [The successor fixture](../cmd/server/publication_successor_test.go) changes one assumption of the [original deduplication trial](#does-a-valid-review-prevent-another-turn-and-another-post). The request changes **inside** one Activity's retry interval. The head, item, plan and reviewer stay fixed.

Start with stored approval R8.1. Reserve its intent, let simhub commit review 1 and lose the POST reply. Before returning the Activity error, open and claim R9.1 for an answered finding. No R9 workflow has started yet. PostgreSQL recorded attempts 1 and 2 for one logical run and one call token.

| Second delivery | GET view | Calls including first delivery | New fixture launches | Committed reviews | R8 receipt | First workflow result |
| --- | --- | --- | ---: | --- | --- | --- |
| Resolve current request | Current | GET POST GET POST | 1 | R8, R9 | Pending | Posted 2 |
| Resolve current request | Frozen empty | GET POST GET POST | 1 | R8, R9 | Pending | Posted 2 |
| Reuse R8 intent | Current | GET POST GET | 0 | R8 | 1 | Posted 1 |
| Reuse R8 intent | Frozen empty | GET POST GET | 0 | R8 | Pending | Unresolved |

The current-request adapter ran the scripted review for R9 inside the delivery of R8's operation. It reserved a different valid key and returned R9's receipt. No individual key had two POSTs. Fresh reads did not prevent the switch. The lookup was already asking about a different request.

After the measurement, restore current reads, reconcile R8 explicitly and dispatch the current request in another workflow. All four cases ended with exactly one R9 launch, two reviews and both matching receipts. Final counts alone hide which invocation launched R9 and which result it returned.

The bound control supplies the known R8 intent on the second delivery. Its reservation survives and no retry grant exists. A durable implementation would need to retain that binding across worker replacement. This fixture does not establish that an obsolete request may still send, or that binding alone makes a repeated write safe. A job intended to drain whichever request is current would also need to distinguish the receipt it returned from earlier outstanding obligations.

## Does a higher review ID identify the current request?

Run `go test -race -count=5 -v ./cmd/server -run '^TestReviewDeliveryOrder$'`. [Six offline schedules](../cmd/server/review_delivery_order_test.go) give R8 and R9 opposite verdicts on the same head by the same fixture reviewer. Use the simulated keyed destination to commit both, then resend the exact R8 payload. Every schedule stored two reviews and replayed the R8 receipt once. Compare the highest visible ID with the review carrying the R9 marker.

| Actual R9 verdict | Commit order | Visible ID 1 | Visible ID 2 | R9 match |
| --- | --- | --- | --- | --- |
| Changes | R8, R9 | Approve | Changes | Changes |
| Approve | R9, R8 | Approve | Changes | Approve |
| Approve | R8, R9 | Changes | Approve | Approve |
| Changes | R9, R8 | Changes | Approve | Changes |
| Changes | R8, R9 with reads held after R8 | Approve | — | Unknown |
| Approve | R8, R9 with reads held after R8 | Changes | — | Unknown |

In each of the first two pairs, actor, commit, IDs and verdicts were identical. The current decisions were opposite. Even reading both reviews in full ID order cannot resolve the ambiguity if the consumer discards request identity. In the last two cases, a missing current match became conclusive only after refreshing the list.

This models delivery order directly at the simulator's commit boundary. The marker is a trusted fixture label and R9 is independently known to be current. The trial does not authenticate free text, choose a policy for earlier objections or model GitHub's merge rules. Keyed replay limits repeated writes within one request. It supplies no ordering between requests.

## What if the same request carries opposite verdicts?

Run `go test -race -count=5 -v ./cmd/server -run '^TestReviewKey$'`. [The fixture](../cmd/server/review_key_test.go) forces both serial orders for one approval and one request for changes. Each writer acts for the same reviewer on R8.1, with the same subject and commit. Assume one allowed decision per request for this comparison. Use the simulated keyed destination and vary how it handles the second submission.

| Key and check | Committed R8 reviews | Reply to the second writer |
| --- | ---: | --- |
| Request including verdict | 2 | 201, its own verdict |
| Request alone | 1 | 200, the opposite verdict and first ID |
| Request with stored verdict comparison | 1 | 409, no review ID |

In every row, an exact retry of the first submission returned its original ID and verdict. An R9 submission with the opposite verdict created a fresh review. In the middle row, a caller looking only at HTTP success and a positive ID could claim its own verdict had been published. Checking the returned state detects the discrepancy.

Separate the choice of which submissions compete from the comparison of their content. A conflict check in the same critical section preserved one decision and surfaced disagreement. Here only the event field varies and the comparison map lives for the test. The experiment covers both serial orders with no crash or dismissal. It neither demonstrates a durable destination contract nor establishes that a later change of mind should be forbidden. That policy determines when to open a new request.

## A publisher upgrade with two receipt formats

Run `DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestReceiptUpgrade$'` with Compose running. [TestReceiptUpgrade](../cmd/server/receipt_upgrade_test.go) calls both versions of the [publisher fixture](../cmd/server/review_dedup_test.go) against one PostgreSQL table and SimHub. One stores a single receipt. The other [merges evidence](../cmd/server/receipt_conflict_test.go) and decides whether to report a conflict from the number of distinct IDs.

The old writer posts review 1 while reads are held empty. The new writer reconciles. Refresh reads, inject a second matching approval and dismiss review 1. Only review 2 now matches the active approval filter. Reconcile with the new writer, the old writer and the new writer again. All schedules ended with exactly the original review and the injected copy.

| Treatment | Empty read | Only 2 active | Evidence then | Old writer | New again | Final scalar |
| --- | --- | --- | --- | --- | --- | ---: |
| Default empty evidence | unresolved/1 | posted/1 | 2 | posted/2 | posted/2 | 2 |
| Backfill before old post | unresolved/1 | posted/1 | 2 | posted/2 | posted/2 | 2 |
| Backfill after old post | posted/1 | conflict/0 | 1, 2 | posted/2 | conflict/0 | 2 |
| Capture receipt updates | posted/1 | conflict/0 | 1, 2 | posted/2 | conflict/0 | 1 |

Each cell with a slash gives phase and returned review ID. All five repetitions agreed. The empty default let the new writer count zero IDs while returning a positive ID. Later it counted one ID but returned a different one, already dismissed. A one-time backfill helped only for the write it covered.

The fixture trigger unions the incoming receipt on update and preserves the first positive scalar. This works here because reservation creates the row before the receipt arrives. Even with both IDs preserved, the old writer still reported posted/2 from its own read. A consumer relying on conflict detection needs to know which writer supplied its result while versions overlap. This is a controlled interleaving of publisher functions, with no worker deployment, live review or production migration.

## Can a late writer undo a receipt conflict?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^Test(LatePublisher|ReceiptRetry)$'`. Both [integration tests](../cmd/server/late_publisher_test.go) use the [two publisher formats](#a-publisher-upgrade-with-two-receipt-formats) with an isolated PostgreSQL schema, Temporal and SimHub.

Start from a recorded approval 1. Hold a fully rendered review list for the old publisher. Let the new publisher record conflict/0 for reviews 1 and 2 before delivering the held response. The two IDs remain in evidence in every case. The fixture trigger can either skip or reject a change of scalar ID once the evidence contains multiple IDs.

| Active matches in delayed response | Guard | Old function result | Final scalar |
| --- | --- | --- | ---: |
| 2 only | None | posted/2 | 2 |
| 2 only | Skip update | posted/2 | 1 |
| 2 only | Raise error | posted/2 plus SQL error | 1 |
| None | Raise error | posted/1 | 1 |
| 1 only | Raise error | posted/1 | 1 |

The second row returned success because the old writer did not inspect the number of rows updated. The third returned a populated value alongside an error. A caller must honor the error. The last two calls never needed to change the scalar. A consumer requiring the evidence set to equal exactly the returned ID rejected all five outcomes here. That comparison relies on complete evidence.

### What Temporal returned after rejection

Start a fresh workflow with scalar 1 and evidence containing both IDs. Only 2 is active. The first Activity attempt always hits the rejecting trigger. Vary what happens after that error.

| After the first rejection | Attempts | Workflow result |
| --- | ---: | --- |
| Keep 2 active | 2 | Failed |
| Dismiss 2 and retry the old function | 2 | posted/1 |
| Dismiss 2 and retry with the evidence-aware function | 2 | conflict/0 |
| Dismiss 2 and classify the rejection as nonretryable | 1 | Failed |

The workflow never consumed the errored attempt's posted/2. With no approvals left, the old retry read the stored scalar from the reservation and returned success without changing it. All four runs retained the same receipt, both evidence IDs and two review records. A successful publication receipt by itself cannot establish current approval or historical uniqueness.

The retry control switches functions inside one registered Activity handler. It does not deploy a second worker build. The nonretryable mapping handles the fixture exception only. It says nothing about transient database errors.

## When the matching review is on page two

With Compose running, use `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewPage$'`. [TestReviewPage](../cmd/server/review_page_test.go) feeds the publisher a first page with a next link, a combined list or a gateway error. SimHub returns a full list. The fixture models pages by taking one row in creation order from each separate GET. The publisher uses a PostgreSQL reservation with evidence retention. Unless specified, it starts with no receipt.

Start with an unrelated comment and matching approval 2. Both are already visible.

| Response | Publisher result | Active matches after publication |
| --- | --- | ---: |
| First page with next link | posted/3 | 2 |
| Same page with stored receipt 2 | posted/2 | 1 |
| Combined list | posted/2 | 1 |
| Gateway returns 503 for incomplete list | Error | 1 |

The fixture publisher decodes the first array and ignores the next link. One extra approval resulted even though the list was current and there was only one writer. A local reservation only helped if the earlier receipt survived.

Now start with approval 1 and an unrelated comment. Dismiss 1 after collecting the first page and before fetching the second.

| Response | Publisher result | Active matches after publication |
| --- | --- | ---: |
| Combined list | posted/1 | 0 |
| Fresh full read after collecting pages | posted/3 | 1 |
| Fresh full read with stored receipt 1 | posted/1 | 0 |
| Add matching approval 3 after dismissal and collect all pages | conflict/0 | 1 |

In the last row the assembled list showed two approvals that were never active together. Both really were published. The evidence conflict makes sense as publication history. It would be misleading as a count of simultaneous approvals. Refreshing the full list alone also allowed a fresh post after dismissal when the receipt was missing.

The gateway responses are scripted. The test exercises the existing publisher against a simulated API. It assumes stable order and no deletion, and measures neither provider page sizes nor snapshot guarantees.

## Can an old page revive a dismissed approval?

Run `go test -race -count=3 -v ./cmd/server -run '^TestReviewObservation$'`. [The consumer fixture](../cmd/server/review_observation_test.go) keeps a page containing approval 1, dismisses it and creates approval 2 on the same request. Feed the page and validated SimHub webhook payloads to the consumer in every delivery order. Some schedules also include a fresh read of review 1 after dismissal. Each source can arrive late, even the earlier page. The oracle always has one active approval, ID 2.

| Sources for dismissal 1 | Orders | False active 1 with last arrival | False active 1 remembering dismissal |
| --- | ---: | ---: | ---: |
| Webhook | 24 | 16 | 0 |
| Neither | 6 | 6 | 6 |
| Webhook and refreshed page | 120 | 60 | 0 |
| Refreshed page alone | 24 | 16 | 0 |

Each consumer retained two distinct publication IDs and correctly kept approval 2 active in every ordering. A last-arrival rule could still revive approval 1. Remembering dismissal per review ID prevented that whenever any source reported it. A refresh can supply a missed dismissal, but the older response can arrive after that refresh. Counting sources as distinct gives 174 schedules, including orders with identical status values. These counts are exhaustive within this fixture and carry no probability estimate.

The comparison assumes dismissal is final for a particular review ID and that both submissions are known approvals for one trusted request. It checks final state in memory. It does not test whether a consumer already acted before learning of the dismissal.

## Which approval does a merge retry use?

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestApprovalMerge$'`. [The v2 graph](../cmd/server/testdata/approval-merge.json) reads approval 1 and routes to MergeApproved. [The worker fixture](../cmd/server/approval_merge_test.go) interrupts the first attempt and dismisses the approval before retry. Only the merge Activity retries. Both attempts received approved and ID 1. Every schedule ended with a dismissed review after refreshing the simulator.

| First attempt | Retry policy | Workflow result | Our PUTs | Actually merged |
| --- | --- | --- | ---: | --- |
| Interrupted before sending | Trust scheduled input | sent | 1 | Yes |
| Interrupted before sending | Check current approval | blocked | 0 | No |
| Interrupted before sending | Check frozen approval | sent | 1 | Yes |
| PUT succeeded before interruption | Check current approval | blocked | 1 | Yes |
| PUT succeeded before interruption | Check merged state first | observed | 1 | Yes |
| A peer merged before interruption | Check merged state first | observed | 0 | Yes |

The first and third cases sent after dismissal. The expected head still matched. Reading the approval again helped only when the read included the dismissal. The second and fourth cases both returned blocked, yet one had already merged. That phase describes the retry's decision. It cannot certify that the operation had no effect.

Checking the merged flag distinguished achieved state from an outstanding merge in these schedules. It left the identity of the successful writer open. The last two runs both observed the same outcome with different PUT counts. The fixture models the lost reply by failing the Activity after a successful simulated HTTP response. It uses a fixed head, one review, a scripted peer and no real repository writes. It leaves open whether a changed authorization should prevent a request already in transit.

## A merge after workflow completion

Run `DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^TestQueuedMerge$'` with Compose up. [The queued request fixture](../cmd/server/approval_merge_test.go) uses the [same graph](../cmd/server/testdata/approval-merge.json) with a one-second StartToClose timeout for MergeApproved. The first attempt issues a real PUT to a local gateway with the expected SHA. The gateway reads the body, dismisses approval 1 and waits for the HTTP caller to disconnect. It preserves the bytes for later delivery.

Attempt two sees dismissal and returns blocked. Wait for Temporal workflow completion and verify the simulated pull is still unmerged. Only then release the queued body. The destination applies one of the following rules.

| Condition at release | Rule | Status | Merged afterward |
| --- | --- | ---: | --- |
| Dismissed, unchanged head | Expected SHA | 200 | Yes |
| New head | Expected SHA | 409 | No |
| Dismissed, unchanged head | Require an active approval | 403 | No |
| Approval 2 for R9 at same head | Require an active approval | 200 | Yes |
| Approval 2 for R9 at same head | Require approval 1 for R8 | 403 | No |

The disconnect, workflow result and pull state at workflow completion agreed in every row. The queued bytes outlived all three. A replacement approval let an earlier request commit under an any-approval rule. Whether approvals transfer across requests is a separate policy choice.

The gateway queues in memory. Only the SHA check is native to the simulated merge. The 403 responses come from fixture checks with no intervening writes. The fixture knows the original ID independently of the SHA-only body. It does not establish support for that condition on a live service, or require a real gateway to preserve canceled requests.

## How long must the destination remember a review?

Run [ReviewRetention](../cmd/server/review_retention_test.go) with local Compose.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewRetention$'
```

Start with a stored R8 approval. The gateway holds the first POST and disconnects its caller. The Temporal Activity retry sends identical bytes, commits review 1 and receives the response. Wait for workflow completion before changing the destination index. In half the schedules dismiss review 1. Hold list reads, deliver the queued request, reconcile once against the stale view, sync and reconcile again. The publisher retains the union of observed publication IDs.

| Index at delayed delivery | Delayed bytes | HTTP | Writes / rows | Active with no dismissal | Active after dismissal | Fresh reconciliation |
| --- | --- | ---: | --- | ---: | ---: | --- |
| Original response | Original | 200 | 1 / 1 | 1 | 0 | posted/1 |
| Key only | Original | 410 | 1 / 1 | 1 | 0 | posted/1 |
| Entry removed | Original | 201 | 2 / 2 | 2 | 1 | conflict/0 |
| Original response | Reordered | 201 | 2 / 2 | 2 | 1 | conflict/0 |
| Response indexed by sorted fields | Reordered | 200 | 1 / 1 | 1 | 0 | posted/1 |

The first four rows index the exact request bytes. In the last two rows the gateway reserializes the queued body as a sorted map of the three generated string fields. The final row also applies this transformation at lookup and insertion. This limited comparison omits path, actor and other scope because those are fixed here. It assumes well-formed fixture requests and defines no general JSON normalization rule.

All ten schedules had four list GETs, three POST arrivals at the gateway (including release), three workflow completions, one stored verdict and zero reviewer launches. Count SimHub commits independently from its final review list. Every stale reconciliation returned posted/1. Only the refreshed read exposed the second publication. In dismissed cases the publisher could combine ID 1 from its local receipt with the newly visible ID 2.

Two observations matter for recovery.

- A successful caller can still have an older copy in transit. Forgetting the key at caller completion allowed that copy to create another approval, including after dismissal. Keeping a retired key prevented the write even without a replayable response.
- Every cached 200 response returned the original APPROVED state for ID 1, including after dismissal. It proves a past publication. Current approval requires separate evidence.

The index and delayed body live in the test gateway. Expiry is an explicit removal between operations, with no clock or measured safe lifetime. The key-only control retains the request bytes. HTTP 410 is a fixture choice. This tests neither a live forge guarantee nor a storage saving.

## Lose the publisher receipt and destination key separately

[ReviewReceiptLoss](../cmd/server/review_retention_test.go) uses the same gateway index as the [delayed delivery trial](#how-long-must-the-destination-remember-a-review). This time, call the publisher adapter directly without a workflow or queued requests. Hold the review list empty before the first POST commits ID 1. Keep or delete the local publication row independently from retiring the destination entry. Optionally dismiss ID 1, call the publisher again, sync the list and call once more.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^Test(ReviewRetention|ReviewReceiptLoss|DismissedReviewIdentity)$'
```

| Local row | Destination | Dismissed 1 | Stale lookup | After sync | POST arrivals / writes | Local IDs after sync |
| --- | --- | --- | --- | --- | --- | --- |
| Kept | Any | Either | posted/1 | posted/1 | 1 / 1 | 1 |
| Lost | Response | Either | posted/1 | posted/1 | 2 / 1 | 1 |
| Lost | Key only | No | HTTP 410 | posted/1 | 2 / 1 | 1 |
| Lost | Key only | Yes | HTTP 410 | HTTP 410 | 3 / 1 | None |
| Lost | Forgotten | No | posted/2 | conflict/0 | 2 / 2 | 1, 2 |
| Lost | Forgotten | Yes | posted/2 | posted/2 | 2 / 2 | 2 |

The first row combines six schedules. The publisher with a local receipt never sent again. That was enough here because the first request had completed and no other copies remained. A key without a response at the destination prevented duplicates but could leave the publisher unable to recover an ID. The adapter looks for active approvals, so even a fresh list did not restore a dismissed match.

### How much can the dismissed row prove?

In the last row of the table the consumer knows only ID 2. Looking for matching body, actor and commit across both DISMISSED and APPROVED returned two possible publications. This recovered the number of writes in every fixture that used the approval publisher.

[TestDismissedReviewIdentity](../cmd/server/review_retention_test.go) changes how the first review was created. Submit review 1 as an approval, request for changes or comment with the same marker. Dismiss 1 and submit approval 2. This is a simulator control with deliberately inconsistent body and state in two cases.

All three final lists encoded to identical JSON. Even the full simulated dismissal webhook body was byte-identical. The original submission event reported three different states. If that evidence is gone, a dismissed match can justify investigating a possible duplicate. Treating every such match as a historical approval overcounts in two controls. This says nothing about which review states a live forge allows an operator to dismiss.

## Restore a receipt from the submission event

[ReviewBackfill](../cmd/server/review_backfill_test.go) keeps the simulated submission event outside the publisher index. Call the adapter directly to publish review 1 with discovery held empty, erase the index and optionally dismiss 1. Validate the fixture webhook payload and select its submitted approval by actor, commit and exact marker on the fixed pull. Replay that ID into the [receipt transaction](../cmd/server/receipt_conflict_test.go) at three different points.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestReviewBackfill$'
```

| Restore ID 1 | Retry returned | After list sync | First ID retained in rebuilt index | All IDs | Committed writes |
| --- | --- | --- | ---: | --- | ---: |
| During stale GET, before reservation | posted/1 | posted/1 | 1 | 1 | 1 |
| During POST, after reservation but before destination write | conflict/0 | conflict/0 | 1 | 1, 2 | 2 |
| After retry returned | posted/2 | conflict/0 | 2 | 1, 2 | 2 |

The same rows held with and without dismissal. Without dismissal every stored review was active. With dismissal the active counts were 0, 1 and 1. Repeating the submission observation left each evidence set unchanged. The test counts simulator commits and final reviews independently.

The first row recovered the publication ID despite an empty list. In the second the earlier evidence was available before the second write, but the publisher had already reserved and sent the request. It could still report the conflict when merging the response. The third row shows why the first receipt in the rebuilt index need not be the earliest publication.

This assumes a trustworthy retained submission event for a single known pull. It restores publication evidence, without deciding current approval eligibility or undoing a duplicate. No workflow restart or live webhook delivery is involved.

## Race two publishers against an uncommitted restore

[ReviewRestoreRace](../cmd/server/review_backfill_test.go) starts with a simulated approval 1 outside the visible snapshot. Insert its receipt into a private PostgreSQL transaction, or update a prior reservation with it. Hold that transaction open. Two publishers finish their stale GETs at a barrier and compete to reserve the same intent.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=5 -v ./cmd/server -run '^TestReviewRestoreRace$'
```

Before committing or rolling back, check two distinct blocked backends holding RowExclusiveLock on the private publication table. At least one must wait directly on the restoring transaction. The second can queue behind the first. Hold any outgoing POST until one caller returns to make the unresolved observation reproducible. Then allow the other caller to finish, sync the list and reconcile.

| Prior local state | Restore | First return | Second return | New writes | After sync |
| --- | --- | --- | --- | ---: | --- |
| Empty | Commit | posted/1 | posted/1 | 0 | posted/1 |
| Empty | Roll back | unresolved/0 | posted/2 | 1 | conflict/0 |
| Pending reservation | Roll back | unresolved/0 | unresolved/0 | 0 | posted/1 |
| Pending with one retry grant | Roll back | unresolved/0 | posted/2 | 1 | conflict/0 |

All four schedules repeated five times. The same hidden approval existed throughout. A pending reservation without a grant survived a failed restore and kept both writers from sending. Spending the grant once limited the competing writers to one new write. That single write still duplicated the initial approval.

These are direct adapter calls against one PostgreSQL database. Approval 1 is seeded, so only additional writes appear in the HTTP commit count. The final list contains one plus that count. The test orders the responses deliberately and makes no claim about which publisher normally returns first.

## Every restore order after two empty reads

[ReviewRestoreOrders](../cmd/server/review_orders_test.go) schedules the two real [test publishers](../cmd/server/review_dedup_test.go) at their SQL and HTTP boundaries. The graph and worker are outside this experiment. A simulated approval 1 exists. Both callers finish an empty GET. Exactly one restore supplies ID 1 to the [receipt merge](../cmd/server/receipt_conflict_test.go). No dismissal, new request or list refresh occurs.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewRestoreOrders$'
```

A and B reserve. Lowercase a and b merge the response or read the existing evidence as one SQL operation. P commits the authorized POST. R restores ID 1.

- Empty index or one retry grant. If R goes first, interleave Aa and Bb in six orders. If A reserves first, interleave Pa, Bb and R in 30 orders. Reverse the writers for another 30.
- Pending without a grant. Neither writer can send. Interleave Aa, Bb and R in 30 orders.

Each schedule checks the response at each merge against the IDs available by then, both stale GETs, the HTTP commit count, the independent simulator snapshot and the final SQL evidence. Each column counts labeled schedules. These frequencies depend on the chosen boundaries and have no probability interpretation.

| Returns in completion order | Empty | Granted | Pending |
| --- | ---: | ---: | ---: |
| posted/1, posted/1 | 6 | 6 | 16 |
| unresolved/0, posted/1 | 0 | 0 | 8 |
| unresolved/0, unresolved/0 | 0 | 0 | 6 |
| posted/2, posted/2 | 6 | 6 | 0 |
| unresolved/0, posted/2 | 6 | 6 | 0 |
| posted/1, conflict/0 | 16 | 16 | 0 |
| posted/2, conflict/0 | 8 | 8 | 0 |
| unresolved/0, conflict/0 | 8 | 8 | 0 |
| conflict/0, conflict/0 | 16 | 16 | 0 |

For example, **ARBPba** restores the old ID between reservations. B returns posted/1 before A merges its new response. A then returns conflict/0. In **APaBbR**, both callers return posted/2. Only the later restore records the conflict.

Across the 162 orders, 120 added a second publication. In 24 of those neither caller saw a conflict. The final evidence contained both IDs in all 120. A consumer that reacts only to conflict responses misses these late discoveries. The schedules serialize individual operations. The [open transaction trial](#race-two-publishers-against-an-uncommitted-restore) separately covers blocking and rollback.

## Which conflict should an operator see?

Install a [test-only PostgreSQL trigger](../cmd/server/review_notice_test.go) in each private schema. After a publication insert or update, collect the distinct evidence IDs in numeric order. If two or more remain, insert one notice keyed by intent and that entire ID set. Nothing sends a message outside the fixture.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReview(Overlap|Notices|RestoreOrders)$'
```

In the [162 writer schedules](#every-restore-order-after-two-empty-reads), the table contained one notice for each of the 120 schedules with an added publication, including all 24 where neither caller reported conflict. It stayed empty in the other 42. The two concurrent insertions control also produced one notice for the pair. Reversed order and repeated observations added nothing.

Force an insert failure for a third ID with a temporary check constraint. The evidence and notice both stayed at {1,2}. Remove the constraint and retry twice. Evidence reached {1,2,3} and the table contained exactly two notices, one for each observed conflict set. An operator may need the later change even if the first was already addressed. This scheme couples evidence availability to the ability to persist a notice. The trial measures committed rows only. Delivery, acknowledgement and retention are separate questions.

### One review on two pages

[ReviewOverlap](../cmd/server/review_notice_test.go) simulates a client concatenating pages with the boundary entry repeated. The underlying simulator supplies a single list. Feed exactly the same list to the publisher twice.

| Supplied IDs | Initial SQL row | First result / evidence | Second result / evidence | Notices |
| --- | --- | --- | --- | ---: |
| 1, 1 | Absent | conflict / {1,1} | posted / {1} | 0 |
| 1, 1 | Reserved | posted / {1} | posted / {1} | 0 |
| 1 | Absent | posted / {1} | posted / {1} | 0 |
| 1, 1, 2 | Absent | conflict / {1,1,2} | conflict / {1,2} | 1 |

The [test publisher](../cmd/server/receipt_conflict_test.go) stores the initial array as supplied and tests cardinality. Its update branch applies DISTINCT. The same input can therefore raise a false conflict on insert and clear it on retry. Both the preexisting row and a distinct input avoided the false alarm. The notice table counted distinct IDs on both paths. These fixtures leave the original publisher behavior observable for comparison.

## Acknowledge the conflict an operator saw

[ReviewNoticeAck](../cmd/server/review_notice_test.go) adds a private acknowledgement flag to the [notice fixture](#which-conflict-should-an-operator-see). Simulate an operator reading one evidence set, applying a command and replaying that command. Compare acknowledging all pending notices for the intent, only an exact ID set, or every notice whose IDs are contained in the observed set. All three queries skip acknowledged rows.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewNoticeAck$'
```

The table shows which notice remained pending after replay. Every schedule starts with {1,2}. Rebuilding discards the publisher index but keeps the notice table.

| Command timing | Seen | Intent only | Exact | Contained |
| --- | --- | --- | --- | --- |
| Acknowledge, add 3, replay | {1,2} | None | {1,2,3} | {1,2,3} |
| Add 3 before applying the old command | {1,2} | None | {1,2,3} | {1,2,3} |
| Read after adding 3 | {1,2,3} | None | {1,2} | None |
| Read after rebuilding with 1 and 3 | {1,3} | None | {1,2} | {1,2} |

The first trial originally asserted every replay changed zero rows. It failed in the first row for intent only. All three policies had a pending notice for {1,2,3} immediately before replay. Repeating the earlier command by intent changed that new row. A command receipt could suppress a repeat, but the second schedule loses the same evidence on the very first application.

Exact matching keeps acknowledgements independent. Containment allows a larger reviewed set to cover an earlier one while protecting a set with an unseen ID. That assumes the action concerns the IDs themselves and the evidence attached to an ID cannot change. The fixture neither resolves the underlying review conflict nor chooses operator policy.

## Same review IDs, different approval state

[ReviewStatusAck](../cmd/server/review_observation_test.go) uses an in-memory consumer with SimHub pages and a dismissal event. The operator saw active approvals 1 and 2. Dismiss 1 before processing any deliveries. Try every ordering of the old page, a fresh page, the dismissal webhook and the acknowledgement of the old view. Both review IDs stay present.

```sh
go test -race -count=5 -v ./cmd/server -run '^TestReview(Observation|StatusAck)$'
```

Compare the command with the consumer's state at arrival. Record what it acknowledged. At the end, evaluate whether that acknowledgement still covers the displayed state. Count a dismissal as hidden if the operator would see no pending change despite having seen both approvals active.

| Match rule | Accepted out of 24 | Accepted before dismissal evidence | Dismissal hidden at end |
| --- | ---: | ---: | ---: |
| IDs alone | 24 | 8 | 24 |
| IDs and active set, last arrival wins | 12 | 8 | 4 |
| IDs and active set, remember dismissal per ID | 8 | 8 | 0 |

For example, deliver the fresh page, then the dismissal, then the old page, then the command. Last arrival revives approval 1 and the command appears current. Remembering the dismissal prevents the revival. If the command arrives first, all three rules accept it. Showing a new change later depends on recomputing coverage when the evidence changes.

This tests acknowledgement of **current approval state**. Acknowledging the historical observation that two publications exist could legitimately remain valid throughout. The experiment assumes dismissal is final for that review ID and both sources of dismissal eventually arrive. The [missing evidence control](#can-an-old-page-revive-a-dismissed-approval) shows the limit of that assumption. No external action is reversed by redisplaying a notice.

## An acknowledgement blocked behind a row lock

[ReviewAckRace](../cmd/server/review_notice_test.go) asks whether recording a unique command ID in the same transaction as an acknowledgement protects a later notice. Assume an operator has only seen reviews 1 and 2. The desired outcome after retry is one pending notice for {1,2,3}.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewAckRace$'
```

1. Lock the {1,2} notice. Begin the acknowledgement at PostgreSQL READ COMMITTED and wait for PostgreSQL to report a blocked writer.
2. On another connection merge review 3 and commit the new notice. Release the lock. All six first statements update exactly one row, even though two notices now exist.
3. Commit or roll back that first transaction. Model a client with no response by issuing the same command again, unconditionally.

| Acknowledgement predicate | Pending after commit and retry | Pending after rollback and retry |
| --- | --- | --- |
| All pending for R8 | None | None |
| All pending for R8 if command ID inserts | {1,2,3} | None |
| Only R8 and the observed {1,2} | {1,2,3} | {1,2,3} |

Before retry, commit left the new notice alone and rollback left both notices. Three runs agreed. The first statement's snapshot excluded the later insert. The retry saw both rows. A committed command receipt prevented a second application. Rollback removed that receipt, so the first **successful** application could acknowledge evidence outside the operator's view. Matching the observed set constrained that first application too.

This private schema isolates SQL effects. It assumes a single command payload and stable IDs. It does not simulate HTTP delivery or resolve [changes to the same reviews](#same-review-ids-different-approval-state).

## A new finding after the resend grant

[ReviewBlocker](../cmd/server/review_blocker_test.go) keeps the head, plan and claimed request R8.1 fixed. Start with a stored approval and a durable publication reservation. Interrupt before send or lose a committed POST reply. Record a fixture retry grant, then open finding F2 before using it. Expect no new approval writes while the finding is open. Try three paths.

- **Current** calls the normal fixture operation. It checks eligibility before even listing reviews.
- **Bound** calls the [original intent publisher](#can-one-retry-publish-the-next-request) directly. This time it has an unspent retry grant.
- **Observe** lists reviews and merges matching IDs only. It cannot send a POST.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewBlocker$'
```

Each cell shows new writes during recovery, locally recorded IDs immediately afterwards and IDs after a synchronized observation with F2 still open.

| Prior outcome | Current | Bound | Observe |
| --- | --- | --- | --- |
| Interrupted before POST | 0, {} → {} | 1, {1} → {1} | 0, {} → {} |
| Lost reply, visible review | 0, {} → {1} | 0, {1} → {1} | 0, {1} → {1} |
| Lost reply, hidden review | 0, {} → {1} | 1, {2} → {1,2} | 0, {} → {1} |

Only the two new writes consumed the grant. In all nine cases the pull refused RecordApproval and the scripted reviewer launch count stayed zero. Binding the retry to R8 prevented changing requests. It did not establish that R8 was still eligible to send. Checking eligibility before every read also delayed discovery of a visible receipt.

Three repetitions used the Go adapter directly with PostgreSQL and SimHub. The observer assumes a complete list after synchronization. An empty read alone cannot establish whether the original writer stopped. No retry expiration or grant revocation was modeled here.

## When can a finding revoke a resend

[ReviewGrantWindow](../cmd/server/review_blocker_test.go) opens and closes F2 without creating a successor. The stored approval is eligible again by the time any POST leaves the publisher. Does a new finding invalidate the old grant even if the finding is subsequently resolved? Compare keeping the grant with clearing an unconsumed retry decision at three points.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=2 -v ./cmd/server -run '^TestReview(GrantWindow|Blocker|Dedup)$'
```

Start with either an interrupted send or a committed review hidden from reads. Issue one retry grant. Call the ordinary fixture operation, synchronize the forge and call the operation again. Each cell shows the two phases and final review count.

| Finding opens and closes | Interrupted before send | Original review hidden |
| --- | --- | --- |
| Before eligibility check, keep grant | posted → posted, 1 | posted → conflict, 2 |
| Before eligibility check, clear grant | unresolved → unresolved, 0 | unresolved → posted, 1 |
| After GET, clear grant before reservation | unresolved → unresolved, 0 | unresolved → posted, 1 |
| After reservation, try to clear before POST | posted → posted, 1 | posted → conflict, 2 |

The last update affected zero rows. The conditional reservation had already consumed the grant. In the middle two rows the retry stopped, a later read recovered the hidden review and the interrupted send remained unresolved. R8.1 remained approved in every case. No reviewer ran. The same eligibility at both ends of this interval cannot reveal the intervening finding.

These are scheduled cuts between statements. The fixture assumes the finding need not trigger a new review. It changes the grant in a separate statement, so this is no proof of atomic revocation under concurrent edits. It demonstrates the difference between stopping a reservation and recalling a send already admitted.

## Dispatch notices across a commit gap

[ReviewNoticeDispatch](../cmd/server/review_notice_test.go) adds a sequence and a sent flag to the private [conflict table](#which-conflict-should-an-operator-see). Three independently committed PostgreSQL tables stand in for receivers. The fixture uses read committed isolation and explicit transaction boundaries.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewNoticeDispatch$'
```

1. Insert R8 {1,2} and leave its transaction open. Insert and commit R9 {3,4}. A poller sees sequence 2. Commit R8. A scan strictly above 2 returns zero rows. Allocation order lost the late commit.
2. Poll all unsent rows using FOR UPDATE SKIP LOCKED. Worker A holds R8. B gets R9 and sees no other work. B delivers and commits. A rolls back before delivery. The next claim recovers R8.
3. Deliver R8 but roll back the sender’s sent flag. Claim it again and pause. Add review 5. Another worker can claim the larger set and deliver it while the retry holds the smaller one. Finish the retry last.

| Receiver uniqueness | R8 deliveries retained in arrival order |
| --- | --- |
| None | {1,2} → {1,2,5} → {1,2} |
| Intent | {1,2} |
| Intent and sorted evidence IDs | {1,2} → {1,2,5} |

A last-arrival display on the first stream shrinks the evidence. Intent alone suppresses the change. Exact sets work here because each notice reports IDs only. [Approval state can change under identical IDs](#same-review-ids-different-approval-state). Even exact deduplication cannot order two previously unseen sets. The test models crashes with rollback and keeps locks across delivery to expose the boundary. It measures neither network failures nor long-lived lock cost.

## What a spent retry proves

[ReviewSpent](../cmd/server/review_spent_test.go) starts with a stored R8.1 approval and freezes the empty review list. A loopback HTTP handler drains a POST or commits it in SimHub and discards the response. In either case it closes the connection. Apply the [one-use resend decision](#can-an-operator-safely-authorize-a-resend) after the first disconnect. Release two competing publishers only once both have read the empty list.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewSpent$'
```

Every schedule returned EOF on the original call. One competing caller got EOF, the other unresolved. Reapplying the decision touched zero rows. Another stale lookup returned unresolved. PostgreSQL showed retry consumed, receipt zero and empty evidence.

| Original committed | Retry committed | Reviews | After refreshing reads |
| --- | --- | ---: | --- |
| No | No | 0 | unresolved |
| No | Yes | 1 | posted |
| Yes | No | 1 | posted |
| Yes | Yes | 2 | conflict |

All twelve runs made exactly two POST attempts and zero model launches. The grant bounded dispatch. It gave no lower bound on commits. Reconciliation recovered the visible IDs without a third POST. The empty case stayed unresolved even after sync. Only the harness knew both requests were finished. An empty list alone cannot rule out a [late first write](#can-an-operator-safely-authorize-a-resend).

These are direct publisher calls with real PostgreSQL transactions. The observation comparison covers caller outcomes and publication state. The fixture can inspect hidden commits and the simulated forge log. No Temporal worker or real forge participated.

## One recorded launch can hide two model calls

The [first review race](#does-a-valid-review-prevent-another-turn-and-another-post) counted launches inside the transaction that stored the verdict. [ReviewTurnLoss](../cmd/server/review_turn_test.go) gives the provider its own call log. Run the real v2 reviewer on Temporal against PostgreSQL. The test activity locks the claimed R8.1, calls the in-process SimLLM messages handler if it lacks a verdict, and applies the parsed reply. The simulator retains its log when PostgreSQL rolls back.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewTurnLoss$'
```

Return a retryable error on the first activity attempt. Inject it either after decoding the answer but before the transaction can commit, or just after commit. On retry, use the stored verdict if present. After workflow completion call the approval publisher twice against a fresh SimHub pull.

| First reply | Next scripted reply | Error before commit | Error after commit |
| --- | --- | --- | --- |
| approved | approved | 2 calls, 1 approval posted | 1 call, 1 approval posted |
| changes | approved | 2 calls, 1 approval posted | 1 call, route to fix |
| approved | changes | 2 calls, route to fix | 1 call, 1 approval posted |

Each workflow had six activity schedules, two CheckVerdict attempts and a single committed launch entry for request 8. A changes verdict returned reserve and both publication attempts declined, leaving zero reviews. The experiment stops before executing a fix. After commit the second scripted reply was never read. Before commit the second reply determined the only stored verdict. Even identical approvals concealed an extra generation.

Count provider work, stored decisions and remote writes independently. A row lock serialized access but could not roll back a completed generation. This tiny fixture holds that lock over a synchronous handler call to isolate the failure. There is no paid inference, real network provider, worker death or claim about a provider’s retry contract. The inputs are fixed and the opposing replies are scripted controls.

## A summary changed the publication key

[ReviewRendering](../cmd/server/review_render_test.go) models a rollback to a publisher that writes a plain marker. Seed SimHub with approval 1 for the same actor, head and R8.1 decision. Its body starts with “Review complete.” and a blank line before that marker. Assume this presentation change leaves the decision valid. Give the earlier publisher a receipt indexed by its entire body, by the stable plain marker, or no surviving receipt.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewRendering$'
```

The exact reader requires the entire body to equal the plain marker. The compatible reader also accepts exactly the formatted spelling above. Both still check actor, commit and state. Call the publisher once, refresh reads and call again. The first call returned posted in every case.

| Prior receipt key | Reader | First list | SQL rows | Reviews | Refreshed result for plain marker |
| --- | --- | --- | ---: | ---: | --- |
| Formatted body | Exact | Current | 2 | 2 | posted {2} |
| Formatted body | Compatible | Current | 2 | 1 | posted {1} |
| Formatted body | Compatible | Empty | 2 | 2 | conflict {1,2} |
| Stable marker | Exact | Current or empty | 1 | 1 | posted {1} |
| Missing | Exact | Current | 1 | 2 | posted {2} |
| Missing | Compatible | Current | 1 | 1 | posted {1} |
| Missing | Compatible | Empty | 1 | 2 | conflict {1,2} |

Even a complete, current list led to a duplicate when both the lookup and the receipt depended on formatting. A compatible lookup recovered the first ID on current reads. When reads lagged it detected the conflict only after the second commit. A receipt under the same logical key suppressed the second write despite the old reader failing to recognize the body. Two SQL rows could describe a single review and one row could hide two.

The trial seeds the earlier state and calls the publication function directly. A test HTTP adapter recognizes one extra spelling on reads. There is no general marker parser, deployment or live provider. Whether a body change needs a new decision is a separate policy choice. [Opposite verdicts](#what-if-the-same-request-carries-opposite-verdicts) exercise a content change that should remain visible.

## A reservation made before the format switch

[ReviewRenderingCutover](../cmd/server/review_render_test.go) starts with an empty list. A plain marker and a marker with a summary represent one approval. The first writer pauses after its SQL reservation commits. Run the entire second publisher before releasing the first POST. Both GETs are current and empty.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewRendering(Cutover)?$'
```

A private BEFORE INSERT trigger maps the exact summary spelling to the plain marker for new reservations and receipt merges. Compare installing it before either writer, during the pause, or during the pause followed by moving the existing summary row to the plain key. Neither writer changes its HTTP body.

| SQL mapping | First reservation | First writer returns | Second writer returns | Reviews | Receipt rows without an ID |
| --- | --- | --- | --- | ---: | ---: |
| Separate keys | Either | posted | posted | 2 | 0 |
| Before both | Either | posted | unresolved | 1 | 0 |
| During pause | Plain | posted | unresolved | 1 | 0 |
| During pause | Summary | conflict | posted | 2 | 1 |
| During pause plus row move | Either | posted | unresolved | 1 | 0 |

The order-sensitive case left three facts that look inconsistent in isolation. The second writer committed ID 1 under the plain key. The first then committed ID 2, and its receipt merge now went to that same plain key. The old summary reservation remained empty even though both writes succeeded. A query for pending rows alone would find the wrong recovery candidate.

Moving the only reservation before the second writer arrived kept the existing claim effective. This fixture provides a pause with no competing SQL during the move. It does not handle two populated keys, queued legacy writes after removing the trigger, or the policy for merging two different payloads. It is a counterexample to relying on a change to future inserts alone.

### Queue a second writer during the switch

The [same test](../cmd/server/review_render_test.go) also opens a transaction, installs the mapping trigger and starts the second publisher on a different connection. Wait for an ungranted RowExclusiveLock on the publication table whose blocking PIDs include the switching transaction. Only then move the reservation and commit or roll back. Release the original POST after the competing caller returns.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewRenderingCutover$/^(plain|summary)$/^(commit|rollback)$'
```

In all six commits the waiting caller returned unresolved. The original publisher committed the only review. All six rollbacks restored separate keys and both publishers posted. In the plain-first order the queued summary writer needed the new mapping. In the summary-first order the queued plain writer needed the earlier reservation to move. Both controls used a current empty list and exactly one reservation at switch time.

The first probe polled pg_stat_activity from the open switching transaction and timed out without confirming the blocked writer. Those trials supply no outcome evidence. Checking pg_locks for the specific table, lock mode and blocking PID observed the wait in both orders. The test measures ordering only. Holding a table lock during a migration has an availability cost this fixture does not quantify.

### Switch after both reservations

Move the same switch one operation later. Pause the first publisher before POST. The second publisher reads the current empty list and reserves under its own spelling. Stop it before POST too. Install the mapping in a transaction. Check there are two pending rows with no receipt, evidence or retry decision and zero reviews on the forge. Collapse the two pending rows into the plain one and commit. Let the second writer finish, then the first.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewRenderingCutover$/^(plain|summary)$/^both-reserved$'
```

All six runs committed two reviews. The second publisher reported posted. The first reported conflict. One SQL row held {1,2} with no empty reservation remaining. The same final row count occurred with a single review in the [queued-writer control](#queue-a-second-writer-during-the-switch).

Neither caller consulted the reservation again after the switch. The first request reached the forge even after the second receipt was durable. Coalescing rows preserved both later observations but did not recall either caller. The fixture deliberately collapses two empty records to test that claim. Losing the distinction between two outstanding sends is itself a risk in such a migration.

## Two generations before the first save

[ReviewTurnOrder](../cmd/server/review_turn_test.go) releases the Pull lock before calling SimLLM. A reads an empty R8.1 and generates approved. Pause A before saving. B reads the same empty request and generates changes. Save both replies under the aggregate lock, varying only save order and the arrival of finding F2. The serial control lets A save before B reads. Invoke the approval publisher twice against a fresh SimHub pull after the last save.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewTurn(Order|Loss|Takeover|Boundary)$'
```

| Save order | Calls | Stored | Late caller returns | Pull action | Reviews |
| --- | ---: | --- | --- | --- | ---: |
| Serial control | 1 | approved | approved | approved | 1 |
| A then B | 2 | approved | approved | approved | 1 |
| B then A | 2 | changes | reserve | reserve | 0 |
| A, F2, B | 2 | approved | approved | wait | 0 |
| B, F2, A | 2 | changes | wait | reserve | 0 |

All five schedules left one launch entry. One saved decision can hide two provider calls even with no failure or retry. Reordering saves alone changed the decision and whether a review reached the forge. In the last two rows the late reply controlled the blocker check while the saved verdict controlled the result. Rechecking with the stored verdict agreed with Pull in every row. This reproduces [the reviewer disagreement](durability.md#a-different-reviewer-worker-reads-the-stored-verdict) with actual scripted generations.

These are deterministic client interleavings with separate PostgreSQL transactions. The two model calls run sequentially before either client saves. There is no Temporal scheduling or measurement of the frequency of overlap. The fixture holds the request, subject and reviewer fixed.

### When the same reviewer owns the slot again

[ReviewTurnTakeover](../cmd/server/review_turn_test.go) commits a separate PostgreSQL slot for A on R8.1. Stop A before generation, lose its reply after generation, or let its approval return late. B either tries to insert a second slot or takes over the existing one before any verdict is saved. B generates changes only on a successful claim. Deliver A's surviving reply before B's. A save that checks ownership locks the slot in the same transaction as the Pull update.

| A's first attempt | Recovery | Provider calls | Stored | Reviews |
| --- | --- | ---: | --- | ---: |
| Stopped before call | Wait | 0 | none | 0 |
| Lost reply | Wait | 1 | none | 0 |
| Late | Wait | 1 | approved | 1 |
| Stopped before call | Transfer to B, check owner | 1 | changes | 0 |
| Lost reply | Transfer to B, check owner | 2 | changes | 0 |
| Late | Transfer to B, skip check | 2 | approved | 1 |
| Late | Transfer to B, check owner | 2 | changes | 0 |
| Late | A → B → A, check owner | 3 | approved | 1 |
| Late | A → B → A, check owner and generation | 3 | changes | 0 |

In the last two rows A owns generation 1, B owns 2 and A returns for 3. All three generate before any save. Deliver approved from A1, changes from B2 and changes from A3 in that order. Owner equality admitted A1. Checking generation discarded both old replies and accepted A3. The same three calls and one saved launch led to opposite decisions.

Waiting left the same empty verdict and occupied slot whether the provider had run or not. We skipped publishing in both unresolved rows. Transferring a slot can recover a missing decision at the cost of another generation. Checking who can commit prevents neither that cost nor an external effect already dispatched. This fixture assigns generations explicitly and uses an independent simulator per attempt. It tests no lease clock, crash detector, provider deduplication or live agent.

### A publisher that can supply its own verdict

[ReviewTurnBoundary](../cmd/server/review_turn_test.go) checks a trap in composing these fixtures. The [original publisher](../cmd/server/review_dedup_test.go) calls `checkVerdict(current, "approved")`. This deliberately combines a scripted review and publication for the original stale-read experiments. It can fill an empty verdict. A call to this adapter is therefore consequential even before its first HTTP request.

Give the separate SimLLM client exactly one reply, changes. Before saving that reply, invoke the combined publisher twice. It stored approved and posted one review with a receipt. Saving changes afterward left approved intact. Save changes first instead and both calls declined, leaving zero reviews and receipts. A caller inspecting Pull before saving saw wait and could defer both invocations until after saving, with the same zero-review outcome. All three schedules showed one model call and one recorded launch for R8.

This is a test adapter boundary. The early approval came from the embedded script. It cannot be attributed to the provider or to a Temporal retry. To measure publication alone, start from an explicit stored verdict and pin the request. The [successor trial](#can-one-retry-publish-the-next-request) shows why checking only the current request can also mislead.

## Two publishers and a lost reply on one request

**One model call can still produce three reviews. One review can still cost two model calls.** [ReviewCombined](../cmd/server/review_combined_test.go) crosses those two controls in the same execution. Run against the local Compose stack.

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestReviewCombined$'
```

Start two Temporal workflows with distinct IDs on the same ready R8.1. Both use the [publication graph](../cmd/server/testdata/post-review.json). Its activity first checks for a verdict. Either let both clients generate before either saves, or hold the Pull lock across the synchronous simulated model call and save. SimLLM returns approved. Both clients reach publication with the verdict already stored.

Freeze SimHub's list before dispatch. Hold each writer after its first GET until both saw an empty list. Commit the first POST but lose its reply. The activity retries once while the list remains empty. Let both workflows finish. Synchronize the list and run a third workflow that retains every matching review ID. Count calls in SimLLM, launches and completions in PostgreSQL, and committed writes and review objects independently in SimHub.

| Generation | Publication | Model calls | Both initial results | Forge commits | After sync |
| --- | --- | ---: | --- | ---: | --- |
| Both read before save | Lookup | 2 | posted | 3 | conflict, 3 IDs |
| Hold Pull lock | Lookup | 1 | posted | 3 | conflict, 3 IDs |
| Both read before save | Reserve | 2 | unresolved | 1 | posted, 1 ID |
| Hold Pull lock | Reserve | 1 | unresolved | 1 | posted, 1 ID |

All four schedules left one recorded launch, one stored approval and three completed workflows including reconciliation. There were three frozen GETs, one lost POST reply and one fresh GET. In the lookup rows the two original POSTs and the retry all committed. Both clients reported success. In the reserved rows the second writer and retry found an occupied intent. A single unconfirmed row survived until the third workflow found its review. Reconciliation needed no new generation or POST.

Three repetitions per row. These barriers force overlap. The synchronous simulator inside a transaction is a control for counting calls, with [known rollback limits](#one-recorded-launch-can-hide-two-model-calls). All writers share one database, the reservation survives and the first dispatch reaches the forge. A [stop before dispatch](#where-recovery-stops) can leave the same unresolved result with zero reviews. There is no claim of eventual delivery, live provider cost or real forge behavior.
