# GitHub simulator

Reproduce out-of-order GitHub deliveries, stale reads and uncertain writes locally. Copy this directory anywhere. Go 1.23+ is the only dependency, and the browser UI is embedded in the binary.

```sh
GOWORK=off GOPROXY=off go test -race ./...
go run ./cmd/simhub
```

Open [the timeline](http://127.0.0.1:9393/). The [starting scenario](cmd/simhub/static/late-green.json) deliberately puts three views of PR #7 out of sync. Rewind to step 6.

* **Repository** has moved from commit A to B. The push notification was dropped.
* **API reads** still return A. Step 7 releases the frozen view.
* **Deliveries** include two copies of B's failed job followed by a delayed success for A.

**Shrink replay** finds four steps that still expose the stale success. Remove the dropped notification and held reads and the stale result can still happen. The finding flags a hazard for a naive consumer. It does not establish that your application accepted the result.

Editing or scrubbing replays a separate preview. **Load step into API** replaces the live in-memory repository with the selected prefix, including a fresh delivery cursor. **Inspect API** reads the live snapshot. The listener is unauthenticated and bound to loopback. Use synthetic data only.

## Save a regression

```sh
go run ./cmd/simhub -seed 1 -search 1000 > replay.json
go run ./cmd/simhub -file replay.json -replay
go run ./cmd/simhub -file replay.json -port 9395
```

Search checks consecutive seeds and prints the first minimized case on stdout. Keep the JSON as the reproducer because generation can change. Use `Shrink(scenario, fails)` with a deterministic predicate that resets the consumer each time. It tries deleting single steps until no valid deletion preserves the failure. It makes no global minimality guarantee.

## Drive a client

`Run` accepts a `Scenario` with `repo` (owner/name), positive `repo_id` and `installation`, and ordered `steps`. A `Hub` implements `http.Handler`. Use `httptest.NewServer(h)` as the client's REST base URL. Call `h.Apply(step)`, then `h.Drain()` to consume newly due deliveries once. For each delivery, `d.Request(receiverURL, testSecret)` creates a POST with the frozen body, event, delivery ID and HMAC-SHA256 signature. The test owns sending and handling the response. `h.Snapshot()` retains the full trace.

The standalone listener also supports these controls. Send POSTs with `Content-Type: application/json`.

| Request | Effect |
| --- | --- |
| GET `/_sim/scenario` or `/_sim/live` | Startup scenario or current live snapshot |
| GET `/_sim/generate?seed=5` | Generated scenario |
| POST `/_sim/preview` or `/_sim/live` | Replay a scenario in isolation or replace live state |
| POST `/_sim/shrink` | Minimize a scenario using the stale-green predicate |
| POST `/_sim/step` | Apply one step to live state |
| POST `/_sim/drain` with `{}` | Consume newly due delivery envelopes, without signing or sending them |

Try a write whose acknowledgement disappears. Against the initial example, both the change and its webhook survive the connection abort. Inspect `calls` for `committed: true` and `status: 0` before deciding whether to retry.

```sh
url=http://127.0.0.1:9393
curl -sS "$url/_sim/step" -H 'Content-Type: application/json' \
  -d '{"op":"fault","method":"PATCH","fault":"lost-ack"}'
curl -sS -X PATCH "$url/repos/demo/orbit/pulls/7" -d '{"state":"closed"}'
curl -sS "$url/repos/demo/orbit/pulls/7"
curl -sS "$url/_sim/live"
```

## Step reference

| `op` | Fields and behavior |
| --- | --- |
| `open`, `issue` | Unused positive `number`. A pull needs a lowercase 40-hex `sha` and accepts `branch` and `title`. An issue requires `title`. |
| `push`, `close`, `reopen`, `merge` | Pull `number`. Push needs a different `sha`. Merge requires the current `sha`. Push and reopen increment a simulator-only generation. |
| `job` | Positive `id`, `name`, `number` or `sha`, optional `run` and `attempt`. Use `state` of queued, in_progress, success, failure, cancelled, skipped, neutral or timed_out. A rerun needs new job IDs. |
| `review`, `dismiss` | Pull `number` and review `id`. Submit with `actor`, optional body `text`, optional associated `sha` and `state` of approved, changes_requested or commented. |
| `hold`, `sync` | Freeze all REST reads at the current view or resume current reads. Writes always operate on repository truth. |
| `advance` | Move virtual time by `ms`. Release due deliveries in stable order. |
| `replay` | Requeue an original `delivery` such as `d-0002` with its original ID and body. |
| `request` | Exercise the internal REST handler with a `path` beginning with `/repos/`, optional `method` (default GET) and JSON `body`. |
| `fault` | Arm one fault for the next `count` matching calls (default one). Optional exact `method` and `path` filters. |

Event-producing steps support `delay` in milliseconds and `duplicate: true`, or `drop: true` alone. Faults include `503`, `rate-limit` (403 with Retry-After), `empty-association` (commit lookups), `timeout` (before mutation) and `lost-ack` (after a successful write). A real HTTP timeout waits up to five wall-clock seconds or client cancellation. Scripted requests record the outcome immediately.

## Fidelity boundary

The [HTTP routes](http.go) cover one repository under `/repos/{owner}/{name}`. Read pulls, individual issues, reviews, commit associations, jobs by ID or run/attempt, and branch refs. Create issues and reviews, change pull state, update a pull head ref and merge with an optional head precondition. Reads of a commit retain historical pull associations after a push. The [webhook shapes](https://docs.github.com/en/webhooks/webhook-events-and-payloads) cover issues, pull_request, workflow_job and pull_request_review. Only modeled fields are populated.

There is no Git object database, Actions runner, authentication, pagination, branch protection or automatic delivery retry. A merge moves the base to the head. Arbitrary query filters are ignored. State and the call ledger live in memory. This aims to test client decisions about evidence and recovery. Use a real test repository to verify permissions and GitHub-specific behavior. The separation of observable API attempts from successful mutations was inspired by [Fabrik's simulator notes](https://github.com/handarbeit/fabrik/tree/main/tests/sim).
