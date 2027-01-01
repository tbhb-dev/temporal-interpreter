| Feature | Expanded case | Upstream strict | Corrected strict |
|---|---|---|---|
| branch.feature | Fork Task With Competing Concurrent Sub Tasks | pass (checks=2) | pass (checks=2) |
| call.feature | Call HTTP With Content Output | fail (the workflow should complete — bare expression in strict mode) | pass (checks=2) |
| call.feature | Call HTTP With Response Output | pass (checks=3) | pass (checks=3) |
| call.feature | Call HTTP With Response Output And Output Filtering | pass (checks=5) | pass (checks=5) |
| call.feature | Call HTTP Using Basic Authentication | pass (checks=1) | pass (checks=1) |
| call.feature | Call OpenAPI With Content Output | fail (the workflow should complete — bare expression in strict mode) | pass (checks=1) |
| call.feature | Call OpenAPI With Response Output | pass (checks=3) | pass (checks=3) |
| data-flow.feature | Input Filtering | fail (the workflow should complete with output: — bare expression in strict mode) | pass (checks=1) |
| data-flow.feature | Output Filtering | fail (the workflow should complete with output: — bare expression in strict mode) | pass (checks=1) |
| data-flow.feature | Use Non-object Output | fail (the workflow should complete with output: — bare expression in strict mode) | pass (checks=1) |
| do.feature | Task With Sequential Sub Tasks | pass (checks=1) | pass (checks=1) |
| emit.feature | Emit Task | pass (checks=5) | pass (checks=5) |
| expression.feature | Expression emitting a single value is returned as-is | pass (checks=1) | pass (checks=1) |
| expression.feature | Expression emitting multiple values is collected into an array | pass (checks=1) | pass (checks=1) |
| expression.feature | Expression emitting no value yields null | pass (checks=1) | pass (checks=1) |
| expression.feature | Expression emitting null yields null | pass (checks=1) | pass (checks=1) |
| expression.feature | Expression raising an error after emitting a value fails evaluation | fail (the workflow should fault with error: — bare expression in strict mode) | pass (checks=1) |
| flow.feature | Implicit Sequence Flow | pass (checks=4) | pass (checks=4) |
| flow.feature | Explicit Sequence Flow | pass (checks=4) | pass (checks=4) |
| for.feature | For Task | fail (the workflow should complete with output: — bare expression in strict mode) | pass (checks=1) |
| raise.feature | Raise task with inline error | pass (checks=1) | pass (checks=1) |
| set.feature | Set Task | pass (checks=1) | pass (checks=1) |
| switch.feature | Switch task with matching case | fail (the workflow should complete with output: — bare expression in strict mode) | pass (checks=3) |
| switch.feature | Switch task with implicit default case | fail (the workflow should complete with output: — bare expression in strict mode) | pass (checks=3) |
| switch.feature | Switch task with explicit default case | fail (the workflow should complete with output: — bare expression in strict mode) | pass (checks=3) |
| try.feature | Try Handle Caught Error | pass (checks=3) | pass (checks=3) |
| try.feature | Try Raise Uncaught Error | pass (checks=1) | pass (checks=1) |

Upstream strict — 17 pass, 10 fail, 0 pending, 0 unsupported

Corrected strict — 27 pass, 0 fail, 0 pending, 0 unsupported
