import assert from "node:assert/strict";
import test from "node:test";
import { sendDraft } from "./panel.mjs";

for (const outcome of ["success", "conflict", "lost-refresh", "duplicate"]) {
  test("edit while answer is pending: " + outcome, async () => {
    const response = Promise.withResolvers();
    const initial = "approve";
    let draft = initial,
      busy = false,
      error = "",
      event,
      reads = 0;
    const sent = sendDraft({
      q: { ask: { assignee: "operator" }, version: 1, answerVersion: 2 },
      id: "panel",
      text: draft,
      present: true,
      crypto: { randomUUID: () => "draft" },
      setBusy(value) {
        busy = value;
      },
      write(value) {
        draft = value;
      },
      attest() {},
      tell(message) {
        error = message;
      },
      inspect() {},
      api(path, body) {
        if (body) {
          event = body;
          return response.promise;
        }
        reads++;
        if (outcome === "lost-refresh") throw Error("refresh failed");
        return {};
      },
    });
    assert.equal(busy, true);
    assert.equal(event.text, initial);
    draft = "changes";
    if (outcome === "conflict") response.reject(Error("conflict"));
    else response.resolve({ accepted: outcome !== "duplicate" });
    await sent;
    assert.equal(event.text, initial);
    assert.equal(busy, false);
    assert.equal(reads, outcome === "conflict" ? 0 : 1);
    assert.equal(
      error,
      { "lost-refresh": "refresh failed", conflict: "conflict" }[outcome] ?? "",
    );
    assert.equal(draft, error ? "changes" : "");
  });
}
