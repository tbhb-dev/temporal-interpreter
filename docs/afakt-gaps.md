# What afakt's workflows need from the interpreter

Design review of afakt's planned workflows at `8eefaaed0a`, 2026-12-30, against [v1](interpreter.md), [Proposal 01](types-and-dataflow.md), [Proposal 02](asynchronous-events.md) and [the pull review](afakt-pull.md). The designs are drafts. The original gap list and build order predate v2. See [what changed in v2](#what-changed-in-v2) for the follow-up.

afakt has 17 planned workflows. By and large, they're going to run on this interpreter. Five of them are system workflows and stay outside:

- The [agent dispatcher][dispatcher] and the [workload workflow][workload] start the agents and machines that graphs ask for.
- [Read][read], [write][write] and [compare][compare] keep afakt and the forge in step. They use no agent and wait for no person, and a broken graph there would cut afakt off from the forge.

This page covers the other 12.

## The short answer

- **None of the 12 runs on v1.** The same two things are missing first: a node that calls a registered activity, and a wait that ends with a wake or a timer and then reads the records again.
- **Fork and join can wait.** No design asks for them. Work side by side runs in other workflows, and the parent reads from the records how it went. What's needed is "start whatever is missing", for a list whose length is only known at run time.
- **Suggestion: bound one pass, and not the whole run.** A pass reads the records, makes the move that fits, and ends in a wait. The host repeats it. [Details below](#suggestion-one-pass-for-each-wake).
- **Best first workflow: [question][question].** It needs no agent node, no child and no direct call to a forge. [Review][review] comes second, because seven others start it. [Pull][pull] stays the hard test for the design, but it can't really run before review and build do.

## What changed in v2

Checked 2026-12-31 against [the spike at `cdddff0`](https://github.com/tbhb-dev/temporal-interpreter/tree/cdddff0b81e5fff3223fe7bf6b8e57ba12300cab). The examples exercise parts of the drafts. The last column is a design proposal.

| Gap | What runs today | Where I'd put the remaining work |
| --- | --- | --- |
| Activity | [Registered contracts](../internal/ir/compile.go) supply types, timeout and delivery attempts. A [failure edge](../internal/ir/state.go) can route the input after the last failure. It has no output or typed error payload. | Keep success and failure routing in the core. Return a refusal or an uncertain outcome as an ordinary typed value. Move the [hard-coded heartbeat choices](../internal/runtime/v2.go) into operation contracts. |
| Wait, entry, no end | [Question](../examples/question.json) and [Review](../examples/review.json) have a fixed entry that reads the record. A wake or absolute deadline ends the wait. The host starts a fresh bounded pass and can [roll over between passes](durability.md#rollover). Multiple wakes can coalesce. | Keep suspend and resume semantics in the core. The host owns history rollover. The graph orders the guards. The record owns the deadline and business counters. |
| Answer | [Question](../internal/question/question_test.go) handles reminders, rejection of invalid replies and replacement. The separate `approval` node ends the run on decline. | Compose a question from operations, wait and typed routes. A decline can then lead to a fix. |
| Interrupt | [Review](../internal/review/review_test.go) can retain an outdated verdict without counting it. A wake doesn't preempt a running activity. [Terminal interrupts](../internal/ir/interrupt.go) exclude graphs with registered activities. | Define where cancellation takes effect and what can still be observed in the core. Decide pause, drop and late-result policy per workflow. |
| Child, list, agent | [Foreach](../internal/runtime/scope.go) joins its children and [excludes activities from its body](../internal/ir/scope.go). [Pull](../internal/runtime/pull.go) carries a reservation across rollover. [Review](../examples/review.json) waits inside Judge. None demonstrates a replacement parent finding live work by record ID. | Try idempotent start, inspect and request-stop operations keyed by record ID. Compose “start what's missing” by claiming one ready item at a time. Record each ID before waiting and observe actual termination separately. |
| Finish, permit | The [host](../internal/runtime/v2.go) tries to record cancellation. That alone cannot guarantee that a grant ends or a queued merge is removed. | Recheck the permit inside every effect attempt. Persist cleanup obligations so another pass can finish them. Test who owns cleanup if the parent disappears. |

### Two tests for independent work

These are proposed fault injections against the drafts. Try both with registered operations, durable records and a wait. Compare the external effects and the evidence for completion across replay and parent replacement.

**1. Withdraw a release while a publication is writing.** Create the [publication record][publication] first. Lose the start acknowledgement, replace Release and redeliver the wake. The running Publication survives. Starting by `publication/<record ID>` must find it and wake it. Count concurrent executions per record, since a later run with the same ID is valid.

Commit the [withdrawal][channels] during a write. The release record immediately says `withdrawn`. Release enters `withdrawing` and cancels its agent and review. Publication continues. Every new [permit][conditions] to publish must fail. Let the in-flight write arrive, lose its reply and require a destination read. Publication must [take the release out][publication-attempts]. Before Release finishes, check each destination for a publication record of `withdrawn` or `skipped`, or an operator decision to leave it there. All required defect items must also exist.

In a second run, use a destination that already has the release and no active Publication. [Crash after withdrawal][release-faults] before the first start. The scan of unsettled releases must restart Release, which starts the missing Publication.

**2. Drop a release while its build is running.** Choose a release that no destination could have. Drop it and request cancellation of the [build keyed by release ID and try number][release-activities]. Delay confirmation from the build system. The [release workflow][release] must stay open until the build has stopped, even if the cancellation request was accepted. This build is an external job, so the test also exercises cleanup outside Temporal's child lifecycle.

**Open questions for the draft owners**

- If Release fails after the drop and before confirmation, who resumes cleanup? The [settlement rule][release-settlement] always counts `dropped` as settled, so the scan of unsettled releases would miss it.
- If `MayWrite` returns yes, the worker pauses, withdrawal commits and only then the worker sends the request, was that write already under way? A read immediately before a call leaves this interval open. Test permit time and dispatch time separately.

## Which workflow needs what

● means that the design needs it, and ○ that it needs a part of it or leaves it open.

| Workflow | Moves | Activity | Wait | Entry | No end | Interrupt | Child | List | Agent | Answer | Finish | Permit |
| --- | ---: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: | :-: |
| [Question][question] | 11 | ● | ● | ● | ● | ○ | | | | ● | | |
| [Review][review] | 12 | ● | ● | ● | ○ | ● | | | ● | ● | ● | |
| [Build][build] | 13 | ● | ○ | | ○ | ○ | | | ● | | ● | |
| [Pull][pull] | 25 | ● | ● | ● | ● | ● | ● | ○ | | ● | ● | |
| [Goal][goal] | 14 | ● | ● | ● | ● | ● | ● | ○ | ● | ● | ● | |
| [Work item][item] | 27 | ● | ● | ● | ● | ● | ● | ● | ● | ● | ● | |
| [Change][change] | 22 | ● | ● | ● | ● | ● | ● | ○ | ● | ● | ● | |
| [Attempt][attempt] | 13 | ● | ● | ● | ○ | ● | | ○ | ● | ● | ● | ● |
| [Release][release] | 22 | ● | ● | ● | ● | ● | ● | ● | ● | ● | ● | |
| [Publication][publication] | 24 | ● | ● | ● | ● | ● | | | | ● | ● | ● |
| [Incident][incident] | 26 | ● | ● | ● | ● | ● | ● | ● | ● | ● | ● | ● |
| [Problem][problem] | 38 | ● | ● | ● | ● | ● | ● | ○ | ● | ● | ● | |

"Moves" counts the rows of the move table. Goal also uses some rows of the work item, which aren't in its number.

## The gaps

### Activity: call a registered activity, and route its failure

Every move begins with an [activity that reads the records][rules], and most of them end with one that writes. v1 has no node for that.

- **Limits belong to the kind of step.** A database call gets 10 seconds for one try, a forge call 30 seconds, and a push 5 minutes with a heartbeat. An agent runs as long as its launch may, and not 5 minutes.
- **The last failed try needs a route.** "The destination doesn't answer" and "the result is `unknown`" are ordinary moves, for example in [publication][publication] and [attempt][attempt-activities]. Proposal 01 says that failed attempts never publish an output, so such a failure has nowhere to go.
- **"No" is a result, not a failure.** `StartAttempt` checks and writes in one transaction, and it may refuse. That leads to another move.
- **A failed read is never an empty answer.** Without an answer, no move happens.

### Wait: end with a wake or a timer, then look again

[`wake`][rules] is the only signal, and it doesn't say what changed. Only build doesn't listen to it.

- **Most time limits don't end a wait.** They tell somebody, and the wait goes on. A question stays open until somebody answers or nobody needs it any more.
- **Some limits do lead to a move.** After a day without a person's verdict, for example, an agent gets the review.
- **The clock often starts before the wait does.** The time of an attempt's step begins with its first permit, and covers all tries and the check.

### Entry: begin in the state that the records show

A new run can't begin at one fixed node. It has to find work that's already under way, and must not start it twice. [Attempt][attempt-faults] has the clearest rule for this: an ordered table in which the first row that fits counts.

### No end: loops that no visit limit fits

- A pull or an incident can live for weeks or longer. Publication [has no last try][publication-attempts] when it withdraws a release. With a try every five minutes and three transitions for each, v1's 1000 transitions last a little over a day.
- The limits that do exist are different ones, such as three failures in a row. An answer from a person starts that count again, and it goes on across runs and agents. It comes from the database, so the engine doesn't need counters for it.

### Interrupt: moves from any state

[The pull review](afakt-pull.md) already separates a late reply from evidence that still counts. The other designs add more kinds:

| What happens | What the workflow does with running work | Example |
| --- | --- | --- |
| The subject has a new version | Lets the agent finish, stores the verdict, and doesn't count it | [Review][review] |
| The item's text changed | Has the item reviewed again. Builds that run can finish | [Work item][item] |
| Somebody edits a change during its attempt | Nothing. An attempt's steps never change | [Change][change] |
| Somebody stops an attempt | Finishes most steps under way, looks once more, starts no other try, and works out the end from what has happened. It doesn't go back | [Attempt][attempt-stop] |
| Somebody drops the record | Cancels the work, and waits until it has really stopped | [Work item][item] |
| A pause | Starts nothing new. What runs can finish, and its result counts after the pause | [Most of them][rules] |

**Pauses can't be one switch in the host.** A question ignores them, an attempt goes on so that it doesn't stop in the middle, and a release can still be withdrawn. Each workflow needs a say in this.

### Child: start, find again, and cancel by ID

The parent starts a child under the ID of its record, so a second one can't begin. Children go on if the parent fails. The next run of the parent finds them by that ID, and cancels them by it too. While it waits for a child, the parent still reacts to a wake. A change, for example, has to notice [an attempt whose workflow is gone][change-rules]. A node that only waits for its child can't do that.

### List: start whatever is missing

- [Work item][plans] starts each build once the pulls before it have merged. That's an order between list entries, not a fork.
- [Release][channels] starts a publication for each destination of each channel that's ready. They go on while the release itself is back at its notes.
- [Incident][incident-steps] has each containment reviewed while its other steps go on.

None of them waits for all branches at the point where it started them.

### Agent: three steps instead of one node

The designs use [create, record, wait][agents]. The agent's ID has to be in the record before the wait begins, because another workflow may need the same agent later. In afakt's first build, an agent has one launch, so `Send` to the same agent can come later. Cancelling means asking the agent to stop, and then waiting until it has.

### Answer: more than yes and no

- **A no has a next move.** It leads back to the plan, closes one channel, or starts a fix with the person's words.
- Answers can be a choice of two or three, free text, or "done" for something that a person did.
- afakt [checks an answer][question]. If it isn't enough, the question stays open and says what's missing.
- A newer answer replaces an older one, even after the question is over.
- A workflow can have several questions open, such as one for each channel of a release.

### Finish: something that has to happen before the end

Examples are a write that's under way, a pull that has to leave the merge queue, and a grant that has to end. Some of these try until they work, also after a cancellation.

### Permit: ask again before each try

[Publication][conditions], attempt and incident check right before each try whether the effect is still allowed. A stop between two tries then counts. **A policy node in front can't replace that,** because Temporal repeats only the activity. If the activity asks by itself, as in publication, the interpreter needs nothing new.

## Suggestion: one pass for each wake

This takes the record-driven experiment from [the pull review](afakt-pull.md) one step further, and was untested when this page was written. [Question and Review in v2](v2.md#question) now work this way.

1. The host waits for a wake, a timer, or the end of something it started.
2. It runs the graph once. The first node reads the records. The guards find the move that fits, and its activities run.
3. The graph ends with "wait, at the latest until this time" or with "over". It also names the state, so that a screen can show it.
4. A wake during a pass leads to one more pass.

Agents, children and long outside jobs aren't nodes that a pass waits in. The pass starts them and writes their ID into the record. Their end is another wake.

| Gap | What happens to it |
| --- | --- |
| No end | Each pass has a limit, so the cycle check and the budget stay as they are. Only the host repeats without one |
| Entry | Each pass begins with the records, so a new run is nothing special |
| Interrupt | Those moves are the first guards of the pass |
| Late replies | A reply never moves the graph. An activity stores it with its version, and the next pass sees whether it counts |
| Long history | The host can start over between two passes |

**What it costs:**

- More reads, because each pass begins with one.
- The order of the guards now decides between moves that fit at the same time. Most of the designs don't say which one comes first.
- The canvas shows how one pass decides, and not a path from the start to the end. The states and moves of the last passes need a view of their own.
- It doesn't suit everything. Build is a path with a short loop and ignores wakes, so one ordinary graph fits it better.

**What would show that it's wrong:** a move that depends on something that no record has, or so many wakes that the reads become a load.

## An order to build in

The order follows what each step makes possible. It looks only at the interpreter. Whether afakt has the records and services for a workflow by then is a separate question.

| Step | What's new | What can run then |
| --- | --- | --- |
| 1 | Records, unions, lists and optionals from Proposal 01. A node for registered activities, with limits for each and a route for the last failure | Nothing yet |
| 2 | The host loop with wake, timer, and entry from the records. Answers with a route for each | **Question** |
| 3 | Agents as create, record and wait. Cancel, and wait until it has stopped | **Review** and build |
| 4 | Children by record ID: start, find again, cancel, and hear of the end | **Pull,** change and goal |
| 5 | Start whatever is missing in a list | **Work item,** release and problem |
| 6 | A stop that lets a step finish. Moves over a list of steps, also backwards | Attempt, publication and incident |

- **Publication** needs little that's new after step 2. It comes late because its mistakes reach the public, and because only a release starts it.
- **Change** can prepare and get its review in step 4, but it can't alter anything before attempt runs. The same goes for release and publication.
- **Question first has a weak side.** It doesn't test agents or most interrupts. That's why review comes right after it.

## What the engine doesn't have to do

afakt's database and services already have these jobs in the designs:

- Locks, queues, turns and priorities. The workflow only needs the answer "not yet" as a result.
- Counts of failures, refusals and tries.
- Large texts. Prompts and results are references, and never in the history.
- Whether an old verdict still counts.

## Where the proposals and the designs disagree

[The pull review](afakt-pull.md) has those about pull. These are the others:

| The spike says | afakt's designs say | A way out |
| --- | --- | --- |
| A rejection ends the run (v1, and the worked graph of Proposal 01) | A no is a result with a next move | Give the approval node a route for each answer |
| Never query PostgreSQL for the latest row (Proposal 01) | Each move reads the records first | Keep the rule for output slots during a replay. What an activity has read is in the history, so a replay gets the same answer |
| Reject a duplicate answer (Proposal 02) | A newer answer replaces the older one | Reject the same delivery twice, but not a second answer |
| A late completion belongs to the old trace (Proposal 02) | An attempt and a publication store the result of a step that a stop overtook, and it counts | Let the record's version decide, and not the generation alone |
| Changed intent can retire the graph during any step (Proposal 02) | Builds that run can finish, and an attempt doesn't change at all | Let the workflow say what a change means for it |

Two things are missing from the types:

- **Times and lengths of time.** Many moves compare them.
- **One entry of a list.** An attempt needs step N, and later goes backwards. A reference in Proposal 01 selects by name only, so this takes a script.

## Still open in afakt's designs

A compiler would stop at the first six. They're for afakt to settle, not for the interpreter.

1. **Work item:** no move says what happens when a build ends as `Failed`, `Cancelled` or `Outdated`. The build page answers it for the first two.
2. **Work item:** after somebody closes a pull, the operator can choose another build, another plan, or an end. The only move for the answer leads back to the state before.
3. **Work item:** the pages don't say what happens to the other builds when one ends as `TooBig`.
4. **Pull:** a review ends as `Outdated` when the item changes, but no move leaves `Reviewing` for that while the head stays the same.
5. **Release:** a new run has no way back into `asking`.
6. **Incident:** when the operator merges two incidents, one page cancels the reviews of the later one, and another moves its open reviews to the earlier one.
7. **Release and history:** a workflow starts over with an empty history only while it has no child. A release can wait for its publications for days. Reading their end from the records would solve that.

## How this list came about

Six agents read the 17 designs with the same 17 questions, and checked their quotes against the cited lines with a script. I then checked the claims that this page depends on most in the sources. The marks in the table are a judgment from reading, and the ones with ○ most of all.

The state diagrams, and most pages outside the `workflows` folders, weren't part of it.

[rules]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/common-rules.md
[agents]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/agents.md
[question]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/question/index.md
[review]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/review/index.md
[build]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/build/index.md
[pull]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/pull/index.md
[goal]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/goal/index.md
[item]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/work-item/index.md
[plans]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/work-management/workflows/work-item/plans.md
[change]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/change-management/workflows/change/index.md
[change-rules]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/change-management/workflows/common-rules.md
[attempt]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/change-management/workflows/attempt/index.md
[attempt-activities]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/change-management/workflows/attempt/activities.md
[attempt-faults]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/change-management/workflows/attempt/faults.md
[attempt-stop]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/change-management/workflows/attempt/going-back.md
[release]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/release-management/workflows/release/index.md
[release-settlement]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/release-management/workflows/index.md#settled-releases
[release-activities]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/release-management/workflows/release/activities.md#L27-L28
[release-faults]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/release-management/workflows/release/faults.md#L40
[channels]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/release-management/workflows/release/channels.md
[publication]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/release-management/workflows/publication/index.md
[publication-attempts]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/release-management/workflows/publication/attempts.md
[conditions]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/release-management/workflows/publication/conditions.md
[incident]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/incident-management/workflows/incident/index.md
[incident-steps]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/incident-management/workflows/incident/steps.md
[problem]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/problem-management/workflows/problem/index.md
[read]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/project-management/workflows/read/index.md
[write]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/project-management/workflows/write/index.md
[compare]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/project-management/workflows/compare/index.md
[dispatcher]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/agents/workflows/agent-dispatcher/index.md
[workload]: https://github.com/tbhb-dev/afakt/blob/8eefaaed0a6d0384fab2a9578a6e6a67f7dc9175/docs/src/content/docs/knowledge/engineering/architecture/workloads/workflows/workload/index.md
