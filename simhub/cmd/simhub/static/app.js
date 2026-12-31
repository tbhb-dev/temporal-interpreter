const $ = (id) => document.getElementById(id);
const dialog = document.querySelector("dialog");
const pretty = (v) => JSON.stringify(v, null, 2);
const short = (s) =>
  s?.startsWith("00000000") ? "…" + s.slice(-7) : s?.slice(0, 8);
const node = (type, text, cls = "") => {
  const e = document.createElement(type);
  e.textContent = text;
  e.className = cls;
  return e;
};
const badge = (text, style) => node("span", text, "badge " + (style || ""));
let scenario,
  at = 0,
  view,
  tab = "hooks",
  timer,
  ticket = 0,
  drag;
async function api(command, data) {
  const res = await fetch(
    "/_sim/" + command,
    data
      ? {
          method: "POST",
          headers: { "Content-Type": "application/json" },
          body: JSON.stringify(data),
        }
      : {},
  );
  if (!res.ok) throw Error((await res.text()).trim());
  return res.json();
}
function fail(error) {
  stop();
  $("error").textContent = error.message;
  $("error").hidden = false;
}
function action(id, fn) {
  $(id).onclick = async () => {
    try {
      stop();
      await fn();
    } catch (e) {
      fail(e);
    }
  };
}
const prefix = (sc, n) => ({ ...sc, steps: sc.steps.slice(0, n) });
async function update(sc, n, changed = false) {
  const turn = ++ticket;
  if (changed && n < sc.steps.length) await api("preview", sc);
  const next = await api("preview", prefix(sc, n));
  if (turn !== ticket) return;
  scenario = sc;
  at = n;
  view = next;
  $("error").hidden = true;
  draw();
}
function stop() {
  clearTimeout(timer);
  timer = null;
  $("play").textContent = "▶  Play";
}
async function play() {
  if (timer) {
    stop();
    return;
  }
  $("play").textContent = "Ⅱ  Pause";
  async function tick() {
    try {
      await update(scenario, at === scenario.steps.length ? 0 : at + 1);
      if (at === scenario.steps.length) stop();
      else timer = setTimeout(tick, 850);
    } catch (e) {
      fail(e);
    }
  }
  await tick();
}
function describe(s) {
  const name = {
    open: "Open pull request",
    job: "CI · " + s.state,
    review: "Review · " + s.state,
    dismiss: "Dismiss review",
    push: "Push commit",
    advance: "Advance clock",
    hold: "Freeze API reads",
    sync: "Refresh API reads",
    fault: "Arm " + s.fault,
    replay: "Redeliver webhook",
    request: s.method || "GET",
    issue: "Open issue",
    merge: "Merge pull request",
    close: "Close pull request",
    reopen: "Reopen pull request",
  };
  return [
    name[s.op] || s.op,
    [
      s.number ? "#" + s.number : "",
      s.name,
      s.actor,
      short(s.sha),
      s.id ? "id " + s.id : "",
      s.op === "advance" ? "+" + s.ms + " ms" : "",
      s.path,
      s.delivery,
    ]
      .filter(Boolean)
      .join(" · "),
  ];
}
function reorder(from, to) {
  if (from === to) return;
  const sc = structuredClone(scenario);
  sc.steps.splice(to, 0, ...sc.steps.splice(from, 1));
  update(sc, to + 1, true).catch(fail);
}
function draw() {
  const steps = scenario.steps,
    step = steps[at - 1];
  $("repo").textContent = scenario.repo;
  $("position").textContent = at + " / " + steps.length;
  $("clock").textContent = "T + " + (view.now / 1000).toFixed(3) + "s";
  $("scrub").max = steps.length;
  $("scrub").value = at;
  $("back").disabled = !at;
  $("next").disabled = at >= steps.length;
  $("play").disabled = !steps.length;
  $("change").disabled = $("remove").disabled = !at;
  $("inject").disabled =
    !step || ["hold", "sync", "fault", "advance", "request"].includes(step.op);
  const list = $("steps");
  list.replaceChildren();
  steps.forEach((s, i) => {
    const line = node(
      "button",
      "",
      "step " + (i + 1 === at ? "selected" : i >= at ? "future" : ""),
    );
    const [title, detail] = describe(s);
    const label = node("span", "");
    label.append(node("b", title), node("code", detail));
    line.append(node("span", i + 1, "num"), label, node("span", "", "spacer"));
    if (s.drop) line.append(badge("Dropped", "drop"));
    if (s.delay) line.append(badge("+" + s.delay / 1000 + "s"));
    if (s.duplicate) line.append(badge("×2"));
    line.onclick = () => {
      stop();
      update(scenario, i + 1).catch(fail);
    };
    line.ondblclick = () => edit("step");
    line.draggable = true;
    line.ondragstart = (ev) => {
      stop();
      drag = i;
      ev.dataTransfer.setData("text/plain", String(i));
    };
    line.ondragover = (ev) => ev.preventDefault();
    line.ondrop = (ev) => {
      ev.preventDefault();
      if (Number.isInteger(drag)) reorder(drag, i);
    };
    line.ondragend = () => (drag = null);
    line.onkeydown = (e) => {
      if (e.altKey && ["ArrowUp", "ArrowDown"].includes(e.key)) {
        e.preventDefault();
        reorder(
          i,
          Math.max(
            0,
            Math.min(steps.length - 1, i + (e.key === "ArrowUp" ? -1 : 1)),
          ),
        );
      }
    };
    list.append(line);
  });
  const selected = list.querySelector(".selected");
  if (selected)
    list.scrollTop = Math.max(
      0,
      selected.offsetTop - list.offsetTop - list.clientHeight / 2,
    );
  const no =
    step?.number && view.truth.pulls[step.number]
      ? step.number
      : Object.keys(view.truth.pulls)[0];
  const p = view.truth.pulls[no];
  $("subject").textContent = p
    ? "#" + p.number + "  " + (p.title || p.head.ref)
    : "Repository state";
  for (const [id, state] of [
    ["actual", view.truth],
    ["visible", view.visible],
  ]) {
    const pr = state.pulls[no],
      dest = $(id);
    if (!pr) {
      dest.replaceChildren(node("p", "No pull request"));
      continue;
    }
    const head = pr.head.sha;
    const latest = state.jobs.filter((j) => j.head_sha === head).at(-1);
    dest.replaceChildren(
      node("code", short(head), "hash"),
      node(
        "p",
        "Generation " +
          pr.generation +
          " · " +
          (pr.merged ? "merged" : pr.state),
      ),
      badge(
        latest?.conclusion || latest?.status || "No CI",
        latest?.conclusion,
      ),
    );
  }
  $("readState").textContent = view.held
    ? "Reads frozen · serving earlier state"
    : "API reads follow repository state";
  $("sync").textContent = view.held ? "Refresh reads" : "Hold reads";
  $("armed").textContent = view.fault ? "Armed · " + view.fault : "";
  $("alert").hidden = !view.finding;
  if (view.finding)
    $("why").textContent =
      "Step " +
      view.finding.step +
      " delivered success for " +
      short(view.finding.checked) +
      " after #" +
      view.finding.pull +
      " moved to " +
      short(view.finding.head) +
      ".";
  drawLedger();
}
function drawLedger() {
  const ledger = $("ledger");
  ledger.replaceChildren();
  for (const btn of document.querySelectorAll("[data-tab]"))
    btn.classList.toggle("active", btn.dataset.tab === tab);
  if (tab === "raw") {
    ledger.append(node("pre", pretty(view)));
    return;
  }
  const rows = [];
  if (tab === "calls") {
    for (const call of view.calls || [])
      rows.push([
        call,
        call.method + " " + call.path,
        call.fault || "",
        (call.status || "no reply") + (call.committed ? " · committed" : ""),
        call.status === 200 ? "success" : "drop",
      ]);
  } else {
    const seen = new Set();
    for (const key of ["delivered", "dropped", "pending"]) {
      for (const d of view[key] || []) {
        const category = key === "delivered" && seen.has(d.id) ? "repeat" : key;
        rows.push([
          d,
          d.event,
          d.id,
          category,
          key === "dropped"
            ? "drop"
            : category === "delivered"
              ? "success"
              : "",
        ]);
        seen.add(d.id);
      }
    }
  }
  if (!rows.length)
    ledger.append(
      node(
        "pre",
        tab === "calls"
          ? "No requests yet. Add an API request step."
          : "No webhooks yet.",
      ),
    );
  for (const [row, title, id, status, style] of rows) {
    const details = node("details", ""),
      summary = node("summary", "");
    summary.append(
      node("code", "+" + (row.at / 1000).toFixed(1) + "s"),
      node("span", title),
      node("code", id),
      node("span", "", "spacer"),
      badge(status, style),
    );
    const body = node("pre", pretty(row));
    if (row.event) {
      const button = node("button", "Replay delivery");
      button.onclick = () =>
        insert({ op: "replay", delivery: row.id }).catch(fail);
      body.prepend(button, node("br", ""));
    }
    details.append(summary, body);
    ledger.append(details);
  }
}
async function insert(step) {
  stop();
  const sc = structuredClone(scenario);
  sc.steps.splice(at, 0, step);
  await update(sc, at + 1, true);
}
function edit(mode, content) {
  const add = mode === "add",
    read = mode === "live",
    full = mode === "scenario";
  $("dialogTitle").textContent = read
    ? "Live API snapshot"
    : full
      ? "Scenario JSON"
      : add
        ? "Add step"
        : "Edit step " + at;
  $("templates").hidden = !add;
  $("submit").hidden = read;
  $("json").readOnly = read;
  $("message").textContent = "";
  const number = Number(Object.keys(view.truth.pulls)[0]) || 7;
  const templates = {
    "Advance clock": { op: "advance", ms: 1000 },
    "Push commit": { op: "push", number, sha: "c".repeat(40) },
    "CI job": {
      op: "job",
      number,
      id: 100 + at,
      name: "test",
      state: "failure",
    },
    Review: {
      op: "review",
      number,
      id: 200 + at,
      actor: "lee",
      state: "approved",
    },
    "API request": {
      op: "request",
      method: "GET",
      path: "/repos/" + scenario.repo + "/pulls/" + number,
    },
    Close: { op: "close", number },
    Open: { op: "open", number: number + 1, sha: "a".repeat(40) },
    Issue: { op: "issue", number: number + 2, title: "Example issue" },
  };
  $("op").replaceChildren(
    ...Object.keys(templates).map((k) => new Option(k, k)),
  );
  $("op").onchange = () => ($("json").value = pretty(templates[$("op").value]));
  $("json").value = pretty(
    read
      ? content
      : full
        ? scenario
        : add
          ? Object.values(templates)[0]
          : scenario.steps[at - 1],
  );
  $("editor").onsubmit = async (e) => {
    e.preventDefault();
    try {
      const value = JSON.parse($("json").value);
      if (full) {
        if (!Array.isArray(value.steps)) throw Error("Expected steps");
        await update(value, value.steps.length);
      } else if (add) await insert(value);
      else {
        const sc = structuredClone(scenario);
        sc.steps[at - 1] = value;
        await update(sc, at, true);
      }
      dialog.close();
    } catch (err) {
      $("message").textContent = err.message;
    }
  };
  dialog.showModal();
}
$("play").onclick = play;
$("scrub").oninput = (e) => {
  stop();
  update(scenario, Number(e.target.value)).catch(fail);
};
action("back", () => update(scenario, at - 1));
action("next", () => update(scenario, at + 1));
action("add", () => edit("add"));
action("change", () => edit("step"));
action("edit", () => edit("scenario"));
action("close", () => dialog.close());
action("remove", () => {
  const sc = structuredClone(scenario);
  sc.steps.splice(at - 1, 1);
  return update(sc, at - 1, true);
});
action("sync", () => insert({ op: view.held ? "sync" : "hold" }));
action("arm", () => insert({ op: "fault", fault: $("fault").value }));
action("inject", () => {
  const sc = structuredClone(scenario),
    s = sc.steps[at - 1],
    value = $("delivery").value;
  delete s.delay;
  delete s.duplicate;
  delete s.drop;
  if (value !== "clear") s[value] = value === "delay" ? 2000 : true;
  return update(sc, at, true);
});
action("generate", async () => {
  const sc = await api("generate?seed=" + encodeURIComponent($("seed").value));
  await update(sc, sc.steps.length);
});
action("shrink", async () => {
  const sc = await api("shrink", prefix(scenario, at));
  await update(sc, sc.steps.length);
});
action("install", async () => {
  await api("live", prefix(scenario, at));
  edit("live", await api("live"));
});
action("inspect", async () => edit("live", await api("live")));
action("save", () => {
  const link = node("a", "");
  link.href = URL.createObjectURL(
    new Blob([pretty(scenario) + "\n"], { type: "application/json" }),
  );
  link.download = "scenario.json";
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
});
for (const btn of document.querySelectorAll("[data-tab]"))
  btn.onclick = () => {
    tab = btn.dataset.tab;
    drawLedger();
  };
async function reset() {
  const sc = await api("scenario");
  await update(sc, sc.steps.length);
}
action("reset", reset);
reset().catch(fail);
