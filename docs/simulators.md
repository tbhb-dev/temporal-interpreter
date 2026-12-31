# Exercising the real clients offline

Use [simhub](../simhub/README.md) for GitHub and [simllm](../simllm/README.md) for the model APIs. Each directory is a self-contained Go module with no external package dependencies. The interpreter's tests import them through local replacements. Either directory can be copied out alone. The production worker and server still use their existing endpoints. Starting a simulator does not redirect a live run.

From the repository root, run each command in a separate terminal.

```sh
(cd simhub && go run ./cmd/simhub)
(cd simllm && go run ./cmd/simllm)
```

Use the [GitHub timeline](http://127.0.0.1:9393/) to inspect deliveries and the [model call ledger](http://127.0.0.1:9394/_sim/calls) to see which scripted turns were consumed. The integration tests below start fresh ephemeral servers. They do not consume either interactive session.

## What the pull owner did

With the [local Compose services](../README.md) up, run the [pull integration test](../cmd/server/simhub_test.go).

```sh
DURABILITY_INTEGRATION=1 go test -count=1 -race -v -run '^TestSimHubPull$' ./cmd/server
```

The test sends signed HTTP deliveries to the webhook receiver and points the Go GitHub client at a simulated repo. It uses the real lookup, NATS subscription, PostgreSQL inbox, Temporal workflow and repair reservation in an isolated schema and queue. The repair is a fixture. No GitHub App credentials, public tunnel or model calls are needed.

1. Open PR #7 at A and fail the first REST lookup with a 503. Assert a pending retry. Bring its deadline forward in SQL to avoid sleeping for the backoff.
2. Hold a green job for A for five virtual seconds. Move to B without delivering its push. Deliver B's failed job twice and release A's success.
3. Check for one repeat, exactly one prepared repair on generation two at B, and `archiveStale` for A. Close the PR and wait for the owner to finish.

That sequence passed under the race detector. It exercises a lost push with a fresh lookup. The browser scenario also freezes reads. A consumer cannot infer B from an API still returning A and a webhook that never arrived. A write precondition or an authoritative reconciliation is essential there.

The browser's seed search found a stale success at seed 5 and reduced 16 steps to four. Opening a pull, delaying a green check, pushing another head and advancing time suffice. That search runs a small example observer. It does not run Temporal. For the interpreter's generation fence across A → B → A, keep running [TestPullRollover](../cmd/server/pull_rollover_test.go) independently.

## What the clients did

On a Mac with the three CLIs, Node and sandbox-exec installed, install the pinned ACP adapters once. Then run the [provider integration test](../internal/runtime/simllm_darwin_test.go).

```sh
pnpm --dir agents install --frozen-lockfile
SIMLLM_INTEGRATION=1 go test -count=1 -race -v -run '^TestSimulatedProvider$' ./internal/runtime
```

Each case creates a new temporary home, work directory and provider. The child process gets explicit fixture credentials and a sandbox that permits outbound TCP only to that provider. ACP uses the worker's stdio client. The prompt asks for “pineapple” and the API sends `MODEL_` and `SIM_37_OK`. The test requires the exact joined marker and a recorded provider call. No provider credits are involved.

| Client | Headless | ACP | API |
| --- | --- | --- | --- |
| Codex CLI 0.180.0 | Passed | codex-acp 2.18.0 passed | Responses |
| Claude Code 2.1.358 | Passed | claude-agent-acp 0.120.1 passed | Messages |
| agy | Passed | Native ACP passed | Gemini |

All six streamed text cases passed repeatedly, including under the race detector. A few details mattered in practice.

* Without a local model catalog, Codex ACP could mix a fallback warning into structured output. The test uses the same synthetic catalog shipped in the [configuration example](../simllm/examples/models.json).
* Claude and agy ACP made background requests. A single global response queue can hand the review verdict to an auxiliary request. Match specific inputs or models before a repeating fallback. [The retry example](../simllm/examples/retry.json) tests this separation.
* agy needed explicit Gemini provider selection in its disposable settings. Closing adapter stdin alone could leave a Claude subprocess running. The test cancels the process group.

Scripted tools, truncated streams and provider errors have [wire tests](../simllm/server_test.go). Real harness tool execution, provider retry policy and a full combined PR-to-agent repair run are still open experiments.

## Portability check

The root Go test pattern stops at nested module boundaries. CI runs the modules separately. For a stronger check, copy them out and disable dependency downloads.

```sh
scratch=$(mktemp -d)
for module in simhub simllm; do
  cp -R "$module" "$scratch/"
  (
    set -e
    cd "$scratch/$module"
    export GOWORK=off GOPROXY=off GOSUMDB=off
    go list -m all
    go test -race -count=1 ./...
    go vet ./...
    go build -o "$scratch/$module-cli" "./cmd/$module"
  ) || exit 1
done
```

Both builds passed this check. Each module listed only itself. The browser checks also covered stepping back to stale reads, generating and shrinking a replay, injecting a 503 and editing a scenario at desktop and mobile widths.
