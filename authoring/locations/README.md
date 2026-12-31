# From a workflow error to an edit

A syntax diagnostic, a source range and an explanation of a computed value answer different questions. We removed a retry expression during editing, then separately exported syntactically valid workflows with a misspelled route. The common checker can name `/steps/retry/on/expired`. Can the host underline the right source?

## While typing

[Parser probes](../editor_test.go) and [Go bindings](bindings_test.go) on the [two waits](../README.md). Native diagnostics in this table use the tools' own numbering. The deletions leave an empty right-hand side at retry or its deadline.

| Go API | What remained after the edit | Extra work |
| --- | --- | --- |
| JSON decoder Token and InputOffset | 30 tokens, stopped at byte offset 317 before the bad value | Keep the stack of keys or use a separate range parser. No suffix recovery here |
| CUE parser.ParseFile with AllErrors | Non-nil file. Could walk review, retry and its deadline. Lost the subsequent escalate label | Retain partial syntax separately from the last valid expansion |
| HCL hclsyntax.ParseConfig | Property and waits blocks available, later step blocks absent. Subject at 9:36–37 | Use the syntax API for editing even when hclsimple cannot decode |
| Jsonnet SnippetToAST | Nil node, structured Loc at 15:12–13 | A separate recovery parser would be needed for structure in this buffer |
| Pkl pkl-go v0.14.0 with Pkl 0.33.2 | EvaluateOutputText returned empty output and EvalError.ErrorOutput with a caret on line 18 in repl:text | This evaluator binding starts Pkl. No editable tree or structured span in this result |
| Dhall dhall-golang/v6 v6.0.2 parser.Parse | Nil term. Error text reports waits.dhall:17:7 at the following comma. Valid input yielded term.Let | Need source annotations or an additional parser to retain expression spans through normalization |

This is one deletion per language. Recovery quality can depend on the next delimiter. In particular the presence of a partial root says little about later siblings. Both additional Go bindings matched the JSON control and its two bad destinations. Pkl's zero-minute error pointed to both the class constraint and the assignment in the rendered message. The shared route typo satisfied the language checks and produced no such message.

## Exact ranges after expansion

The ranges below are zero-based UTF-16 line and character pairs, end exclusive, including quotes. Each test puts 💡 earlier on that line. Derive these positions from the original bytes using the format's offsets. A single emoji occupies four UTF-8 bytes and two UTF-16 units. Do not apply the column of the normalized output to the source.

| Case | Original file and range | What links it to retry |
| --- | --- | --- |
| JSON | waits.json (18,37)–(18,46) | Walk the keys using HCL's JSON ParseExpression and ExprMap alongside normal decoding. Only the second occurrence is the retry edit. This assumes unique literal keys |
| HCL | waits.hcl (5,31)–(5,40) | The existing Go block expander copies the attribute range to both paths. Its implicit 30 has no source token. Offer an insertion at the wait as a separate action |
| CUE | generated.cue (5,33)–(5,42) | LookupPath followed by Source, Pos and End on this literal. Both generated steps share it |
| Jsonnet | waits.jsonnet (6,22)–(6,31) | Candidate only. Walking the desugared object finds one expired expression. The exported path carries no link proving which function call used it |
| Pkl and Dhall | Unresolved | A class default or function body supplied both routes. Exported values contain no origin in these probes. Matching a string in source would guess |

These are edited in-memory versions of the linked fixtures. [The range helper](../generated_test.go) compares the bytes of the input set before using offsets. A leading newline in the main file invalidated the range. Changing only the imported CUE file also invalidated it. For a real cache include the evaluator configuration and external inputs in the revision. A stale diagnostic can be displayed as historical evidence without offering a current edit.

## Primary and related sites

In [generated.cue](../testdata/generated.cue), review and retry both come from a comprehension. The primary edit for a shared typo is the quoted literal. Tell the author it affects both waits. A retry-only change needs a different expression. The generated field at (9,8)–(9,26) is related context and has no distinct retry body.

* Value.Pos alone omitted the imported contributor. Value.Expr exposed two conjuncts. Their field values led to the literal and to [policy.cue](../testdata/policy.cue) (5,17)–(5,23), the string constraint. Editing that constraint would leave the misspelling in place.
* Default returned 30 with the whole field as its source. Inspecting the declaration's starred arm identified policy.cue (4,20)–(4,22). That source shape is specific to this declaration. Do not assume every evaluated default has a distinct surviving Expr operand.
* [TestImportedTemplate](../editor_test.go) generates the same two steps from an imported Jsonnet function. Passing zero identified the assertion in policy.libsonnet at 2:3–34. Switching an external variable selected different typo literals on lines 5 and 6 yet produced byte-identical JSON. Resolving that ambiguity requires tracing evaluation or restricting the template language.

Only CUE and Jsonnet exercised imported definitions and comprehensions here. The JSON control has neither. HCL expansion and its defaults are host code. The Pkl and Dhall binding probes stop at local templates. This comparison covers the named Go APIs, with no language servers or external recovery grammars.

## Reproduce

Use the versions from [the comparison](../README.md) and put Pkl on PATH. From authoring, populate both module caches before the offline run. The nested module isolates the two extra bindings.

```sh
go mod download
(cd locations && go mod download)
GOWORK=off GOPROXY=off go test -race -count=2 -v -run 'Test(IncompleteWait|RouteRanges|GeneratedOrigins|ImportedTemplate)$' .
(cd locations && AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v .)
```
