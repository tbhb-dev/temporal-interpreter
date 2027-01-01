# Strict expression audit · Open Workflow v1.1.0

[Per-case scores](matrix.md) · [Delimiter-only patch](testdata/strict.patch) · [Negative controls](strict_test.go) · [Coverage gaps](requirements.md)

**The unchanged release scores 17/27.** The ten failures all encounter a bare expression string. Seventeen delimiter pairs in five files suffice for a separate 27/27 run. The strict interpreter has no compatibility switch. Passing an expected-failure matrix is a regression result. It cannot certify the ten failures as passes.

| Corpus | Default strict | Explicit strict |
| --- | --- | --- |
| Released definitions | 17 pass, 10 fail | 17 pass, 10 fail |
| Local delimiter corrections | 27 pass, 0 fail | 27 pass, 0 fail |

No pending or unsupported scenarios. SDK simulation and live Temporal agreed. All 108 live case executions and 15 separate controls replayed with matching serialized results. The controls cover seven probes in both modes plus rejection of unsupported loose mode. Both [mutation witnesses](verification.md) still failed as expected. The live runs used the existing loopback service, no remote service calls from the workflow and no external scripts.

## Which strings are expressions?

The [runtime rule](https://github.com/open-workflow-specification/specification/blob/09ad1deea8a8bb9d34bfded261b14c054dcf92c7/dsl.md#L378-L403) and [evaluation reference](https://github.com/open-workflow-specification/specification/blob/09ad1deea8a8bb9d34bfded261b14c054dcf92c7/dsl-reference.md#L155-L160) require delimiters on all expressions in strict mode. Neither grants an exception when only an expression makes sense. The [workflow](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L100-L109) and [schema](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml#L163-L179) put evaluate.mode at the root and default it to strict. The old runner looked under use and could silently ignore an explicit mode. This runner reads the root and reports loose as unsupported. It also recognizes outer whitespace on delimited expressions while preserving literal whitespace.

| Position | Reference | Released schema | Strict decision |
| --- | --- | --- | --- |
| input.from and output.as | [Input](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L2264) and [output](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L2300) describe transformations | [String or object](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml#L1659-L1690) | A scalar string here denotes an expression. An object is a template whose members can be literals or delimited expressions. A quoted jq object constructor is still a scalar. |
| for.in | [Collection](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L714) | [String or inline array](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml#L705-L717) | The string alternative is an expression. An actual array can contain literal strings. |
| switch case when | [Condition](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L1228) | [Optional string](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml#L1018-L1022) | An expression if present. Omission denotes a default. |
| Task if | [Raw guard](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L284) | [Optional string](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml#L197-L200) | Same delimiter requirement. Supplemental only. |
| Template members and names | [Set](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml#L984-L991) and [catch.as](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L1283) | Object values can be ordinary data. Aliases are names. | Keep a bare .id in a set member literal. Preserve err in catch.as and the URL template tokens. Never parse substituted input again. |

The schema defines a [delimiter pattern](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml#L1833-L1837). None of the four failing positions uses that reference. All original and patched definitions validated structurally in both modes, without format assertions. Structural acceptance supplies no implicit jq evaluation rule.

## Every failing definition

Line numbers refer to the original [feature directory](testdata/features). Each row fails in both strict variants and passes after the indicated wrapping. No other lines change.

| Feature and scenario | Lines | Why the assertion needs evaluation |
| --- | --- | --- |
| call · HTTP With Content Output | 26 | Output .[0] selects a pet object with id, name and status. |
| call · OpenAPI With Content Output | 157 | Output . followed by the length filter is a bare expression. Upstream only checks completion. The supplemental oracle checks the resulting 1. |
| data-flow · Input Filtering | 18 | .user.claims.subject must become the player ID before set. |
| data-flow · Output Filtering | 51 | .id must produce numeric 1. |
| data-flow · Use Non-object Output | 80, 88 | .id feeds the next call. Its quoted object constructor combines $input and the next .id into [1,2]. The first failure masks the second. |
| expression · Error after emitting a value | 117 | The filter must yield 1 then raise boom. Bare syntax prevents evaluation entirely. |
| for · For Task | 21 | .colors must produce the input array to enumerate. |
| switch · Matching case | 18, 21, 24 | The red condition must select setRed. Green and blue are also bare even though the red match short-circuits. |
| switch · Implicit default | 63, 66, 69 | All three comparisons must be false for yellow to end unchanged. |
| switch · Explicit default | 106, 109, 112 | All comparisons must be false for yellow to reach setCustomColor. The default stays unconditional. |

The host reports a bare expression slot as [configuration 400](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#L2133-L2135) when reached. The release does not explicitly assign a diagnostic to missing delimiters. A runtime using expression 400 for this rejection could accidentally satisfy the late-error assertion without evaluating the stream. A runtime treating a bare output filter as literal could satisfy the completion-only OpenAPI assertion. Neither demonstrates the intended filter. The supplemental checks require the actual late error and projected value. The fixture has no general preflight phase. A malformed output filter can therefore fail after a simulated call.

## Reproduction and scope

Run in this module with Git, Go and the [pinned release checkout](README.md). The live setting uses the local Temporal service and local activity doubles. No upstream scripts run.

```sh
OWS_SCHEMA=/tmp/ows-release/schema/workflow.yaml go test -race -count=1 -v -run '^Test(CTK|StrictControls)$' .
OWS_SCHEMA=/tmp/ows-release/schema/workflow.yaml OWS_LIVE=1 go test -race -count=1 -v -run '^Test(CTK|StrictControls)$' .
```

The default subtest feeds original bytes directly to Gherkin. A separate corpus is produced with git apply in a temporary copy. Both digests are pinned before execution. The harness compares all compiled steps after the definition, including input and assertions, plus names and definition step text. The explicit subtest adds only root evaluate.mode=strict after decoding each definition. Those runs are controls. Only upstream/default is the unchanged release score. Both modes must independently reproduce every row of the matrix. Unexpected passes, failures, unsupported cases, pending cases or corrected scores below 27 fail the test.

The earlier [compatibility comparison](https://github.com/tbhb-dev/temporal-interpreter/tree/8a5094400ffa217c736468daec744956ef8f4511/ows) remains reproducible at its own revision. This strict increment uses no loose evaluator. It does not extend protocol coverage or close the wider runtime gaps.

## Upstream check

On 2027-01-01 the [release tags](https://github.com/open-workflow-specification/specification/tags) showed v1.1.0 as the latest numbered release. The [comparison with inspected main](https://github.com/open-workflow-specification/specification/compare/09ad1deea8a8bb9d34bfded261b14c054dcf92c7...65df6bbc0ce656ab843fa7146f9705ac81f28016) contained only a catch.as default change. No CTK diff, published delimiter correction or relevant erratum surfaced in the checked repository, releases or public search. This does not exclude an unmerged discussion. No upstream issue or change was submitted.
