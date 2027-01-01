# Two waits, one concrete tree

Keep [JSON](waits.json) as the interchange format. [CUE](waits.cue) was the most informative authoring trial for this fragment. Its shared constraint and source positions survived expansion. [Jsonnet](waits.jsonnet) made changing either deadline independent with a small function. [HCL](waits.hcl) moved defaults and route expansion into a Go adapter. [Pkl](waits.pkl) put positive minutes on a class and [Dhall](waits.dhall) used a function of a natural number. None of the exporters established that an answer exists on a particular path.

This is a separate test module. The fragment models two entry waits for the **same** question, review. Both listen for review.answer. The reply property names that future answer once. Only checkRevision reads it. An expired or withdrawn path goes to escalate without an answer. The fixture has no timer service, expression evaluator or new interpreter syntax. The existing runtime and its Go dependencies are unchanged.

## Reproduce

From this directory, populate the pinned module cache once, then run offline.

```sh
go mod download
go mod verify
GOWORK=off GOPROXY=off go test -count=2 -v ./...
GOWORK=off GOPROXY=off go test -race ./...
```

[The tests](waits_test.go) compare decoded JSON values, ignoring whitespace and key order. They use the same [text edits](edits.json) as the token counter. Starting from 30 and 5 minutes, shorten only retry to 2 or add withdrawn to both waits. Each base and edited tree matched JSON. Invalid inputs that exported also matched the corresponding JSON before running the common checks.

| Edit | Authoring result | Common check and location |
| --- | --- | --- |
| Retry 5 → 0 | JSON parsed. CUE rejected the bound. Jsonnet rejected the explicit assertion during manifestation | JSON steps.retry.withinMinutes. CUE lines 3 and 18 include the constraint and value. Jsonnet points at assertion line 2 and names steps.retry in the stack |
| checkRevison typo in shared answered route | All exported | Both expanded targets absent. Both CUE paths map to line 15, column 23 |
| Read reply in escalate | All exported | steps.escalate.read is unavailable on expiry. CUE line 20, column 16 |
| Name an unknown future question | All exported | properties.reply.answerOf and its consumer steps.checkRevision.read. CUE lines 11 and 19 |

The common check walks these direct edges only. A workflow with joins, loops or correlated events needs its own availability rules. JSON paths refer directly to the source tree. With CUE the test keeps the evaluated value and uses LookupPath and Pos alongside export. Discarding it loses provenance. The Jsonnet adapter returns JSON text and no source map for later semantic errors. The zero check in Jsonnet required writing an assertion. JSON has no accompanying schema here. A schema could catch simple bounds too.

### The other deadline edit

Setting 20 explicitly in review while retaining `retry: review & {withinMinutes: 5}` failed. CUE reported conflicting 20 and 5 at lines 14 and 19 of that edit. A default can yield to an explicit value. An explicit value cannot be overridden by conjunction. One scripted repair in TestIndependentDeadline matched the 20/5 control.

```cue
#Shared: #Wait & {
    receive: "review.answer"
    on: answered: "checkRevision"
    on: expired: "escalate"
}
review: #Shared & {withinMinutes: 20}
retry:  #Shared & {withinMinutes: 5}
```

Jsonnet's `review: wait(20)` matched on the first scripted edit. Prefer separate instances of a template when either wait might later change. These are deliberately constructed mutations. There were no independent agent attempts or measured correction rates.

### What workflow-specific blocks buy

The [HCL source](waits.hcl) declares one property, one waits group and two named terminal steps. The [adapter](blocks_test.go) uses hclsimple with a nil evaluation context. Its 67-line blocks function includes a Go schema, expansion, a 30-minute default, uniqueness checks and a map of expanded paths to original ranges. HCL handles syntax and block decoding. The host owns what these blocks mean. Both deadline edits were independent. The route edit was one insertion. All expanded values matched JSON, including invalid ones that reached the common checker.

