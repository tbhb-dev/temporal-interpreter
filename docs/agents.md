# Agent execution and ingress

## Modes

| Provider | What happens | Verified |
| --- | --- | --- |
| fixture | Returns deterministic text inside the activity | Full run, default for browser and webhook |
| factory-acp | Codex build, local Node checks and three concurrent patch reviews | One issue completed with independent Claude and agy approvals |
| local-acp | Node test double reads the detached checkout and counts results from the issue broker | Full run through sandbox, ACP, GitHub App and approval |
| codex-acp | [Codex ACP 2.18.0](https://github.com/agentclientprotocol/codex-acp/releases/tag/v2.18.0) | Native login and one successful sandboxed Review turn |
| claude-acp | [Claude Agent ACP 0.120.1](https://github.com/agentclientprotocol/claude-agent-acp/releases/tag/v0.120.1) | Native login and a counted sandboxed Review verdict |
| agy-acp | Native agy acp, installed agy 1.6.6 | Native login and a counted sandboxed Review verdict |
| codex, claude, agy | Headless CLI entry points | Wired, no live turn verified |

The two upstream adapter releases were checked on 2026-12-30 and pinned in [agents/package.json](../agents/package.json). The Node adapters are installed separately from the web app. The worker resolves their entry points from the project, and uses the installed agy executable on PATH.

## Live review boundary

[Versioned review](v2.md#versioned-review) defaults to a twelve-second fixture. The local ACP test double returns a structured verdict after reading the pinned worktree. Its review path skips the GitHub request. Browser verification and the test suite use no paid provider.

Select `codex-acp`, `claude-acp` or `agy-acp` for a live model turn. The server pins the sibling test repository commit before launching. The worker runs `git ls-tree -rl` against that exact commit and sends the subject and a manifest of at most 16 KiB. This includes paths, blob IDs and sizes. The reviewer starts in an empty directory, with no checkout or project hooks. A verdict assesses the manifest and cannot establish source correctness. Keep private data out of this example. The unauthenticated API must stay on loopback. Graph definitions and webhook deliveries cannot choose a live provider.

The [parallel review panel](v2.md#parallel-review-panel) uses the same sandbox per branch. Only the explicit `panel-acp` provider can launch live reviewers there. The API pins one checkout commit for all three. Agent text streams on separate `runs.ID.output-codex`, `runs.ID.output-claude` and `runs.ID.output-agy` subjects. Partial text is transient. Reopening an execution reloads the durable vote and note from PostgreSQL.

### Factory boundary

The [factory](v2.md#software-factory) is restricted to the test repository and issue 1. Run the normal worker with Node 26 on macOS. For live work install the pinned adapters, sign in to each provider and run `mise exec -- .bin/broker` separately. The worker uses the broker for one fixed issue path. No ACP prompt contains the broker key. The worker snapshots the title and body once. An edit to the GitHub issue after that read does not refresh a run.

The builder gets the issue and tests in its prompt and returns a JSON object containing module source. Reviewers get the issue body, test output, base revision and exact patch. Each provider uses its own native login and scratch directory. The host creates both files in a disposable detached Git worktree, refuses existing paths and stores the resulting patch. The fixture replaces issue and agent responses while exercising the same Git and Node path.

Test checks the digest, applies the patch in a fresh checkout and launches Node with the [test sandbox](../internal/runtime/test-js.sb), a minimal environment, a five-second deadline and an 8 KiB output cap. The profile permits reads of the two named files in the checkout. It gives the module no network, provider login or child process access. The module and assertions share a JavaScript process. A hostile implementation could fake the expected output. Keep this experiment scoped to the disposable test repository. A stronger oracle would compare returned values outside the process under test.

### Tested macOS sandbox permissions

The [common profile](../internal/runtime/review.sb) and [launcher](../internal/runtime/sandbox.go) start from deny by default plus Apple's system rules. They allow system files, filesystem metadata, the selected runtime, a private scratch directory, DNS and trust services, and outbound port 443. The port rule permits **any destination on 443**. There is no shell, GitHub broker token, steering or external MCP server. The worker declines ACP permission requests. Each attempt has a five-minute limit and heartbeats. Cancellation targets the process group so adapter children cannot keep writing during cleanup.

| Reviewer | Additional access and settings | What exposed the dependency |
| --- | --- | --- |
| Codex | Node, adapter packages, Codex CLI and a read-only link from scratch to `~/.codex/auth.json`. Ephemeral read-only session with web search disabled. | App-server routing and rate-limit calls needed the system CA bundle and trust services. |
| Claude | Node, adapter packages and Claude Code 2.1.358. Native `USER` and `HOME`, scratch `CLAUDE_CODE_TMPDIR`, Apple’s `/usr/bin/security` helper and `com.apple.securityd.xpc`. The login keychain file read rule requires an Apple platform binary. | CLI login status could succeed with the wrong auth method. Check for the subscription through ACP. Claude's SDK options disable tools, settings sources, session persistence and permission bypass. |
| agy | Native `agy acp`, a read-only link to the CLI OAuth login and a loopback TCP listener for the embedded language server. Default customizations and telemetry disabled. | Session creation failed on an ephemeral loopback bind. It worked without a general outbound loopback exception. No Node or adapter directory needed. |

These are tested permissions on one Mac. They are not a proof of minimum privilege. Claude has its real home path, while personal settings and history remain outside the read rules. The worker never parses a provider credential or forwards `CLAUDE_CODE_OAUTH_TOKEN`. Treat the CLIs and adapters as trusted. The Apple helper is a capability in its own right and the sandbox does not restrict its arguments or Keychain queries to one item. Login refresh may require running the ordinary CLI outside the sandbox. See [Claude Code authentication](https://code.claude.com/docs/en/authentication) for supported credential stores.

After changing a CLI, adapter or profile, run this from the repo root on a configured Mac.

```sh
CHECK_NATIVE_ACP=1 go test -count=1 -v ./internal/runtime -run TestNativeReviewSessions
```

The [opt-in check](../internal/runtime/review_sandbox_test.go) starts real sessions and uses the network. It sends no review task. For Claude it uses the pinned adapter's local `/usage` command and checks for subscription information without logging the reply. For Codex and agy it checks session creation only. To verify an actual verdict, run [Versioned review](v2.md#versioned-review) with a live provider. That can consume credits. See the [experiment log](experiments.md#2026-12-30--claude-and-agy-over-acp) for the results.

## Process boundary

For v1 research and the local ACP test double, the [activity](../internal/runtime/agent.go) creates a detached worktree of the sibling temporal-interpreter-test repository at its current HEAD. Override TEST_REPO with a trusted test checkout. An agent invocation gets a fresh scratch home and a read-only worktree. The worker removes them on return. A host crash may leave a worktree registered. Inspect with git worktree list before cleanup.

The original [macOS profile](../internal/runtime/agent.sb) starts from deny-by-default and imports Apple's common system rules. It allows runtime and adapter reads, scratch writes, process startup and local broker access. The launcher passes an explicit environment and no GitHub App private key, installation token or webhook secret. Sandbox startup failure fails the activity. There is no fallback to unrestricted execution. This is a prototype on the current macOS build. There is no Linux sandbox or claim of adversarial containment.

The ACP client uses newline-delimited JSON-RPC. It initializes protocol 1, creates a session with no external MCP servers, submits a text prompt and collects agent text chunks. Permission requests are declined. The first prompt and up to four queued follow-ups share one session. A five-minute activity limit, heartbeats, and a 64 KiB text cap bound the normal path. Cancellation ends the subprocess through its context. A graceful ACP cancel negotiation remains open.

NATS carries runs.ID.events, runs.ID.output and runs.ID.steer. The API streams updates to the browser via SSE. A follow-up posted during an active turn can become the next prompt. There is no durable steering inbox, delivery acknowledgement or vendor-specific mid-turn steering. JetStream is enabled in Compose. This first implementation uses core NATS.

## ACP identity and trailers

The [identity package](../internal/identity/identity.go) implements the subset of the legacy `tbhbdev` convention used by this experiment. It has no runtime dependency on afakt or the legacy CLI. Normal Git hooks still run on the test clone.

**Who wrote this?** A workflow ID identifies the whole panel. Each sandbox launch gets a different random ID on the host. Steering on an existing ACP session keeps the same launch. The host stores the first 16 lowercase hexadecimal digits of SHA-256 for both the launch and ACP session IDs, with the `sha-256-64:` prefix. These are correlation keys. They do not prove who controlled a provider account. The ACP session ID need not be the native harness's root session ID.

| Field | Evidence |
| --- | --- |
| Harness | The worker selects `codex`, `claude-code` or `antigravity` from the launch configuration. |
| Version | ACP initialization reports the adapter version. Studio shows it separately because it may differ from the executable's version. |
| Model and effort | Session configuration and updates supply the selected model and reasoning effort. The host qualifies recognized model families by provider. Claude can report `default` at startup. A single model in the completed turn's usage can resolve it. Multiple models or a model change make attribution ambiguous. |
| Subject | The pinned commit for a worktree, manifest or build. Patch reviewers get the digest of the actual diff they saw. |

After a successful ACP exchange the host writes an [agent session](../migrations/006_agent_sessions.sql) before accepting its result. The run inspector shows the observation, including the exact trailer when available. An incomplete identity or local fixture never produces a publishable trailer. The model returns only source or a verdict and note. The host links the recorded launch to its output. That link stays out of graph-visible votes and repair prompts. A crash during the exchange can leave a claimed activity without a session record. The existing paid-work claim still prevents automatic redelivery.

The live delivery path adds the builder's `Generated-by` line to the commit, verifies it after hooks, and checks it again before push. It looks up both reviewers by launch, workflow, seat, operation and full diff digest. The spike requires three distinct launches, ACP sessions and model providers for the builder and two reviewers. A missing identity blocks publication. This stricter rule applies at the live write boundary. Offline panels continue to support fixtures.

**Reproduction.** On a configured local stack the following runs a sandboxed fixture and shows the audit record without using a model. The last command opens the three native adapters with their local logins and sends no prompt.

```sh
rev=$(.bin/flow save examples/review.json | jq -r .id)
run=$(.bin/flow run "$rev" examples/subject.json local-acp | jq -r .id)
# After the run finishes
.bin/flow show "$run" | jq '{agents, reviewer: .review.agentRun}'
CHECK_NATIVE_ACP=setup go test -count=1 -run TestNativeReviewSessions ./internal/runtime
```

Use `PULL_INTEGRATION=1 go test -race -count=1 ./internal/identity ./internal/review ./internal/runtime ./cmd/server` to exercise the temporary Git and PostgreSQL attribution checks, including a replaced trailer, stale subject and unrelated workflow. The tests never submit a GitHub review. The [loopback Reviews App trial](simulators.md#reviews-app-on-loopback) models publication and reconciliation. Live App publication, verifying all PR authors and reconciling GitHub's own review decision remain open.

### Who contributed before the tip?

On macOS with local PostgreSQL run `PULL_INTEGRATION=1 go test -race -count=2 -v ./internal/runtime -run '^Test(AuthorHistory|DeliveryAttribution)$'`. The [range test](../internal/runtime/author_history_test.go) creates disposable Git histories and stores synthetic launch records through the existing session writer. Each reviewer is bound to the digest of the full base-to-tip diff. The current [delivery identity check](../internal/runtime/delivery.go) accepted the final builder and both reviewers in all eight cases.

The comparison assumes a trusted commit-to-launch map. For every commit reachable from the tip beyond the base, resolve the mapped builder against the workflow, operation, node and parent. Compare the actual trailer with the host record. Check that builder against both reviewers using the same independence predicate. Authors may share a provider with each other.

| Earlier contribution | Range decision |
| --- | --- |
| Same provider as final builder, independent of both reviewers | Eligible |
| Earlier author and reviewer both use Anthropic in separate sessions | Overlap |
| Earlier author and reviewer share a session identifier | Overlap |
| Earlier harness differs but its model and the reviewer both use Google | Overlap |
| No mapping despite a plausible trailer | Unknown |
| Trailer copied from a different recorded launch | Unverified |
| Reviewer provider contributed earlier, final builder replaced all its text | Overlap |
| Earlier contribution is in the base itself | Eligible |

A range rule answers whether a provider participated in the proposed history. It can exclude a reviewer even when no contributed lines remain. A rule concerned with the surviving diff would need different evidence. Moving the base also changes the set under review.

**Limits.** This isolates attribution. The map is supplied by the fixture. Session metadata and trailers alone cannot establish a historical mapping. The histories are linear with one recorded builder per commit. No merge commits, rewrites, coauthors, provider accounts, actual model sessions or publication are exercised.

## Rechecking a stored tool proposal

Run `DURABILITY_INTEGRATION=1 go test -race -count=3 -v ./cmd/server -run '^TestToolTurn$'` with Compose. The [fixture](../cmd/server/tool_turn_test.go) stores one synthetic turn before dispatch. Only a typed Research proposal can request an effect. Its destination records a row in another transaction. No native tool or provider runs.

The host stores the raw proposal, intent, evidence digest, Cedar policy text, deciding rule and status. A fixture approval binds the turn key and all those inputs. Reopen the row on every dispatch. Verify the binding, evaluate the host policy with current facts, and reconcile any prior destination receipt. Repeat dispatch for each case.

| Change | Result | Destination rows |
| --- | --- | ---: |
| Final text | Final | 0 |
| Unknown tool, numeric repo or proposed approval field | Invalid | 0 |
| Disallowed repository without a graph policy node | Denied by host | 0 |
| No approval | Pending | 0 |
| Changed intent, evidence or policy bytes | Stale | 0 |
| Policy revoked before dispatch | Denied | 0 |
| Duplicate dispatch or lost result with current evidence | Done | 1 |
| Lost result then policy revoked | Retired, previous effect still recorded | 1 |
| Live grant checked at destination | Done | 1 |
| Grant revoked after final host check | Done | 1 |
| Same timing with a locked destination check | Denied | 0 |

The host check catches changes visible before dispatch. In the last two cases the host saw a live grant. The driver then committed revocation before the insert. The destination that selected the live grant under a row lock in the insert statement saw no eligible row. A later revocation cannot undo an earlier effect.

This models a destination sharing the grant store. A remote tool may have no such enforcement. A lost result means the test skips the local status update after committing the destination row. Lookup assumes current reads and serial retries. The policy revision includes whitespace, so even a trailing newline invalidates the approval. The fixture models one turn and no overrides. It does not implement a production tool registry, quotas or a Studio resume path.

## Three different HTTP surfaces

1. The editor and CLI talk to the unauthenticated local API at 127.0.0.1:8090. Only trusted local users should run it.
2. Cloudflare connects exclusively to 127.0.0.1:8091. A dedicated mux handles POST / and checks the GitHub HMAC over the raw body before JSON decoding. It accepts only issue openings on the test repository. Workflow IDs use the issue database ID so resending a delivery cannot launch a second factory run. GitHub input always selects the fixture.
3. The [broker](../cmd/broker/main.go) listens at 127.0.0.1:8092. It resolves the test repository's installation, requests an installation token scoped to that repository and read-only issues, and sends a fresh GitHub request. Allowed paths are GET /issues and GET /issues/N. It accepts no arbitrary destination, forwarded headers, query strings or redirects.

The broker creates a random local bearer token at .local/broker.key with mode 0600. It rotates on broker startup. The sandbox receives this narrow capability as BROKER_TOKEN and the origin as GITHUB_BROKER. It is shared across local runs for that broker lifetime. Do not print it, add it to a prompt or put it in a workflow definition. Per-run capabilities and response filtering remain open.

Private settings belong in the ignored mise.local.toml. The webhook uses GITHUB_APP_WEBHOOK_SECRET. The broker uses GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY_FILE. No secret belongs in a Vite variable. Check the configured origin and listener before starting a connector.

## References

The design follows the [Temporal replay constraints](https://docs.temporal.io/workflow-definition), [GitHub signature procedure](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries), [installation token scoping](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app), and [ACP prompt turn model](https://agentclientprotocol.com/protocol/v1/prompt-turn).
