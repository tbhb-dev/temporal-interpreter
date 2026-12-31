import { useState } from "react";
import { Badge, Button } from "@radix-ui/themes";
import { describe, type Step, type Trace, type EdgeSelection } from "./graph";

import type { Value } from "./fixtures";
const pretty = (v: unknown) => JSON.stringify(v, null, 2);
export function Pin({
  t,
  apply,
  pending,
}: {
  t: Trace;
  apply: (value: unknown) => void;
  pending: boolean;
}) {
  const [source, edit] = useState(pretty(t.output));
  const [error, report] = useState("");
  return (
    <details className="inject">
      <summary>Pin or override output</summary>
      <p>
        Offline only · applies to {t.call.id} visit {t.call.visit}. Guards run
        again. Later effects use fixture values, even if their inputs change.
      </p>
      <textarea
        aria-label="Pinned output"
        rows={9}
        value={source}
        onChange={(e) => edit(e.target.value)}
      />
      <div className="miniBar">
        <Button
          size="1"
          disabled={pending}
          onClick={() => {
            try {
              report("");
              apply(JSON.parse(source));
            } catch (e) {
              report((e as Error).message);
            }
          }}
        >
          Pin and simulate
        </Button>
        <Button
          variant="soft"
          size="1"
          onClick={() => {
            edit(pretty(t.output));
            report("");
          }}
        >
          Reset
        </Button>
      </div>
      {error && <p role="alert">{error}</p>}
    </details>
  );
}

const reasons: Record<string, string> = {
  "group false": "Shared guard was false",
  "lower priority": "Earlier match · not evaluated",
  "fallback skipped": "Already matched · fallback skipped",
  "different variant": "Different outcome · guard skipped",
  "condition false": "Guard returned false",
  matched: "Matched",
};

// Resolve only recorded reads. A missing value is not a false condition.
function sample(
  ref: string,
  step: number,
  t: Trace,
  root: unknown,
  visits: Trace[],
) {
  const recorded = (t as Trace & { bindings?: Record<string, unknown> })
    .bindings;
  if (recorded && Object.hasOwn(recorded, ref)) return recorded[ref];
  if (ref === "visits") return t.call.visit;
  const [scope, ...fields] = ref.split(".");
  let value: unknown;
  if (scope === "nodes") {
    value = visits.find((e) => e.call.step === step)?.output;
    fields.splice(0, fields.indexOf("output") + 1);
  } else if (scope === "root") value = root;
  else if (scope === "input") value = t.call.input;
  else if (scope === "out") value = t.output;
  else return;
  value = (value as Value | undefined)?.data;
  for (const field of fields) {
    if (!value || typeof value !== "object" || !Object.hasOwn(value, field))
      return;
    value = (value as Record<string, unknown>)[field];
  }
  return value;
}
export function Evidence({
  t,
  root,
  visits = [],
  node,
  seek,
  inspect,
}: {
  t: Trace;
  node: Step;
  root?: unknown;
  visits?: Trace[];
  seek: (step: number) => void;
  inspect?: (e: EdgeSelection) => void;
}) {
  const parallel = node.kind === "fork" || node.kind === "race";
  return (
    <div className="evidence">
      <h4>
        Step {t.call.step} · {node.id} <span>Visit {t.call.visit}</span>
      </h4>
      {t.exit && <p>Loop exit · {t.exit}</p>}
      {!!t.decisions?.length && (
        <>
          <p>
            {parallel && node.mode !== "first" ? "All matches" : "First match"}
            {parallel
              ? " · concurrent · " +
                (node.kind === "race" ? "first success" : "join selected")
              : ""}
          </p>
          {t.decisions.map((d, i) => {
            const route = node.routes?.[i],
              group = route?.group;
            const yes = d.reason === "matched";
            return (
              <div key={i}>
                {group && group !== node.routes?.[i - 1]?.group && (
                  <div className="sharedGuard">
                    {group} · {describe(node.groups?.[group])}
                  </div>
                )}
                <button
                  className={"row verdict " + (yes ? "yes" : "")}
                  disabled={!inspect}
                  onClick={() =>
                    inspect?.({ source: node.id, key: "routes/" + i })
                  }
                >
                  <strong>
                    {i + 1} · {d.to}
                  </strong>
                  <code>
                    {[route?.case, describe(route?.when)]
                      .filter(Boolean)
                      .join(" · ") ||
                      (route?.otherwise || (!parallel && i > 0)
                        ? "Otherwise"
                        : "Always")}
                  </code>
                  <span>
                    {reasons[d.reason] ?? d.reason}
                    {yes &&
                      t.winner &&
                      (d.to === t.winner ? " · winner" : " · lost")}
                  </span>
                </button>
              </div>
            );
          })}
        </>
      )}
      {!t.decisions?.length && t.next && (
        <p>
          {t.phase} → <b>{t.next}</b>
          {!t.route && node.routes && node.routes.length > 1
            ? " · no recorded verdicts"
            : ""}
        </p>
      )}
      {!!t.sources && Object.keys(t.sources).length > 0 && (
        <details open>
          <summary>Values read</summary>
          {Object.entries(t.sources).map(([ref, step]) => {
            const value = sample(ref, step, t, root, visits);
            return (
              <button
                key={ref}
                className="row sourceRow"
                disabled={!step}
                onClick={() => seek(step)}
              >
                <code>
                  {ref}
                  {value !== undefined && (
                    <strong>
                      {" "}
                      ={" "}
                      {value !== null && typeof value === "object"
                        ? "{…}"
                        : JSON.stringify(value).slice(0, 80)}
                    </strong>
                  )}
                </code>
                <Badge color="gray">
                  {step
                    ? "#" + step
                    : ref.startsWith("root")
                      ? "input"
                      : "absent"}
                </Badge>
              </button>
            );
          })}
        </details>
      )}
      <details>
        <summary>Input and output</summary>
        <pre>{pretty(t.call.input)}</pre>
        <pre>{pretty(t.output) ?? "No recorded output"}</pre>
      </details>
    </div>
  );
}
