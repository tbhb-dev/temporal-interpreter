import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import test from "node:test";
import { runInNewContext } from "node:vm";

// Run just the checked-in refresh effect with controlled promises. No
// React renderer, HTTP traffic, or real five-second waits in this fixture.
const source = readFileSync(
  new URL("../src/routes/index.tsx", import.meta.url),
  "utf8",
);
const start = source.indexOf("useEffect(() => {\n    let current = true;");
const end = source.indexOf("}, [id]);", start);
assert.ok(start >= 0 && end > start);
const effect = source.slice(start, end + "}, [id]);".length);

function mount(wrap = (api) => api) {
  const details = [];
  const lists = [];
  const writes = [];
  let tick, hint, cleanup, summary;
  const ignore = () => {};
  runInNewContext(effect, {
    id: "panel",
    useEffect: (fn) => {
      cleanup = fn();
    },
    setInterval: (fn, ms) => {
      assert.equal(ms, 5000);
      tick = fn;
    },
    clearInterval: ignore,
    subscribe: (fn) => {
      hint = fn;
      return ignore;
    },
    stream: ignore,
    setStreams: ignore,
    online: ignore,
    error: assert.fail,
    api: wrap((path) => {
      assert.ok(path === "runs" || path === "runs/panel");
      return new Promise((resolve) => {
        (path === "runs" ? lists : details).push(resolve);
      });
    }),
    inspect: (row) => {
      if (row) writes.push(row.status);
    },
    list: ([row]) => {
      summary = row.status;
    },
  });
  return {
    details,
    lists,
    writes,
    tick,
    hint,
    cleanup,
    summary: () => summary,
  };
}

const rows = ["selecting", "running", "completed"].map((status) => ({
  id: "panel",
  status,
}));

const orders = ["012", "021", "102", "120", "201", "210"];

test("a late run response can undo a completed display until the next poll", async () => {
  let regressed = 0;
  for (const order of orders) {
    const view = mount();
    view.hint(JSON.stringify({ subject: "runs.panel.events" }));
    view.tick();
    assert.equal(view.details.length, 3);
    view.lists.forEach((resolve, i) => resolve([rows[i]]));
    for (const i of order) {
      view.details[i](rows[i]);
      await Promise.resolve();
    }
    assert.equal(view.summary(), "completed");
    assert.deepEqual(
      view.writes,
      Array.from(order, (i) => rows[i].status),
    );
    if (view.writes.at(-1) !== "completed") regressed++;
    view.tick();
    view.lists[3]([rows[2]]);
    view.details[3](rows[2]);
    await Promise.resolve();
    assert.equal(view.writes.at(-1), "completed");
    view.cleanup();
  }
  assert.equal(regressed, 4);
});

test("cleanup protects a changed selection from both outstanding responses", async () => {
  const view = mount();
  view.cleanup();
  view.details[0](rows[0]);
  view.lists[0]([rows[0]]);
  await Promise.resolve();
  assert.deepEqual(view.writes, []);
  assert.equal(view.summary(), undefined);
});

// Independent permutations of database observation order and response
// arrival. A revision here is a model input, absent from the current API.
test("request issue order cannot identify the newest database view", async () => {
  const stale = { arrival: 0, issued: 0, revision: 0 };
  for (const reads of orders) {
    for (const arrivals of orders) {
      const view = mount();
      view.hint(true);
      view.tick();
      let issued = -1;
      let revision = -1;
      let byIssue, byRevision;
      for (const i of arrivals) {
        const observed = reads.indexOf(i);
        const row = rows[observed];
        view.details[i](row);
        view.lists[i]([row]);
        if (Number(i) > issued) {
          issued = Number(i);
          byIssue = row.status;
        }
        if (observed > revision) {
          revision = observed;
          byRevision = row.status;
        }
        await Promise.resolve();
      }
      if (view.writes.at(-1) !== "completed") stale.arrival++;
      if (byIssue !== "completed") stale.issued++;
      if (byRevision !== "completed") stale.revision++;
      view.cleanup();
    }
  }
  assert.deepEqual(stale, { arrival: 24, issued: 24, revision: 0 });
});

test("one shared stream still fans out list and detail requests", async () => {
  const { stripTypeScriptTypes } = await import("node:module");
  const worker = stripTypeScriptTypes(
    readFileSync(new URL("../src/events.worker.ts", import.meta.url), "utf8"),
  );
  const feeds = [];
  let connect;
  runInNewContext(worker, {
    EventSource: class {
      static OPEN = 1;
      readyState = 1;
      constructor(url) {
        feeds.push(this);
        assert.equal(url, "/api/events?studio=shared");
      }
    },
    self: {
      addEventListener(name, fn) {
        assert.equal(name, "connect");
        connect = fn;
      },
    },
  });
  const tabs = Array.from({ length: 3 }, () => {
    const view = mount();
    const port = {
      postMessage: view.hint,
      close() {
        view.cleanup();
      },
    };
    connect({ ports: [port] });
    return { view, port };
  });
  assert.equal(feeds.length, 1);
  const counts = () =>
    tabs.map(({ view }) => {
      assert.equal(view.details.length, view.lists.length);
      return view.details.length;
    });
  const publish = (subject) =>
    feeds[0].onmessage({ data: JSON.stringify({ subject, data: "fixture" }) });
  assert.deepEqual(counts(), [2, 2, 2]);
  for (let i = 0; i < 100; i++) publish("runs.other.events");
  assert.deepEqual(counts(), [102, 102, 102]);
  tabs[2].port.onmessage({ data: "disconnect" });
  publish("runs.panel.output");
  assert.deepEqual(counts(), [102, 102, 102]);
  publish("runs.panel.events");
  assert.deepEqual(counts(), [103, 103, 102]);
  feeds[0].onerror();
  feeds[0].onopen();
  assert.deepEqual(counts(), [104, 104, 102]);
  for (const { port } of tabs.slice(0, 2))
    port.onmessage({ data: "disconnect" });
});

// Test-only adapters. All hints arrive while the original request still
// holds a snapshot taken before completion.
test("sharing a pending request can swallow the final refresh", async () => {
  for (const trailing of [false, true]) {
    const view = mount((api) => {
      const inFlight = new Map();
      return function read(path) {
        const prior = inFlight.get(path);
        if (prior) {
          if (!trailing) return prior.first;
          prior.next ??= prior.first.then(() => read(path));
          return prior.next;
        }
        const first = api(path).finally(() => inFlight.delete(path));
        inFlight.set(path, { first });
        return first;
      };
    });
    for (let i = 0; i < 100; i++)
      view.hint(JSON.stringify({ subject: "runs.panel.events" }));
    assert.equal(view.details.length, 1);
    assert.equal(view.lists.length, 1);
    view.details[0](rows[0]);
    view.lists[0]([rows[0]]);
    await new Promise(setImmediate);
    if (trailing) {
      assert.equal(view.details.length, 2);
      assert.equal(view.lists.length, 2);
      view.details[1](rows[2]);
      view.lists[1]([rows[2]]);
      await new Promise(setImmediate);
    }
    assert.equal(view.writes.length, 101);
    assert.equal(view.writes.at(-1), trailing ? "completed" : "selecting");
    assert.equal(view.summary(), view.writes.at(-1));
    view.tick();
    assert.equal(view.details.length, trailing ? 3 : 2);
    view.details.at(-1)(rows[2]);
    view.lists.at(-1)([rows[2]]);
    await new Promise(setImmediate);
    assert.equal(view.writes.at(-1), "completed");
    view.cleanup();
  }
});
