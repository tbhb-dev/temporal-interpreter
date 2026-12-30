import { useEffect, useRef, useState } from "react";
import { Badge, Button } from "@radix-ui/themes";
import { PlayIcon, DownloadIcon } from "@radix-ui/react-icons";
import { Graph, project, type Definition, type Trace } from "./graph";
import research from "../../examples/scenarios/research.json";
import stale from "../../examples/scenarios/stale.json";
import loop from "../../examples/scenarios/fix-loop.json";
import withdrawal from "../../examples/scenarios/withdrawal.json";
import atomic from "../../examples/scenarios/atomic.json";

import question from "../../examples/scenarios/question.json";
import offer from "../../examples/scenarios/question-offer.json";
import parallel from "../../examples/scenarios/parallel.json";
import loop2 from "../../examples/scenarios/fix-loop.v2.json";
const presets = {
  "Question · replacements": question,
  "Question · earlier answer": offer,
  "Parallel checks · v2": parallel,
  "Fix loop · v2": loop2,
  "Research · faults": research,
  "Research · stale evidence": stale,
  "Fix loop · escalation": loop,
  "Merge model · withdrawal": withdrawal,
  "Merge model · atomic": atomic,
  Custom: { effects: {} },
};
type Frame = Trace & { choice: number; at: number; events?: string[] };
type Report = {
  status: string;
  incomplete?: string;
  reason?: string;
  states: number;
  limit: number;
  transitions: number;
  violations: number;
  warnings?: string[];
  covered?: string[];
  outcomes: Record<string, number>;
  policies: number;
  policyCases: number;
  trace: Frame[] | null;
};
type Scenario = { model?: string; path?: number[]; simulate?: boolean };
type Bundle = { definition?: Definition; input?: unknown; scenario: Scenario };
const pretty = (v: unknown) => JSON.stringify(v, null, 2);

