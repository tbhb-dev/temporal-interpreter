import {
  ReactFlow,
  Background,
  Controls,
  Position,
  Handle,
  MarkerType,
  type NodeProps,
  type Node,
} from "@xyflow/react";
import {
  CodeIcon,
  CheckIcon,
  PersonIcon,
  LightningBoltIcon,
  LockClosedIcon,
  Share2Icon,
  ArrowRightIcon,
} from "@radix-ui/react-icons";
import { useState } from "react";

export const icons = {
  script: CodeIcon,
  approval: PersonIcon,
  policy: LockClosedIcon,
  branch: Share2Icon,
  agent: LightningBoltIcon,
  end: CheckIcon,
};
export type Step = {
  id: string;
  kind: keyof typeof icons;
  accept: string[];
  returns?: string;
  code?: string;
  maxVisits?: number;
  exhausted?: string;
  routes?: { when?: string; to: string }[];
};
export type Definition = {
  version: number;
  name: string;
  types: Record<string, Record<string, string>>;
  entry: string;
  budget: number;
  nodes: Step[];
};
export type Trace = {
  phase: string;
  call: { id: string; step: number; visit: number; input: unknown };
  output?: unknown;
  next?: string;
  object?: string;
};
type Card = Node<{ step: Step; phase?: string; entry: boolean }, "card">;
function CardNode({ data, selected }: NodeProps<Card>) {
  const { step, phase, entry } = data;
  const Icon = icons[step.kind] ?? CodeIcon;
  return (
    <div className={"card " + (selected ? "selected " : "") + (phase ?? "")}>
      <Handle type="target" position={Position.Top} />
      <span className={"glyph " + step.kind}>
        <Icon width={19} height={19} />
      </span>
      <div>
        <strong>{step.id}</strong>
        <small>
          {step.kind} {step.maxVisits ? " · ×" + step.maxVisits : ""}
        </small>
      </div>
      {phase ? (
        <span className="phase">
          {phase === "advanced" ? <CheckIcon /> : phase}
        </span>
      ) : entry ? (
        <span className="phase">entry</span>
      ) : (
        <ArrowRightIcon />
      )}
      {step.kind !== "end" && (
        <Handle type="source" position={Position.Bottom} />
      )}
    </div>
  );
}
const nodeTypes = { card: CardNode };
export function Graph({
  def,
  events,
  selected,
  select,
  edit,
}: {
  def: Definition;
  events: Trace[];
  selected: string;
  select: (s: string) => void;
  edit?: (d: Definition) => void;
}) {
  const [placed, place] = useState<Card[]>([]);
  const previous = new Map(placed.map((n) => [n.id, n]));
  const layout = new Map<string, { x: number; y: number }>();
  const queue = [def.entry];
  const byID = new Map(def.nodes.map((n) => [n.id, n]));
  let y = 0;
  while (queue.length) {
    const row = queue.splice(0);
    let x = 0;
    for (const id of row) {
      const node = byID.get(id);
      if (!node || layout.has(id)) continue;
      layout.set(id, { x, y });
      x += 320;
      for (const route of node.routes ?? []) queue.push(route.to);
      if (node.exhausted) queue.push(node.exhausted);
    }
    y += 112;
  }
  const nodes: Card[] = def.nodes.map((step, i) => ({
    type: "card",
    id: step.id,
    selected: selected === step.id,
    data: {
      step,
      phase: events.filter((e) => e.call.id === step.id).at(-1)?.phase,
      entry: def.entry === step.id,
    },
    measured: previous.get(step.id)?.measured,
    position: previous.get(step.id)?.position ??
      layout.get(step.id) ?? { x: 0, y: y + i * 112 },
  }));
  const edges = def.nodes.flatMap((n) =>
    [
      ...(n.routes ?? []),
      ...(n.exhausted ? [{ to: n.exhausted, when: "exhausted" }] : []),
    ].map((r, i) => {
      const active = events.some((e) => e.call.id === n.id && e.next === r.to);
      const color = active ? "#229377" : "#969db2";
      return {
        id: n.id + "-" + i,
        source: n.id,
        target: r.to,
        type: i === 0 ? "smoothstep" : "default",
        animated: active,
        style: { stroke: color, strokeWidth: 1.7 },
        markerEnd: { type: MarkerType.ArrowClosed, color },
        label:
          r.when === "exhausted"
            ? "limit"
            : (n.routes?.length ?? 0) > 1
              ? r.when
                ? "if"
                : "else"
              : "",
        labelStyle: { fill: "#666e86", fontSize: 11 },
      };
    }),
  );
  return (
    <ReactFlow
      nodes={nodes}
      edges={edges}
      fitView
      fitViewOptions={{ padding: 0.16, maxZoom: 1.15 }}
      minZoom={0.25}
      nodeTypes={nodeTypes}
      nodesConnectable={!!edit}
      onNodeClick={(_, node) => select(node.id)}
      onNodesChange={(changes) => place(changes.applyTo(nodes))}
      onConnect={({ source, target }) =>
        edit?.({
          ...def,
          nodes: def.nodes.map((n) =>
            n.id === source
              ? {
                  ...n,
                  routes: [
                    ...(n.routes ?? []).filter((r) => r.when),
                    { to: target },
                  ],
                }
              : n,
          ),
        })
      }
    >
      <Background gap={18} size={1.15} color="#cbd0de" />
      <Controls showInteractive={false} />
    </ReactFlow>
  );
}
