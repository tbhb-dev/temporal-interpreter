# Agent execution and ingress

## Modes

| Provider | What happens | Verified |
| --- | --- | --- |
| fixture | Returns deterministic text inside the activity | Full run, default for browser and webhook |
| local-acp | Node test double reads the detached checkout and counts results from the issue broker | Full run through sandbox, ACP, GitHub App and approval |
| codex-acp | [Codex ACP 2.18.0](https://github.com/agentclientprotocol/codex-acp/releases/tag/v2.18.0) | ACP initialization |
| claude-acp | [Claude Agent ACP 0.120.1](https://github.com/agentclientprotocol/claude-agent-acp/releases/tag/v0.120.1) | ACP initialization |
| agy-acp | Native agy acp, installed agy 1.6.6 | ACP initialization |
| codex, claude, agy | Headless CLI entry points | Wired, no live turn verified |

The two upstream adapter releases were checked on 2026-12-30 and pinned in [agents/package.json](../agents/package.json). The Node adapters are installed separately from the web app. The worker resolves their entry points from the project, and uses the installed agy executable on PATH.

**Provider authentication decision.** Use the operator's existing CLI logins for live model turns. Keep the credential broker specific to GitHub. The current sandbox still gives each adapter an empty home and only permits outbound TCP to the issue broker, so vendor sessions cannot yet reach their services. The next integration test needs to verify native login and provider connectivity while keeping App credentials and unrelated home files out of the agent workspace. Use local-acp for the working end-to-end test today.

## Process boundary

The [activity](../internal/runtime/agent.go) creates a detached worktree of the sibling temporal-interpreter-test repository at its current HEAD. Override TEST_REPO with a trusted test checkout. An agent invocation gets a fresh scratch home and a read-only worktree. The worker removes them on return. A host crash may leave a worktree registered. Inspect with git worktree list before cleanup.

The [macOS profile](../internal/runtime/agent.sb) starts from deny-by-default and imports Apple's common system rules. It allows runtime and adapter reads, scratch writes, process startup and local broker access. The launcher passes an explicit environment and no GitHub App private key, installation token or webhook secret. Sandbox startup failure fails the activity. There is no fallback to unrestricted execution. This is a prototype on the current macOS build. There is no Linux sandbox or claim of adversarial containment.

The ACP client uses newline-delimited JSON-RPC. It initializes protocol 1, creates a session with no external MCP servers, submits a text prompt and collects agent text chunks. Permission requests are declined. The first prompt and up to four queued follow-ups share one session. A five-minute activity limit, heartbeats, and a 64 KiB text cap bound the normal path. Cancellation ends the subprocess through its context. A graceful ACP cancel negotiation remains open.

NATS carries runs.ID.events, runs.ID.output and runs.ID.steer. The API streams updates to the browser via SSE. A follow-up posted during an active turn can become the next prompt. There is no durable steering inbox, delivery acknowledgement or vendor-specific mid-turn steering. JetStream is enabled in Compose. This first implementation uses core NATS.

## Three different HTTP surfaces

1. The editor and CLI talk to the unauthenticated local API at 127.0.0.1:8090. Only trusted local users should run it.
2. Cloudflare connects exclusively to 127.0.0.1:8091. A dedicated mux handles POST / and checks the GitHub HMAC over the raw body before JSON decoding. It accepts only issue openings on the test repository. Workflow IDs use the issue database ID so resending a delivery cannot launch a second factory run. GitHub input always selects the fixture.
3. The [broker](../cmd/broker/main.go) listens at 127.0.0.1:8092. It resolves the test repository's installation, requests an installation token scoped to that repository and read-only issues, and sends a fresh GitHub request. Allowed paths are GET /issues and GET /issues/N. It accepts no arbitrary destination, forwarded headers, query strings or redirects.

The broker creates a random local bearer token at .local/broker.key with mode 0600. It rotates on broker startup. The sandbox receives this narrow capability as BROKER_TOKEN and the origin as GITHUB_BROKER. It is shared across local runs for that broker lifetime. Do not print it, add it to a prompt or put it in a workflow definition. Per-run capabilities and response filtering remain open.

Private settings belong in the ignored mise.local.toml. The webhook uses GITHUB_APP_WEBHOOK_SECRET. The broker uses GITHUB_APP_ID and GITHUB_APP_PRIVATE_KEY_FILE. No secret belongs in a Vite variable. Check the configured origin and listener before starting a connector.

## References

The design follows the [Temporal replay constraints](https://docs.temporal.io/workflow-definition), [GitHub signature procedure](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries), [installation token scoping](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-an-installation-access-token-for-a-github-app), and [ACP prompt turn model](https://agentclientprotocol.com/protocol/v1/prompt-turn).