* Zero passed block decoding. The common check points to line 9, columns 35–36. Keeping the optional field as a pointer distinguishes omission from an explicit zero.
* Both misspelled destinations map to line 5, columns 24–38. The expired read maps to line 13, columns 26–33. An unknown question points to the binding on line 1 and the use on line 12.
* A misspelled deadline field failed CUE's closed definition at 18:22. HCL suggested the correct spelling at 9:18. JSON and Jsonnet reached the strict Go decoder, which named the bad field without a source position.
* Inserting an empty retry before the real retry produced the original tree in Go's JSON decoder and CUE. CUE unified compatible declarations. Jsonnet rejected the duplicate on line 15. HCL decoded a list of waits. Our explicit duplicate check reported the second label at line 10, columns 8–15. If a workflow requires unique source declarations, checking the expanded tree alone cannot detect all duplicates.

Use HCL for this shape only if the host is prepared to maintain the block vocabulary, normalization and source map. Its shorter document benefits from putting those decisions in Go. For a trial retaining constraints in the authoring file, try CUE with sibling instances of a shared definition first. Keep raw JSON as the control and compare the concrete tree for every change.

### Two external evaluators

To include both command-line exporters, put Pkl 0.33.2, Dhall 1.42.2 and dhall-to-json 1.7.12 on PATH. The harness uses the installed binaries. Check their versions before reproducing.

```sh
pkl --version
dhall --version
dhall-to-json --version
AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v ./...
```

Both produced the JSON control for both deadline edits and the new route. Both accepted the typo, the unavailable answer on expiry and the unknown question ID. The same semantic checks caught them. After conversion these adapters retained no link from the expanded path to an original line.

| Probe | Pkl | Dhall |
| --- | --- | --- |
| Reuse | Two instances of Wait, with a typed Routes property | Apply wait to defaultMinutes or a literal |
| Zero | The explicit positive Int constraint reported lines 8 and 18 | Natural accepted zero. The host rejected it |
| Misspelled minutes | Unknown class property at line 18 | Inferred a different record field. Strict host decoding failed |
| Empty retry followed by full retry | Duplicate definition at line 19 | Compatible records combined into the same tree |
| Property read | The first source used bare read. One manual edit escaped the reserved name with backticks | Dotted record syntax worked directly |

The repeated empty field probe is deliberately compatible. These results do not generalize to conflicting definitions. Dhall's inferred return type was not pinned to a separate schema. Pkl's class constraints did not cover every step. Comparing schema effort would require matching those choices across all six formats.

Both Go adapters here use a subprocess per export with input on stdin. Pkl ran with project discovery disabled. Dhall used the converter directly. The separate Dhall 1.42.2 CLI also normalized the base source. Neither trial added a Go library dependency. Deployment still needs pinned executables, process management and a trusted input boundary. No imports or external reads are in these examples. Only use this harness with the checked-in fixtures.

## Static edit costs

Run `uv run --python 3.13 measure.py` with the pinned package and o200k_base vocabulary available. The [counter](measure.py) uses tiktoken 0.12.0. The first column is the whole source read once. Edit cells count complete lines removed / added, including indentation and line endings. For example a zero on the left means pure insertion. Neither measure includes instructions, generated JSON, diagnostics, files opened by an agent or reasoning. Formatting and inline validation costs differ. These figures are not billed usage.

| Source | Full input | Shorter retry | Add route | Zero | Typo | Expired read | Unknown ID |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| JSON | 139 | 8 / 8 | 18 / 38 | 8 / 8 | 16 / 20 | 7 / 12 | 11 / 11 |
| CUE | 119 | 12 / 12 | 0 / 10 | 12 / 12 | 9 / 11 | 4 / 9 | 10 / 10 |
| Jsonnet | 118 | 7 / 7 | 0 / 8 | 7 / 7 | 7 / 9 | 4 / 10 | 15 / 15 |
| HCL | 87 | 12 / 12 | 0 / 15 | 12 / 12 | 13 / 15 | 7 / 13 | 12 / 12 |
| Pkl | 106 | 12 / 12 | 0 / 10 | 12 / 12 | 9 / 11 | 3 / 11 | 10 / 10 |
| Dhall | 108 | 8 / 8 | 0 / 9 | 8 / 8 | 8 / 10 | 7 / 8 | 11 / 11 |

