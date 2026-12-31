# faultlab

Small Go test harness for replaying faults at observed operations. This directory is a standalone Go 1.23 module with no dependencies outside the standard library.

```sh
GOWORK=off GOPROXY=off go test -race -count=1 ./...
```

## Adapter contract

1. Create a fresh `Trial` with `New(Schedule{})` in a supervisor that survives worker loss. Pick a stable step name for each logical invocation. Include the visit number for repeated nodes. Use the same name on retries.
2. Call `Hit(ctx, Point{Step: name, Edge: "before"}, attempt)` before the operation. Call it with `"after"` following success, before acknowledging the result. Start attempts at 1. A trial is safe for concurrent calls.
3. Handle `ErrCrash` by stopping only the disposable worker. Let the host observe the actual exit. Handle `ErrLostReply` by withholding the successful result and arranging redelivery. Delay waits on a cancelable timer. The harness never terminates processes itself.
4. Observe completion and external effects independently. Pass counts and any failed rule names to `trial.Report`. Use stable rule names such as `one-review`. Keep variable IDs and counts out of the names. Check `Passed()` because an unreached scheduled point also invalidates a trial.
5. Use `Singles(baseline, seed, Crash, LostReply, Delay)` to generate individual reruns from a passing trace. Before and after support crashes and delays. Only after supports lost replies. Discovery uses 25 ms delays. A custom schedule can request 1–60,000 ms. The seed changes the order of cases. Save the actual schedule because the baseline and case ordering can change.

A schedule targets the first delivery of a point once. The shorthand below delays dispatch and loses the successful reply.

```json
{"seed":17,"faults":[
  {"step":"publish/1","edge":"before","kind":"delay","millis":20},
  {"step":"publish/1","edge":"after","kind":"lost-reply"}
]}
```

## Reading failures

A JSON report contains the schedule, chronological hits, observed counts, missed points and named failures. The hit records the injection requested by the supervisor. Check effects such as worker death and redelivery in the adapter. Supply synthetic names and counters only. Do not record provider payloads.

`Shrink(report, "one-review", replay)` reruns subsets of the failing schedule. The adapter must recreate the workflow, persistence and external service state for each replay. It drops one fault at a time, restarting the search after each successful deletion. It keeps the named violation and rejects candidates with missed injections. The result is locally minimal under single deletions for a deterministic reproducer. The harness does not shrink workflow inputs or control the host scheduler.

A baseline with repeated point labels or retries is ambiguous and rejected. Enumerating one fault per observed point says nothing about paths the baseline never visited, arbitrary instruction boundaries or combinations of failures. The adapter determines which physical effects can be observed and which schedules are supported.
