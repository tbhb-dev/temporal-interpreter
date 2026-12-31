# Temporal workflow interpreter

A standalone spike for afakt. A Go interpreter executes versioned, typed graphs with cycles on Temporal. The first domain is a software factory. The engine has no dependency on afakt.

[Work list](TODO.md) · [Durability experiments](docs/durability.md) · [Temporal roadmap](docs/temporal-roadmap.md) · [Workflow verification](docs/verification.md) · [afakt workflow gaps](docs/afakt-gaps.md) · [Candidate afakt test suite](docs/afakt-tests.md)

[Workflow builder field study](docs/workflow-builders.md) · [Chrome screenshot tour](docs/workflow-builders/tour.md) · [Studio UX checklist](docs/workflow-builders/ux.md)

**[Try the Studio walkthrough](docs/studio.md)** to follow GitHub deliveries, inspect a particular visit, fork a recorded run offline, pin an output and extract a stage.

**[Run the offline simulators](docs/simulators.md)** to replay a dropped GitHub push in [simhub](simhub/README.md) or point Codex, Claude and agy at [scripted model APIs](simllm/README.md). Both directories work independently.

**[Replay a duplicate review](docs/fault-campaign.md)** and see how [faultlab](faultlab/README.md) finds crash points and reduces a failure to one lost reply.

