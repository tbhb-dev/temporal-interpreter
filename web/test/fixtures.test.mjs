import assert from "node:assert/strict";
import test from "node:test";
import { capture, fixture } from "../src/fixtures.ts";
import selective from "../../examples/selective.json" with { type: "json" };
import loop from "../../examples/iteration.json" with { type: "json" };
import factory from "../../examples/factory.json" with { type: "json" };

test("skip stays absent in a captured join and an override cannot select a branch", () => {
  const t = {
    call: { id: "changed", step: 1, visit: 1 },
    decisions: [
      { to: "browser", reason: "matched" },
      { to: "docs", reason: "fallback skipped" },
    ],
  };
  const skipped = { tag: "Skipped", data: {} };
  const completed = { tag: "Completed", data: { passed: false } };
  const output = {
    tag: "Report",
    data: { browser: completed, docs: skipped, service: skipped },
  };
  const pin = fixture(selective, t, output);
  assert.deepEqual(Object.keys(pin.branches), ["browser"]);
  assert.deepEqual(pin.branches.browser, {
    tag: "Check",
    data: { passed: false },
  });
  assert.throws(
    () =>
      fixture(selective, t, {
        ...output,
        data: { ...output.data, docs: completed },
      }),
    /eligibility/,
  );
});

test("loop visits keep distinct child exits and the snapshot does not mutate", () => {
  const visits = ["continue", undefined, "break"].map((exit, i) => ({
    call: { id: "retry", visit: i + 1, step: i + 1 },
    exit,
    output: { tag: "Attempt", data: { number: i + 1 } },
  }));
  const seed = capture(loop, visits, 1);
  visits[1].output.data.number = 99;
  const { effects } = JSON.parse(seed.source);
  assert.deepEqual(
    effects.retry.map((f) => [f.visit, f.childExit, f.output.data.number]),
    [
      [1, "continue", 1],
      [2, "", 2],
      [3, "break", 3],
    ],
  );
});

test("factory reconstruction keeps outcomes and drops patch and test bodies", () => {
  const frames = [false, true].map((passed, i) => ({
    call: { id: "test", visit: i + 1, step: i + 1 },
    output: {
      tag: "FactoryState",
      data: { passed, patch: "private", tests: "private" },
    },
  }));
  const { source } = capture(factory, frames, 1);
  assert.deepEqual(JSON.parse(source).effects.test, [
    { visit: 1, passed: false },
    { visit: 2, passed: true },
  ]);
});

test("a conditional race replays the concrete winner, never a synthetic Skipped win", () => {
  const t = { call: { id: "preview", step: 3, visit: 1 }, winner: "web" };
  const output = { tag: "Completed", data: { name: "web" } };
  assert.deepEqual(fixture(selective, t, output), {
    visit: 1,
    winner: "web",
    output: { tag: "Preview", data: { name: "web" } },
  });
  assert.throws(
    () => fixture(selective, t, { tag: "Skipped", data: {} }),
    /winning outcome/,
  );
});
