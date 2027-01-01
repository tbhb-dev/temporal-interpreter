// Exercise the panel's actual send closure with a retained draft and
// simulated presence. The caller supplies the visible Question snapshot.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { sendDraft } from "./panel.mjs";
const ignore = () => {};
const q = JSON.parse(readFileSync(0, "utf8")).question;
assert.equal(q.pending, false);
assert.equal(q.stage, "Answered");
const failRead = process.argv[2] === "lost-refresh";
let draft = "approve",
  present = true,
  error = "",
  posted,
  reads = 0;
await sendDraft({
  q,
  id: "panel",
  text: draft,
  present,
  crypto: { randomUUID: () => process.argv[2] },
  setBusy: ignore,
  write: (value) => {
    draft = value;
  },
  attest: (value) => {
    present = value;
  },
  tell: (message) => {
    error = message;
  },
  inspect: ignore,
  api: async (path, event) => {
    if (event) {
      assert.equal(path, "runs/panel/question");
      posted = event;
      return { accepted: true };
    }
    assert.equal(path, "runs/panel");
    reads++;
    if (failRead) throw new Error("fixture refresh failed");
  },
});
assert.equal(reads, 1);
assert.equal(draft, failRead ? "approve" : "");
assert.equal(present, failRead);
assert.equal(error, failRead ? "fixture refresh failed" : "");
process.stdout.write(JSON.stringify(posted));