**[Run the Score tree](docs/v2.md#score-tree)** to inspect a recursive MapReduce execution, recover a failed leaf and upgrade a pinned child workflow. See the [flat versus tree measurements](docs/experiments.md#score-tree).

**[Try IR v2](docs/v2.md)** in Studio under **Examples**. Try [selective checks](docs/v2.md#grouped-routes) or [loop exits](docs/v2.md#loop-exits). Build and download a tested patch in the [software factory](docs/v2.md#software-factory), run a [parallel review panel](docs/v2.md#parallel-review-panel), retire an in-flight review, join two builds and race mirrors, try a bounded batch loop or answer a durable Question. [Fork a simulation](docs/verification.md#interactive-debugger) to change an event at a breakpoint. The [type proposal](docs/types-and-dataflow.md) and [events experiment](docs/asynchronous-events.md) explain the design. V1 remains available for the agent and policy workflow.

**[Open the studio](http://127.0.0.1:5173/) · [Temporal UI](http://127.0.0.1:8233/) · [IR and execution model](docs/interpreter.md) · [Experiment log and handoff](docs/experiments.md) · [Agents and security boundaries](docs/agents.md)**

## Try it in two minutes

1. Open the studio. The initial draft is [Issue research](examples/research.json) with [a synthetic issue](examples/issue.json).
2. Switch between **Canvas** and **JSON**. Select a node to inspect its definition. Select an edge or condition row to inspect the decision order and edit a guard or destination. Reconnecting previews the change before validation. Edit record types, scripts and visit limits in JSON. Canvas positions are transient.
3. Select **Validate**, then **Run**. Run saves a content-addressed revision. The default `fixture` agent returns canned text. On the configured Mac, `local-acp` exercises a real detached Git worktree, sandbox, ACP session and GitHub App read without invoking a model.
4. The run waits at `review`. Expand the research event in the trace to inspect the output and RustFS key. Approve, reject, or cancel. Reopen any execution from the sidebar to see its pinned graph.
5. Try [CI and review loop](examples/fix-loop.json) with [the change input](examples/change.json). Choose its saved revision or paste the definition in JSON. The input follows the entry type. Reset input restores the example. Edits persist per input shape until a refresh. Set `reviewPassAt` to 9 to exhaust the two fixes. The third attempt takes the escalation edge. Merge is simulated.

## Try verification without launching an agent

Open **Verify** with the Issue research draft. **Simulate** follows a two-week approval delay instantly. **Verify scenario** explores the declared alternatives. Choose **Research · stale evidence** to see a push invalidate approval. Replay the counterexample on the canvas and save a regression. The two merge presets explore a separate model of the forge.

The offline CLI only needs Go. See [verification](docs/verification.md) for fault schedules, policy cases, bounds and the TLA+ comparison.

```sh
go run ./cmd/flow verify examples/scenarios/research.json examples/research.json examples/issue.json
go run ./cmd/flow verify examples/scenarios/fix-loop.json examples/fix-loop.json examples/change.json
spec/check.sh  # also needs Java, curl and shasum
```

## Run locally

Use Go 1.27.3, Node 26 and pnpm 10, plus Docker Compose. Run commands from the repository root. No afakt checkout, Bazel, or global agent adapter installation is needed.

```sh
docker compose up -d --wait
pnpm --dir web install --frozen-lockfile
pnpm --dir agents install --frozen-lockfile
mkdir -p .bin
go build -o .bin/ ./cmd/...
```

Run these in separate terminals. Start the server first so goose can apply the migrations. If Temporal is still starting, wait for the UI and retry.

```sh
.bin/server
.bin/worker
pnpm --dir web dev
```

For the installed GitHub App, use `mise exec -- .bin/server` instead of the plain server command. Start `mise exec -- .bin/broker` in another terminal for v1 research, the local ACP fixture or a live factory issue read. [Live v2 reviewers](docs/agents.md#live-review-boundary) use native logins and run without the broker. Keep the worker and UI free of App credentials. The server omits the webhook listener when the secret is unset. The research fixture works without a broker, App, tunnel, or sibling checkout. The factory fixture needs the test checkout and macOS sandbox for its real Node tests.

The existing named tunnel and DNS record are already provisioned. Run a connector only when receiving public webhooks. Never point it at the API, UI, or broker.

```sh
cloudflared tunnel --url http://127.0.0.1:8091 run temporal-interpreter-webhook.tbhb.dev
```

Stop host processes with Ctrl-C. Use `docker compose stop` to retain this dev server's Temporal history. The Temporal CLI stores SQLite in its container. Removing or recreating the container discards history. Postgres, NATS and RustFS use named volumes. Losing Temporal history leaves old dashboard rows that can no longer be resumed.

## CLI

The API and CLI speak JSON. These examples use jq to extract identifiers.

```sh
.bin/flow validate examples/research.json
rev=$(.bin/flow save examples/research.json | jq -r .id)
run=$(.bin/flow run "$rev" examples/issue.json fixture | jq -r .id)
.bin/flow list
.bin/flow show "$run" | jq '.status, .events[-1]'
# Once waiting, use the exact step number from the trace.
.bin/flow approve "$run" 5
.bin/flow revisions

loop=$(.bin/flow save examples/fix-loop.json | jq -r .id)
.bin/flow run "$loop" examples/change.json
```

Other commands are `reject ID STEP`, `cancel ID`, and `steer ID "follow-up"`. Steering is best effort while an ACP turn is active. An HTTP success confirms publication only.

## Boundaries

Every listener binds to loopback. The UI uses Vite's same-origin proxy to reach the Go API. The API has no authentication. Run trusted local definitions only.

| Port | Process | Responsibility |
| --- | --- | --- |
| 5173 | Vite / TanStack Start | React Flow, CodeMirror, Radix Themes, IBM Plex |
| 8090 | Go server | Local API under /api, event stream at /api/events |
| 8091 | Separate Go listener and mux | GitHub POST / only, sole Cloudflare origin |
| 8092 | Go broker | Read-only issue requests for the test repo |
| 7233, 8233 | Temporal CLI | Workflow service and UI |
| 55432 | PostgreSQL | Revisions, runs and execution events |
| 4222 | NATS | PR wakes, live notifications, agent chunks and follow-up prompts |
| 19000, 19001 | RustFS | S3 API and console, workflow-io bucket |

The public receiver accepts signed deliveries only for `tbhb-dev/temporal-interpreter-test`. Opening an issue starts the fixture research example. Pull changes, completed Actions jobs and submitted or dismissed reviews drive the [pull owner](docs/afakt-pull.md#dispatching-a-pull-wake). The server pins the bundled graph for each PR. Editing a draft in the browser cannot change a public trigger. Webhooks can prepare fixture repairs only. An operator can explicitly [request a local Codex patch](docs/afakt-pull.md#one-local-repair) or [grant one bounded delivery](docs/afakt-pull.md#reviewed-delivery).

## Verification

```sh
go test ./...
go vet ./...
pnpm --dir web check
pnpm --dir web build
docker compose config --quiet
```

See the [experiment log](docs/experiments.md) for the observed results, reliability limits, and next questions. This is a local prototype. Do not expose the editor, run untrusted scripts, or use production credentials.
