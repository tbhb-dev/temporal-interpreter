# Open Workflow 1.1.0 on Temporal

**Feasible to run the kit. Full runtime conformance remains open.** This separate Go module is test code. It neither registers a production worker nor modifies the existing interpreter. It accepts only the reviewed fixture shapes. Do not use it as a general workflow loader.

[Strict audit](strict.md) · [Case matrix](matrix.md) · [Guard and jq verification](verification.md) · [Replay and delivery](durability.md) · [Normative gaps](requirements.md) · [Pinned release](https://github.com/open-workflow-specification/specification/tree/09ad1deea8a8bb9d34bfded261b14c054dcf92c7/ctk)

The 12 original Apache-2.0 feature files and upstream license are under testdata. Cucumber Go Gherkin parses them and compiles the expanded cases. There are 27 scenarios and no outlines. The harness checks the SHA-256 of their concatenated bytes in filename order. It compares every scenario's observed classification against the recorded matrix. A green regression test means the matrix reproduced, including expected failures. The original files remain pinned. The separately scored [patch](testdata/strict.patch) applies only in a temporary copy.

Run from this directory with Git and Go 1.27.3. The default uses the Temporal SDK test environment. For real executions start the repository's local Temporal service first. The release schema check is optional and independent of runtime scoring. It verifies the schema digest before use.

```sh
go test -race -count=1 -v .
git clone --depth 1 --branch v1.1.0 https://github.com/open-workflow-specification/specification.git /tmp/ows-release
OWS_SCHEMA=/tmp/ows-release/schema/workflow.yaml OWS_LIVE=1 go test -race -count=1 -v -run '^Test(CTK|StrictControls)$' .
```

The runner delegates YAML to go.yaml.in/yaml/v3, jq parsing and execution to gojq, scheduling to Temporal and optional definition validation to jsonschema/v6 with regexp2 for lookahead. It interprets the ordered task lists, flow directives, bindings, task outcomes and Gherkin assertions locally. Object comparisons use JSON values. Expected error fields are a subset, since the expression case supplies only type and status. An unknown task is unsupported. A missing step binding needs implementation. The runner is designed for this pinned vocabulary.

## First blockers

1. [Strict is the default](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#evaluate). The [runtime rules](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl.md#runtime-expressions) require delimited expressions. Ten scenarios rely on bare jq in input.from, output.as, for.in or switch.when. All 27 definitions passed the structural schema check without format assertions. The strict probe reports a configuration fault for a bare expression in an expression slot, a diagnostic choice. Unchanged strict scored 17/27. A separate delimiter-only corpus scored 27/27 under the same strict runner. [The audit](strict.md) covers each failure and the historical compatibility comparison.
2. No released case tests a false task guard or actually retries. Try compares a simulated 404 against filters for 404 and 503. The two tests do not specify a complete remote fixture. The local Petstore handles IDs 1 and 2, available status and a missing name lookup. The OpenAPI double maps two operation IDs to these same local operations. Basic authentication checks agreement of the interpolated path with the supplied public example parameters. It does not test a network handshake. Emit returns a local CloudEvent. No external request, real secret, arbitrary script or command runs.
3. [Retry prose](https://github.com/open-workflow-specification/specification/blob/v1.1.0/dsl-reference.md#retry-limit) describes maximum attempts. [The schema](https://github.com/open-workflow-specification/specification/blob/v1.1.0/schema/workflow.yaml#L1754-L1766) describes retry attempts. A count of one on a 503 followed by success distinguishes these readings. The probe permits one retry after the initial attempt. This is an explicit choice.
4. [Retry duration](verification.md#retry-duration-ambiguity) also differs. Two four-second retries succeed with five seconds each and time out with five seconds shared. The supplemental fixture defaults to the schema reading.

## Minimal witnesses

Under a standard 1.1.0 document header the following task list and input `{"id":7}` suffice. A bare filter cannot yield the required 7 in the strict probe. Replacing only the filter with `${ .id }` would remove the conflict. The released files remain unchanged.

```yaml
do:
  - read:
      input: {from: .id}
      set: {value: '${ . }'}
```

[Raw guard and retry probes](semantics_test.go) run separately. A false guard passes the raw object through even though the absent payload would fault input transformation. The trace contains one skipped visit and zero attempts. On true, the input transform precedes set. Expression-looking user data remains data. A missing payload on true faults before the operation. A single try visit binds the payload once, then retries its body on a matching 503. Both calls receive the same petId. Two 503s exhaust the chosen budget. For these probes SDK activity attempts are capped at one to keep infrastructure retries separate.

No definition extension was needed to record skipped visits or retain the bound try input. The visit numbering, exposed trace and wrapper retry accounting are host instrumentation. The kit does not require them. Retrying the body creates two child visits. Re-evaluating a child that reads mutable context or an external resource could change its arguments. Stable arbitrary arguments across retries, per-phase budgets and custom skip outputs would need additional policy.
