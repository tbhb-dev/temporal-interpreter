import {
  ReactFlow,
  useNodesInitialized,
  useReactFlow,
  Background,
  Controls,
  Position,
  Handle,
  MarkerType,
  type NodeProps,
  type Node,
} from "@xyflow/react";
import {
  LayersIcon,
  ClockIcon,
  GearIcon,
  CodeIcon,
  CheckIcon,
  PersonIcon,
  LightningBoltIcon,
  LockClosedIcon,
  Share2Icon,
  ArrowRightIcon,
} from "@radix-ui/react-icons";
import { useLayout, edgeTypes } from "./layout";
import { useState, useEffect } from "react";

export const icons = {
  call: LayersIcon,
  mapreduce: Share2Icon,
  stage: LayersIcon,
  loop: Share2Icon,
  try: LockClosedIcon,
  race: LightningBoltIcon,
  foreach: LayersIcon,
  select: ClockIcon,
  fork: Share2Icon,
  join: LayersIcon,
  activity: GearIcon,
  wait: ClockIcon,
  script: CodeIcon,
  approval: PersonIcon,
  policy: LockClosedIcon,
  branch: Share2Icon,
  agent: LightningBoltIcon,
  end: CheckIcon,
};
export type Condition =
  string | { and: Condition[] } | { or: Condition[] } | { not: Condition };
export function describe(condition?: Condition, cel = false): string {
  if (!condition) return "";
  if (typeof condition === "string") return condition;
  if (typeof condition !== "object") return "Invalid condition";
  if ("not" in condition)
    return (cel ? "!(" : "NOT (") + describe(condition.not, cel) + ")";
  const and = "and" in condition;
  const terms = and ? condition.and : condition.or;
  return Array.isArray(terms)
    ? "(" +
        terms
          .map((t) => (cel ? "(" + describe(t, true) + ")" : describe(t)))
          .join(cel ? (and ? " && " : " || ") : and ? " AND " : " OR ") +
        ")"
    : "Invalid condition";
}
export type RouteSpec = {
  when?: Condition;
  group?: string;
  otherwise?: boolean;
  case?: string;
  to: string;
  send?: unknown;
};
export type EdgeSelection = { source: string; key: string };
export type Step = {
  revision?: string;
  tree?: import("./hierarchy").TreeSpec;
  subscribe?: string;
  mode?: "first" | "all";
  groups?: Record<string, Condition>;
  exit?: "break" | "continue";
  id: string;
  kind: keyof typeof icons;
  accept: string[];
  returns?: string;
  code?: string;
  maxVisits?: number;
  exhausted?: string | RouteSpec;
  failure?: RouteSpec;
  routes?: RouteSpec[];
  activity?: string;
  body?: { nodes: Step[]; entry: RouteSpec };
  concurrency?: number;
  signals?: string[];
  timeoutSeconds?: number;
  input?: unknown;
};
export type Definition = {
  library?: Record<string, Definition>;
  on?: Record<string, string>;
  version: number;
  name: string;
  types: Record<string, Record<string, string>>;
  entry: string;
  budget: number;
  nodes: Step[];
};
// Project v2 ports for layout only. Edits always target the original JSON.
export function project(value: unknown): Definition {
  const v = value as Definition;
  if (v.version !== 2) return v;
  return {
    ...v,
    entry: (v.entry as unknown as RouteSpec).to,
    nodes: v.nodes.map((n) => ({
      ...n,
      accept: [
        typeof n.input === "string"
          ? n.input
          : n.input && typeof n.input === "object" && "outcome" in n.input
            ? "Outcome"
            : "Exhausted",
      ],
    })),
  };
}
export function exits(n: Step) {
  const normal = (n.routes ?? []).map((r, i, all) => ({
    key: "routes/" + i,
    route: r,
    label: r.otherwise
      ? "else"
      : n.kind === "fork" || n.kind === "race"
        ? n.kind
        : r.case
          ? "case"
          : i < all.length - 1
            ? i
              ? "else if"
              : "if"
            : all.length > 1
              ? "else"
              : "then",
  }));
  if (n.exhausted)
    normal.push({
      key: "exhausted",
      route:
        typeof n.exhausted === "string" ? { to: n.exhausted } : n.exhausted,
      label: "limit",
    });
  if (n.failure)
    normal.push({ key: "failure", route: n.failure, label: "failure" });
  return normal;
}
export type Trace = {
  temporalRun?: string;
  children?: import("./hierarchy").Partition[];
  sources?: Record<string, number>;
  exit?: string;
  decisions?: { to: string; reason: string }[];
  winner?: string;
  route?: string;
  phase: string;
  call: {
    id: string;
    step: number;
    visit: number;
    exhausted?: boolean;
    input: unknown;
  };
  output?: unknown;
  next?: string;
  object?: string;
};
type Card = Node<
  {
    step: Step;
    handler?: string;
    expanded: boolean;
    toggle: () => void;
    phase?: string;
    visit?: number;
    entry: boolean;
    horizontal: boolean;
    chosen?: string;
    active?: string[];
    exit?: string;
    inspect?: (e: EdgeSelection) => void;
  },
  "card"
