import { useEffect, useState } from "react";
import { Badge, Button } from "@radix-ui/themes";
import {
  ChevronDownIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  LayersIcon,
} from "@radix-ui/react-icons";
import type { Definition, Step, Trace } from "./graph";
import type { Plan } from "./structure";

export type TreeSpec = {
  mapper: string;
  reducer: string;
  recovery?: string;
  fanout: number;
  leafSize: number;
  concurrency: number;
  maxDepth: number;
  maxChildren: number;
  partial?: boolean;
};
export type Fault = { path: string; kind: "primary" | "fail" | "cancel" };
type Attempt = {
  revision: string;
  visits?: { id: string; next?: string; decisions?: unknown }[];
  error?: string;
  output?: unknown;
};
export type Partition = {
  path: string;
  role: string;
  start: number;
  count: number;
  revision: string;
  status: string;
  workflow?: string;
  run?: string;
  attempts?: Attempt[];
  result?: {
    value?: { tag?: string; data?: unknown };
    failed?: number[];
    recovered?: number[];
    error?: string;
  };
};

const pretty = (v: unknown) => JSON.stringify(v, null, 2);
const range = (row: Partition) =>
  row.role === "call"
    ? "Direct call"
    : row.count === 0
      ? "Empty"
      : row.count === 1
        ? "Item " + row.start
        : "Items " + row.start + "–" + (row.start + row.count - 1);
const colors: Record<
  string,
  "red" | "amber" | "green" | "iris" | "gray" | "blue"
> = {
  failed: "red",
  partial: "amber",
  recovered: "blue",
  running: "iris",
  completed: "green",
  canceled: "gray",
};

