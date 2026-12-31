import { Button } from "@radix-ui/themes";
import { useState } from "react";
import type { Definition, Trace } from "./graph";

export type Frame = Trace & {
  choice: number;
  choices?: number[];
  at: number;
  events?: string[];
  bindings?: Record<string, unknown>;
  sources?: Record<string, number>;
  evaluations?: { cel: string; result: unknown; cost: number }[];
  sent?: unknown;
};
export type Injection = {
  after?: number;
  version?: number;
  fail?: boolean;
  cancel?: boolean;
  interrupt?: string;
  signal?: string;
  command?: unknown;
};

export function Debugger({
  frame,
  definition,
  pending,
  fork,
}: {
  frame: Frame;
  definition: Definition;
  pending: boolean;
  fork: (choice: number, inj?: Injection) => void;
}) {
  const [seconds, advance] = useState(0);
  const [action, choose] = useState("");
  const [command, write] = useState('{"kind":"drop","id":"interrupt"}');
  const [error, tell] = useState("");
  const [choice, pick] = useState(frame.choice);
  const node = definition.nodes.find((n) => n.id === frame.call.id);
  const review = ["readReview", "readPanel"].includes(definition.entry);
  const input = frame.call.input as {
    data?: { current?: number; version?: number };
  };
  const [version, bump] = useState(
    (input?.data?.current ?? input?.data?.version ?? 0) + 1,
  );
  function branch() {
    const inj: Injection = {};
    if (seconds) inj.after = seconds;
    if (action === "cancel") inj.cancel = true;
    if (action === "fail") inj.fail = true;
    if (action === "advance") inj.version = version;
    if (action.startsWith("interrupt/")) inj.interrupt = action.slice(10);
    if (action.startsWith("signal/")) inj.signal = action.slice(7);
    if (action === "command") {
      try {
        inj.command = JSON.parse(command);
      } catch (e) {
        tell((e as Error).message);
        return;
      }
    }
    fork(node?.kind === "wait" && seconds > 0 ? 0 : choice, inj);
  }
  return (
    <>
      {frame.exit && (
        <p>
          Loop exit · <b>{frame.exit}</b>
        </p>
      )}
      <div className="decisions">
        {frame.decisions?.map((d, i) => (
          <div key={"route-" + i}>
            <code>{d.to}</code>
            <b className={d.reason === "matched" ? "hit" : "miss"}>
              {d.reason}
            </b>
          </div>
        ))}
        {frame.evaluations?.map((e, i) => (
          <div key={i}>
            <code>{e.cel}</code>
            <b className={e.result === false ? "miss" : "hit"}>
              {String(e.result)}
            </b>
            <small>Cost {e.cost}</small>
          </div>
        ))}
      </div>
      {frame.bindings && (
        <details>
          <summary>Bindings &amp; provenance</summary>
          {Object.entries(frame.bindings).map(([ref, v]) => (
            <div key={ref}>
              <code>{ref}</code> ·{" "}
              {frame.sources?.[ref] === 0
                ? "root or absent"
                : "step " + frame.sources?.[ref]}
              <pre>{JSON.stringify(v, null, 2)}</pre>
            </div>
          ))}
          {frame.sent != null && (
            <>
              <b>Sent to {frame.next}</b>
              <pre>{JSON.stringify(frame.sent, null, 2)}</pre>
            </>
          )}
        </details>
      )}
      <details className="inject">
        <summary>Fork from this step</summary>
        <p>
          Replay the prefix, then change what happens here. Later steps use the
          first matching choice.
        </p>
        {frame.choices && frame.choices.length > 1 && (
          <label>
            Scenario choice
            <select value={choice} onChange={(e) => pick(+e.target.value)}>
              {frame.choices.map((i) => (
                <option value={i} key={i}>
                  Choice {i}
                  {frame.choice === i ? " · current" : ""}
                </option>
              ))}
            </select>
          </label>
        )}
        <label>
          Inject event
          <select value={action} onChange={(e) => choose(e.target.value)}>
            <option value="">No interrupt</option>
            {review && <option value="advance">New subject version</option>}
            {definition.entry === "read" && (
              <option value="command">Question command</option>
            )}
            {node?.kind !== "end" &&
              Object.keys(definition.on ?? {}).map((e) => (
                <option key={e} value={"interrupt/" + e}>
                  Interrupt · {e}
                </option>
              ))}
            {node?.signals?.map((s) => (
              <option key={s} value={"signal/" + s}>
                {s}
              </option>
            ))}
            {node &&
              [
                "try",
                "script",
                "activity",
                "stage",
                "foreach",
                "fork",
                "race",
                "loop",
              ].includes(node.kind) && (
                <option value="fail">Fail effect</option>
              )}
            <option value="cancel">Cancel execution</option>
          </select>
        </label>
        {action === "advance" && (
          <label>
            Version
            <input
              type="number"
              min="1"
              value={version}
              onChange={(e) => bump(+e.target.value)}
            />
          </label>
        )}
        {action === "command" && (
          <textarea
            aria-label="Question command"
            rows={3}
            value={command}
            onChange={(e) => write(e.target.value)}
          />
        )}
        <label>
          Advance clock (seconds)
          <input
            type="number"
            min="0"
            max="31536000"
            value={seconds}
            onChange={(e) => advance(+e.target.value)}
          />
        </label>
        {error && <p role="alert">{error}</p>}
        <Button disabled={pending} size="1" onClick={branch}>
          Simulate fork
        </Button>
      </details>
    </>
  );
}
