# What survives a Temporal boundary?

[Live probes and exact definitions](durability_test.go) · [Checkpoint code](listen_test.go) · [Conformance gaps](requirements.md)

Run this from the isolated module with the local Temporal server on loopback port 7233. Use the [pinned release](README.md) for the optional schema check. All effects go to in-process doubles. The worker uses a fresh queue per probe.

```sh
OWS_LIVE=1 OWS_SCHEMA=/tmp/ows-release/schema/workflow.yaml go test -race -count=1 -v .
```

## Restart inside a listen

Both policies run the same four tasks. Skip a guarded set, emit ready, bind the emitted data to listen, then project the answer. Once the worker reports waiting, stop it, enqueue rollover followed by an answer and start a replacement worker in the same process. Give rollover priority when both signals are ready. Continue-As-New resumes the suspended visit using the saved index and trace, including its bound input.

| Host policy | Signals in old / new history | Output | Ready writes |
| --- | --- | --- | --- |
| Drain pending answers into checkpoint | 2 / 0 | original | 1 |
| Omit pending answers | 2 / 1 | replacement | 1 |

The second run in the omission control reached waiting before the test sent a replacement. The original answer is visible in the old history. Saving the cursor and input alone lost it to the consumer. In both runs of the experiment, the combined trace had four visits. The skip had zero attempts and the listen had one, still bound to `{"bound":"A"}`. The first history had one activity schedule and the second had none.

This is a graceful worker replacement and a forced rollover at a single root listen. The host control signal, waiting query, checkpoint and precedence rule live outside the definition. The fixture has one matching answer, type equality and default data projection. It cannot establish ordering across concurrent arrivals, correlation, duplicate suppression, general queue retention or recovery after a machine crash. Copying the entire trace each time would also need a size bound.

## A winner cannot retract an effect

Two competing emit branches each start once. Hold slow at the destination and allow fast to commit only after slow arrives. The trace has three visits including the fork, each with one attempt. History has two activity schedules. Fast wins and one write is visible at workflow close. Release slow after close and the destination has two writes with distinct event IDs. The slow double deliberately ignores cancellation. Replay can reproduce the winner without discovering the later write. An operation that must never lose this race needs fencing at the destination or a commit step after winner selection.

## A single emit with an ambiguous reply

The destination records a commit and returns an activity error on delivery one. This simulates lost acknowledgement at the adapter boundary. It does not drop a network packet. Every history has one activity schedule and the interpreter records one visit with one logical attempt.

| Host policy | SDK attempts observed by destination | Writes | Interpreter outcome |
| --- | --- | --- | --- |
| Stop on error | 1 | 1 | fault |
| Retry blindly | 1, 2 | 2 | success |
| Retry with destination deduplication | 1, 2 | 1 | success |

The fake serializes receipt checks and writes in memory. Its key combines run ID, task path and local visit count, fixed in the scheduled input. This only demonstrates redelivery of that schedule. A fresh run, another invocation of the same nested fork or an author retry can require a different identity scheme. Real recovery needs durable receipts with an explicit scope and atomicity guarantee.

## Replay evidence

The live runner fetches both histories for each rollover and one for each other probe. Temporal's Go replayer checks command compatibility. On completed runs the harness also compares the serialized result, including order, visits, bound inputs, attempt counts and fault. The old rollover runs have no terminal result to compare. The harness checks their signal counts and the successor's behavior. Replay uses the same implementation and recorded activity outcomes. It does not prove cross-version compatibility or exactly-once delivery.
