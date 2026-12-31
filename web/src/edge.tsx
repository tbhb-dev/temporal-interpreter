import { useEffect, useState, type ComponentProps } from "react";
import { BindingPicker, type Plan } from "./structure";
import { Evidence } from "./evidence";
import { Predicate } from "./condition";
import { Badge, Button } from "@radix-ui/themes";
import {
  exits,
  describe,
  type Trace,
  type Step,
  type Definition,
  type EdgeSelection,
  type RouteSpec,
} from "./graph";

export function EdgeInspector({
  def,
  raw,
  propose,
  seek,
  trace,
  visits,
  root,
  edge,
  select,
  write,
}: {
  def: Definition;
  raw: Definition;
  propose: (p: Plan) => void;
  seek: (step: number) => void;
  trace?: Trace;
  visits: Trace[];
  root?: unknown;
  edge: EdgeSelection;
  select: (s: EdgeSelection) => void;
  write?: (n: Step) => void;
}) {
  const node = def.nodes.find((n) => n.id === edge.source);
  const [options, show] =
    useState<ComponentProps<typeof BindingPicker>["options"]>();
  const source = JSON.stringify(raw);
  const canBind =
    write &&
    def.version === 2 &&
    edge.key.startsWith("routes/") &&
    !["fork", "race"].includes(node?.kind ?? "") &&
    !def.nodes.some(
      (n) =>
        ["fork", "race"].includes(n.kind) &&
        n.routes?.some((r) => r.to === edge.source),
    );
  useEffect(() => {
    show(undefined);
    if (!canBind) return;
    const controller = new AbortController();
    const timer = setTimeout(async () => {
      try {
        const res = await fetch(
          "/api/validate?source=" +
            encodeURIComponent(edge.source) +
            "&route=" +
            edge.key.split("/")[1],
          {
            method: "POST",
            headers: { "Content-Type": "application/json" },
            body: source,
            signal: controller.signal,
          },
        );
        if (res.ok) show(await res.json());
      } catch {
        /* The editor reports validation and connection errors. */
      }
    }, 220);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [!!canBind, source, edge.source, edge.key]);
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
  const dispatch = node.kind === "fork" || node.kind === "race";
  const fixed =
    dispatch &&
    node.routes?.some(
      (r) => def.nodes.find((n) => n.id === r.to)?.kind === "activity",
    );
  const group = route.group;
  const guard = group && node.groups?.[group];
  const index = Number(key.split("/")[1]);
  const last = index === (node.routes?.length ?? 0) - 1;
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
      {trace && (
        <Evidence
          t={trace}
          root={root}
          visits={visits}
          node={node}
          seek={seek}
          inspect={select}
        />
      )}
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
            Only selected branches run. The join records Skipped for each
            excluded branch.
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
      {dispatch && !fixed && (
        <label>
          Match mode
          <select
            disabled={!write}
            value={node.mode ?? "all"}
            onChange={(e) =>
              write?.({ ...node, mode: e.target.value as Step["mode"] })
            }
          >
            <option value="first">First match</option>
            <option value="all">All matches</option>
          </select>
        </label>
      )}
      {fixed && <p>Registered panel votes require every branch.</p>}
      {options && (
        <BindingPicker
          options={options}
          send={route.send}
          update={(send) => change({ send })}
        />
      )}
      {rows.map((r, i) => (
        <button
          key={r.key}
          className={"row rule " + (key === r.key ? "current" : "")}
          onClick={() => select({ source: node.id, key: r.key })}
        >
          <b>
            {r.route.group && r.route.group + " · "}
            {r.label} → {r.route.to}
          </b>
          <code>
            {[r.route.case, describe(r.route.when)].filter(Boolean).join(" · ")}
          </code>
          {r.key.startsWith("routes/") && trace?.decisions?.[i] && (
            <Badge
              color={trace.decisions[i].reason === "matched" ? "green" : "gray"}
            >
              {trace.decisions[i].reason}
            </Badge>
          )}
        </button>
      ))}
      {route.case && <p>Variant · {route.case}</p>}
      {def.version === 2 &&
        key.startsWith("routes/") &&
        (!parallel || (dispatch && !fixed)) &&
        (node.kind !== "loop" || index === 0) && (
          <>
            {write && node.kind !== "loop" && (dispatch || !last) && (
              <label>
                Shared guard
                <select
                  value={group ?? ""}
                  onChange={(e) => {
                    let name = e.target.value;
                    const groups = { ...node.groups };
                    if (name === "+") {
                      let i = 1;
                      while (groups["group" + i]) i++;
                      name = "group" + i;
                      groups[name] = "true";
                    }
                    const routes = node.routes?.map((r, i) =>
                      i === index ? { ...r, group: name || undefined } : r,
                    );
                    if (group && !routes?.some((r) => r.group === group))
                      delete groups[group];
                    write({ ...node, groups, routes });
                  }}
                >
                  <option value="">None</option>
                  {Object.keys(node.groups ?? {}).map((k) => (
                    <option key={k}>{k}</option>
                  ))}
                  <option value="+">New shared guard</option>
                </select>
              </label>
            )}
            {guard && (
              <>
                <h4>Group · {group}</h4>
                <Predicate
                  value={guard}
                  write={
                    write
                      ? (v) =>
                          write({
                            ...node,
                            groups: { ...node.groups, [group!]: v },
                          })
                      : undefined
                  }
                />
              </>
            )}
            {write && (dispatch || group) && (
              <label>
                Route rule
                <select
                  value={
                    route.otherwise
                      ? "fallback"
                      : route.when != null
                        ? "when"
                        : "always"
                  }
                  onChange={(e) =>
                    change({
                      when: e.target.value === "when" ? "true" : undefined,
                      otherwise: e.target.value === "fallback" || undefined,
                    })
                  }
                >
                  <option value="always">Always</option>
                  <option value="when">When</option>
                  <option value="fallback">Otherwise</option>
                </select>
              </label>
            )}
            {route.when != null && (
              <>
                <h4>Route condition</h4>
                <Predicate
                  value={route.when}
                  write={write ? (v) => change({ when: v }) : undefined}
                />
              </>
            )}
            {dispatch && (
              <p>
                Guards read input, root and visits. A branch that can be skipped
                needs a typed outcome or a race fallback.
              </p>
            )}
          </>
        )}
      {def.version === 1 &&
        (label === "if" || label === "else if" || label === "case") && (
          <label>
            CEL condition
            <textarea
              readOnly={!write}
              rows={4}
              value={describe(route.when)}
              onChange={(e) => change({ when: e.target.value })}
            />
          </label>
        )}
      <label>
        Destination
        <select
          disabled={!write || parallel || (node.kind === "loop" && index === 0)}
          value={route.to}
          onChange={(e) => {
            const to = e.target.value;
            const next = { ...route, to };
            propose({
              title: "Reconnect",
              description:
                node.id +
                " → " +
                to +
                " · Replaces " +
                route.to +
                " and preserves the guard and mapping.",
              focus: node.id,
              definition: {
                ...raw,
                nodes: raw.nodes.map((n) =>
                  n.id !== node.id
                    ? n
                    : key === "failure"
                      ? { ...n, failure: next }
                      : key === "exhausted"
                        ? { ...n, exhausted: def.version === 1 ? to : next }
                        : {
                            ...n,
                            routes: n.routes?.map((r, i) =>
                              i === index ? next : r,
                            ),
                          },
                ),
              },
            });
          }}
        >
          {def.nodes.map((n) => (
            <option key={n.id}>{n.id}</option>
          ))}
        </select>
      </label>
      {key === "exhausted" && <p>After {node.maxVisits} completed visits</p>}
      {write &&
        !parallel &&
        node.kind !== "loop" &&
        key.startsWith("routes/") && (
          <div className="editRules">
            <Button
              size="1"
              variant="soft"
              onClick={() => {
                const routes = [...(node.routes ?? [])];
                const i = Number(key.split("/")[1]);
                routes.splice(i, 0, {
                  group: route.group,
                  when: "false",
                  to: route.to,
                });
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
                  const groups = { ...node.groups };
                  if (group && !routes.some((r) => r.group === group))
                    delete groups[group];
                  write({
                    ...node,
                    routes,
                    groups: node.groups ? groups : undefined,
                  });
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
