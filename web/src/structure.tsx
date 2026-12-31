import { Button } from "@radix-ui/themes";
import { useState } from "react";
import { exits, type Step, type Definition, type EdgeSelection } from "./graph";

export type Plan = {
  title: string;
  description: string;
  definition: unknown;
  focus: string;
};
type Propose = (plan: Plan) => void;
export function splice(
  def: Definition,
  raw: Definition,
  edge: EdgeSelection,
  kind: "branch" | "script",
): Plan {
  const index = Number(edge.key.split("/")[1]);
  const route = def.nodes.find((n) => n.id === edge.source)!.routes![index];
  const target = def.nodes.find((n) => n.id === route.to)!;
  let i = 1;
  while (def.nodes.some((n) => n.id === kind + i)) i++;
  const id = kind + i,
    type = target.input;
  const inserted = {
    id,
    kind,
    input: type,
    ...(kind === "script"
      ? { returns: type, code: "def run(tag, data):\n    return data" }
      : {}),
    routes: [{ to: route.to }],
  };
  const nodes = raw.nodes.map((n) =>
    n.id === edge.source
      ? {
          ...n,
          routes: n.routes!.map((r, j) => (j === index ? { ...r, to: id } : r)),
        }
      : n,
  );
  return {
    title: "Insert " + kind,
    description:
      edge.source +
      " → " +
      id +
      " → " +
      target.id +
      " · " +
      JSON.stringify(type) +
      ". Keep the condition and binding on " +
      edge.source +
      ". Uses one extra step per visit.",
    definition: { ...raw, nodes: [...nodes, inserted] },
    focus: id,
  };
}

export function chain(def: Definition, first: Step) {
  const list: Step[] = [];
  let n: Step | undefined = first;
  while (
    n &&
    !list.includes(n) &&
    ["script", "branch"].includes(n.kind) &&
    !n.maxVisits &&
    !n.subscribe &&
    n.routes?.length === 1 &&
    typeof n.input === "string" &&
    !n.routes[0].when &&
    !n.routes[0].group &&
    !n.routes[0].case &&
    !n.routes[0].send
  ) {
    if (
      list.length &&
      (def.entry === n.id ||
        Object.values(def.on ?? {}).includes(n.id) ||
        def.nodes.flatMap(exits).filter((e) => e.route.to === n!.id).length !==
          1)
    )
      break;
    list.push(n);
    const next: string = n.routes[0].to;
    n = def.nodes.find((x) => x.id === next);
  }
  return list;
}
export function extract(raw: Definition, list: Step[]): Plan {
  const first = list[0],
    last = list.at(-1)!;
  const result = last.returns ?? last.input;
  const ids = list.map((n) => n.id);
  const body = ids.map((id) => raw.nodes.find((n) => n.id === id)!);
  let end = "result";
  while (ids.includes(end)) end += "_";
  const stage = {
    id: first.id,
    input: first.input,
    kind: "stage",
    returns: result,
    routes: last.routes,
    body: {
      entry: { to: first.id },
      budget: list.length + 1,
      nodes: [
        ...body.slice(0, -1),
        { ...body.at(-1), routes: [{ to: end }] },
        { id: end, kind: "end", input: result },
      ],
    },
  };
  return {
    title: "Extract stage",
    description:
      ids.join(" → ") +
      " · One Temporal child with private history and a " +
      (list.length + 1) +
      " step budget. The stage keeps the ID of its first node.",
    definition: {
      ...raw,
      nodes: raw.nodes
        .filter((n) => !ids.slice(1).includes(n.id))
        .map((n) => (n.id === first.id ? stage : n)),
    },
    focus: first.id,
  };
}

export function GroupSteps({
  def,
  raw,
  node,
  propose,
}: {
  def: Definition;
  raw: Definition;
  node: Step;
  propose: Propose;
}) {
  const list = chain(def, node).slice(0, 63);
  const [count, set] = useState(2);
  if (list.length < 2) return null;
  return (
    <div className="structure">
      <h4>Group as stage</h4>
      <label>
        Include through
        <select
          value={Math.min(count, list.length)}
          onChange={(e) => set(+e.target.value)}
        >
          {list.slice(1).map((n, i) => (
            <option key={n.id} value={i + 2}>
              {n.id} · {i + 2} steps
            </option>
          ))}
        </select>
      </label>
      <Button
        size="1"
        variant="soft"
        onClick={() => propose(extract(raw, list.slice(0, count)))}
      >
        Preview extraction
      </Button>
    </div>
  );
}

export function WireTools({
  def,
  raw,
  edge,
  propose,
}: {
  def: Definition;
  raw: Definition;
  edge: EdgeSelection;
  propose: Propose;
}) {
  const source = def.nodes.find((n) => n.id === edge.source);
  const row = source && exits(source).find((r) => r.key === edge.key);
  if (
    !source ||
    !row ||
    !edge.key.startsWith("routes/") ||
    ["race", "fork", "loop"].includes(source.kind) ||
    def.nodes.some(
      (n) =>
        ["race", "fork"].includes(n.kind) &&
        n.routes?.some((r) => r.to === source.id),
    )
  )
    return null;
  const target = def.nodes.find((n) => n.id === row.route.to);
  if (!target) return null;
  return (
    <div className="structure">
      <h4>Insert on wire</h4>
      <div className="miniBar">
        <Button
          size="1"
          variant="soft"
          onClick={() => propose(splice(def, raw, edge, "branch"))}
        >
          + Branch
        </Button>
        {typeof target.input === "string" &&
          raw.types[target.input]?.record && (
            <Button
              size="1"
              variant="soft"
              onClick={() => propose(splice(def, raw, edge, "script"))}
            >
              + Script
            </Button>
          )}
      </div>
    </div>
  );
}

type Options = Record<string, { type: unknown; choices: string[] | null }>;
export function BindingPicker({
  options,
  send,
  update,
}: {
  options: Options;
  send: unknown;
  update: (value: unknown) => void;
}) {
  const binding = send as
    { ref?: string; fields?: Record<string, { ref?: string }> } | undefined;
  return (
    <div className="bindings">
      {Object.entries(options).map(([key, opt]) => {
        const current = key
          ? binding?.fields?.[key]?.ref
          : (binding?.ref ?? (send ? undefined : "out"));
        const choices = opt.choices ?? [];
        if (!choices.length)
          return key ? (
            <small key={key}>{key} · no compatible references</small>
          ) : null;
        return (
          <label key={key}>
            {key || "Payload"} ·{" "}
            {typeof opt.type === "string" ? opt.type : JSON.stringify(opt.type)}
            <select
              aria-label={"Bind " + (key || "payload")}
              value={current ?? ""}
              onChange={(e) => {
                const value = { ref: e.target.value };
                update(
                  key
                    ? {
                        ...binding,
                        fields: { ...binding?.fields, [key]: value },
                      }
                    : value,
                );
              }}
            >
              <option value="" disabled>
                Keep current mapping
              </option>
              {choices.map((ref) => (
                <option key={ref}>{ref}</option>
              ))}
            </select>
          </label>
        );
      })}
    </div>
  );
}
