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
