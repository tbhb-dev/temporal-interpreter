import { Badge, Button } from "@radix-ui/themes";
import {
  exits,
  type Step,
  type Definition,
  type EdgeSelection,
  type RouteSpec,
} from "./graph";

export function EdgeInspector({
  def,
  edge,
  select,
  write,
}: {
  def: Definition;
  edge: EdgeSelection;
  select: (s: EdgeSelection) => void;
  write?: (n: Step) => void;
}) {
  const node = def.nodes.find((n) => n.id === edge.source);
  if (!node) return null;
  const rows = exits(node);
  const row = rows.find((r) => r.key === edge.key);
  if (!row) return null;
  const { key, route, label } = row;
  const change = (patch: Partial<RouteSpec>) => {
    const next = { ...route, ...patch };
    if (key === "exhausted")
      write?.({ ...node, exhausted: def.version === 1 ? next.to : next });
    else if (key === "failure") write?.({ ...node, failure: next });
    else
      write?.({
        ...node,
        routes: node.routes?.map((r, i) => (key === "routes/" + i ? next : r)),
      });
  };
  const race =
    node.kind === "race" ||
    def.nodes.some(
      (n) => n.kind === "race" && n.routes?.some((r) => r.to === node.id),
    );
  const parallel =
    race ||
    node.kind === "fork" ||
    def.nodes.some(
      (n) => n.kind === "fork" && n.routes?.some((r) => r.to === node.id),
    );
  return (
    <>
      <h4>Edge inspector</h4>
      <h3>
        {node.id} → {route.to}
      </h3>
      <Badge>
        {node.id} / {key}
      </Badge>
      {race ? (
        <>
          <h4>Race</h4>
          <p>
            The first valid success wins. Remaining work receives a cancellation
            request.
          </p>
        </>
      ) : parallel ? (
        <>
          <h4>Parallel branches</h4>
          <p>
            All named branches start together. The join waits for every typed
            result.
          </p>
        </>
      ) : (
        <>
          <h4>Decision order</h4>
          <p>
            The first matching route wins. A visit limit takes precedence over
            normal routes.
          </p>
        </>
      )}
      {rows.map((r) => (
        <button
          key={r.key}
          className={"row rule " + (key === r.key ? "current" : "")}
          onClick={() => select({ source: node.id, key: r.key })}
        >
          <b>
            {r.label} → {r.route.to}
          </b>
          <code>
            {[r.route.case, r.route.when].filter(Boolean).join(" · ")}
          </code>
        </button>
      ))}
      {route.case && <p>Variant · {route.case}</p>}
      {(label === "if" || label === "else if" || label === "case") && (
        <label>
          CEL condition
          <textarea
            readOnly={!write}
            rows={4}
            value={route.when ?? ""}
            onChange={(e) => change({ when: e.target.value })}
          />
        </label>
      )}
      <label>
        Destination
        <select
          disabled={!write || parallel}
          value={route.to}
          onChange={(e) => change({ to: e.target.value })}
        >
          {def.nodes.map((n) => (
            <option key={n.id}>{n.id}</option>
          ))}
        </select>
      </label>
      {key === "exhausted" && <p>After {node.maxVisits} completed visits</p>}
      {write && !parallel && key.startsWith("routes/") && (
        <div className="editRules">
          <Button
            size="1"
            variant="soft"
            onClick={() => {
              const routes = [...(node.routes ?? [])];
              const i = Number(key.split("/")[1]);
              routes.splice(i, 0, { when: "false", to: route.to });
              write({ ...node, routes });
            }}
          >
            Insert condition before
          </Button>
          {label !== "else" && label !== "then" && (
            <Button
              size="1"
              color="red"
              variant="ghost"
              onClick={() => {
                const routes = node.routes!.filter((r) => r !== route);
                write({ ...node, routes });
                select({
                  source: node.id,
                  key: "routes/" + (routes.length - 1),
                });
              }}
            >
              Remove condition
            </Button>
          )}
        </div>
      )}
      <h4>Data binding</h4>
      {route.send ? (
        <pre>{JSON.stringify(route.send, null, 2)}</pre>
      ) : (
        <p>
          {key === "exhausted"
            ? "Pass the limit result"
            : key === "failure"
              ? "Pass the original input"
              : "Pass the node output unchanged"}
        </p>
      )}
    </>
  );
}