The JSON route edit also changes two commas. CUE's closed definition already allowed optional withdrawn. Full files after adding the route were 159, 129, 126, 102, 116 and 117 tokens respectively. Reuse mattered more for a shared edit than for changing a number.

## Integration boundary

Go 1.27.3 on macOS arm64. Go list reported these nonstandard package and distinct module counts, including the named library. They measure import closure in this module, not incremental binary size or cold build time.

| Entry point | Packages | Modules | Host work |
| --- | ---: | ---: | --- |
| encoding/json | 0 | 0 | Decode and check the concrete tree |
| cuelang.org/go/cue/cuecontext v0.18.0 | 138 | 12 | Compile one string, require concrete values, marshal and retain positions |
| github.com/google/go-jsonnet v0.22.0 | 12 | 4 | Evaluate one snippet with an empty in-memory importer, decode output |
| github.com/hashicorp/hcl/v2/hclsimple v2.25.0 | 31 | 8 | Decode blocks and implement the explicit transformation described above |

```sh
for p in encoding/json cuelang.org/go/cue/cuecontext github.com/google/go-jsonnet github.com/hashicorp/hcl/v2/hclsimple
do
  go list -deps -f '{{if .Module}}{{.Module.Path}}{{end}}' "$p" |
    awk 'NF {a[$1]=1; n++} END {print n+0, length(a)}'
done
```

For the original two waits, no fixture imports, injected variables, directory discovery or clock inputs are needed to build the tree. With cached dependencies and Go proxy disabled the tests also passed under UTC/C and America/New_York/en_US.UTF-8. The host session prevented a fully empty environment run. This is a repeatability observation for these inputs, not sandboxing evidence for arbitrary programs. Keep evaluation outside workflow replay and pin the resulting concrete tree.

## Editor follow-up

[Go parser recovery and exact source ranges](locations/README.md) covers broken edits, Unicode, stale revisions, imported constraints, generated steps and defaults. The follow-up deliberately adds imports and an external variable to test where an exported path becomes ambiguous.

## Can the environment change a deadline?

[The ambient input trial](ambient_test.go) sets only the synthetic variable WAIT_FIXTURE_MINUTES, first to 2 and then to 9. It checks every successful expansion against the full JSON control with the expected retry value. Each unedited source kept 30 and 5. The edited source for each language stayed byte-identical across the two settings.

| Source edit | Observed with 2 and 9 |
| --- | --- |
| JSON placeholder string | Literal string both times. The typed decoder rejected it |
| CUE integer tag on the existing 5 | Kept 5. CompileString received no tag injection |
| Jsonnet parseInt of extVar | Manifestation failed. No external variable supplied to the VM |
| HCL variable expression | Decode failed with the nil evaluation context |
| Pkl read of the environment resource | 2 then 9, even with project discovery disabled |
| Dhall environment import as Natural | 2 then 9 through dhall-to-json |

Both changing trees passed the common workflow checks. A source-only cache would miss the change. A pinned interpreter and pinned source still need an input policy if the language can read other values.

**Two controls.** The Pkl JSON renderer itself read prop:pkl.outputFormat. Denying all resources broke even the unchanged fixture. Allowing only that property with `--allowed-resources='^prop:pkl[.]outputFormat$'` preserved the original tree and rejected the environment read. For Dhall, pass the input through `dhall normalize` first, then feed only the normalized bytes to dhall-to-json. The additional process preserved the baseline and rejected the environment import. Both controls were checked under UTC/C and America/New_York/en_US.UTF-8.

Run from this module with the three pinned tools above.

```sh
AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^Test(Restrict)?AmbientDeadline$' .
```

This is a test of one declared synthetic variable, with the host environment otherwise intact. It does not establish general isolation, cover every module import or demonstrate reproducibility under an empty environment. No arbitrary author input was evaluated.

## When a tree comparison hides a changed integer

[The number trial](numbers_test.go) replaces only the literal 5 at the retry deadline. Run `AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^TestDeadlineNumbers$' .` with the pinned tools. This is an encoding stress test. Nobody schedules these durations.

