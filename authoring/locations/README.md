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

### Can I still jump to the expiry target?

From `authoring`, run `GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^TestDeadlineRecovery$'` with cached modules. [The recovery matrix](../editor_test.go) edits only the retry deadline. Keep the inline braces or move the assignment to a line of its own between them. Look for the retry declaration and the two following destinations in the current syntax tree. Separately try expansion and, when possible, the shared workflow checks.

| Deadline buffer | CUE inline / multiline | HCL inline / multiline | Expansion |
| --- | --- | --- | --- |
| Empty expression | neither / neither | neither / both | Both fail |
| `5 +` | neither / neither | neither / both | Both fail |
| `(` | neither / neither | neither / neither | Both fail |
| `0` | both / both | both / both | CUE rejects zero. HCL expands and the checker flags `steps.retry.withinMinutes` |
| `5` | both / both | both / both | Both pass |

Both and neither count the later declarations checkRevision and escalate. Retry itself survived in all 20 cases. The HCL probe sliced every recovered destination label by its original byte range and checked the quoted spelling. With multiline HCL, an editor could still locate both destinations after a trailing plus. One opening parenthesis lost both. CUE retained neither destination for any incomplete expression in this fixture.

Missing destinations in a partial parse are weak evidence of a broken route. A previous successful expansion can still help with navigation if the editor keeps its revision visible. These probes reparse complete buffers with CUE 0.18.0 and HCL 2.25.0. They measure no incremental editing latency.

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

