# Workflow builders in Chrome

[Field study](../workflow-builders.md) · [Capabilities](../workflow-builders.md#capability-inventory) · [Studio UX checklist](ux.md)

**How to read this tour.** I captured these examples on 30 December 2026 in Google Chrome using an isolated headless profile. The first image is a live interaction with the public bpmn.io modeler. The other 15 captures show the illustrated portions of official documentation as rendered in Chrome. They include the publishers' highlights and example data. Each source is linked alongside its image. Select a picture to inspect it at full size. Product imagery belongs to the respective publishers.

## Can I see the process think?

[![bpmn.io ATM simulation with a purple token leaving the interaction gateway and a log of the preceding steps on the right](simulation.png)](simulation.png)

**[bpmn.io token simulation](https://bpmn-io.github.io/bpmn-js-token-simulation/modeler.html)** · I selected Prepare Cash, switched to simulation, opened the log and triggered the sample ATM transaction. At capture time the purple token is entering the withdrawal path. Prepare Cash still has its blue selection outline. The log shows the gateway just reached. Those are three independent things an editor has to represent.

**Borrow for Studio** · Keep selection stable while execution advances. Offer an explicit **Follow** toggle and make each log row jump to one visit. Show the split inside Cash Withdrawal even when the author is focused on the larger process. [Camunda describes the limits of token simulation](https://docs.camunda.io/docs/components/hub/workspace/modeler/validation/token-simulation/). Our simulator should similarly tell authors when a child result is a fixture.

## Which paths run?

| [Zapier Classic · rule groups](https://help.zapier.com/hc/en-us/articles/8496288555917-Add-branching-logic-to-Classic-Zaps-with-Paths) | [Windmill · branch inspector](https://www.windmill.dev/docs/flows/flow_branches) |
|---|---|
| [![Zapier rule editor with Add AND and Add OR rule group buttons below the current rule](conditions.png)](conditions.png) | [![Windmill branch parent selected beside one branch settings panel with default, predicate and previous result](branch.png)](branch.png) |
| The two insertion controls specify the scope of the next rule. Authors can distinguish adding a clause from adding an alternative. | The selected parent owns the branch configuration. The editor keeps sibling paths visible while the author changes a predicate. |

[![Zapier illustration with orange arrows descending each parallel-looking column in sequence](order.png)](order.png)

**[Zapier Classic order](https://help.zapier.com/hc/en-us/articles/8496288555917-Add-branching-logic-to-Classic-Zaps-with-Paths)** · The orange arrows are the publisher's explanation of execution order. A slow earlier path holds up the next one. [Make](https://help.make.com/router) likewise processes routes sequentially and can arrange them according to an explicit order. [Windmill](https://www.windmill.dev/docs/flows/flow_branches) also supports parallel branches with a concurrency limit.

**Borrow for Studio** · Put a sentence on the fork, for example **Run all matches concurrently · wait for all selected**. Keep a separate row for every predicate, show exactly where a fallback belongs and show the chosen outputs on the join. A race could instead say **First success wins · cancel remaining · skip if empty**. Dragging a card across another must have no scheduling effect.

## How do I change a running design?

| [AWS Step Functions · proposed drop](https://docs.aws.amazon.com/step-functions/latest/dg/workflow-studio-create.html) | [Workato · insert a construct](https://docs.workato.com/en/recipes/editor) |
|---|---|
| [![A Lambda task being dragged above a Choice with the insertion line highlighted](drop.png)](drop.png) | [![Workato insertion strip offering an action, function, condition, loops, stop and error handling](insert.png)](insert.png) |
| A visible insertion point predicts which connection will change. | A small menu at the insertion site makes loops and error handling discoverable without a permanent large toolbox. |

[![Node-RED before and after dropping a function between a timestamp and a debug node](splice.png)](splice.png)

**[Node-RED · splice a wire](https://nodered.org/docs/user-guide/editor/workspace/wires)** · The dashed connection previews the target. The second panel shows the two resulting wires. Studio should preview both type checks and show where the old condition will live. For a conditional wire, default to keeping its guard at the source. Offer the same operation by selecting the wire and pressing **Insert**.

| [Kestra · code and topology](https://kestra.io/docs/ui/flows) | [Activepieces · publication history](https://www.activepieces.com/docs/flows/versioning) |
|---|---|
| [![Kestra editor with YAML and a three-node topology side by side](source.png)](source.png) | [![Activepieces editor with unpublished changes, Publish action and version history beside the canvas](versions.png)](versions.png) |
| A source-oriented author can keep the graph visible. | Draft state and the publication action are visible next to version history. |

**Borrow for Studio** · Follow the same node between CodeMirror, React Flow and validation errors. If JSON is temporarily invalid, label the canvas with its last valid revision and block destructive synchronization. Show which revision handles new events and which one an existing pull still runs.

## Where did this value come from?

| [Activepieces · choosing a value](https://www.activepieces.com/docs/flows/passing-data) | [Dify · inspecting a value](https://docs.dify.ai/en/cloud/use-dify/debug/variable-inspect) |
|---|---|
| [![Activepieces step settings with a picker expanded over previous steps and their sample fields](bind.png)](bind.png) | [![Dify variable inspector below a graph with the selected step output visible at the right](inspect.png)](inspect.png) |
| The picker places example data beside the destination field, with an expandable producer. | A persistent inspector gives output data its own space. Editing a variable leaves the producing node's last run intact. |

**Borrow for Studio** · A binding should answer “which visit of which node, what type, what sample, which revision?” Show the original and overridden values together, flag stale dependents and reset a single override. [n8n's pinning model](https://docs.n8n.io/build/work-with-data/pin-and-mock-data) is useful here. An editor fixture should be impossible to include in a live request by accident.

## Who can answer and what happens next?

| [Windmill · configuring a wait](https://www.windmill.dev/docs/flows/flow_approval) | [Windmill · responding to it](https://www.windmill.dev/docs/flows/flow_approval) |
|---|---|
| [![Windmill settings for required approvals, timeout and continuation after disapproval or timeout](wait.png)](wait.png) | [![Expense approval request with amount, explanatory note, reject and approve actions](approval.png)](approval.png) |
| The author defines the number of replies and the timeout behavior. | The respondent needs a compact decision surface with enough context to choose. |

**Borrow for Studio** · Give the operator a focused Question view linked to the graph. Show the diff, exact commit, evidence, eligible voters, deadline and consequence. If the head advances with the form open, mark the request superseded and reject the stale submission on the server.

## What happened in production?

| [AWS Step Functions · iteration timeline](https://docs.aws.amazon.com/step-functions/latest/dg/concepts-view-execution-details.html) | [Camunda Operate · incident context](https://docs.camunda.io/docs/components/operate/userguide/resolve-incidents-update-variables/) |
|---|---|
| [![Expandable Map iterations with successes and failures, durations, start offsets and horizontal timing bars](timeline.png)](timeline.png) | [![Incident on a process diagram with selected scope, failed activity and variables underneath](incident.png)](incident.png) |
| The task definition occurs once on the canvas. The table gives each item a row and a start time. | Selecting the failed activity provides the location and the relevant variables together. |

**Borrow for Studio** · Make the canvas, visit table and timeline share one selection. Above the run, link to a delivery record. [Azure Logic Apps trigger history](https://learn.microsoft.com/en-us/azure/logic-apps/view-workflow-status-run-history) suggests the inverse navigation too. Start at a GitHub delivery and explain why there is no run, or open the run that received it.

[![Kestra replay confirmation indicating a new execution with original, latest or specific revision choices](restart.png)](restart.png)

**[Kestra · replay confirmation](https://kestra.io/docs/how-to-guides/replay)** · The dialog identifies that a new execution will be created and presents a revision choice. Before retrying a factory step, add the selected SHA, effects already committed, operations that may repeat and independent authorization requirements. Compare the [recovery vocabulary](../workflow-builders.md#a-vocabulary-for-recovery) before naming the action.
