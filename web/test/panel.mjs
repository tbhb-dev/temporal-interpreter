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
const send = stripTypeScriptTypes(source.slice(start, end));
const page = readFileSync(
  new URL("../src/routes/index.tsx", import.meta.url),
  "utf8",
);
const a = page.indexOf("submit={async (e) => {");
const b = page.indexOf("}}", a);
assert.ok(a >= 0 && b > a);
const submit = page.slice(a + "submit={".length, b + 1);
export function sendDraft(bindings) {
  return runInNewContext(
    "const submit=" + submit + ";\n" + send + '\nsend("answer")',
    bindings,
  );
}
