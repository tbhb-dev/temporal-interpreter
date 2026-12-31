# Two waits, one concrete tree

Keep [JSON](waits.json) as the interchange format. [CUE](waits.cue) was the most informative authoring trial for this fragment. Its shared constraint and source positions survived expansion. [Jsonnet](waits.jsonnet) made changing either deadline independent with a small function. Neither exporter established that an answer exists on a particular path.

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

## Static edit costs

Run `uv run --python 3.13 measure.py` with the pinned package and o200k_base vocabulary available. The [counter](measure.py) uses tiktoken 0.12.0. The first column is the whole source read once. Edit cells count complete lines removed / added, including indentation and line endings. For example a zero on the left means pure insertion. Neither measure includes instructions, generated JSON, diagnostics, files opened by an agent or reasoning. Formatting and inline validation costs differ. These figures are not billed usage.

| Source | Full input | Shorter retry | Add route | Zero | Typo | Expired read | Unknown ID |
| --- | ---: | ---: | ---: | ---: | ---: | ---: | ---: |
| JSON | 139 | 8 / 8 | 18 / 38 | 8 / 8 | 16 / 20 | 7 / 12 | 11 / 11 |
| CUE | 119 | 12 / 12 | 0 / 10 | 12 / 12 | 9 / 11 | 4 / 9 | 10 / 10 |
| Jsonnet | 118 | 7 / 7 | 0 / 8 | 7 / 7 | 7 / 9 | 4 / 10 | 15 / 15 |

The JSON route edit also changes two commas. CUE's closed definition already allowed optional withdrawn. Full files after adding the route were 159, 129 and 126 tokens respectively. Reuse mattered more for a shared edit than for changing a number.

## Integration boundary

Go 1.27.3 on macOS arm64. Go list reported these nonstandard package and distinct module counts, including the named library. They measure import closure in this module, not incremental binary size or cold build time.

| Entry point | Packages | Modules | Host work |
| --- | ---: | ---: | --- |
| encoding/json | 0 | 0 | Decode and check the concrete tree |
| cuelang.org/go/cue/cuecontext v0.18.0 | 138 | 12 | Compile one string, require concrete values, marshal and retain positions |
| github.com/google/go-jsonnet v0.22.0 | 12 | 4 | Evaluate one snippet with an empty in-memory importer, decode output |

```sh
for p in encoding/json cuelang.org/go/cue/cuecontext github.com/google/go-jsonnet
do
  go list -deps -f '{{if .Module}}{{.Module.Path}}{{end}}' "$p" |
    awk 'NF {a[$1]=1; n++} END {print n+0, length(a)}'
done
```

No fixture imports, injected variables, directory discovery or clock inputs are needed to build the tree. With cached dependencies and Go proxy disabled the tests also passed under UTC/C and America/New_York/en_US.UTF-8. The host session prevented a fully empty environment run. This is a repeatability observation for these inputs, not sandboxing evidence for arbitrary programs. Keep evaluation outside workflow replay and pin the resulting concrete tree.
