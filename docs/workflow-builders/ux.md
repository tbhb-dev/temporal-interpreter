# Studio UI and UX must-haves

[Field study](../workflow-builders.md) · [16 Chrome captures](tour.md) · [Five observed tasks](#five-observed-tasks)

Use this as a design review checklist. **Must** means a user needs the behavior to author, understand or operate safely. **Next** means the interaction pays off as graphs, histories or teams grow. These are proposed acceptance criteria. Some are already demonstrable in [Studio](../v2.md).

## One workspace, three modes

Keep workflow name, revision, environment, mode and validation or connection state in a persistent header. Reserve the center for the graph or JSON, the right side for the selection and a resizable lower panel for evidence. Let an operator start in a searchable list. A canvas is a poor inbox.

| Mode | Main question | Primary actions | What is protected |
|---|---|---|---|
| Draft | What have I defined? | Edit, validate, preview changes, create revision | Published graph, historical evidence and live trigger bindings |
| Simulate | What would happen if this input or event changed? | Step, inject, override, compare, save regression | Original run, provider credits and external systems |
| Execution | What happened and who acts next? | Inspect, follow, answer, open incident, fork simulation | Pinned graph and recorded evidence. Live actions require explicit authority. |

Keep one selection across views. A definition target needs revision, node and optionally route or field. An execution target also needs run, scope, visit and optionally item or attempt. Preserve a linkable target without putting payloads, tokens or prompt text in the URL. A route that was removed in the draft must still resolve in its pinned run.

## 1. Build and navigate

[Visual references](tour.md#how-do-i-change-a-running-design)

| Priority | Acceptance criterion |
|---|---|
| Must | Start from a blank graph, valid JSON or a runnable example with an input. The empty canvas offers a searchable first action and an obvious starting point. |
| Must | Search the palette by verb, integration, construct and compatible type. Show the input, possible outcomes and effect class before adding a node. |
| Must | Add by drag, by clicking a port or insertion control, and by keyboard. Highlight valid targets, preview the exact edge change and explain rejected drops. |
| Must | Selecting a node, wire, decision row or validation error opens the right inspector. Thin edges have forgiving hit areas. Escape returns focus predictably. |
| Must | Preview a splice, reconnect or delete, including guards and dangling bindings. Undo restores the whole operation in one step. A new wire cannot silently overwrite a fallback. |
| Must | Pan, zoom, fit, center selection and find by ID or label. Preserve the viewport across inspector changes and background events. Offer explicit relayout. |
| Next | Multi-select, move, duplicate, cut and paste a coherent subgraph. Remap internal IDs and review references that cross its boundary. |
| Next | Collapse regions or stages with input, output, active count and incident badges. Provide breadcrumbs into children and back to the same parent visit. |
| Next | Add an outline, minimap, local annotations and alignment tools for large graphs. Persist presentation separately from executable content. |

## 2. Make control flow legible

[Visual references](tour.md#which-paths-run) · [Current semantics](../v2.md#grouped-routes)

| Priority | Acceptance criterion |
|---|---|
| Must | Show related rows under one decision with a shared heading, common guard and numbered order. Selecting any outgoing line reveals every sibling in that group. |
| Must | Offer explicit reorder controls with keyboard equivalents. Distinguish group fallback, global fallback and unconditional execution in text. Repositioning a card never changes priority. |
| Must | Edit nested AND, OR and NOT with visible scope. Preview parentheses and CEL. Preserve advanced expressions verbatim when a visual form cannot express them. |
| Must | Explain each observed decision with true, false, short-circuited, blocked by parent, earlier match, evaluation error or unavailable evidence. Show source values on demand. |
| Must | Separate selection, dispatch and completion in the header. Hide unsupported combinations. Changing first to all previews changed outputs and affected consumers. |
| Must | Connect each named branch to its join field. Show eligible, queued, running, skipped, won, canceled and failed states in words. Distinguish an empty race from failed contenders. |
| Must | Render loop backs on a distinct return path. Show the visit counter, remaining budget, normal exit and exhaustion route. Clicking break or continue highlights its target. |
| Must | Show what can wake or interrupt a scope, even while another step runs. Reveal event correlation, timer and priority without drawing permanent lines to every node. |
| Next | Compare two paths on one stable layout. Highlight the first divergence and offer a side-by-side value or guard diff. |

### Example of the decision inspector

Use the [Selective checks example](../../examples/selective.json) with the [default input](../../examples/selective-input.json) and switch the fork to first match. This is an illustrative presentation of the decision.

> **Changed files** · First matching branch · Join selected results
>
> Shared condition **Ready** · `!draft && (ui || api || !hotfix)` → true
>
> **1 · Browser** · UI changed → true → selected
>
> **2 · Service** · API changed → not evaluated because Browser matched first
>
> **Otherwise · Docs** · group already matched
>
> **Join** · Browser completed · Service skipped · Docs skipped

The API input can be true even when its guard was never evaluated. A counterfactual preview may show that the guard *would* pass, but it belongs in Simulate. Switching to all matches should show Browser and Service selected together. Suppressing the group by making the pull a draft also suppresses Docs.

## 3. Configure and move data

[Visual references](tour.md#where-did-this-value-come-from)

| Priority | Acceptance criterion |
|---|---|
| Must | Render schema-aware forms for records, variants, collections, required fields and defaults. Distinguish a literal, binding, expression, template and secret reference. |
| Must | Search values in scope with producer, field path, type, sample and freshness. Explain why a tempting value from a sibling, a future visit or a skipped path is unavailable. |
| Must | Preview the fully resolved input beside the result. Trace one value backward to its producing visit and forward to its consumers. Keep large artifacts behind safe previews. |
| Must | Preserve valid edits across Canvas and JSON. Jump from a form error to a precise range and back. Invalid JSON remains editable without losing text or overwriting the last valid graph. |
| Must | Show inline type errors, evaluation failures, warnings and policy denials separately. Offer a concrete repair. For example, a conditional fork field needs an outcome type. |
| Must | Keep secrets out of previews, clipboard defaults, exports and traces. Show which environment and connection will be used and which permissions the action requires. |
| Next | Offer expression completion and sample evaluation beside the target field. Show interpolation before dispatch and preserve source positions for CEL and Starlark errors. |

## 4. Verify and debug

[Visual references](tour.md#can-i-see-the-process-think) · [Current simulation limits](../verification.md#interactive-debugger)

| Priority | Acceptance criterion |
|---|---|
| Must | Make simulated, fixture-backed, paid and externally mutating actions unambiguous before a click. A simulation cannot dispatch a live provider or a GitHub write. |
| Must | Choose a sample, paste an event or copy a sanitized historical input. Display its origin, revision, schema and redactions. Explain missing data instead of fabricating a value. |
| Must | Pin and override one result for a scenario. Mark affected downstream samples stale, show original and overridden values, and support reset. |
| Must | Run to a step, step forward or back through recorded frames, pause at a visit and fork a new scenario. Tell users whether an action moves a cursor or evaluates a new path. |
| Must | Inject a late event, failed action, timeout or chosen race winner. Show the simulated clock and whether each outcome was computed, supplied or abstracted. |
| Must | Open a failed invariant at the offending visit. Export its sanitized input, choices, event sequence, bounds and revision so the CLI can reproduce it. |
| Next | Show route and outcome coverage with unexplored states, known bounds and unsupported constructs. A bounded pass must never appear as an unrestricted proof. |

## 5. Operate a workflow

[Visual references](tour.md#what-happened-in-production) · [Waiting for people](tour.md#who-can-answer-and-what-happens-next)

| Priority | Acceptance criterion |
|---|---|
| Must | Search deliveries separately from runs. Surface rejected, duplicate, stale, unmatched, signaled and started outcomes. Link in both directions where a run exists. |
| Must | Show subject, current activity, waiting party, age, deadline, last event and next action in each dashboard row. Support filters and direct links to results. |
| Must | Synchronize graph, visits, timeline and details. Clicking a failed iteration selects that item and attempt, even after the node succeeds on another visit. |
| Must | Separate queued time, active work, retries and waiting. Display the next wake, retry or timeout in relative and absolute time with timezone. |
| Must | Allow live follow, pause scrolling and resume. Show disconnected, catching up and current states. Recover missing events without duplicate rows or an endless spinner. |
| Must | Render a decision card with evidence, eligible actors, exact subject version, vote tally and expiry. Reject obsolete or repeated answers and display the accepted receipt. |
| Must | Separate model transcript, tool request, host attribution, independent verdict and posted GitHub review. Link the exact artifact, commit and CI result that a merge would rely on. |
| Must | Explain why a run failed and what can safely be done. Before retry, cancel, reset or restart, preview repeated side effects, revision, subject, scope and required authority. |
| Next | Summarize fleet health by revision, queue and integration. Drill from aged waits, repeated failures and cost outliers to filtered runs. |

## 6. Trust the editor

[Accessibility baseline](https://www.w3.org/WAI/standards-guidelines/wcag/new-in-22/) · [Version comparison](https://docs.camunda.io/docs/components/hub/workspace/modeler/modeling/versions/) · [Change controls](https://www.tines.com/stories/docs/stories/change-control/)

| Priority | Acceptance criterion |
|---|---|
| Must | Provide a keyboard sequence and a single-pointer alternative to drag. The outline exposes names, ports, routes, order and actions to assistive technology. Focus remains visible. |
| Must | Pair color with text, shape or icon. Support reduced motion and zoom. Target at least 24 × 24 CSS pixels for common controls and provide larger hit areas around ports. |
| Must | Show unsaved, saving, saved, offline and conflict states. Recover a draft after reload and prevent another tab from silently overwriting an edit. |
| Must | Preview changed guards, limits, bindings, effects, subscriptions and dependencies separately from layout noise. Show what becomes active and what stays pinned. |
| Must | Preserve useful read-only information on narrow displays. Replace simultaneous panes with explicit tabs. Long values wrap or expand without hiding the primary action. |
| Must | Keep large histories and payloads bounded in the client. Test several open Studio tabs with live events, an idle worker and a disconnected stream. Navigation must still complete or show a recoverable error. |
| Next | Share a deep link to one revision, visit, field or diff. Anchor comments to stable IDs and show whether the issue still exists in the current draft. |

## Five observed tasks

These are proposed moderated usability tests, not results. Start each with an unfamiliar author or operator. Give them the task, withhold the expected outcome and record their first prediction, path, time and mistakes. Use fixtures only.

| Task | What the participant should be able to demonstrate |
|---|---|
| **1. Predict selective checks** | Given UI and API changes, predict first versus all. Clear both change flags with hotfix off, then mark the pull a draft. Explain why Docs runs once in the first case and never in the second. Repeat with hotfix on and explain why neither case runs Docs. Distinguish skipped preview from a failed race. |
| **2. Explain the last repair** | Find the second visit to Fix, identify CI or requested changes as its cause, and show the effect of break versus continue on the final allowed visit. Relayout and repeat the prediction. |
| **3. Chase a stale green check** | Start with a delivery for SHA A after the head moved to B. Find the owner and explain why A cannot authorize B. Locate a duplicate and an unrelated delivery without needing a run ID. |
| **4. Reproduce an incident** | Fork from a failed run, override one result, inject a timeout and save a CLI regression. Return to the original run and verify its recorded values are unchanged. Identify which command would repeat an external effect. |
| **5. Decide whether to merge** | Identify the patch author, advisory seat, two independent votes, current head and CI receipt. Explain whether an actual GitHub approval was posted. Advance the head while Question is open and confirm the old action is refused. |

**Release gate for the experiment** · Any silent graph change, live effect from simulation, stale approval accepted or misleading claim about what executed blocks that interaction. For ordinary usability problems, compare the two designs by correct predictions without help, then time to the first correct explanation.
