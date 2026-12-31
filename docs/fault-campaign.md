# One completion, two reviews

A successful workflow can leave a duplicate review. We lost the activity result just after the simulated GitHub server committed the review. Temporal delivered the activity again. The workflow completed once in both runs.

| On redelivery | HTTP calls across both attempts | Reviews committed | PostgreSQL completion events | Temporal history events |
| --- | --- | ---: | ---: | ---: |
| Post again | POST, POST | 2 | 1 | 42 |
| Look for the review first | GET, POST, GET | 1 | 1 | 42 |

[Paired reports](review-retry.json) · [Smallest failing schedule](../cmd/server/testdata/lost-review-reply.json) · [Graph](../cmd/server/testdata/post-review.json) · [Test adapter](../cmd/server/campaign_test.go)

The decisive observation came from [simhub](../simhub/README.md). The adapter checks both its call log and the reviews stored on the pull. It separately checks the returned review ID, the workflow result and the completion event in PostgreSQL. Counting workflow completions alone would have missed the duplicate.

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

The experiment favors suppressing duplicates while retaining visible uncertainty. It depends on all writers sharing durable state. It does not establish eventual publication or exactly-once effects. A next test could compare destination-enforced uniqueness with an explicit operator decision when the destination offers no such guarantee. Reconciliation here is started by the test. No background repair service, real GitHub write or interpreter change is involved.