| Source | 5.0 and 5e0 | 9007199254740993 |
| --- | --- | --- |
| JSON | Preserved spelling, typed int decode failed | Preserved |
| CUE | Rejected at export | Preserved |
| Jsonnet | Exported 5 | Exported 9007199254740992 |
| HCL adapter | Exported 5 | Preserved |
| Pkl | Rejected at export | Preserved |
| Dhall | Rejected at export | Preserved |

All six preserved 5, 9007199254740991 and 9007199254740992 as written. Decoding both trees into Go any with default JSON settings converted numbers to float64. That comparison returned equal even for the changed Jsonnet integer. The [shared test comparison](waits_test.go) now uses UseNumber to preserve token spelling while ignoring whitespace and object order. All earlier two-wait examples still passed. The stress test retains the old comparison to demonstrate the difference.

The narrow authoring check accepts positive values fitting the host int on this 64-bit machine. The [v2 integer validator](../internal/ir/types.go) limits magnitude to 9007199254740991 and requires integer spelling. Both sides of the one-unit change are outside that range. This shows why to check both the concrete export and the destination type. It does not establish a runtime scheduling error.

## Change one inherited route, then add another

[The retry-only trial](override_test.go) changes retry's answered edge to escalate. Keep review pointing to checkRevision and leave both expired edges alone. Then apply the [existing shared withdrawn edit](edits.json). Both waits should acquire that third edge. Compare the whole tree after each edit and run the workflow checker on successful exports.

| Format and edit | Retry only | Both acquired withdrawn | First edit tokens removed / added | Full output tokens |
| --- | --- | --- | ---: | ---: |
| JSON, change second literal | Yes | Yes | 8 / 9 | 140 |
| CUE, sibling with explicit receive and expired references | Yes | No | 12 / 42 | 149 |
| CUE, keep inheritance with a default | Yes | Yes | 21 / 34 | 132 |
| Jsonnet, nested additive field | Yes | Yes | 7 / 20 | 131 |
| HCL, nested on block in retry | Adapter rejected | — | 12 / 29 attempted | 104 attempted |
| Pkl, amend retry's on property | Yes | Yes | 12 / 26 | 120 |
| Dhall, nested `with` update | Yes | Yes | 8 / 19 | 119 |

The original CUE conjunction failed when given a different concrete target. Copying selected fields into another instance fixed the immediate edit. Later the shared withdrawn route reached review only, and the common checker accepted the result. The checker cannot infer the author's intent to extend both. These two edits to the original CUE fixture kept inheritance intact instead.

```cue
// In review
on: answered: *"checkRevision" | string
// In steps
retry: review & {withinMinutes: 5, on: answered: "escalate"}
```

This makes the target a default that can yield to an explicit value. That is a policy change if the original target was required. A source location alone cannot establish that changing a constraint is appropriate. The HCL limitation belongs to the current Go block schema, which defines routes only on the group. No per-wait override or precedence rule was added.

Run `AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^TestRetryRoute$' .`. The [line counter](measure.py) covers the first spelling for each format. Applying the same counting method separately to the CUE default variant gave 9 / 13 for the target line and 12 / 21 for retry. All counts are static. The edits were scripted and provide no independent agent correction rates.

## Two declarations of the same wait

[TestConflictingWaits](conflict_test.go) extends the empty declaration probe. Copy the entire retry wait and set its deadline to 9. Try 5 then 9, 9 then 5 and the identical pair 5 then 5. Each declaration is individually valid. Keep the shared route definitions unchanged.

| Source | Different deadlines, either order | Identical pair | Source location reported | Conflict input / delete |
| --- | --- | --- | --- | --- |
| JSON with Go decoder | Last wins | Accepted | None | 186 / 47 |
| CUE | Rejected | Unified | Both numbers at 18:37 and 19:37 | 131 / 12 |
| Jsonnet | Rejected | Rejected | Second retry at 16:5–10 | 125 / 7 |
| HCL with adapter | Rejected | Rejected | Second label at 10:8–15 | 99 / 12 |
| Pkl | Rejected | Rejected | Second retry on line 19 | 118 / 12 |
| Dhall | Rejected | Rejected | Record starting at 15:7, retry.on.answered | 116 / 8 |

