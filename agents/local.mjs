// Offline ACP test double for exercising the real stdio, worktree, sandbox,
// broker, and streaming paths without an LLM account.
import { createInterface } from "node:readline";
import { readdir } from "node:fs/promises";
const send = (message) =>
  console.log(JSON.stringify({ jsonrpc: "2.0", ...message }));
for await (const line of createInterface({ input: process.stdin })) {
  const { id, method, params } = JSON.parse(line);
  if (method === "initialize")
    send({ id, result: { protocolVersion: 1, agentCapabilities: {} } });
  else if (method === "session/new")
    send({ id, result: { sessionId: "local" } });
  else if (method === "session/prompt") {
    const chunk = (text) =>
      send({
        method: "session/update",
        params: {
          sessionId: "local",
          update: {
            sessionUpdate: "agent_message_chunk",
            content: { type: "text", text },
          },
        },
      });
    const files = (await readdir(".")).filter((f) => f !== ".git");
    if (params.prompt[0].text.startsWith("Read-only review of this pinned commit.")) {
      chunk(JSON.stringify({ verdict: "approve", note: `Local fixture read ${files.length} entries` }));
      send({ id, result: { stopReason: "end_turn" } });
      continue;
    }
    chunk("Test worktree contains " + files.length + " top-level entries. ");
    try {
      const res = await fetch(process.env.GITHUB_BROKER + "/issues", {
        headers: { Authorization: "Bearer " + process.env.BROKER_TOKEN },
        redirect: "error",
      });
      if (!res.ok) throw Error("issue broker unavailable");
      const issues = await res.json();
      chunk(
        "GitHub returned " +
          issues.length +
          " issues and pull requests on the first page.",
      );
      send({ id, result: { stopReason: "end_turn" } });
    } catch {
      send({ id, error: { code: -32603, message: "broker request failed" } });
    }
  } else send({ id, error: { code: -32601, message: "unknown method" } });
}