export function Verify({
  draft,
  input,
  post,
}: {
  draft: string;
  input: string;
  post: (path: string, body: unknown) => Promise<Report>;
}) {
  const graph = project(JSON.parse(draft));
  const entry = graph.entry;
  const initial =
    graph.version === 2
      ? entry === "checks"
        ? "Parallel checks · v2"
        : entry === "read"
          ? "Question · replacements"
          : entry === "test"
            ? "Fix loop · v2"
            : "Custom"
      : entry === "extract"
        ? "Research · faults"
        : entry === "test"
          ? "Fix loop · escalation"
          : "Custom";
  const [preset, setPreset] = useState<string>(initial);
  const [source, write] = useState(pretty(presets[initial]));
  const [imported, load] = useState<Bundle>();
  const [pending, busy] = useState(false);
  const [result, show] = useState<{ report: Report; bundle: Bundle }>();
  const [error, tell] = useState("");
  const [index, seek] = useState(0);
  const [playing, play] = useState(false);
  const report = result?.report;
  const trace = report?.trace ?? [];
  const frame = trace[index];
  const timeline = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const list = timeline.current;
    const row = list?.children[index] as HTMLElement | undefined;
    if (list && row)
      list.scrollTop = row.offsetTop - list.offsetTop - list.clientHeight / 2;
  }, [index, frame]);
  const model = result?.bundle.scenario.model;
  useEffect(() => {
    if (!playing) return;
    if (index >= trace.length - 1) {
      play(false);
      return;
    }
    const t = setTimeout(() => seek(index + 1), 1000);
    return () => clearTimeout(t);
  }, [playing, index, trace.length]);
  function reset() {
    play(false);
    seek(0);
    show(undefined);
    tell("");
  }
  function edit(text: string) {
    reset();
    write(text);
  }
  async function run(simulate: boolean) {
    reset();
    busy(true);
    try {
      const scenario = JSON.parse(source);
      if (!scenario || Array.isArray(scenario) || typeof scenario !== "object")
        throw Error("Expected a scenario object");
      if (simulate) {
        delete scenario.path;
        scenario.simulate = true;
      }
      const bundle: Bundle = scenario.model
        ? { scenario }
        : {
            scenario,
            definition: imported?.definition ?? JSON.parse(draft),
            input: imported?.input ?? JSON.parse(input),
          };
      const report = await post("verify", bundle);
      show({ report, bundle });
    } catch (e) {
      tell((e as Error).message);
    } finally {
      busy(false);
    }
  }
  function save() {
    if (!result) return;
    const scenario = {
      ...result.bundle.scenario,
      path: trace.map((f) => f.choice),
    };
    delete scenario.simulate;
    const url = URL.createObjectURL(
      new Blob([pretty({ ...result.bundle, scenario }) + "\n"], {
        type: "application/json",
      }),
    );
    const link = document.createElement("a");
    link.href = url;
    link.download = "regression.json";
    link.click();
    setTimeout(() => URL.revokeObjectURL(url), 1000);
  }
  function go(i: number) {
    play(false);
    seek(i);
  }
  return (
    <div className="verification">
      <div className="lab">
        <div className="labBar">
          <select
            aria-label="Scenario preset"
            value={preset}
            disabled={pending}
            onChange={(e) => {
              const key = e.target.value as keyof typeof presets;
              setPreset(key);
              load(undefined);
              edit(pretty(presets[key]));
            }}
          >
            {imported && <option value="Imported">Saved regression</option>}
            {Object.keys(presets).map((k) => (
              <option key={k}>{k}</option>
            ))}
          </select>
          <Button variant="soft" disabled={pending} onClick={() => run(true)}>
            Simulate
          </Button>
          <Button disabled={pending} onClick={() => run(false)}>
            {pending
              ? "Checking…"
              : imported
                ? "Run regression"
                : "Verify scenario"}
          </Button>
        </div>
        {error && (
          <div className="failure" role="alert">
            {error}
          </div>
        )}
        {report && (
          <div className="findings" aria-live="polite">
            <div className="metrics">
              <Badge
                color={
                  report.violations
                    ? "red"
                    : report.incomplete
                      ? "amber"
                      : report.status === "simulated"
                        ? "blue"
                        : "green"
                }
              >
                {report.incomplete
                  ? "Incomplete"
                  : report.violations
                    ? "Counterexample"
                    : report.status === "simulated"
                      ? "One simulation"
                      : "Exhaustive within model"}
              </Badge>
              <span>
                {report.states} / {report.limit} states
              </span>
              <span>{report.transitions} transitions</span>
              <span>
                {report.violations}{" "}
                {report.violations === 1 ? "violation" : "violations"}
              </span>
            </div>
            {report.reason && <div className="failure">{report.reason}</div>}
            {report.incomplete && (
              <div className="failure">{report.incomplete}</div>
            )}
            {report.warnings?.map((w) => (
              <p key={w}>{w}</p>
            ))}
            <details>
              <summary>Coverage & outcomes</summary>
              {!model && (
                <p>
                  Workflow, CEL and Starlark checked · {report.policies} Cedar
                  schemas checked · {report.policyCases} policy cases passed
                </p>
              )}
              <p>Reached {report.covered?.join(", ") || "no nodes"}</p>
              <p>
                {Object.entries(report.outcomes)
                  .map(([key, v]) => key + " × " + v)
                  .join(" · ")}
              </p>
            </details>
          </div>
        )}
        {!report ? (
          <div className="intro">
            <h3>Explore a workflow</h3>
            <p>
              Simulate the first choice at each step, or explore every declared
              alternative up to the state limit. No live activities run.
            </p>
            <p>
              Workflow scenarios use your draft and input. Script outputs and
              agent replies come from the scenario. Cedar and CEL run locally.
              The two merge models are independent of your draft.
            </p>
            {imported && (
              <p>
                Imported bundle ·{" "}
                {imported.definition?.name ?? imported.scenario.model} · uses
                its saved definition and input.
              </p>
            )}
          </div>
        ) : (
          <>
            {trace.length > 0 && (
              <div className="labBar playback">
                <Button
                  size="1"
                  variant="soft"
                  onClick={() => {
                    if (!playing) seek(0);
                    play(!playing);
                  }}
                >
                  <PlayIcon />
                  {playing ? "Pause" : model ? "Replay" : "Replay on canvas"}
                </Button>
                <input
                  type="range"
                  aria-label="Trace step"
                  min={0}
                  max={trace.length - 1}
                  value={index}
                  onChange={(e) => go(+e.target.value)}
                />
                <span>
                  {index + 1} / {trace.length}
                </span>
                {!report.incomplete && (
                  <Button size="1" variant="outline" onClick={save}>
                    <DownloadIcon /> Save regression
                  </Button>
                )}
              </div>
            )}
            {model ? (
              <div className="race">
                <h4>Independent merge model · {model}</h4>
                <p>
                  {model === "atomic"
                    ? "The forge checks plan freshness at merge."
                    : "The forge can merge before it sees a withdrawal."}
                </p>
                {trace.map((f, i) => (
                  <button
                    className={"row " + (i === index ? "current" : "")}
                    key={i}
                    onClick={() => go(i)}
                  >
                    {i + 1} · {f.call.id}
                  </button>
                ))}
                {frame && <pre>{pretty(frame.output)}</pre>}
              </div>
            ) : (
              result?.bundle.definition && (
                <div className="canvas">
                  <Graph
                    def={project(result.bundle.definition)}
                    events={trace.slice(0, index + 1)}
                    selected={frame?.call.id ?? ""}
                    select={(id) => {
                      const i = trace.findIndex((f) => f.call.id === id);
                      if (i >= 0) go(i);
                    }}
                  />
                </div>
              )
            )}
          </>
        )}
      </div>
      <aside className="details">
        {frame && (
          <>
            <h4>
              {report?.violations ? "Counterexample" : "Sample path"} ·{" "}
              {frame.at}s
            </h4>
            <b>
              {frame.call.id} · {frame.phase}
            </b>
            {frame.events?.map((e, i) => (
              <p key={i}>{e}</p>
            ))}
            <details>
              <summary>Step data</summary>
              <pre>{pretty(frame)}</pre>
            </details>
            <div className="timeline" ref={timeline}>
              {trace.map((f, i) => (
                <button
                  key={i}
                  onClick={() => go(i)}
                  className={"row " + (index === i ? "current" : "")}
                >
                  {i + 1} · {f.call.id} <small>{f.phase}</small>
                </button>
              ))}
            </div>
          </>
        )}
        <h4>Scenario JSON</h4>
        <textarea
          value={source}
          aria-label="Scenario JSON"
          disabled={pending}
          rows={frame ? 10 : 22}
          spellCheck={false}
          onChange={(e) => edit(e.target.value)}
        />
        <label>
          Load regression
          <input
            type="file"
            accept=".json"
            disabled={pending}
            onChange={async (e) => {
              const file = e.target.files?.[0];
              e.target.value = "";
              if (!file) return;
              reset();
              try {
                const bundle = JSON.parse(await file.text());
                if (
                  !bundle?.scenario ||
                  (!bundle.scenario.model &&
                    (!bundle.definition || !bundle.input))
                )
                  throw Error("Expected a saved regression bundle");
                setPreset("Imported");
                load(bundle);
                write(pretty(bundle.scenario));
              } catch (e) {
                tell((e as Error).message);
              }
            }}
          />
        </label>
        <p>
          Regression files include the input, graph and scenario. Keep sensitive
          data out of shared files.
        </p>
      </aside>
    </div>
  );
}