>;
function CardNode({ data, selected }: NodeProps<Card>) {
  const { step, phase, entry } = data;
  const Icon = icons[step.kind] ?? CodeIcon;
  const routes = exits(step);
  const grouped = routes.length > 1;
  return (
    <div
      className={
        "card " +
        (grouped ? "grouped " : "") +
        (data.expanded ? "expanded " : "") +
        (selected ? "selected " : "") +
        (phase ?? "")
      }
    >
      <Handle
        type="target"
        position={data.horizontal ? Position.Left : Position.Top}
      />
      <span className={"glyph " + step.kind}>
        <Icon width={19} height={19} />
      </span>
      <div>
        <strong>{step.id}</strong>
        <small>
          {step.subscribe
            ? "NATS · " + step.subscribe
            : data.handler
              ? "on " + data.handler
              : step.kind}{" "}
          {step.mode && " · " + step.mode} {data.exit && " · " + data.exit}
          {step.concurrency && "× " + step.concurrency}{" "}
          {step.maxVisits
            ? " · " + (data.visit ?? 0) + "/" + step.maxVisits
            : data.visit && data.visit > 1
              ? " · visit " + data.visit
              : ""}
        </small>
      </div>
      {step.body ? (
        <button
          aria-expanded={data.expanded}
          className="nodrag expand"
          title={"Toggle " + step.id + " steps"}
          onClick={(e) => {
            e.stopPropagation();
            data.toggle();
          }}
        >
          {data.expanded ? "−" : "+"} {step.body.nodes.length}
        </button>
      ) : phase ? (
        <span className="phase">
          {phase === "advanced" ? <CheckIcon /> : phase}
        </span>
      ) : entry ? (
        <span className="phase">entry</span>
      ) : (
        <ArrowRightIcon />
      )}
      {grouped ? (
        <div className="decision">
          {routes.map(({ key, route, label }, i) => {
            const condition = [route.case, describe(route.when)]
              .filter(Boolean)
              .join(" · ");
            return (
              <div
                className={
                  "choice " +
                  (route.group ? "inGroup " : "") +
                  (data.chosen === key ? "picked " : "") +
                  (data.active?.includes(key) ? "taken" : "")
                }
                key={key}
              >
                <button
                  type="button"
                  className="nodrag"
                  title={condition || label}
                  onClick={(e) => {
                    if (data.inspect) {
                      e.stopPropagation();
                      data.inspect({ source: step.id, key });
                    }
                  }}
                >
                  <b>
                    {route.group && <small>{route.group}</small>}
                    {label}
                  </b>
                  <code>{condition}</code>
                  <span>→ {route.to}</span>
                </button>
                <Handle
                  type="source"
                  id={key}
                  position={
                    !data.horizontal && !i ? Position.Left : Position.Right
                  }
                  isConnectable={
                    key.startsWith("routes/") &&
                    !["fork", "race", "loop"].includes(step.kind)
                  }
                />
              </div>
            );
          })}
        </div>
      ) : (
        step.kind !== "end" &&
        step.kind !== "wait" && (
          <Handle
            type="source"
            position={data.horizontal ? Position.Right : Position.Bottom}
          />
        )
      )}
      {data.expanded && (
        <div className="inside">
          {step.body?.nodes.map((n) => (
            <div key={n.id}>
              <b>{n.id}</b>
              <small>{n.exit ?? n.kind}</small>
              <code>{n.routes?.map((r) => "→ " + r.to).join(" ")}</code>
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
function Follow({ id }: { id: string }) {
  const ready = useNodesInitialized();
  const { fitView } = useReactFlow();
  useEffect(() => {
    if (!ready) return;
    void fitView({
      nodes: id ? [{ id }] : undefined,
      padding: "52px",
      maxZoom: 1,
      duration: 240,
    });
  }, [ready, id, fitView]);
  return null;
}
const nodeTypes = { card: CardNode };
export function Graph({
  def,
  follow,
  votes,
  events,
  selected,
  select,
  edit,
  edge,
  inspect,
}: {
  def: Definition;
  follow?: boolean;
  votes?: Record<string, { verdict: string }>;
  events: Trace[];
  selected: string;
  select: (s: string) => void;
  edit?: (
    source: string,
    key: string | null | undefined,
    target: string,
  ) => void;
  edge?: EdgeSelection;
  inspect?: (e: EdgeSelection) => void;
}) {
  const [opened, expand] = useState<string[]>([]);
  const horizontal = def.nodes.some((n) => exits(n).length > 4);
  const layout = useLayout(
    def.nodes.map((n) => ({
      id: n.id,
      extra:
        n.body && opened.includes(n.id) ? n.body.nodes.length * 32 + 12 : 0,
      ports: exits(n).map((r) => ({ key: r.key, to: r.route.to })),
    })),
    horizontal,
  );
  const [placed, place] = useState<{ key: string; nodes: Card[] }>();
  if (!layout) return <p>Arranging workflow…</p>;
  const previous = new Map(
    (placed?.key === layout.key ? placed.nodes : []).map((n) => [n.id, n]),
  );
  const branchOwner = new Map(
    def.nodes
      .filter((n) => n.kind === "fork" || n.kind === "race")
      .flatMap((n) => exits(n).map(({ route }) => [route.to, n.id] as const)),
  );
  const latest = (id: string) =>
    events.filter((e) => e.call.id === (branchOwner.get(id) ?? id)).at(-1);
  function skipped(id: string) {
    const reason =
      branchOwner.has(id) &&
      latest(id)?.decisions?.find((d) => d.to === id)?.reason;
    return reason && reason !== "matched";
  }
  function taken(n: Step) {
    const e = latest(n.id);
    if (!e?.next) return;
    if (n.kind === "fork")
      return exits(n)
        .filter((_, i) => !e.decisions || e.decisions[i]?.reason === "matched")
        .map((r) => r.key);
    if (n.kind === "race")
      return exits(n)
        .filter((r) => r.route.to === e.winner)
        .map((r) => r.key);
    if (e.winner && e.winner !== n.id) return;
    if (branchOwner.has(n.id)) return skipped(n.id) ? [] : ["routes/0"];
    const options = exits(n);
    if (e.route)
      return options
        .filter((o) => e.route?.endsWith("/" + o.key))
        .map((o) => o.key);
    const matched = options.filter((o) => o.route.to === e.next);
    return matched.length === 1 ? [matched[0].key] : undefined;
  }
  const nodes: Card[] = def.nodes.map((step, i) => ({
    type: "card",
    id: step.id,
    selected: selected === step.id,
    data: {
      step,
      handler: Object.entries(def.on ?? {}).find(
        ([, target]) => target === step.id,
      )?.[0],
      expanded: !!step.body && opened.includes(step.id),
      toggle: () =>
        expand((prev) =>
          prev.includes(step.id)
            ? prev.filter((id) => id !== step.id)
            : [...prev, step.id],
        ),
      horizontal,
      exit: latest(step.id)?.exit,
      phase: skipped(step.id)
        ? "skipped"
        : (votes?.[step.id]?.verdict ??
          (latest(step.id)?.winner &&
          branchOwner.has(step.id) &&
          latest(step.id)?.winner !== step.id
            ? "lost"
            : latest(step.id)?.phase)),
      visit: latest(step.id)?.call.visit,
      inspect,
      chosen: edge?.source === step.id ? edge.key : undefined,
      active: taken(step),
      entry: def.entry === step.id,
    },
    measured: previous.get(step.id)?.measured,
    position: previous.get(step.id)?.position ??
      layout.positions.get(step.id) ?? { x: 0, y: i * 112 },
  }));
  const edges = def.nodes.flatMap((n) => {
    const ports = exits(n);
    return ports.map(({ route, key }) => {
      const active = taken(n)?.includes(key) ?? false;
      const chosen = edge?.source === n.id && edge.key === key;
      const color = chosen ? "#5642d9" : active ? "#16886b" : "#969db2";
      return {
        id: n.id + "/" + key,
        source: n.id,
        target: route.to,
        sourceHandle: ports.length > 1 ? key : undefined,
        type: "routed",
        data: { points: layout.lines.get(n.id + "/" + key) },
        animated: active,
        selected: chosen,
        interactionWidth: 24,
        style: { stroke: color, strokeWidth: chosen ? 3 : active ? 2.5 : 1.7 },
        markerEnd: { type: MarkerType.ArrowClosed, color },
      };
    });
  });
  return (
    <ReactFlow
      nodes={nodes}
      edges={edges}
      fitView
      fitViewOptions={{ padding: "36px", maxZoom: 1.15 }}
      minZoom={0.25}
      nodeTypes={nodeTypes}
      edgeTypes={edgeTypes}
      nodesConnectable={!!edit}
      onEdgeClick={(_, e) =>
        inspect?.({ source: e.source, key: e.id.slice(e.source.length + 1) })
      }
      onNodeClick={(_, node) => select(node.id)}
      onNodesChange={(changes) =>
        place({ key: layout.key, nodes: changes.applyTo(nodes) })
      }
      onConnect={({ source, sourceHandle, target }) =>
        edit?.(source, sourceHandle, target)
      }
    >
      {follow !== undefined && <Follow id={follow ? selected : ""} />}
      <Background gap={18} size={1.15} color="#cbd0de" />
      <Controls showInteractive={false} />
    </ReactFlow>
  );
}
