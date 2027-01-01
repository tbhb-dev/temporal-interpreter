import assert from "node:assert/strict";
import test from "node:test";
import { receiptLabel, recordedWait } from "../src/recovery.ts";

test("only recorded outcomes identify the answer that applied", () => {
  const q = { version: 2, answerVersion: 3 };
  const answer = { kind: "answer", id: "a", version: 1, base: 2 };
  const label = (outcome, answerVersion) =>
    receiptLabel({ ...answer, outcome, answerVersion }, q);
  assert.equal(label(null), "Outcome unknown");
  assert.equal(label("pending"), "Pending · stale subject");
  assert.equal(label("rejected"), "Rejected");
  assert.equal(label("withdrawn"), "Withdrawn");
  assert.equal(label("applied", 2), "Replaced · answer 2");
  assert.equal(label("applied", 3), "Applied · answer 3");
  assert.equal(
    receiptLabel({ kind: "advance", version: 2 }, undefined, { current: 3 }),
    "Superseded revision",
  );
});

test("a wait needs a matching latest trace", () => {
  for (const [phase, kind] of [
    ["waiting", "Approval"],
    ["selecting", "Event"],
    ["sleeping", "Wake or timer"],
  ]) {
    const event = { phase, call: { id: "review", step: 4 } };
    assert.equal(recordedWait(phase, event), kind + " · review · step 4");
    assert.equal(recordedWait("completed", event), undefined);
    assert.match(
      recordedWait(phase, { ...event, phase: "completed" }),
      /disagrees/,
    );
  }
});

test("missing evidence cannot establish failure or grant a retry", async () => {
  const { publicationLabel } = await import("../src/recovery.ts");
  assert.equal(publicationLabel({ ids: [] }), "Publication unconfirmed");
  assert.match(publicationLabel({ ids: [], checked: true }), /unconfirmed/);
  assert.match(publicationLabel({ ids: [], rejected: true }), /failed/);
  assert.match(publicationLabel({ ids: ["1"] }), /published/);
  assert.match(publicationLabel({ ids: ["1"], dismissed: true }), /dismissed/);
  assert.match(publicationLabel({ ids: ["1", "2"] }), /Conflicting/);
  assert.match(publicationLabel({ ids: ["1"], rejected: true }), /Conflicting/);
});
