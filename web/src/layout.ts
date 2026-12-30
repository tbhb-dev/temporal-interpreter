import type { ElkNode, ElkPoint } from "elkjs/lib/elk-api";
import { useEffect, useState } from "react";
import { BaseEdge, getSmoothStepPath, type EdgeProps } from "@xyflow/react";
import { createElement } from "react";

type Layout = {
  positions: Map<string, ElkPoint>;
  lines: Map<string, ElkPoint[]>;
};
type Shape = {
  extra: number;
  id: string;
  ports: { key: string; to: string }[];
}[];
async function arrange(shape: Shape, horizontal: boolean): Promise<Layout> {
  const { default: ELK } = await import("elkjs/lib/elk.bundled.js");
  const graph: ElkNode = {
    id: "$graph",
    layoutOptions: {
      "elk.algorithm": "layered",
      "elk.direction": horizontal ? "RIGHT" : "DOWN",
      "elk.edgeRouting": "ORTHOGONAL",
      "elk.spacing.nodeNode": "40",
      "elk.layered.spacing.nodeNodeBetweenLayers": "54",
      "elk.layered.considerModelOrder.strategy": "NODES_AND_EDGES",
    },
    children: shape.map(({ id, ports, extra }) => {
      const group = ports.length > 1;
      const width = group ? 430 : 245,
        height = (group ? 68 + ports.length * 48 : 70) + extra;
      function port(key: string, side: string, x: number, y: number) {
        return {
          id: id + "/" + key,
          width: 0,
          height: 0,
          x,
          y,
          layoutOptions: { "elk.port.side": side },
        };
      }
      return {
        id,
        width,
        height,
        layoutOptions: { "elk.portConstraints": "FIXED_POS" },
        ports: [
          horizontal
            ? port("in", "WEST", 0, height / 2)
            : port("in", "NORTH", width / 2, 0),
          ...ports.map(({ key }, i) =>
            group
              ? !horizontal && !i
                ? port(key, "WEST", 0, 92 + i * 48)
                : port(key, "EAST", width, 92 + i * 48)
              : horizontal
                ? port(key, "EAST", width, height / 2)
                : port(key, "SOUTH", width / 2, height),
          ),
        ],
      };
    }),
    edges: shape.flatMap(({ id, ports }) =>
      ports
        .filter((r) => shape.some((n) => n.id === r.to))
        .map(({ key, to }) => ({
          id: "edge:" + id + "/" + key,
          sources: [id + "/" + key],
          targets: [to + "/in"],
        })),
    ),
  };
  const result = await new ELK().layout(graph);
  const positions = new Map<string, ElkPoint>();
  for (const n of result.children ?? [])
    positions.set(n.id, { x: n.x ?? 0, y: n.y ?? 0 });
  const lines = new Map<string, ElkPoint[]>();
  for (const e of result.edges ?? []) {
    const section = e.sections?.[0];
    if (section)
      lines.set(e.id.slice(5), [
        section.startPoint,
        ...(section.bendPoints ?? []),
        section.endPoint,
      ]);
  }
  return { positions, lines };
}
export function useLayout(shape: Shape, horizontal: boolean) {
  const key = JSON.stringify(shape);
  const [layout, set] = useState<Layout & { key: string }>();
  useEffect(() => {
    let live = true;
    const nodes: Shape = JSON.parse(key);
    arrange(nodes, horizontal)
      .then((result) => {
        if (live) set({ ...result, key });
      })
      .catch(() => {
        if (live)
          set({
            key,
            positions: new Map(
              nodes.map((n, i) => [n.id, { x: 0, y: i * 200 }]),
            ),
            lines: new Map(),
          });
      });
    return () => {
      live = false;
    };
  }, [key, horizontal]);
  return layout?.key === key ? layout : undefined;
}
function RoutedEdge(props: EdgeProps) {
  const {
    id,
    style,
    markerEnd,
    interactionWidth,
    sourceX,
    sourceY,
    targetX,
    targetY,
  } = props;
  const points = props.data?.points as ElkPoint[] | undefined;
  const a = points?.[0],
    b = points?.at(-1);
  // Dragging changes endpoints. Fall back to React Flow until relayout.
  const aligned =
    a &&
    b &&
    Math.hypot(a.x - sourceX, a.y - sourceY) < 10 &&
    Math.hypot(b.x - targetX, b.y - targetY) < 10;
  const path = aligned
    ? "M " + points!.map((p) => p.x + "," + p.y).join(" L ")
    : getSmoothStepPath(props)[0];
  return createElement(BaseEdge, {
    id,
    path,
    style,
    markerEnd,
    interactionWidth,
  });
}
export const edgeTypes = { routed: RoutedEdge };
