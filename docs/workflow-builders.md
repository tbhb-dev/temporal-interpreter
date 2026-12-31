# What a workflow builder needs

Field study · 30 December 2026 · [Chrome screenshot tour](workflow-builders/tour.md) · [Studio UX checklist](workflow-builders/ux.md) · [Capability inventory](#capability-inventory) · [Sources by product](#evidence-by-product)

**Build the next Studio experiment around one question. Why did this particular pull request take this route, on this commit, this time?** A graph gives the possible paths. Answering the question takes the event that arrived, the values read by each condition, the step visits that actually ran and the authority for each external action. Keep those connected as the user moves between editing, simulation and a real execution.

| Priority for the next experiments | What to put in front of an author | Evidence |
|---|---|---|
| 1. Explain a decision | Select a wire to open the entire ordered decision, with sample values and verdicts. Show selection, scheduling and completion separately. | [Zapier, Windmill and Make](workflow-builders/tour.md#which-paths-run) |
| 2. Reproduce an execution safely | Copy a sanitized event and selected outputs into a fixture. Override one value, rerun downstream in simulation and compare visits. | [Activepieces, Dify and n8n](workflow-builders/tour.md#where-did-this-value-come-from) |
| 3. Follow work over time | Link an incoming delivery to its disposition, then to a run, visit, waiting party, child, artifact or incident. Include deliveries that started nothing. | [AWS, Azure and Camunda](workflow-builders/tour.md#what-happened-in-production) |
| 4. Make structural edits trustworthy | Preview insertion on a wire. Keep JSON, the diagram and validation synchronized. Let users review a semantic diff before activation. | [Node-RED, AWS, Kestra and Activepieces](workflow-builders/tour.md#how-do-i-change-a-running-design) |

**What to reuse here.** Studio already has an [edge inspector, pinned graphs and ELK layout](v2.md), a [forkable simulator](verification.md#interactive-debugger), [event experiments](asynchronous-events.md) and a [pull workflow](afakt-pull.md). Start from those. A shared selection that survives switching views is more valuable at this stage than another node type. Keep view positions separate from the executable revision. The inventory below is a design checklist spanning existing behavior, gaps and ideas. It is neither a shipped-feature list nor a commitment to build every item.

## Evidence by product

I reviewed official product documentation and examples for 18 products, plus the public bpmn.io modeler. The sample covers freeform wiring, constrained insertion points, code alongside a diagram, business processes and agent orchestration. Some entries are adjacent references for one interaction, such as trigger history. Inclusion does not imply arbitrary graph editing, equivalent runtime semantics or availability on a free plan. The groupings describe what was studied. They are not a licensing audit.

### Open-source projects and open cores

| Product | Observed behavior | Decision for Studio |
|---|---|---|
| [Node-RED](https://github.com/node-red/node-red) | [Wires](https://nodered.org/docs/user-guide/editor/workspace/wires) support quick-add and insertion mid-wire. A [selection can become a subflow](https://nodered.org/docs/user-guide/editor/workspace/subflows.html) subject to boundary rules. [Debug values](https://nodered.org/docs/user-guide/messages) expose paths. | Check a proposed splice against both endpoint types. Show exactly which incoming bindings obstruct extraction. |
| [Activepieces](https://github.com/activepieces/activepieces/blob/main/docs/about/license.mdx) | [Step samples](https://www.activepieces.com/docs/flows/passing-data) power the data picker. Changed or untested steps invite another test. Editing a [locked published version](https://www.activepieces.com/docs/flows/versioning) creates a draft. | Give samples freshness and provenance. Preserve the revision that actually ran. |
| [Windmill](https://github.com/windmill-labs/windmill) | [Branch one](https://www.windmill.dev/docs/flows/flow_branches) checks guards in order. Branch all has concurrency controls. [Testing](https://www.windmill.dev/docs/flows/test_flows) supports running to a step and restarting selected work. [Approval](https://www.windmill.dev/docs/flows/flow_approval) has its own rules. | Put related guards on the parent. Make limits and wait policy visible beside the branches. Deployed restart options depend on edition. |
| [Kestra](https://github.com/kestra-io/kestra) | [Flow editor](https://kestra.io/docs/ui/flows) combines source, topology, revisions, errors and dependencies. [Replay](https://kestra.io/docs/how-to-guides/replay) can use a chosen flow revision. | Synchronize the code cursor with the canvas. Name the revision and new execution before a rerun. |
| [Langflow](https://github.com/langflow-ai/langflow) | A [component canvas, Playground and logs](https://docs.langflow.org/concepts-overview) sit in the same workspace. | Give an agent node a focused prompt and transcript test surface with inspectable ports. |

### Self-hostable and hosted builders

| Product | Observed behavior | Decision for Studio |
|---|---|---|
| [n8n, fair-code](https://docs.n8n.io/) | [Pinned data](https://docs.n8n.io/build/work-with-data/pin-and-mock-data) is for development. [Debug in editor](https://docs.n8n.io/build/understand-workflows/understand-executions/debug-executions) can copy a past execution and pin its first node, subject to plan and history retention. | Make a sanitized fixture from a failed run. A production request must never consume an editor override. |
| Dify | The [variable inspector](https://docs.dify.ai/en/cloud/use-dify/debug/variable-inspect) can change a value for testing while preserving the original last run. [Iteration](https://docs.dify.ai/en/cloud/use-dify/nodes/iteration) separates parallelism and error handling. | Keep evidence immutable. Show which consumers read an override and how failed item positions are represented. |
| Flowise | [Agentflow V2](https://github.com/FlowiseAI/FlowiseDocs/blob/main/en/using-flowise/agentflowv2.md) describes checkpoints around human feedback and resuming after interruption. | Test a worker restart while waiting for feedback, including a duplicate answer. |
| Camunda | [Message correlation](https://docs.camunda.io/docs/components/modeler/bpmn/message-events/), [first-event gateways](https://docs.camunda.io/docs/components/modeler/bpmn/event-based-gateways/), [simulation](https://docs.camunda.io/docs/components/hub/workspace/modeler/validation/token-simulation/), [version comparison](https://docs.camunda.io/docs/components/hub/workspace/modeler/modeling/versions/) and [incident handling](https://docs.camunda.io/docs/components/operate/userguide/resolve-incidents-update-variables/) address different parts of a process. | Model subscriptions explicitly. Distinguish an educational simulation, a recorded execution and a repair. Retrying an incident still needs outcome verification. |
| Budibase | [Branches](https://docs.budibase.com/docs/branching) take the first match. | Show which later predicates were never evaluated. |
| Novu | [Conditions](https://docs.novu.co/platform/workflow/add-and-configure-steps/step-conditions) gate individual steps using subscriber, payload and workflow data. | A skipped action and a branch that never received control deserve distinct explanations. |

### Hosted automation and cloud orchestration

| Product | Observed behavior | Decision for Studio |
|---|---|---|
| AWS Step Functions | [Workflow Studio](https://docs.aws.amazon.com/step-functions/latest/dg/workflow-studio-create.html) previews the insertion point. [Execution details](https://docs.aws.amazon.com/step-functions/latest/dg/concepts-view-execution-details.html) tie the graph to rows, events and timings. [Redrive](https://docs.aws.amazon.com/step-functions/latest/dg/redrive-executions.html) of eligible Standard executions retains the definition and execution ARN. | Link each iteration to its exact history. Display which successful work is retained and which effects might repeat. |
| Azure Logic Apps | [Trigger and run histories](https://learn.microsoft.com/en-us/azure/logic-apps/view-workflow-status-run-history) distinguish trigger attempts from resulting workflow runs. | A webhook that failed a filter needs a discoverable explanation even without a run ID. |
| Make | The [router](https://help.make.com/router) orders routes, processes them sequentially, supports fallback and can align the diagram to that order. | Offer explicit reordering. A layout pass must never change behavior. |
| Zapier Classic | [Paths](https://help.zapier.com/hc/en-us/articles/8496288555917-Add-branching-logic-to-Classic-Zaps-with-Paths) support grouped rules and fallback. Side-by-side paths execute sequentially. [Human review](https://help.zapier.com/hc/en-us/articles/38733184458765-Use-Human-in-the-Loop-to-pause-Classic-Zaps-pending-human-review) can pause a Zap. | Display both the logic and the scheduling contract. Show who can unblock a pause. Scope this observation to Classic. |
| Workato | The [recipe editor](https://docs.workato.com/en/recipes/editor) offers structured logic at insertion points. [Job debug tracing](https://docs.workato.com/en/recipes/job-debug-tracing) exposes individual calls within a step. | Put control-flow constructs beside ordinary actions in the palette. Let a step expand into attempts and external calls. |
| Retool Workflows | The [IDE walkthrough](https://docs.retool.com/education/labs/fundamentals/workflowide) combines blocks, functions, a loop runner, environment selection and debugging. | Keep the target environment visible while editing code and testing a block. |
| Tines | [Change control](https://www.tines.com/stories/docs/stories/change-control/) separates drafts from live stories and supports draft-specific test credentials and resources. | Separate test capabilities from production grants. A copied graph must not implicitly acquire live authority. |

The [bpmn.io simulation demo](https://bpmn-io.github.io/bpmn-js-token-simulation/modeler.html) is a separate visual reference. I started its bundled ATM process in Chrome and watched a token move through the decision. The other observations come from documentation and published examples. I did not sign into hosted products, evaluate paid plans, measure vendor reliability or run comparative benchmarks.

## Capability inventory

These are proposed requirements for our interpreter, inferred from the comparisons and the factory use case. The right column gives a test or a design decision that would demonstrate the capability. **Core** protects meaning, correctness or safety in this spike. **Next** makes that behavior usable across workflows. **Later** needs a stronger use case. The priority applies even where we already have a working example to protect.

| Define | Execute | Operate |
|---|---|---|
| [1. Definitions and reuse](#1-definitions-and-reuse) | [5. Values and artifacts](#5-values-and-artifacts) | [9. Simulation and verification](#9-simulation-and-verification) |
| [2. Events and entry points](#2-events-and-entry-points) | [6. Actions and extensions](#6-actions-and-extensions) | [10. Runtime visibility](#10-runtime-visibility) |
| [3. Routing and iteration](#3-routing-and-iteration) | [7. People and durable waits](#7-people-and-durable-waits) | [11. Change control and governance](#11-change-control-and-governance) |
| [4. Concurrency and composition](#4-concurrency-and-composition) | [8. Resilience and recovery](#8-resilience-and-recovery) | [12. Agent workflows and the factory](#12-agent-workflows-and-the-factory) |

### 1. Definitions and reuse

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Portable source | A JSON document survives import, export and a visual edit without losing valid fields. Unknown executable constructs fail validation. |
| Core | Stable identity | Renaming a label, moving a card or folding a group preserves executable IDs and historical links. |
| Core | Versioned node contracts | A node declares typed configuration, input, outcomes, effects and interpreter compatibility. A missing implementation fails before dispatch. |
| Core | Compilation | One compiler checks reachability, route coverage where decidable, type compatibility, bounded returns and scope. Diagnostics identify a field and graph element. |
| Next | Reusable components | Extract selected nodes behind explicit input and result contracts. Pin the referenced version and show affected callers before an upgrade. |
| Next | Starter library | Ship runnable examples with input, expected path, failing variant and simulated effects. Clone without credentials, history or live triggers. |

### 2. Events and entry points

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Trigger contracts | Manual, API, webhook and bus entry normalize to a versioned envelope with origin, event ID, subject, time, correlation and typed payload. |
| Core | Durable ingress | Record delivery and deduplication before acknowledging. A duplicate is harmless and the same ID with changed contents is diagnosable. |
| Core | Correlation and activation | A subscription names start, signal or signal-with-start behavior and a stable business key. Two events for one open pull reach the same owner. |
| Core | Mid-run handling | Specify when an event interrupts, queues, coalesces, invalidates work or is ignored. Expose the handling route and what happens at a blocked activity. |
| Core | Ordering and freshness | Reject stale results by subject version. Preserve why an early, late, duplicate or unmatched message had no effect. |
| Next | Scheduled and replayed triggers | Define timezone, overlap, missed ticks, backfill bounds and catch-up policy. Preview affected subjects before dispatch. |

### 3. Routing and iteration

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Typed outcomes | Branch on explicit variants. CI failure and review changes can reach one repair node without erasing the cause. |
| Core | Boolean composition | Type-check CEL leaves, nested AND, OR and NOT, shared guards and grouping. Record short-circuit decisions without evaluating skipped leaves for display. |
| Core | Selection and fallback | Distinguish first, all matches, unconditional, group fallback, global fallback and no match. An outer false guard suppresses its local fallback. |
| Core | Bounded return | Count visits in a declared scope. Every cycle, including a limit route, must terminate or be rejected. Exhaustion can route to Question. |
| Core | Structured loop exits | Show the target of break and continue. Exercise both on the final permitted visit and distinguish normal exit from exhaustion. |
| Next | Collection processing | Support ordered map, filter, reduction, chunking and bounded repetition. Define empty input, item identity and behavior on partial failure. |

### 4. Concurrency and composition

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Named forks | Evaluate eligibility against a frozen input. Concurrent siblings cannot accidentally depend on each other's completion order. |
| Core | Join contract | Address results by branch name. Make a skipped field explicit. Specify fail-fast versus collecting failures and which siblings are awaited. |
| Core | Races | Distinguish first success, first completion and first external event. Declare the no-contender, all-failed, timeout and late-loser outcomes. |
| Core | Cancellation | Propagate cancellation to owned children and tasks. Record whether a loser started, stopped, completed late or has an uncertain effect. |
| Next | Capacity controls | Bound branch, item and per-resource concurrency independently. Show queued work and define whether output follows input or completion order. |
| Next | Scopes and children | Distinguish a presentation group, a stage with local bindings and an independently running child. Expose version, return type, parent-close behavior and drill-through. |

### 5. Values and artifacts

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Runtime boundary checks | Validate trigger data, activity results, child results and human answers against pinned schemas before consumers run. Identify a failing path without leaking its value. |
| Core | Visible scope | Offer only available root, input, output, visit and branch values. Distinguish absent, null, empty, skipped and zero. |
| Core | Bindings and provenance | Trace a consumed field to a producing visit or event, its transformation and its schema. Disallow references to a future or ambiguous visit. |
| Core | Expressions and templates | Preserve types for whole-value bindings. Give interpolation explicit escaping, missing-field behavior, resource limits and a preview with redaction. |
| Core | Artifact references | Store large payloads outside history. Carry immutable references with digest, media type, size, retention and access rules. Explain expired artifacts. |
| Next | Durable business state | Separate per-run values from records such as a Question. Test two competing writes with an expected version and reconcile the loser. |

### 6. Actions and extensions

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Effect boundary | Keep pure evaluation deterministic. Put clock, network, processes and writes behind recorded commands or activities with explicit capabilities. |
| Core | Integration lifecycle | Declare connection, permissions, input validation, resource lookup, response mapping and failure classes. Show the exact repo and ref a write will target. |
| Core | Script execution | Validate Starlark, bound resources, version allowed helpers and capture typed outputs. Prevent unrecorded I/O during replay. |
| Next | Connector development | A new action publishes schemas, editor hints, examples, test doubles and compatibility information from a single contract. |
| Next | External callbacks | Model request, durable wait, progress, authenticated completion, cancellation and expiry. Duplicate callbacks cannot complete another visit. |
| Later | Distribution | Curate reusable components by owner, dependency, provenance and deprecation status. Require explicit upgrade and migration tests. |

### 7. People and durable waits

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Durable questions | Display subject, requested decision, eligible actor and deadline. A browser close or worker restart does not lose an answer. |
| Core | Typed answers | Validate required fields and reasons. Separate approve, reject, request changes, cancel, expire and error. |
| Core | Decision authority | Bind approval to an immutable subject version. Enforce eligibility, independent votes, quorum and self-review restrictions outside the graph. |
| Core | Deadlines | Race a reply against a durable timer. Explain the winner and retain the disposition of a late answer. |
| Next | Work queues | Filter by owner, waiting party, age and due time. Support claim, delegate, remind and escalate with an audit trail. |
| Next | Communication | Connect questions to a conversation, notification or callback. Reopen the exact waiting visit from the reply and report the final disposition. |

### 8. Resilience and recovery

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Failure taxonomy | Separate worker or transport failure, timeouts, validation, policy denial, domain rejection and uncertain external completion. Only eligible classes retry. |
| Core | Retry budgets | Show infrastructure attempts, action-level backoff and author-visible repair loops separately. Cap combined attempts, elapsed time and cost. |
| Core | Idempotent effects | Reuse a stable effect key across retries. After a lost response, reconcile against the external system before issuing another write. |
| Core | Recovery scope | Identify retained results, repeated effects, selected definition, resulting run identity and permission requirements before recovery. |
| Next | Load protection | Apply rate limits, timeouts, circuit breaking, backpressure and per-connector isolation. Surface the responsible limit and next attempt. |
| Next | Compensation | Capture completed effects and their inverses. Handle partial compensation and irreversible actions with explicit operator escalation. |

### 9. Simulation and verification

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Layered validation | Combine structural checks, type and expression checking, script validation and policy tests. Label uncertainty and unsupported constructs. |
| Core | Reusable fixtures | Capture sanitized triggers and outputs, pin them by revision and schema, edit copies and flag stale dependencies. Live execution excludes fixture overrides. |
| Core | Controlled simulation | Step, pause, run to selection, advance time and fork at an event or outcome. Show where simulated effects differ from a worker. |
| Core | Fault injection | Exercise duplicates, delivery reorder, outdated SHA, worker loss, timeout, blocked approval, failed sibling and a successful write with a lost response. |
| Core | Counterexamples | Turn a failed invariant into a navigable path and a saved CLI regression with input, event schedule, choices and bounds. |
| Next | Compatibility checks | Replay recorded Temporal histories against worker changes. Compare evaluator transitions with an independent model and state coverage limits in the report. |

### 10. Runtime visibility

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Execution index | Search by workflow, revision, business key, commit, delivery, status, duration, waiting party and time range. |
| Core | Linked traces | Connect delivery, owner, run, child, node visit, activity attempt, artifact and external receipt. A repeated node has more than one selectable visit. |
| Core | Decision evidence | Record evaluated guards, binding sources, branch eligibility, winner and skip reasons. Distinguish evidence missing from a negative verdict. |
| Core | Live updates | Stream progress with ordering, reconnect and catch-up. Snapshot again after a gap. Multiple tabs cannot starve ordinary API requests. |
| Next | Operations metrics | Separate queue delay, active time, human wait, retry delay and provider cost. Report throughput, failures and aged waits by revision. |
| Next | Incident management | Assign, annotate, link, acknowledge and resolve incidents. Verify recovery outcomes and preserve the original failure. |

### 11. Change control and governance

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Revision lifecycle | Separate draft, validated revision, active trigger binding and running instance. A new publish cannot silently migrate an open pull. |
| Core | Environment isolation | Make fixture, sandbox and live resources distinct. Require explicit grants for paid or irreversible effects and recheck at execution time. |
| Core | External policy | Cedar evaluates actor, effect, resource and current facts at the protected action. Deleting a visual review step cannot grant merge authority. |
| Core | Sensitive data | Use connection references, redact before persistence or streaming, audit access and expire retained traces and artifacts deliberately. |
| Next | Collaboration and release | Provide autosave, conflict detection, review comments, semantic diff, approval, promotion and rollback. Treat trigger and permission changes as consequential. |
| Later | Long-lived upgrades | Explicitly migrate state, partition active versions, test compatibility and support draining old workers. Document behavior across continued runs. |

### 12. Agent workflows and the factory

| Priority | Capability | What good looks like |
|---|---|---|
| Core | Agent execution contract | Bind provider, model, prompt revision, worktree, sandbox, tools, output schema, spend and turn limits. Reject malformed verdicts visibly. |
| Core | Host attribution | Relate an ACP session and harness to a patch, vote or comment. Keep an agent verdict, GitHub review and authorization to merge distinct. |
| Core | Independent review | Show advisory and counting seats. Refresh the subject before tallying. A builder cannot supply its own independent vote. |
| Core | Delivery evidence | Tie issue, base, patch digest, reviewed commit, target ref, CI receipt and final merge result together. Reconcile an external change before retrying. |
| Next | Live steering | Stream redacted progress and tool approvals. Route steering, cancel and resume to one session, record acknowledgments and reject late instructions. |
| Next | Evaluation | Compare model, prompt and tool revisions on a fixed fixture set. Report invalid responses, quality, latency, token cost and repeated effects. |

## A vocabulary for recovery

Vendor labels overlap. [Kestra replay](https://kestra.io/docs/how-to-guides/replay) can produce another execution on a chosen revision. [AWS redrive](https://docs.aws.amazon.com/step-functions/latest/dg/redrive-executions.html) reuses the execution ARN and definition for eligible runs. In this project [Temporal history replay](verification.md#temporal-history-replay) checks compatibility. One generic **Replay** button would conceal material differences.

| Suggested command | Source and result | Can it cause live effects? |
|---|---|---|
| Inspect history | Read immutable events from the original execution. | No |
| Fork simulation | Copy a scenario and change a choice or fixture. Preserve original evidence. | No |
| Check worker compatibility | Replay recorded history against worker code in the verification harness. | No live activity dispatch |
| Retry failed work | Continue eligible work under an explicit recovery contract. Show retained steps, new attempts and identifiers. | Yes |
| Start a new run | Choose a revision and sanitized input. Create a distinct linked execution. | Yes |
| Reset execution | If ever exposed, specify the history point, new run and treatment of later events and completed effects. | Yes, require operator review |

## How to validate the shortlist

Run the [Studio exercises](workflow-builders/ux.md#five-observed-tasks) with an author and an operator. Record wrong predictions, time to explain a skip and any attempt to repeat a live effect. Prioritize the first misunderstanding over adding more palette entries. Defer component marketplaces, infinite styling options and automatic migration of running graphs until real workflows demand them.
