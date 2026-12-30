# Spike log and handoff to afakt

## 2026-12-30 · First walking skeleton

This repository is independent of afakt. The question is whether a typed, executable graph is a good way to describe factory behavior. There is no dependency on afakt's architecture, deployment model, tooling or source tree. The graphs here are experiments. No proposed change to afakt follows automatically.

### What is worth inspecting

- Start with the [bounded fix loop](../examples/fix-loop.json). Follow the two failure tags into a shared fix node. Then read [the cycle check](../internal/engine/compile.go) and [the transition function](../internal/engine/state.go).
- Compare that to [the Temporal driver](../internal/runtime/workflow.go). It handles durable waits, activities and cancellation. The evaluator determines which effect is due and where the result goes.
- [Issue research](../examples/research.json) includes a Starlark transform, CEL eligibility, Cedar authorization, an agent and a human decision. [The agent notes](agents.md) distinguish protocol support from authenticated model execution.
- [The browser](http://127.0.0.1:5173/) shows the persisted graph of a selected run. Expand trace entries to inspect the input tag, visit count, next node, output and object key.

### Observed experiments

| Experiment | Observation | What it tells us |
| --- | --- | --- |
| Invalid graph | Unknown targets, incompatible records, missing fallback, invalid guards and unbounded cycles are rejected | Several classes of workflow errors can surface before starting Temporal |
| Ordinary recovery | Stopped the worker at approval step 5. Sent approval while offline. Restarted the worker. Run 1bbed4a2-2be6-46e6-a767-d22f95ec2942 completed with one output for each of six nodes | A durable human wait can survive a worker restart. This says nothing about crashes during external side effects |
| CI and review | Run 24e0ec2e-a2f9-4fce-8329-e2db8cbdc0f4 took both fix paths and reached the simulated merge | Distinct incoming tags let one node serve both failures |
| Exhaustion | With reviewPassAt set to 9, run 5b504296-c0eb-40a1-9038-1deec7dc179a exhausted fix at step 11 and waited at step 12. Rejection ended the run | The attempted third visit did not execute another fix |
| Webhook | A synthetic signed issues.opened payload sent twice through the tunnel produced one github-issue-899999999999997 run. Modifying the body invalidated its signature. The API and broker paths returned 404. Canceled the waiting test run | The public origin is isolated and issue IDs deduplicate deliveries. No actual GitHub issue was created |
| Local ACP | Run 7151ffc3-9d1d-4abb-84f1-1ead43bd3846 counted one worktree entry and read an empty first page of GitHub issues through the broker. The worktree was removed. Approval completed the run | End-to-end, sandboxed subprocess I/O works with the local ACP test double |
| Vendor adapters | All three responded to ACP initialize using protocol 1 inside the sandbox | This verifies the installed binaries and initial negotiation only |
| Studio | A temporary Chrome profile loaded React Flow and CodeMirror, validated an example, started it, approved the wait and observed completion | The main browser path works against the running services |

The IDs are local examples. They can disappear when the dev environment is reset. The [quick start](../README.md) uses fresh IDs.

### What surprised us

1. Exhaustion edges are part of the termination proof. A bounded node whose exhausted route returns to its predecessor can still cause an infinite traversal. Keeping those edges during the cycle check closes that hole.
2. An execution step and a node visit need separate identities. The exhaustion attempt has its own step but the visit count stays at two. The same distinction makes retries and stale human decisions easier to reason about.
3. A single JSON format is workable for the canvas and text editor. Layout is currently derived from breadth-first traversal and manual positions stay in browser memory. Complex loops need better edge routing.
4. Apple process startup requires common system sandbox rules on this host. The first restricted profile aborted before ACP negotiation. Importing system.sb and using a canonical, private scratch home allowed the adapters to initialize. Codex objected to a helper location under the system temporary directory.
5. There are several independent failure domains in one step. Temporal records the activity result, RustFS stores an event, PostgreSQL projects it, and NATS distributes updates. Reusing the event identity helps retries. It does not give a distributed transaction or exactly-once effects.

### What remains unproven

- The full Research → Plan → Build → Test → Review → Merge factory. Current tests simulate CI, review, revision increments and merge. No code is pushed and no PR is merged.
- A real vendor model turn, authenticated provider access, process recovery during a turn, and live interruption. ACP follow-ups queue until a turn ends.
- Durable external event routing beyond opening a test issue. A real factory needs head SHA correlation, stale-result handling and idempotent writes.
- Parallelism, joins, containers, child workflows, typed historical bindings, large object references, WASM validation and replay compatibility across interpreter changes.
- Host isolation against malicious workloads. The local editor can author scripts. The sandbox covers agent subprocesses only. There is no tenant or production security model.

### Suggested next experiment

Make CI and review results belong to an explicit revision. Deliver an old green result after a fix changes the revision. Show that it cannot authorize the new head. Repeat with a duplicate delivery and with a worker restart between the change and the stale result. This tests dataflow, correlation and policy together before adding parallelism.

### First operator feedback

The first studio kept the Issue input when switching to a definition that accepted Change. The engine correctly rejected it, but the UI had made it easy to submit the wrong record. The editor now keys draft inputs by the first accepted entry tag and its field schema. The bundled examples supply defaults. Other records start with empty strings, zeroes and false. Reset input replaces a malformed draft. Syntax errors identify the input or workflow editor.

A browser regression run reproduced the original mismatch. After the fix it switched to Change, recovered from malformed JSON, retained a modified review threshold across two switches, ran to escalation, and rejected the decision. This also uncovered and fixed a separate Reject endpoint bug. A second browser run approved the research example to completion. Both use temporary Chrome profiles. The production web build passes with a large-chunk warning.

### Repeat the recovery check

Start the fixture example in the studio and wait for review. In the worker terminal press Ctrl-C, leaving the server and containers running. Approve from the CLI with the recorded run ID and step. Verify the dashboard still shows the wait. Restart the worker, then inspect the trace. The ordered output IDs should be extract, eligible, authorize, research, review, complete, each once.

To exercise the public receiver without creating an issue, use a synthetic payload with a unique test issue database ID and a locally computed GitHub signature. Send exactly the same body twice. Expect two HTTP 202 responses and one run. Change one byte without resigning and expect 401. Never log the signature, the secret or the private key.
