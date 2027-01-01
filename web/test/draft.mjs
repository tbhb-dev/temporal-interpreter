// Exercise the panel's actual send closure with a retained draft and
// simulated presence. The caller supplies the visible Question snapshot.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { stripTypeScriptTypes } from "node:module";
import { runInNewContext } from "node:vm";

const source = readFileSync(
  new URL("../src/question.tsx", import.meta.url),
  "utf8",
);
const start = source.indexOf("async function send(");
const end = source.indexOf("const action =", start);
assert.ok(start >= 0 && end > start);
const ignore = () => {};
const q = JSON.parse(readFileSync(0, "utf8")).question;
assert.equal(q.pending, false);
assert.equal(q.stage, "Answered");
const send = stripTypeScriptTypes(source.slice(start, end));
const page = readFileSync(
  new URL("../src/routes/index.tsx", import.meta.url),
  "utf8",
);
const a = page.indexOf("submit={async (e) => {");
const b = page.indexOf("}}", a);
assert.ok(a >= 0 && b > a);
const submit = page.slice(a + "submit={".length, b + 1);
const failRead = process.argv[2] === "lost-refresh";
let draft = "approve",
  present = true,
  error = "",
  posted,
  reads = 0;
await runInNewContext(
  "const submit=" + submit + ";\n" + send + '\nsend("answer")',
  {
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
  },
);
assert.equal(reads, 1);
assert.equal(draft, failRead ? "approve" : "");
assert.equal(present, failRead);
assert.equal(error, failRead ? "fixture refresh failed" : "");
process.stdout.write(JSON.stringify(posted));