The [static counts](measure.py) use o200k_base for the full 5 then 9 source and the lines removed to restore 5. That deletion adds zero lines. No agent read, write or correction counts were measured. The test checks the exported tree against the corresponding JSON control for each accepted pair.

A message about the second declaration can direct a deletion. It cannot decide which deadline the author intended. CUE additionally mentions the 30 minute default in a failed branch, but the other conflict identifies both competing literals. Dhall encountered overlapping route fields even when the numbers agreed. Its first reported collision in these runs was unrelated to the deadline change. The HCL rejection comes from our adapter.

The JSON workflow checks found no issue in either order. The comparison decoder also discarded the earlier declaration. An authoring rule requiring unique step declarations must run while the source still preserves them. A rule requiring only consistent values would admit CUE's identical pair. Those policies differ even if the accepted output tree is the same.

## Duplicate names at the v2 save boundary

The two-wait JSON control above uses the standard library. The interpreter runs an extra [token walk](../internal/ir/types.go) before decoding. [TestAuthoringRoundTrip](../cmd/server/authoring_roundtrip_test.go) exercises [saveRaw](../cmd/server/v2.go) on the real Question definition with an isolated PostgreSQL schema. It reads the same typed field from the source, the [canonical revision](../internal/ir/hierarchy.go) and the database. It starts no workflow.

From the repository root with local Compose available, run

```sh
DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestAuthoringRoundTrip$'
```

| Source fields in order | Typed source | Canonical | Stored |
| --- | --- | --- | --- |
| budget 8 | 8 | 8 | 8 |
| budget 8 twice | Duplicate key | — | — |
| budget 8, budget 9 | Duplicate key | — | — |
| budget 8, `budg\u0065t` 9 | Duplicate key | — | — |
| Budget 9 | 9 | 9 | 9 |
| budget 8, Budget 9 | 9 | 8 | 8 |
| Budget 9, budget 8 | 8 | 8 | 8 |

Both spellings name distinct JSON members. The typed Go reader accepts either for the same struct field. The last two rows received the same revision ID. Canonical map serialization already put the capitalized spelling first before PostgreSQL saw the bytes. The original typed value changed in one order even though the generic JSON tree kept both members.

This narrows the JSON comparison. Raw repeated keys, including escaped equivalents, were rejected by v2. A conversion through a generic map can erase that evidence. For an editor, compare the exact field names and typed values across the save boundary as well as the expanded JSON tree. The experiment leaves the decoder and runtime unchanged.

## Who defines the expiry event

[ExpiryName and ExpiryOverride](expiry_test.go) leave the destination escalate intact. Change the shared route name from expired to expierd, then separately remove the route. Edit both JSON copies. Use the same source fragments as the [withdrawn edit](edits.json). Compare each successful export with the edited JSON control, run the original workflow checker and independently look up the event named expired on both waits.

```sh
AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -count=1 -v -run '^TestExpiry' .
```

| Edit | Observed result |
| --- | --- |
| CUE route typo with unchanged #Wait | Both expanded waits reported the unknown field at line 16, column 13 and an incomplete required field at line 6, column 18 |
| CUE route deleted | Both pointed at the required string on line 6, column 18. There is no remaining assignment to underline |
| CUE schema and assignment renamed together | Export succeeded with two misspelled events |
| JSON, Jsonnet, HCL, Pkl and Dhall shared route changed or removed | All matched the corresponding edited JSON. Neither wait had an expired destination |
| Pkl instance override with Routes held fixed | The correct assignment matched the baseline. The typo failed at steps.review.on, underlined expierd on line 17 and suggested expired |

The shared Pkl edit changes a class declaration that also supplies a default. CUE separates the required label from its value in this file. Both caught a typo against a fixed declaration. Both allowed the author to change that declaration. The other files have no independent event vocabulary in this comparison.