export function Children({
  run,
  trace,
  def,
  live,
  inject,
  back,
}: {
  run?: string;
  trace: Trace;
  def: Definition;
  live?: boolean;
  inject?: (f: Fault) => void;
  back: () => void;
}) {
  const [fetched, set] = useState<Partition[]>([]);
  const [error, tell] = useState("");
  const [focus, pick] = useState("0");
  const [hidden, fold] = useState<string[]>([]);
  const [filter, search] = useState("");
  const step = trace.call.step;
  useEffect(() => {
    if (!run) return;
    const controller = new AbortController();
    let timer: number;
    async function refresh() {
      try {
        const res = await fetch("/api/runs/" + run + "/children/" + step, {
          signal: controller.signal,
        });
        if (!res.ok) throw Error(await res.text());
        set(await res.json());
        tell("");
      } catch (e) {
        if (!controller.signal.aborted) tell((e as Error).message);
      }
      if (live && !controller.signal.aborted)
        timer = window.setTimeout(refresh, 1100);
    }
    refresh();
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [run, step, live]);
  const rows = trace.children ?? fetched;
  const node = def.nodes.find((n) => n.id === trace.call.id);
  const current = rows.find((x) => x.path === focus) ?? rows[0];
  const visible = rows.filter((r) =>
    filter
      ? [r.path, r.role, r.status, r.revision].some((s) =>
          s.includes(filter.toLowerCase()),
        )
      : !hidden.some((k) => r.path.startsWith(k + ".")),
  );
  const parents = new Set(
    rows.map((r) => r.path.slice(0, r.path.lastIndexOf("."))),
  );
  const done = rows.filter((r) => r.status !== "running").length;
  const root = rows[0];
  const input = trace.call.input as { data: { items?: unknown[] } };
  return (
    <div className="hierarchy">
      <div className="treeHeading">
        <div>
          <small>
            {run ? "Temporal" : "Simulation"} · Step {step}
          </small>
          <h3>
            {trace.call.id}{" "}
            <Badge color={colors[root?.status]}>
              {root?.status ?? trace.phase}
            </Badge>
          </h3>
        </div>
        <Button variant="soft" size="1" onClick={back}>
          Back to canvas
        </Button>
      </div>
      <div className="treeMetrics">
        <span>
          <b>
            {done} / {rows.length}
          </b>{" "}
          workflows closed
        </span>
        <span>
          <b>{rows.filter((r) => r.role === "map").length}</b> leaves
        </span>
        <span>
          <b>
            {rows.reduce((d, r) => Math.max(d, r.path.split(".").length), 0)}
          </b>{" "}
          levels
        </span>
        {node?.tree && (
          <span>
            <b>{node.tree.concurrency}</b> concurrent limit
          </span>
        )}
      </div>
      {error && <p role="alert">{error}</p>}
      {!current ? (
        <p>
          {live
            ? "Waiting for the first child…"
            : "No child started for this visit."}
        </p>
      ) : (
        <div className="treeColumns">
          <div className="treeList">
            <input
              type="search"
              placeholder="Filter by path or status"
              aria-label="Find child"
              value={filter}
              onChange={(e) => search(e.target.value)}
            />
            <div className="miniBar">
              <Button variant="ghost" size="1" onClick={() => fold([])}>
                Expand all
              </Button>
              <Button
                variant="ghost"
                size="1"
                onClick={() => fold([...parents])}
              >
                Collapse all
              </Button>
            </div>
            {visible.map((r) => (
              <div
                key={r.path}
                className={"treeRow " + (current === r ? "picked" : "")}
                style={{ paddingLeft: 7 + (r.path.split(".").length - 1) * 13 }}
              >
                {parents.has(r.path) && !filter ? (
                  <button
                    aria-label={"Toggle " + r.path}
                    aria-expanded={!hidden.includes(r.path)}
                    onClick={() =>
                      fold(
                        hidden.includes(r.path)
                          ? hidden.filter((k) => k !== r.path)
                          : [...hidden, r.path],
                      )
                    }
                  >
                    {hidden.includes(r.path) ? (
                      <ChevronRightIcon />
                    ) : (
                      <ChevronDownIcon />
                    )}
                  </button>
                ) : (
                  <span className="twig">└</span>
                )}
                <button
                  className="branchSelect"
                  aria-label={"Inspect " + r.path}
                  onClick={() => pick(r.path)}
                >
                  <span>
                    <b>{r.path}</b> · {r.role}
                    <small>{range(r)}</small>
                  </span>
                  <Badge color={colors[r.status]}>{r.status}</Badge>
                </button>
              </div>
            ))}
            {!visible.length && <p>No matching children</p>}
          </div>
          <div className="treeDetail" key={current.path}>
            <h4>
              <LayersIcon /> {current.role} · {current.path}
            </h4>
            <h3>{def.library?.[current.revision]?.name ?? node?.id}</h3>
            <p>
              {range(current)} · {current.status}
            </p>
            {current.workflow && (
              <a
                href={
                  "http://127.0.0.1:8233/namespaces/default/workflows/" +
                  encodeURIComponent(current.workflow) +
                  "/" +
                  current.run +
                  "/history"
                }
                target="_blank"
                rel="noreferrer"
              >
                Temporal history <ExternalLinkIcon />
              </a>
            )}
            {inject && (
              <div className="injectTree">
                <h4>Inject here · offline</h4>
                <div className="miniBar">
                  {current.role === "map" && node?.tree?.recovery && (
                    <Button
                      size="1"
                      variant="soft"
                      onClick={() =>
                        inject({ path: current.path, kind: "primary" })
                      }
                    >
                      Fail primary
                    </Button>
                  )}
                  <Button
                    size="1"
                    variant="soft"
                    color="amber"
                    onClick={() => inject({ path: current.path, kind: "fail" })}
                  >
                    Fail partition
                  </Button>
                  <Button
                    size="1"
                    variant="soft"
                    color="red"
                    onClick={() =>
                      inject({ path: current.path, kind: "cancel" })
                    }
                  >
                    Cancel tree
                  </Button>
                </div>
              </div>
            )}
            {current.result?.error && (
              <p role="alert">{current.result.error}</p>
            )}
            {current.result?.value?.tag && (
              <>
                <h4>Result · {current.result.value.tag}</h4>
                <pre>{pretty(current.result.value.data)}</pre>
              </>
            )}
            {current.result?.failed?.length && (
              <p>Missing indexes · {current.result.failed.join(", ")}</p>
            )}
            {current.result?.recovered?.length && (
              <p>Recovered indexes · {current.result.recovered.join(", ")}</p>
            )}
            {current.attempts?.map((a, i) => (
              <div key={i}>
                <h4>
                  {i ? "Recovery" : "Child path"} · {a.revision.slice(0, 9)}
                </h4>
                {a.error && <p role="alert">{a.error}</p>}
                {a.visits?.map((v, k) => (
                  <details key={k}>
                    <summary>
                      {k + 1} · {v.id} {v.next ? "→ " + v.next : "· return"}
                    </summary>
                    <pre>
                      {pretty(
                        v.decisions ??
                          def.library?.[a.revision]?.nodes.find(
                            (n) => n.id === v.id,
                          ) ??
                          v,
                      )}
                    </pre>
                  </details>
                ))}
                <details>
                  <summary>Pinned revision</summary>
                  <pre>{a.revision}</pre>
                  <pre>{pretty(def.library?.[a.revision])}</pre>
                </details>
              </div>
            ))}
            <details>
              <summary>
                {current.role === "call" ? "Call input" : "Source records"}
              </summary>
              <pre>
                {pretty(
                  current.role === "call"
                    ? trace.call.input
                    : input.data.items?.slice(
                        current.start,
                        current.start + current.count,
                      ),
                )}
              </pre>
            </details>
          </div>
        </div>
      )}
    </div>
  );
}

type Revision = { id: string; definition: Definition };
export function ChildSettings({
  node,
  raw,
  revisions,
  propose,
}: {
  node: Step;
  raw: Definition;
  revisions: Revision[];
  propose: (p: Plan) => void;
}) {
  const roles = node.tree
    ? ([
        "mapper",
        "reducer",
        ...(node.tree.recovery ? ["recovery"] : []),
      ] as const)
    : (["revision"] as const);
  const candidates = new Map(
    revisions
      .filter(
        (r) =>
          r.definition.version === 2 &&
          !r.definition.library &&
          r.definition.nodes.every((n) =>
            ["script", "end", "branch"].includes(n.kind),
          ),
      )
      .map((r) => [r.id, r.definition]),
  );
  for (const [id, d] of Object.entries(raw.library ?? {}))
    candidates.set(id, d);
  function update(role: string, id: string) {
    const changed = raw.nodes.map((n) =>
      n.id !== node.id
        ? n
        : role === "revision"
          ? { ...n, revision: id }
          : { ...n, tree: { ...n.tree!, [role]: id } },
    );
    const used = new Set(
      changed.flatMap((n) => [
        n.revision,
        n.tree?.mapper,
        n.tree?.reducer,
        n.tree?.recovery,
      ]),
    );
    const library = Object.fromEntries(
      [...candidates].filter(([ref]) => used.has(ref)),
    );
    propose({
      title: "Pin " + role,
      description:
        node.id +
        " → " +
        id.slice(0, 10) +
        " · check child ports and preserve earlier runs",
      focus: node.id,
      definition: { ...raw, nodes: changed, library },
    });
  }
  return (
    <div className="pins">
      <h4>{node.tree ? "MapReduce tree" : "Child workflow"}</h4>
      {node.tree && (
        <p>
          {node.tree.fanout} branches · {node.tree.leafSize} per leaf · depth{" "}
          {node.tree.maxDepth} · {node.tree.maxChildren} children max ·{" "}
          {node.tree.partial
            ? "keep partial results"
            : "fail on missing partition"}
        </p>
      )}
      {roles.map((role) => {
        const id =
          role === "revision"
            ? node.revision
            : node.tree?.[role as "mapper" | "reducer" | "recovery"];
        return (
          <label key={role}>
            {role}
            <select
              aria-label={"Pin " + role}
              value={id}
              onChange={(e) => update(role, e.target.value)}
            >
              {id && !candidates.has(id) && (
                <option value={id}>{id.slice(0, 10)}</option>
              )}
              {[...candidates].map(([ref, d]) => (
                <option key={ref} value={ref}>
                  {d.name} · {ref.slice(0, 8)}
                </option>
              ))}
            </select>
          </label>
        );
      })}
      <p>
        Edit and save a child independently. Select its revision here to preview
        an upgrade.
      </p>
    </div>
  );
}
