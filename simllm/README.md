# Scripted model APIs

Point real Codex, Claude Code and agy clients at one loopback HTTP server. The harness still assembles prompts, parses streams, invokes tools and handles retries. You choose the provider replies. Go 1.23+ is sufficient to run this directory on its own.

```sh
GOWORK=off GOPROXY=off go test -race ./...
go run ./cmd/simllm
```

The default response is `OFFLINE_SIM_OK`. Try this from a second terminal.

```sh
url=http://127.0.0.1:9394
curl -NsS "$url/v1/responses" -H 'Content-Type: application/json' \
  -d '{"model":"sim","input":"retry-demo","stream":true}'
curl -sS "$url/_sim/calls"
```

Restart with `go run ./cmd/simllm -script examples/retry.json`. Run the same POST three times. Expect a 429 with a one-second Retry-After, a two-chunk success and a 409 for script exhaustion. Other inputs use an independent background response. Use `-text` for a constant reply without a script or `-port` to run isolated instances.

## Point a harness at the simulator

Use a disposable working directory and home, fake keys, an empty inherited environment and an outbound allowlist for the simulator port. The server never forwards requests. Base URL settings alone cannot constrain other harness traffic. Only use trusted scripts because a running client may act on tool calls. Keep the unauthenticated listener private.

The following settings were exercised with streaming text in both headless and ACP modes. Substitute the actual temporary home and port. Set variables on the harness or adapter process only.

### Codex

Set `CODEX_HOME` and `CODEX_SQLITE_HOME` to the temporary home and `SIMULATOR_KEY=fixture`. Copy [models.json](examples/models.json) into that home and put this in `$CODEX_HOME/config.toml`. Replace the catalog path with an absolute path. The catalog keeps fallback metadata warnings out of structured ACP output.

```toml
model_provider = "sim"
model = "sim-codex"
model_catalog_json = "/absolute/path/to/models.json"
check_for_update_on_startup = false
[model_providers.sim]
name = "local simulator"
base_url = "http://127.0.0.1:9394/v1"
wire_api = "responses"
env_key = "SIMULATOR_KEY"
request_max_retries = 0
stream_max_retries = 0
```

Use `codex exec --skip-git-repo-check --ephemeral --sandbox read-only 'hello'`. For codex-acp set `CODEX_PATH` to the Codex executable, `INITIAL_AGENT_MODE=read-only` and `CODEX_ACP_PROMPT_SUGGESTIONS=false`. The retry limits keep each test turn observable. Change them for retry experiments.

### Claude Code

Set `ANTHROPIC_BASE_URL=http://127.0.0.1:9394`, `ANTHROPIC_API_KEY=fixture`, `DISABLE_AUTOUPDATER=1` and `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1`. Set `CLAUDE_CONFIG_DIR` and `CLAUDE_CODE_TMPDIR` to the scratch directory. Use `claude -p --tools "" --output-format text --no-session-persistence 'hello'`. For claude-agent-acp set `CLAUDE_CODE_EXECUTABLE` to the Claude binary.

### agy

Set `GEMINI_API_KEY=fixture` and `GOOGLE_GEMINI_BASE_URL=http://127.0.0.1:9394`. Write `{"modelProvider":"gemini"}` into the temporary `$HOME/.gemini/antigravity-cli/settings.json`. Use `agy --no-server --mode plan -p 'hello'` or `agy acp --include-default-customizations=false --disable-telemetry`. The provider selection matters even when the URL is set.

## Script rules

[The example](examples/retry.json) is a JSON array. The first matching rule consumes its next reply. An exhausted rule returns 409 even if a later rule would match. `repeat_last: true` reuses the final reply. Each rule has a separate counter shared across clients of this server. Use one server per test for deterministic ordering. In Go, `simllm.New(rules)` returns an `http.Handler` suitable for `httptest.NewServer`.

* Filter by exact `api` (responses, messages or gemini), exact `model`, `contains` or `tool_result: true`. Filters combine with AND. The substring is matched in serialized Responses input, the last non-system Messages entry or the last Gemini content entry. Tool results use the protocol envelope. Put specific rules before a general fallback for background calls.
* Reply with `text` or a `chunks` array. Add one `tool` such as `{"name":"lookup","id":"call_7","input":{"n":7}}`. For Responses tools with a namespace, set `namespace` and `name` separately, for example `{"namespace":"mcp__probe","name":"receipt","input":{}}`. A later rule can match the client's tool result. The simulator itself executes no tools.
* Use `stop: "length"` to simulate an output limit. Use `status` from 400 to 599 with optional `retry_after` seconds, or a transport `fault` of `disconnect`, `truncate` (clean HTTP EOF without the final events), `abort-stream` (flush the same partial response and break the connection) or `stall` (until cancellation or one minute). `delay_ms` delays a reply by up to 60 seconds of wall time.
* Inspect `GET /_sim/calls` or `Calls()` for order, API, model, streaming, tool-result detection, one-based rule, status and fault. Zero status denotes an interruption before headers. An interrupted stream can have status 200. The ledger omits headers and prompt bodies. Token-count probes consume no turns.

## Wire coverage

| Client | Modeled endpoints and references |
| --- | --- |
| Codex | `/v1/responses` and `/responses`, JSON or [Responses SSE](https://developers.openai.com/api/reference/resources/responses/streaming-events). [Configuration schema](https://developers.openai.com/codex/config-schema.json) |
| Claude | `/v1/messages` and `/v1/messages/count_tokens`, JSON or [Messages SSE](https://platform.claude.com/docs/en/build-with-claude/streaming). [Gateway configuration](https://code.claude.com/docs/en/llm-gateway-protocol) |
| agy | `/v1beta/models/{model}:generateContent`, `:streamGenerateContent` and `:countTokens`. Streaming supports `?alt=sse` or JSON arrays. [Gemini API](https://ai.google.dev/api/generate-content) and [Antigravity configuration](https://antigravity.google/docs/gemini-api/) |

Scope is scripted generation over HTTP. Usage is synthetic, token counts are approximate, and conversation state belongs to the client. There is no authentication, WebSocket transport, model reasoning, complete request validation or provider-side persistence. The [protocol tests](server_test.go) cover scripted tool exchanges and faults separately from the real harness text checks.