The original checker returned zero issues for every exported tree. It iterates the edges present and checks their destinations and reads. A valid target says nothing about whether the named event can occur or a required edge is absent. A host that requires answered and expired can check these keys independently of the author-editable definitions. No runtime behavior for an unhandled event was simulated.

## Validate minutes before converting to seconds

The [v2 compiler](../internal/ir/compile.go) accepts a select timeout of 1 through 86,400 seconds. For a whole-minute field targeting that node the range is 1 through 1,440. This is a hypothetical translation of one field. The six authoring examples have no runtime adapter.

```sh
# From authoring with the pinned external tools on PATH
AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=1 -v -run '^Test(DeadlineNumbers|MinuteLimit)$' .
(cd .. && go test -race -count=1 -v ./internal/ir -run '^TestWaitMinutes$')
```

All six [baseline exports](numbers_test.go) preserved 1,440 and 1,441. The shared positive-minute check accepted both. Add a bound to three templates in memory. All accepted 1,440 and rejected 1,441.

- CUE's invalid bound paired the literal at waits.cue line 18 column 37 with the constraint at line 3 column 38. The default also contributed a conflict with 30.
- Pkl underlined the value on line 18 and the predicate on line 8. Standard input appeared as repl:text. The host needs to retain the file identity.
- Jsonnet named retry and steps and pointed to the assertion on line 2. The trace omitted the call-site literal. The assertion message needs updating when its range changes.
- The HCL adapter supplied the exact value range on line 9, columns 35 through 39 exclusive. The host must decide whether to reject it. JSON and Dhall kept their original checks. A shared post-export diagnostic can name /steps/retry/withinMinutes. Locating the original token still requires the [source mapping work](locations/README.md).

The [compiler control](../internal/ir/wait_minutes_test.go) deliberately multiplies before validating. These are separate inputs to Go using exact integers. Each column shows the resulting seconds and compiler decision.

| Minutes | Signed 32-bit arithmetic | Signed 64-bit arithmetic |
| ---: | --- | --- |
| 1,440 | 86,400 accepted | 86,400 accepted |
| 1,441 | 86,460 rejected | 86,460 rejected |
| 1,073,741,829 | 300 accepted | 64,424,509,740 rejected |
| 4,611,686,018,427,387,909 | 300 accepted | 300 accepted |

The large inputs are five more than two to the power of 30 or 62. Multiplying by 60 discards the high term at the corresponding width. Jsonnet already rounded the last literal down by five during export. The other five exporters preserved it on the 64-bit test host. Check the original integer against the target range before narrowing or multiplying. Once the compiler receives 300 seconds it has no evidence of the original edit.

## Clearing the short deadline

[Replace retry's five with null](null_test.go) in each fixture. Dhall uses `None Natural` to express absence. The control is the same two waits and workflow checker. From this directory with the pinned executables on PATH, run `AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^TestNullDeadline$'`.

| Source | Observed result | Where to look |
| --- | --- | --- |
| JSON | Preserved null. Decoding into a fresh Go integer left zero, failing positivity | Shared checker at `steps.retry.withinMinutes` |
| CUE | Rejected both alternatives in the deadline constraint | Assignment at waits.cue:18:37 plus the declaration and inherited values |
| Jsonnet | Failed the positive minute assertion while rendering retry | waits.jsonnet:2:3–109 in the helper, with retry in the field stack |
| HCL | Expanded to 30. The checker accepted both waits | [Explicit null in the original block](locations/README.md#does-an-unmapped-deadline-need-an-insertion) |
| Pkl | Rejected null for Int | Type on line 8 and assignment on line 18 |
| Dhall | Rejected an optional argument to a function expecting Natural | Application at line 16, column 17 |

The HCL adapter lengthened the wait sixfold. A checker seeing only its output cannot distinguish that edit from a request for 30 minutes. The behavior follows from this host's optional pointer and fallback. A host wishing to distinguish omission from an explicit request to clear the value can inspect the attribute before applying the fallback. For JSON the checker reports the deadline path but loses the distinction between null and a literal zero.
