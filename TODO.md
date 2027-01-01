# Interpreter work list

## Next experiments

The [Temporal roadmap](docs/temporal-roadmap.md) links each experiment to its source, current implementation and acceptance test. The order favors interpreter compatibility and safe recovery before more live work.

### Authoring

- [x] [Locate a workflow diagnostic inside a guard string](authoring/locations/README.md#underlining-score-inside-a-workflow-guard) across literal, escaped and split spellings.
- [x] [Trace an expanded route to its authoring source](authoring/locations/README.md) and test partial parses, imports, defaults, generated steps, Unicode and stale revisions.
- [x] [Check navigation while editing a deadline](authoring/locations/README.md#can-i-still-jump-to-the-expiry-target) with inline and multiline waits.
- [x] [Distinguish an omitted HCL deadline from explicit null](authoring/locations/README.md#does-an-unmapped-deadline-need-an-insertion) when applying a source edit.
- [x] [Clear the short deadline in all six fixtures](authoring/README.md#clearing-the-short-deadline) and compare expansion with workflow checks.
- [x] [Compare two fixes sharing a CUE literal](authoring/locations/README.md#two-suggested-fixes-at-the-same-location) and add a third generated wait.
- [x] [Apply corrections at each CUE contributor](authoring/locations/README.md#can-the-editor-fix-just-the-primary-location) and compare fixed and default imports producing identical trees.
- [x] [Move the Pkl and Dhall waits into local imports](authoring/locations/README.md#which-policy-did-the-go-binding-read) and vary the working directory and evaluator lifetime.
- [x] [Edit and create a Jsonnet import](authoring/locations/README.md#jsonnet-also-remembers-a-missing-file) and vary the VM and FileImporter independently.
- [x] [Rename retry to _retry](authoring/locations/README.md#a-wait-disappears-after-a-rename) and check both the exported tree and the route lookup.
- [x] [Try keyword wait names](authoring/locations/README.md#a-wait-name-that-fails-only-inside-a-template) in six sources, direct references and CEL templates.
- [x] [Locate an interpolation beside a literal copy](authoring/locations/README.md#same-compiler-diagnostic-three-different-edits) with Unicode and an escaped keyword.
- [x] [Reuse a renamed producer’s ID](docs/studio.md#when-a-renamed-wait-still-typechecks) and check the picker, source step and output of two v2 selects.
- [x] [Replay captured waits after edits](docs/studio.md#what-survives-a-captured-wait) and compare node order, producer step and arrival time.
- [x] [Replay a captured panel ballot](docs/studio.md#captured-ballots-and-version-changes) across an input edit and a version change during tally.
- [x] [Capture panel events through the run API](docs/studio.md#capture-from-the-run-api) and submit them to verification before and after a restart.
- [x] [Compare two waits in JSON, CUE and Jsonnet](authoring/README.md) with identical expansion and workflow checks.
- [x] [Contrast workflow-specific HCL blocks and source ranges](authoring/README.md#what-workflow-specific-blocks-buy) with the same control.
- [x] [Run Pkl and Dhall against the same waits](authoring/README.md#two-external-evaluators) and check exported diagnostics.
- [x] [Vary an ambient deadline in six source formats](authoring/README.md#can-the-environment-change-a-deadline) and check restricted evaluation of the external fixtures.
- [x] [Check exact numeric tokens across six exporters](authoring/README.md#when-a-tree-comparison-hides-a-changed-integer) and preserve the original floating-point comparison as a control.
- [x] [Check minute limits before conversion](authoring/README.md#validate-minutes-before-converting-to-seconds) against actual select compilation and source diagnostics.
- [x] [Change the imported CUE default](authoring/locations/README.md#which-deadline-does-the-bound-constrain) while both generated waits inherit or override it.
- [x] [Change one inherited route, then add another](authoring/README.md#change-one-inherited-route-then-add-another) and compare complete trees and static edit costs.
- [x] [Duplicate a wait with competing deadlines](authoring/README.md#two-declarations-of-the-same-wait) in both orders and repeat identical declarations.
- [x] [Compare the JSON control with v2 save](authoring/README.md#duplicate-names-at-the-v2-save-boundary) for repeated, escaped and differently capitalized names.
- [x] [Rename and remove the expiry event](authoring/README.md#who-defines-the-expiry-event) and separate errors in assignments from edits to declarations.
- [x] [Reverse a v2 select guard](docs/verification.md#both-ends-covered-with-both-events-reversed) and compare terminal counts with per-event expectations and the Temporal test clock.

### First

- [x] [Connect Studio authoring and execution evidence](docs/studio.md). Explain decisions, bind typed values, fork visits offline, trace GitHub deliveries and preview structural edits.
- [x] [Compare flat foreach with a bounded MapReduce tree](docs/experiments.md#score-tree) on identical inputs. Inspect failed leaves, partial recovery and cancellation across generations.
- [x] [Compare partition receipts with Temporal closure](docs/durability.md#whose-partition-result-does-studio-show) after losing final saves and restarting a failed leaf. [Compare cancellation and termination](docs/durability.md#two-closed-workflows-still-marked-running) in an attached tree.
- [x] [Compare child completions with result signals](docs/durability.md#child-result-delivery). Inject duplicate, missing and stale results. Measure peak open workflows and cancellation lag.
- [x] [Replay older parent and child Temporal histories](docs/verification.md#temporal-history-replay) in the Go suite used by CI. Include a deliberately incompatible workflow and a versioned fix.
- [x] [Change InvokeV2 arguments while preserving replayed decisions](docs/verification.md#same-routes-and-result-different-activity-inputs) and compare scheduled payloads.
- [x] [Detect a changed retry limit under the same operation key](docs/verification.md#same-operation-key-different-delivery-limits) and count attempts after a transient failure.
- [x] [Pair saved child histories with parent starts and results](docs/verification.md#a-parent-can-replay-with-a-different-child-definition) and compare replay with fresh execution.
- [x] [Compare a version marker with pinned worker deployments](docs/durability.md#live-upgrades) across a live upgrade while a Question is asleep.
- [x] [Recover committed v2 starts and single-reviewer turns](docs/durability.md#recovering-starts-and-review-turns) after host loss or uncertain replies.
- [x] [Recover interrupted panel and builder reservations](docs/durability.md#panel-and-builder-recovery) without launching another agent.
- [x] [Fail a panel reservation or the final answer save](docs/durability.md#when-saving-a-panel-vote-fails) and measure runner calls and majority tally.
- [x] [Retire a reserved panel seat](docs/durability.md#retire-a-reserved-panel-seat) around duplicate delivery, late approval and caller cancellation.
- [x] [Compare panel failure and retirement through Temporal](docs/durability.md#a-dirty-review-that-the-sweep-skips) with a lost vote save or a lost reply.
- [x] [Move retirement across the retry](docs/durability.md#move-retirement-across-the-retry-transaction) after the same failed approval save.
- [x] Cancel a pending start before or after Temporal accepts it and fence delayed submissions.
- [x] Recover a missing wake after a command commit and observe a timer firing during worker loss.
- [x] [Move patch and test bodies out of Temporal histories](docs/durability.md#rustfs-patch-evidence) with opt-in typed RustFS references. Measure history size and replay cost. Test corruption and retention across rollover.
- [x] [Measure object reads and retained copies](docs/durability.md#four-readers-and-a-shared-patch), compare SDK storage and define when shared evidence can be collected.
- [x] [Test a read-only cleanup report](docs/durability.md#read-only-evidence-report) with two chains sharing a digest, a late consumer and an orphaned upload.
- [x] [Race a late reference against a final cleanup check](docs/durability.md#a-late-reader-at-the-cleanup-boundary). Compare snapshots taken before and after writer exclusion without deleting objects.

### Offline simulators

- [x] [Enumerate identical merge observations with opposite approval outcomes](docs/afakt-pull.md#can-the-owner-reconstruct-eligibility-at-merge).
- [x] [Race a plan edit and withdrawal against a queued merge](docs/afakt-pull.md#when-the-plan-changes-under-a-queued-pull) with typed notifications and bare wakes.
- [x] [Replay GitHub faults](docs/simulators.md#what-the-pull-owner-did) with separate repository, read and delivery state. Shrink a stale-green trace and exercise the real pull owner.
- [x] [Drive all three harnesses](docs/simulators.md#what-the-clients-did) through headless and ACP text turns using scripted local model APIs.
- [x] [Interrupt responses after a real sandboxed MCP tool](docs/simulators.md#tool-experiment) in all three harnesses. Count actual executions and retries independently.
- [x] [Test early EOF and broken connections in ACP reviews](docs/simulators.md#review-experiment). Reproduce a plausible approval without a Gemini finish event and check a test-only completion receipt.
- [x] [Drive a simulated PR through a sandboxed repair](docs/simulators.md#simulated-repair-and-uncertain-publication). Lose the write acknowledgement and confirm one published change after reads catch up.
- [x] [Compare afakt's agy stream-json contract with provider completion](docs/simulators.md#what-afakts-workload-output-can-prove) using identical approval text with and without a finish event.
- [x] [Measure agy input truncation](docs/simulators.md#when-success-loses-the-end-of-the-prompt) with simllm. Compare byte counts and digests of the synthetic user text sent and received on the foreground call. Vary UTF-8 width and check input integrity independently of output completion.
- [x] [Bind a tool-written verdict](docs/simulators.md#which-call-wrote-the-verdict) to the exact decision call and numbered workload output. Reject evidence from a later summary or an earlier turn.
- [x] [Bind a simulated provider completion to a reserved review attempt and patch digest](docs/simulators.md#can-a-complete-response-certify-a-pending-vote). Reject unconfirmed ACP verdicts, background calls and mixed retries.

### Long-lived pulls

- [x] [Route typed CI and review events](docs/afakt-pull.md#routing-individual-pull-events) into a shared repair decision in Studio with stale and in-progress fixtures.
- [x] Bind the event source to NATS and a durable per-pull inbox. Race a job failure against a requested change, duplicate both deliveries and restart the owner. Require two reasons, one repair reservation and one budget charge.
- [x] Verify the public webhook round trip with [draft PR #2](https://github.com/tbhb-dev/temporal-interpreter-test/pull/2). Its failed job woke the same owner and prepared one fixture repair.
- [x] Run a [reviewed delivery](docs/afakt-pull.md#reviewed-delivery) from an operator grant. Preserve one commit across both reviews and surface a blocked write as a durable Question.
- [x] [Reconcile a simulated lost publication acknowledgment and check workflow identity, attempt and required jobs](docs/simulators.md#green-observations-after-a-lost-push). Test merge authority independently of graph edits.
- [x] [Test current job attempts, dismissed reviews, A → B → A and a job with no associated PR at delivery time](docs/simulators.md#when-a-delayed-failure-still-starts-a-repair).
- [x] [Compare bounded association rechecks with redelivery](docs/simulators.md#can-another-read-recover-the-right-work). Revalidate delayed job and review reasons before reserving a repair.
- [x] [Compare signed invalidations](docs/simulators.md#when-the-webhook-is-newer-than-the-read) with lagging reads, missed deliveries and independent run identities.
- [x] [Deliver an invalidation between dispatch and repair reservation](docs/simulators.md#can-a-retired-failure-still-reserve-work). Compare pending work and already committed work.
- [x] [Recheck surviving repair reasons](docs/simulators.md#which-reasons-survive-until-launch) after reservation and before a simulated launch. Include two reasons and a late invalidation.
- [x] [Replay recorded forge observations with immediate invalidation, delayed reads and a missed webhook](docs/afakt-pull.md#invalidate-first-and-share-the-read).
- [x] [Measure sustained invalidation and out-of-order read completion](docs/afakt-pull.md#a-busy-owner-and-two-outstanding-reads) with distinct jobs and exact replays.
- [x] [Force Continue-As-New](docs/durability.md#rollover) with pending commands, deadlines and a child. Verify generations, budgets and trace continuity across the run chain.
- [x] [Compare Temporal history suggestions and host pass limits](docs/durability.md#how-far-past-a-history-suggestion) with different amounts of work per pass.
- [x] [Count starts after a rollover suggestion inside foreach](docs/durability.md#a-suggestion-inside-one-fan-out) and measure repeated definition bytes.
- [x] [Compare full and reduced Scoped definitions](docs/durability.md#does-a-script-child-need-the-entire-parent) and remove a parent-only operation from the child registry.
- [x] [Replay a pinned script with its source unavailable](docs/durability.md#where-does-the-pinned-definition-live) and compare inline, worker and Activity delivery.
- [x] [Change review request during a publication retry](docs/fault-campaign.md#can-one-retry-publish-the-next-request) and compare receipt ownership under fresh and stale reads.
- [x] [Retire a review receipt before delayed delivery](docs/fault-campaign.md#how-long-must-the-destination-remember-a-review) and compare byte identity, field order and dismissal.
- [x] [Expire publisher and destination receipts independently](docs/fault-campaign.md#lose-the-publisher-receipt-and-destination-key-separately) and compare submission evidence with dismissal.
- [x] [Recover the publication ID from the submission event](docs/fault-campaign.md#restore-a-receipt-from-the-submission-event) around redispatch and compare caller results with durable evidence.
- [x] [Race two stale writers against receipt recovery](docs/fault-campaign.md#race-two-publishers-against-an-uncommitted-restore) with and without a surviving retry grant.
- [x] [Enumerate receipt recovery after two empty reads](docs/fault-campaign.md#every-restore-order-after-two-empty-reads) and compare returned conflicts with the final evidence.
- [x] [Persist distinct review conflict sets](docs/fault-campaign.md#which-conflict-should-an-operator-see) and compare overlapping pages with true duplicate writes.
- [x] [Acknowledge conflict notices around a third review](docs/fault-campaign.md#acknowledge-the-conflict-an-operator-saw) and replay the same command.
- [x] [Dispatch conflict notices across a commit gap](docs/fault-campaign.md#dispatch-notices-across-a-commit-gap) with two workers and a late retry.
- [x] [Replay acknowledgement around dismissal](docs/fault-campaign.md#same-review-ids-different-approval-state) with unchanged review IDs and out-of-order pages.
- [x] [Block acknowledgement while another writer commits](docs/fault-campaign.md#an-acknowledgement-blocked-behind-a-row-lock) and compare command IDs with observed review IDs after commit and rollback.
- [x] [Open a finding after a retry grant](docs/fault-campaign.md#a-new-finding-after-the-resend-grant) and compare a bound resend with receipt recovery alone.
- [x] [Race two writers for one resend](docs/fault-campaign.md#what-a-spent-retry-proves) and disconnect both POSTs independently before or after commit.
- [x] [Count generations across verdict rollback](docs/fault-campaign.md#one-recorded-launch-can-hide-two-model-calls) separately from stored launches and published reviews.
- [x] [Reverse two reviewer saves](docs/fault-campaign.md#two-generations-before-the-first-save), transfer the slot back to its first owner and isolate the publisher’s scripted decision.
- [x] [Combine two publishers, a frozen list and one lost reply](docs/fault-campaign.md#two-publishers-and-a-lost-reply-on-one-request) while varying generation and publication independently.
- [x] [Revoke a resend around its reservation](docs/fault-campaign.md#when-can-a-finding-revoke-a-resend) with the same eligible approval before and after a finding.
- [x] [Reverse same-head review commit order](docs/fault-campaign.md#does-a-higher-review-id-identify-the-current-request) and compare highest ID with current request identity.
- [x] [Submit opposite verdicts for one review request](docs/fault-campaign.md#what-if-the-same-request-carries-opposite-verdicts) and verify the replayed response as well as the write count.
- [x] [Change review body formatting](docs/fault-campaign.md#a-summary-changed-the-publication-key) across a rollback with current and stale reads.
- [x] [Switch review keys during dispatch](docs/fault-campaign.md#a-reservation-made-before-the-format-switch) with both writer orders and an existing reservation.
- [x] [Block the competing writer inside the key switch](docs/fault-campaign.md#queue-a-second-writer-during-the-switch) and compare commit with rollback.
- [x] [Combine two pending publication records](docs/fault-campaign.md#switch-after-both-reservations) before either reserved writer sends.
- [x] [Lose a panel tally reply](docs/durability.md#a-lost-tally-reply-across-a-version-change) around version delivery with complete and incomplete votes.
- [x] [Retry an already committed escalation](docs/durability.md#lose-the-reply-after-opening-the-question) with a buffered wake or a running timer.
- [x] [Replace a detached operator answer](docs/afakt-pull.md#replacement-answers-after-detaching-a-question) around a head change and search again on return.
- [x] [Overlap two dispatchers on one duplicate job](docs/afakt-pull.md#one-inbox-row-and-two-owner-changes) and compare a stale first lookup with a stale second writer.
- [x] [Swap CI attempt labels and delay the older failure](docs/afakt-pull.md#a-successful-rerun-and-an-exhausted-repair-budget) to compare the publication receipt with the next repair reservation.
- [x] [Retire a reservation before preparation](docs/afakt-pull.md#retiring-a-repair-before-preparation) and inspect the reason chosen after a new objection and a sweep.
- [x] [Withdraw the failed job from the delivery claim](docs/afakt-pull.md#when-does-delivery-need-the-failed-job) and compare later withdrawals with a generation change.
- [x] [Replay a signed review after a stale first snapshot](docs/afakt-pull.md#a-real-review-behind-a-stale-pull-snapshot) and dismiss the objection between reads.
- [x] [Reconsider an archived review separately](docs/afakt-pull.md#reconsider-an-archived-review-without-rewriting-it) and lose push and dismissal notifications.
- [x] [Exercise Pull and Review at the same head](docs/durability.md#pull-to-review-at-an-unchanged-head). Invalidate before reservation, coalesce causes before claim and deduplicate lost acknowledgements.
- [x] [Reset a completed review publication](docs/durability.md#reset-a-completed-review-publication) and compare Temporal results with SQL and RustFS evidence.
- [x] [Compare operation tokens across retry and reset](docs/durability.md#does-a-reset-preserve-the-operation-token) for the original and successor review requests.
- [x] [Reset interrupted builder and judge turns](docs/durability.md#reset-with-a-reserved-builder-or-reviewer) and check reservations, launch counts and operator Questions.
- [x] [Cancel during a reserved build](docs/durability.md#cancel-during-a-reserved-build) before return and during receipt insertion.
- [x] [Compare first and repeated heartbeats](docs/durability.md#a-second-heartbeat-after-closure) after verified closure.
- [x] [Order patch writes and cancellation](docs/durability.md#order-a-patch-against-the-cancellation-record) and replay a version delivery after terminal recording fails.
- [x] [Replay a missing cancellation](docs/durability.md#can-replaying-a-canceled-object-hide-a-replacement) across replacement startup and check eligibility of the next answer.
- [x] [Drain queued wakes after cancellation repair](docs/durability.md#can-a-queued-wake-cross-repaired-cancellation) and count the resulting Temporal runs.
- [x] [Reset a completed child or its parent](docs/durability.md#reset-a-completed-child-or-its-parent) and compare consumed results with latest executions and stored rows.
- [x] [Reset around a live child start](docs/durability.md#reset-while-a-leaf-is-evaluating) and check whether work outlives the replacement.
- [x] [Return a patch after active reset](docs/durability.md#can-the-terminated-builder-still-save-a-patch) and verify the old execution is terminated before the write.
- [x] [Advance the subject during a reserved turn](docs/durability.md#which-late-result-clears-the-version-wake) and compare recovery eligibility and verdict attribution.
- [x] [Answer a Question after its Review becomes outdated](docs/durability.md#the-question-that-outlived-its-review) and compare exact and changed prompts.
- [x] [Reset an approval gate](docs/durability.md#can-an-approval-cross-a-reset) and compare reapplied votes, delayed requests and run-specific delivery.
- [x] [Reset before a completed approval Update](docs/durability.md#which-update-did-the-reset-run-apply) and compare the original receipt with the new payload.
- [x] [Reset an inbox after partial restoration](docs/durability.md#what-survives-an-inbox-reset) and redeliver the original key against a changed payload.
- [x] [Recover a claimed review](docs/durability.md#recovering-a-claimed-review). Kill the worker on either side of commit and Temporal acceptance, terminate Pull and race two submissions.
- [x] [Supersede a claimed review during recovery](docs/durability.md#when-a-review-becomes-outdated-during-recovery). Retire the delayed review without a scripted launch or fix charge. Resume Pull against the current request.
- [x] [Lose the verdict wake and both Pull owners](docs/durability.md#recovering-a-verdict-after-a-lost-wake). Discover the unfinished pull from records and consume the verdict once even after a delayed scan reopens Pull.
- [x] [Reopen a reviewer on a different worker](docs/durability.md#a-different-reviewer-worker-reads-the-stored-verdict) and compare its result with Pull eligibility under a new blocker.
- [x] [Race a delayed scan against a new request](docs/durability.md#when-stale-scans-arrive-in-a-burst). Measure queued and serial duplicates and verify that R8 cannot authorize R9 or duplicate its reviewer.
- [x] [Call an independently versioned child workflow](docs/temporal-roadmap.md#reusable-child-workflows) with typed inputs and outputs, pinned revisions and explicit cancellation and parent-close behavior.
- [x] [Withdraw a release during publication](docs/durability.md#independent-work-after-parent-loss). Recover a lost start reply without concurrent duplicates, reconcile a late write and recover a crash before the first start.
- [x] [Drop a release during a build](docs/durability.md#independent-work-after-parent-loss). Delay stop confirmation and crash Release while cancellation is outstanding. Identify who still owns cleanup.
- [x] [Compare Temporal Updates with a durable command plus wake](docs/durability.md#which-approval-did-the-receipt-acknowledge).
- [x] [Put a pending start behind a full page of dirty Questions](docs/durability.md#can-an-older-backlog-hide-a-committed-start) and test ties and late arrivals.
- [x] [Recover an accepted wake left unread at rollover](docs/durability.md#a-wake-buffered-behind-rollover) and retry after loss of the application result.
- [x] [Compare approval visibility, direct queries and receipts](docs/durability.md#which-run-is-waiting-for-approval) before worker startup and across rollover.
- [x] [Check whether stored Question evidence identifies a rejected answer](docs/durability.md#can-studio-reconstruct-a-question-receipt) and force a receipt rollback.
- [x] [Replace a settled Question answer before and after Review consumes it](docs/durability.md#replacing-the-answer-after-review-finishes) and check dispatcher eligibility.
- [x] [Block a replacement between state update and wake insertion](docs/durability.md#a-new-answer-beside-an-old-wake) and compare two locking reads.
- [x] [Change an earlier answer during an offer](docs/durability.md#which-prior-answer-gets-offered) and compare the effect of reads, rejections and retries on ranking.
- [x] [Delay a Question wake until both answers settle](docs/durability.md#a-late-wake-changed-the-next-offer) and compare the next recommendation with wake order.
- [x] [Reverse commit order for two matching answers](docs/durability.md#two-acceptances-in-opposite-commit-order) and compare lookup, wake allocation and shared locking.
- [x] [Queue opposing offer replies before expiry](docs/durability.md#which-offer-reply-survives-expiry) and hold row reads or receipt writes across a real deadline.
- [x] [Submit conflicting votes through the Studio API](docs/durability.md#two-successful-replies-for-one-approval) while offline and delay a decline into the next gate.
- [x] [Buffer both a release signal and its timeout](docs/durability.md#which-clock-closes-a-selection) and delay the selecting Activity reply.
- [x] [Queue a choice for a later wait](docs/durability.md#two-waits-sharing-the-selection-channel) and compare direct Temporal signals with Studio admission.
- [x] [Reset to a different question at the same step](docs/durability.md#different-prompts-at-the-same-step-after-reset) and compare Studio admission, PostgreSQL, NATS and RustFS.
- [x] [Restore only part of the event projection](docs/durability.md#reusing-step-numbers-after-losing-the-event-projection) and resubmit the old prompt’s exact answer.
- [x] [Read the scheduled prompt from each execution](docs/durability.md#what-history-can-recover-about-a-prompt) while holding Record before and after storage.
- [x] [Redeliver a prior wait during a selection](docs/durability.md#can-the-same-wait-record-reopen-an-old-step) and compare status with the trace and command routes.
- [x] [Compare sleeping runs with timer history](docs/studio.md#one-sleeping-response-for-three-timer-states) across creation, buffered wakes and cancellation.
- [x] [Overlap prompt deliveries](docs/durability.md#two-executions-writing-the-same-prompt-slot) and compare SQL, run detail, RustFS and NATS.
- [x] [Switch prompt ownership after an early delivery](docs/durability.md#choose-the-active-execution-separately) with rollback and missed notifications.
- [x] [Reorder Studio refreshes](docs/studio.md#can-a-poll-undo-a-completion) at request, read and return boundaries.
- [x] [Count shared stream refreshes](docs/studio.md#one-shared-stream-and-three-panels) across tabs and compare sharing a read with a follow-up.
- [x] [Submit a retained Question draft](docs/studio.md#a-draft-that-crosses-an-answer-replacement) across a replacement and a failed refresh.
- [x] [Edit during a pending answer submission](docs/studio.md#editing-during-submission) and check which responses clear the unsent edit.
- [x] [Resubmit after an answer conflict](docs/studio.md#two-tabs-and-one-pending-answer) across application, rejection and withdrawal.
- [x] [Block two answer writers behind settlement](docs/studio.md#two-writers-blocked-behind-settlement) and compare duplicate, colliding and distinct deliveries.
- [x] [Check whether a panel sequence orders responses](docs/studio.md#can-the-review-sequence-order-responses) through reservation, settlement and redelivery.
- [x] [Compare parent and review counters](docs/studio.md#what-does-the-response-counter-block) while two panel seats settle under a parent lock.
- [x] [Answer after TimerFired](docs/durability.md#the-answer-after-timerfired) and retry a reminder across a lost wake.
- [x] [Show command receipts, stale decisions and active waits in Studio](docs/studio.md#reading-recovery-evidence).

### Agent work

- [x] [Record ACP launch identity](docs/agents.md#acp-identity-and-trailers), retain host-written trailers with the builder and reviewers, and check provider independence before publishing a repair.
- [x] [Exercise the repair branch lease across a rewind and recreation](docs/afakt-pull.md#what-does-a-repair-branch-lease-remember) and check atomic generation updates.
- [x] [Retry a repair push with a create-only receipt ref](docs/afakt-pull.md#can-a-receipt-ref-prevent-a-second-push) and distinguish rewinds, lost evidence and a competing writer.
- [x] [Close a pull during delivery](docs/afakt-pull.md#closing-pull-during-a-delivery) and release the in-flight request after child termination or destination reopen.
- [x] [Reorder matching CI jobs and delivery finalization](docs/afakt-pull.md#which-publication-does-a-ci-job-confirm) and reuse a candidate commit across two generations.
- [x] [Compare reviewed diff with integrated tree after a competing merge](docs/simulators.md#the-review-diff-and-the-integrated-tree) and observe simulated approval IDs.
- [x] [Compare two best merge bases](docs/simulators.md#two-merge-bases-and-a-missing-deletion) against both deletions in the integrated tree.
- [x] [Hold both tips fixed across shallow history boundaries](docs/simulators.md#a-shallow-comparison-agrees-with-a-shallow-merge) and inspect each merge tree.
- [x] [Control merge parent order and commit dates](docs/simulators.md#which-extra-file-did-git-show) while preserving the integrated tree.
- [x] [Delay a successful check update past dismissal](docs/durability.md#a-delayed-green-check-after-dismissal) and contrast review ID matching with decision ordering.
- [x] [Simulate attributed Reviews App publication](docs/simulators.md#reviews-app-on-loopback) with head and merge-base checks, review IDs, signed webhooks and a loopback `conclusion` check. Live enforcement remains untested.
- [x] [Persist a fixture turn, validate typed tool requests and recheck Cedar decisions at dispatch](docs/agents.md#rechecking-a-stored-tool-proposal).
- [x] [Compare tip attribution with provider and session independence over a synthetic commit range](docs/agents.md#who-contributed-before-the-tip).
- [x] [Compare single-pass and bounded source-linked extraction against a pinned head](docs/experiments.md#does-bounded-research-improve-coverage). Measure plan coverage and script cost.
- [x] [Compare independent Git searches with a shared line budget](docs/experiments.md#2026-12-31--did-separate-searches-improve-the-plan) and score complete components.
- [x] [Measure retrieval under token ceilings](docs/experiments.md#2026-12-31--can-one-more-token-displace-a-component) across two pinned revisions.
- [x] [Evaluate 512 partial port moves](docs/experiments.md#2026-12-31--which-partial-port-moves-stay-consistent) and compare complete queries with line-by-line selection.
- [x] [Share a citation across two port edits](docs/experiments.md#2026-12-31--one-citation-carried-two-independent-edits) and compare deduplicating text with dropping edit intent.
- [x] [Reverse conflicting research questions](docs/experiments.md#2026-12-31--two-questions-sharing-an-id) and compare valid citations with actual question coverage.
- [x] [Change a question during extraction](docs/experiments.md#2026-12-31--same-git-head-different-research-question) and compare head, content and question version.
- [x] [Chain and swap the target ports](docs/experiments.md#2026-12-31--when-complete-searches-cannot-be-applied-independently) while holding the retrieved sources constant.
- [x] [Compare independent retrieval and scripted synthesis with deterministic extraction](docs/experiments.md#2027-01-01--does-independent-retrieval-improve-the-plan) across two tasks and three revisions.

### Operations

- [x] [Run the Open Workflow 1.1.0 CTK unchanged](ows/README.md) and separate runtime gaps from suite coverage.
- [x] [Replay Open Workflow runs and count destination effects](ows/durability.md) through worker replacement, rollover, competition and delivery retry.
- [x] [Challenge guard order and jq stream handling](ows/verification.md) with mutations, reference comparisons and fresh payload checks.
- [x] [Separate collection recovery from build attempts](docs/experiments.md#2027-01-01--does-collection-spend-a-build-attempt) across worker replacement.
- [x] [Change external storage thresholds across rollover and replay](docs/experiments.md#2027-01-01--changing-the-storage-threshold-across-rollover) and remove the objects.
- [x] [Defer execution arguments](docs/experiments.md#2027-01-01--when-does-an-execution-argument-resolve) across guards and retries with feedback.
- [x] [Separate validation recovery from notification attempts](docs/experiments.md#2027-01-01--what-can-a-notification-retry-reopen) after a committed effect.
- [x] [Check event routing and exhausted cycles](docs/verification.md#static-witnesses-for-event-routing) before execution.
- [x] [Compare pure skip outputs with reader fallbacks](docs/experiments.md#2027-01-01--who-produced-a-skipped-value) and replay original producer references across rollover.
- [x] [Crash a publication worker](docs/durability.md#a-worker-exits-before-saving-the-review-id) before saving the review ID and race two writers.
- [x] [Measure stale success and blocked valid approvals](docs/durability.md#how-long-can-dismissal-stay-green) with expiry, polling and invalidation.
- [x] [Reconcile a simulated review in Studio](docs/studio.md#recovering-a-review-after-worker-loss) and count forge requests after recovery.
- [x] [Restore the request and publication tables](docs/durability.md#restoring-publication-state-behind-temporal) behind Temporal and a simulated forge.
- [x] [Compare indistinguishable approval histories](docs/durability.md#what-the-consumer-can-actually-observe) without a freshness oracle.
- [x] [Race two Studio operators](docs/studio.md#two-operators-and-a-delayed-receipt) against a dismissal and a late submission.
- [x] [Carry a validated Retry-After into a cancelable durable wait](docs/durability.md#a-durable-retry-after-deadline). Count infrastructure attempts, service requests and domain visits separately.
- [x] [Measure Question latency under provider saturation and worker process loss](docs/durability.md#a-question-behind-provider-traffic).
- [x] [Compare first success with explicit operations](docs/experiments.md#first-success-on-a-live-temporal-queue) and replay both winner orders.
- [x] [Lose a queue read or stop reply](docs/experiments.md#a-destructive-read-can-change-the-winner) and compare retries and resets with the same two successes.
- [x] [Repeat an identical queue read](docs/experiments.md#a-second-visit-and-a-second-request) within a loop, across scopes and under a new request.
- [x] [Reset before stream selection](docs/experiments.md#reset-before-selecting-the-stream) and [read a competing receipt](docs/experiments.md#a-receipt-hidden-from-its-competing-writer) at both transaction outcomes.
- [x] [Race two SQL reads for one request](docs/experiments.md#one-receipt-for-two-dequeues) and check both order and remaining items.
- [x] [Compare different requests on one queue](docs/experiments.md#two-requests-sharing-the-queue) with and without skipping a locked head.
- [x] [Commit an earlier item while a reader waits](docs/experiments.md#can-a-blocked-reader-see-the-earlier-insert) and compare statement boundaries under two isolation levels.
- [x] [Reserve publication during answer replacement](docs/durability.md#reserving-publication-from-a-mixed-read) with repeated text and rejection controls.
- [x] [Delay the original approval](docs/durability.md#a-replacement-after-dispatch) across an answer change, pending correction and rejection.
- [x] [Follow an approval through a change](docs/fault-campaign.md#follow-an-approval-through-a-change) and replay the expanded review regression set in shuffled order.
- [x] [Replay the server and runtime trials](docs/experiments.md#replaying-the-review-and-runtime-trials) and verify the three standalone modules offline.
- [x] [Register versioned operations](docs/v2.md#registering-an-operation) with typed effects, heartbeat limits and exact worker bindings.
- [x] [Separate loser cleanup from race completion and try typed findings for independent checks](docs/experiments.md#when-can-the-next-writer-reuse-a-workspace).
- [x] [Test idempotent compensation for reversible workspace effects, including failed cleanup](docs/experiments.md#undoing-an-interrupted-workspace-setup).

## Verification spike

Track evidence and reproduction steps in [Verification](docs/verification.md). Keep simulations offline and feed the same Go interpreter that drives Temporal.

- [x] Extract [faultlab](faultlab/README.md) with seeded schedules, JSON reports, replay and shrinking.
- [x] [Discover activity boundaries](docs/fault-campaign.md) and check workflow completion and simulated GitHub writes across 30 faults.
- [x] [Repeat the review experiment with stale reads and competing writers](docs/fault-campaign.md#does-a-valid-review-prevent-another-turn-and-another-post). Separate reviewer launches from publication and test unresolved dispatch.
- [x] [Compare destination-enforced uniqueness with explicit operator recovery](docs/fault-campaign.md#can-an-operator-safely-authorize-a-resend) after an ambiguous review dispatch.
- [x] [Preserve conflicting receipt IDs during review reconciliation](docs/fault-campaign.md#what-survives-a-late-duplicate). Deliver a stale response after detecting a second copy.
- [x] [Mix old and new publishers on the same receipt table](docs/fault-campaign.md#a-publisher-upgrade-with-two-receipt-formats) across stale reads, a duplicate and dismissal.
- [x] [Release an older publisher after conflict](docs/fault-campaign.md#can-a-late-writer-undo-a-receipt-conflict) and retry the rejected update after dismissal.
- [x] [Split review evidence across pages](docs/fault-campaign.md#when-the-matching-review-is-on-page-two) and dismiss an approval between reads.
- [x] [Reorder signed review events and paged observations](docs/fault-campaign.md#can-an-old-page-revive-a-dismissed-approval) while counting active approvals and publication IDs separately.
- [x] [Dismiss approval between merge attempts](docs/fault-campaign.md#which-approval-does-a-merge-retry-use) and compare the workflow result with actual writes.
- [x] [Release a queued merge after workflow completion](docs/fault-campaign.md#a-merge-after-workflow-completion) and test a replacement approval at the same head.
- [x] [Test a downstream decision before and after a second review appears](docs/fault-campaign.md#does-dismissal-restore-eligibility). Distinguish historical publication conflicts from current approval validity after dismissal.
- [x] Validate Cedar schemas and concrete permissions, CEL routes, Starlark entry points and generated JSON Schema contracts.
- [x] Static graph diagnostics and independent prerequisites, including exhaustion routes.
- [x] Run finite effect contracts against the v1 evaluator. Check safety and permitted outcomes. Report incomplete searches.
- [x] Inject faults on virtual time. Exercise loss, duplicates, reordering, crash recovery, retries, timeouts, policy changes, withdrawal and cancellation.
- [x] Explore the stale approval race with and without an atomic merge guard.
- [x] Check independent TLA+ models for merge safety, scheduling, retry, join, cancellation and progress.
- [x] Generate and minimize regression cases against the evaluator.
- [x] Run scenarios from the CLI and wire the same checks into CI.
- [x] Add Studio Verify with canvas replay and portable regression files.
- [x] Exercise the UI, publish results and record assumptions.

## Design questions and follow-ups

- [x] Prototype [grouped routes](docs/v2.md#grouped-routes) with nested AND, OR and NOT, shared guards and explicit first-match or all-matches selection. Show the group tree in the edge inspector and trace. Verify typed joins when some branches are skipped.
- [x] Add typed [break and continue](docs/v2.md#loop-exits) inside sequential loop bodies. Preserve visit limits, reject out-of-scope exits and check skipped steps on replay.
- [x] Build [a patch from a GitHub issue](docs/v2.md#software-factory), execute trusted checks, collect two independent approvals and exercise a bounded repair.
- [x] Separate [service resilience](docs/v2.md#resilience-boundaries) from Temporal infrastructure retries. Exercise Failsafe-go on the issue read and inject recovered, exhausted and denied reads in Verify.

- [x] Try [Question](docs/v2.md#question) first. Register a typed activity, wait for a wake or a timer, reread records, and bound one pass. Test duplicate delivery against a replacement answer.
- [x] Fan out to the [parallel review panel](docs/v2.md#parallel-review-panel), join named votes and resolve a split through a durable Question.
- [x] Run [sandboxed ACP reviews](docs/agents.md#tested-macos-sandbox-permissions) with Codex, Claude and agy. Recheck native sessions after adapter upgrades.
- [x] Try [Review](docs/v2.md#versioned-review). Exercise retirement of an outstanding verdict, independent reviewers and a late agent result.
- [x] Handle record changes during Review and graph-wide terminal interrupts in Batch release.
- [x] Add typed child stages, bounded foreach, race, select, explicit loops and failure routes.
- [x] Step, pause, inspect CEL, inject events, fork and save a replay in Studio.
- [x] Validate [typed references and interpolation](docs/types-and-dataflow.md) in the v2 factory fix loop.
- [x] Generate finite TLA+ models from the typed IR and declared effect contracts. Flag unsupported semantics as incomplete and fail the CI coverage check when a new node kind lacks a model. Keep the [independent interpreter spec and Go comparison](docs/verification.md#keeping-the-interpreter-and-the-spec-in-sync).
- [x] Run [parallel checks](docs/v2.md#parallel-checks) as isolated named scripts with an exclusive typed join.
- [x] Compare v2 with an [independent transition model](spec/V2.tla). Include activity completion order, duplicate wake hints and commands arriving mid-pass.
- [x] Deliver Question wake records to a real waiter and exercise supersession during an in-flight effect.
- [x] Review [the 12 candidate workflows](docs/afakt-gaps.md) and identify the first shared gaps.
- [x] [Check research policy implication by partitioning repository IDs](docs/verification.md#does-a-research-policy-widen-access). Keep the trusted baseline outside the editable graph. Limited to unconditional wildcard and equality resource scopes.