CUE and Jsonnet exercised imported definitions and comprehensions together here. The JSON control has neither. HCL expansion and its defaults are host code. The [import follow-up](#which-policy-did-the-go-binding-read) exercises local Pkl and Dhall imports with two explicit uses. This comparison covers the named Go APIs, with no language servers or external recovery grammars.

## Reproduce

Use the versions from [the comparison](../README.md) and put Pkl on PATH. From authoring, populate both module caches before the offline run. The nested module isolates the two extra bindings.

```sh
go mod download
(cd locations && go mod download)
GOWORK=off GOPROXY=off go test -race -count=2 -v -run 'Test(IncompleteWait|RouteRanges|GeneratedOrigins|ImportedTemplate)$' .
(cd locations && AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v .)
```

## Underlining score inside a workflow guard

[The guard test](../guard_test.go) holds the workflow string fixed at `review.score >= 3`. Assume the workflow checker reports decoded bytes [7,12) in retry. None of the configuration languages interprets that comparison. A pair of fields named review and retry isolates reuse from all other wait syntax.

All six formats produced both strings literally and with escapes. The second spelling is `"re\u0076iew.\u0073core >= 3"` with braced escapes in Pkl. The first escape shifts the start. The second changes the length of the underline. Applying the decoded offsets directly inside the quotes failed on every escaped literal where we had a range.

| Source | Reuse and mapping work | Plain → escaped range on line zero | Replace the guard with numeric 3 |
| --- | --- | --- | --- |
| JSON | Two independent literals. Select the second value in the fixed object using HCL's JSON parser | [46,51) → [61,71) | Number exported |
| CUE | Follow retry by ReferencePath to #G, then select the literal side of the string conjunction. Its Source covered the whole declaration | [21,26) → [26,36) | Rejected by string constraint |
| Jsonnet | Take the sole local binding's literal for this known template. The VM output alone cannot prove the binding | [18,23) → [23,33) | Number exported |
| HCL | Go expands one attribute twice and retains its expression range | [16,21) → [21,31) | hclsimple silently converted it to "3". Evaluating the source expression separately still reported number |
| Pkl | One typed local, no origin returned by JSON export | Unresolved | Rejected by String |
| Dhall | One typed let, no origin returned by JSON export | Unresolved | Rejected by Text |

The four mapped cases translate decoded byte boundaries to raw positions by decoding each source character, check the complete literal against the exported guard and reject a changed buffer. The test covers these spellings only. A general editor needs language-specific decoding, including any interpolation and multiline handling. An edit to a shared declaration affects both sites.

**Where one underline fails.** Concatenating `"review.sc"` and `"ore >= 3"` in CUE, Jsonnet, Pkl and Dhall gave the same guard without a contiguous score token anywhere. Highlight the producing expression if known, or keep a path-only diagnostic. Precise disjoint highlights need origin tracking through the computation. Sharing a single literal avoids this particular cost. String constraints can reject the wrong type but cannot tell whether score exists.

From authoring with both external exporters on PATH, run `AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v -run 'Test(GuardSource|SplitGuard)$' .`.

## Can the editor fix just the primary location?

[GeneratedEdit](../generated_test.go) changes only the imported expired constraint in the [generated waits](../testdata/generated.cue). Start with the same misspelled target in both files. Compare a fixed string in policy.cue with a default that permits another string.

```sh
GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^TestGenerated(Edit|Origins)$' .
```

Run from authoring. Both exports were byte-identical. Both reported two bad destinations. For retry, Value.Pos returned generated.cue:6:36 and Source returned a literal in each case. The shared source contains 💡 before the token. Converting its byte offsets to zero-based UTF-16 gave generated.cue (5,33)–(5,42). Expr exposed an AND with two source fields in each case.

Follow each field's value, descending through the starred arm for the default. Check the half-open ranges against the exact quoted text. Replace only those ranges with `"escalate"`, rebuild both files together and run the workflow checks on successful exports.

| Imported constraint | Literal in policy.cue | Edit generated.cue alone | Edit policy.cue alone | Edit both |
| --- | --- | --- | --- | --- |
| `"escalte"` | (5,17)–(5,26) | Conflict | Conflict | Both routes fixed |
| `*"escalte" \| string` | (5,18)–(5,27) | Both routes fixed | Both errors remain | Both routes fixed |

A precise underline can still be a poor automatic fix. In the first row neither individual edit produces a tree. In the second, changing only the import leaves the explicit value in place. Here a preview can test the local edit and point to the related policy when it conflicts. Applying an imported change could also affect other definitions outside these two waits. This experiment measures scripted substitutions in a known syntax shape. It does not infer permission to edit a shared policy, implement a general CUE refactoring or count human corrections.

## Which policy did the Go binding read?

[Imports test](imports_test.go) moves the shared Pkl classes or Dhall wait function into a local policy file. Keep both wait instances in the entry file. Compare the whole exported tree with the original JSON and a control where both expired edges point to escalte. Run from authoring/locations with Pkl 0.33.2 on PATH.

```sh
AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=3 -v -run '^Test(Dhall|Pkl)Origin$' .
```

**Dhall.** Pass an absolute entry path. The entry imports ./policy.dhall. Put the correct policy beside it and a second policy with the typo in a different temporary directory. Run from that second directory. In dhall-golang/v6 v6.0.2 the two Go paths returned different trees from the same entry file.

| Go call sequence | Destination in both waits |
| --- | --- |
| dhall.UnmarshalFile(path, &value) | escalte from the working directory |
| parser.ParseFile(path), imports.Load(tree, term.LocalFile(path)), core.TypeOf, core.Eval, dhall.Decode | escalate from the entry directory |

The high-level path calls imports.Load without a source ancestor in this version. Passing one explicitly supplies the origin for relative imports. Delete the imported literal, leaving a 💡 comment, and load the same parsed entry again with that origin. The parse error identified policy.dhall at 8:11, the following brace. There was no quoted value left to select. An absolute entry name alone was insufficient to reproduce the tree.

**Pkl.** In pkl-go v0.14.0 use FileSource, a temporary root, local file and Pkl modules and the output format property. Evaluate the valid entry, then replace just the expired default in policy.pkl with a typo after a 💡 comment. The same evaluator returned byte-identical original JSON. Giving it another entry filename with identical source still returned the old value. A new evaluator reading the original path returned the edited JSON. Replacing the imported string with the integer 3 and creating a fresh evaluator reported policy.pkl, line 3, with carets for the type and expression.

A type or parse failure can identify an imported file. The successfully exported misspelled target still came without a semantic source range in either binding. These observations support pinning both the import base and the imported bytes, and checking evaluator lifetime when previewing a revision. They cover local files, two explicit uses and one changed dependency. They do not establish cache behavior for other APIs or versions.

### Jsonnet also remembers a missing file

[JsonnetImporter](../importer_test.go) extracts the existing wait function into policy.libsonnet in a temporary directory. The entry imports it by relative path. Run EvaluateFile from another empty directory with an absolute entry path. First evaluate with a valid policy or with the import missing. Then put the same edited policy on disk in both cases. Its expired destination is deliberately misspelled. Compare every successful tree with the corresponding JSON control.

```sh
GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^TestJsonnetImporter$' .
```

Run from authoring. With go-jsonnet v0.22.0, the following results depended on the importer instance.

| After the edit | Previously valid | Previously absent |
| --- | --- | --- |
| Same VM and FileImporter | escalate | Missing |
| Reinstall same FileImporter | escalate | Missing |
| New VM with old FileImporter | escalate | Missing |
| Original VM with new FileImporter | escalte | escalte |
| New VM with new default importer | escalte | escalte |

The old importer retained both a successful lookup and a miss. For these edits, replacing the importer was sufficient on the original VM. A new VM with the old importer still served the earlier revision.

A separate fresh EvaluateAnonymousSnippet call with the same absolute name and source failed to resolve the relative import. Its diagnostic displayed waits.jsonnet:1:14–39. The displayed filename gives an error location without establishing the import base. The [in-memory fixture](../editor_test.go) instead maps the import name explicitly. These are local tests with fixed source files, no search path additions and no network imports.

## A wait disappears after a rename

[WaitLabel and GeneratedLabel](../labels_test.go) rename retry to _retry. A leading underscore is allowed by the v2 [identifier expression](../../internal/ir/types.go) used for [node IDs](../../internal/ir/compile.go). The two-wait fixture represents steps as object keys. This checks the authoring step before any conversion to nodes.

```sh
AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^Test(Wait|Generated)Label$' .
```

Run from authoring with the pinned CLIs. Compare the complete exported tree to JSON after changing only the name.

| Source edit | Result |
| --- | --- |
| JSON, Jsonnet, HCL, Pkl and Dhall | Kept both waits and matched the renamed control |
| CUE field `_retry: review & {withinMinutes: 5}` | Valid export, exactly the renamed wait absent |
| CUE field `"_retry": review & {withinMinutes: 5}` | Matched the renamed control |
| CUE comprehension over the renamed string with a quoted interpolated key | Kept both generated waits. The field position was generated.cue:10:9 |

The unquoted CUE label is hidden. The common checker reported no issues because no other step refers to retry in this fragment. Checking only diagnostics would miss the deletion.

A second trap survives quoting. Looking up the visible key by parsing `steps._retry.on.expired` produced a hidden-label error with Exists still true. Check Err and construct the path from string selectors. Using cue.MakePath with cue.Str for each component recovered escalate and its original waits.cue:16:22 location. This one label illustrates a mismatch between a workflow name, a source identifier and a lookup expression. It does not establish a naming convention for afakt.

## Which deadline does the bound constrain?

Change only the imported policy supplying the two generated waits. Correct the unrelated route typo for the export trial. Compare inheriting the default with assigning both waits an explicit five minutes. See the [tests](../generated_test.go) and the [target range](../README.md#validate-minutes-before-converting-to-seconds).

```sh
# From authoring
GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^Test(ImportedDeadline|PolicyDefault)$' .
```

| CUE expression in the policy | Both inherit | Both override |
| --- | --- | --- |
| `*1441 \| (int & >0 & <=1440)` | 1441 exported | 5 exported |
| `(*1441 \| int) & >0 & <=1440` | Incomplete, no JSON | 5 exported |
| `(*1440 \| int) & >0 & <=1440` | 1440 exported | 5 exported |

In the first row the literal is a separate allowed choice. In the second row the bound discards that choice and leaves a range with no concrete value. CUE reported an incomplete review deadline at generated.cue line 10 column 20 and policy.cue line 5 column 20. These point at the generated use and the expression. A successful export with overrides says little about an unused default.

For an independent policy check, name the value and validate that definition directly with the CUE Go API.

```cue
#Minutes: int & >0 & <=1440
#Default: #Minutes & 1441
#Wait: withinMinutes: *#Default | #Minutes
```

Looking up #Default and requiring a concrete value identified the bad literal at policy.cue line 10 column 22 and the related bound at line 9 column 22 in the test file (one-based). Changing the literal to 1440 passed and supplied retry with 1440. This extra check fits a policy whose defaults must stand on their own. A workflow-only check can focus on the values actually used.

## A wait name that fails only inside a template

Rename retry to each of `in`, `true`, `false` and `null` in the two-wait [sources](../labels_test.go). Compare each export with JSON using the same string key. Separately use those names as v2 select IDs and forward the chosen event into a record [two ways](../../internal/ir/wait_keyword_test.go).

```sh
# From authoring with the external tools on PATH
AUTHORING_CLI=1 GOWORK=off GOPROXY=off go test -race -v -count=1 -run '^TestKeywordLabel$' .
(cd .. && go test -race -v -count=1 ./internal/ir -run '^TestWaitKeyword$')
```

| Source | Replace just the characters in retry | Quote the declaration |
| --- | --- | --- |
| JSON and HCL | All four matched inside existing double quotes | Already quoted |
| CUE | All four matched | Double quotes also matched |
| Jsonnet | All four rejected at line 15 column 5 | Double quotes matched |
| Pkl | All four rejected | Backticks matched |
| Dhall | Only in rejected | Backticks matched |

Of 40 source variants, 31 produced the exact renamed tree. Each name can be expressed in all six examples. The resulting strings have no record of their quoting.

For a wait called true, these two bindings both aim to send the selected event.

```json
{"ref":"nodes.true.output.event"}
```

```json
{"template":"${nodes.true.output.event}"}
```

All four direct references compiled, delivered answered and recorded source step 1. All four templates failed to compile. The error identified /nodes/1/routes/0 under /send/fields/event and pointed to line 1 column 7 of the embedded CEL expression, the first character after `nodes.`. The column excludes the interpolation opener and surrounding JSON. A diagnostic should point to the use and relate it to the producer declaration. Quoting only the declaration upstream preserves the same failing string.

The controls retry, if, for, let and _retry passed in both binding forms. A list of keywords from just one authoring language would misclassify these cases. This trial tests the current template evaluator and separate source examples. No automatic translation or new naming rule was introduced.

### Same compiler diagnostic, three different edits

Run `go test -race -count=5 -v ./internal/ir -run '^TestWaitKeywordLocation$'` from the repository root. Put `${'💡' + nodes.true.output.event}` in the template twice and give one copy an extra dollar sign. The copy starting with two dollar signs is literal text. Swap which copy is live. Then spell both occurrences of true as `\u0074rue` in the JSON.

The complete compiler errors were identical. All named the same binding and CEL line 1 column 13. Twelve Unicode code points precede the token in the expression. The bulb takes four UTF-8 bytes and two UTF-16 units. Here are the correct half-open ranges on zero-based line 2 of the [test graph](../../internal/ir/wait_keyword_test.go).

| Live copy | JSON spelling | Bytes | UTF-16 |
| --- | --- | --- | --- |
| First | true | [146,150) | [144,148) |
| Second | true | [183,187) | [179,183) |
| Second | escaped | [188,197) | [184,193) |

Rename the producer and its entry route to retry. Try changing just the first or just the last occurrence in the template. In each pair only the edit at the listed range compiled. The first two buffers even have the same byte length. Neither the error text nor a search for the decoded expression distinguishes the primary site. Keep the interpolation’s start during template scanning, map through JSON escapes and check the buffer revision before editing. The test probes both candidates in a known graph. It supplies no general source mapper.

## Two suggested fixes at the same location

Run `GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^TestGeneratedRouteFix$' .` from authoring. [The test](../generated_test.go) adds an archive step to [the generated fixture](../testdata/generated.cue). Specify two desired fixes. The first wait should escalate on expiry and the retry should archive. Both error paths identify exactly the same quoted literal in generated.cue. Apply either suggested replacement once, then re-export and check both paths. Compare two edits that move the decision into the comprehension. Finally add recheck to the list of wait names.

| Edit | review | retry | recheck added later |
| --- | --- | --- | --- |
| Replace shared literal with escalate | escalate | escalate | escalate |
| Replace shared literal with archive | archive | archive | archive |
| Default to escalate, constrain retry | escalate | archive | escalate |
| Constrain both names explicitly | escalate | archive | incomplete string at steps.recheck.on.expired |

All four two-wait exports passed the workflow checks. Both single substitutions removed both diagnostics and missed one requested change. A useful preview would group suggestions by source range and compare their desired values before applying one. A post-edit check needs the intended value for **each expanded path**.

The last two exports were byte-identical before adding recheck. In both cases the shared expired field became a string constraint. The default variant placed the following inside the generated field alongside #Shared.

```cue
on: expired: *"escalate" | string
if name == "retry" {on: expired: "archive"}
```

The explicit variant used a separate condition for each known name. The Go API returned Value.Pos in policy.cue for the defaulted review and recheck, even though that file only requires a string. Retry pointed into generated.cue. Both explicit destinations pointed into generated.cue. This is another reason to inspect contributors before offering an edit. The edits are scripted against a fixed comprehension. No third-wait policy is implied by the original JSON.

## Does an unmapped deadline need an insertion?

[Five HCL spellings](../blocks_test.go) exported exactly the same JSON with review at 30 minutes and retry at five. Set only review to 20. Use the syntax tree to find the assignment before deciding whether to insert text. From `authoring`, run `GOWORK=off GOPROXY=off go test -race -count=2 -v -run '^TestBlockDefaultOrigin$'`.

| Review expression | Existing expansion map has a range | Current syntax edit in waits.hcl |
| --- | --- | --- |
| Omitted | No | Insert before closing brace at (7,28) |
| `null` | No | Replace (7,44)–(7,48) |
| `30` | Yes | Replace (7,44)–(7,46) |
| `5 * 6` | Yes | Replace (7,44)–(7,49) |
| `true ? 30 : 5` | Yes | Replace (7,44)–(7,57) |

The fixture decodes the optional attribute into a pointer. Omission and explicit null both left it nil. The host applied 30 and skipped the source map entry. Appending a new assignment after null failed with “Invalid single-argument block definition” on line 8. Looking up the attribute in the current block distinguished the two cases. Removing the null assignment invalidated its old range despite preserving the exported tree.

Each range is zero-based UTF-16 with an exclusive end. The inputs use CRLF and put a 💡 comment before the edit. All five patched files matched the full control tree with one changed deadline. The test replaces the entire arithmetic or conditional expression. That discards authored logic and should be presented as an explicit override. The parser can locate the expression without establishing which operand the author wanted to edit.
