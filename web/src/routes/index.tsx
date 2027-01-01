import { createFileRoute } from "@tanstack/react-router";
import { lazy, Suspense, useEffect, useState } from "react";
import { Badge, Button, SegmentedControl } from "@radix-ui/themes";
import {
  PlayIcon,
  CheckCircledIcon,
  PlusIcon,
  LayersIcon,
  ChevronRightIcon,
  CodeIcon,
  DashboardIcon,
  CounterClockwiseClockIcon,
} from "@radix-ui/react-icons";
const CodeMirror = lazy(() => import("@uiw/react-codemirror"));
import { json } from "@codemirror/lang-json";
import change from "../../../examples/change.json";
import issue from "../../../examples/issue.json";
import { GroupSteps, WireTools, type Plan } from "../structure";
import { Deliveries } from "../deliveries";
import { Evidence } from "../evidence";
import { capture, type ForkSeed } from "../fixtures";
import { Verify } from "../verify";
import { subscribe } from "../events";
import { ReviewPanel, type Review } from "../review";
import selective from "../../../examples/selective.json";
import selectiveInput from "../../../examples/selective-input.json";
import pullEvents from "../../../examples/pull-events.json";
import pullInputs from "../../../examples/pull-event-inputs.json";
import iteration from "../../../examples/iteration.json";
import iterationInput from "../../../examples/iteration-input.json";
import factory from "../../../examples/factory.json";
import factoryInput from "../../../examples/factory-input.json";
import panel from "../../../examples/panel.json";
import panelInput from "../../../examples/panel-input.json";
import review from "../../../examples/review.json";
import subject from "../../../examples/subject.json";
import batch from "../../../examples/batch.json";
import { Children, ChildSettings } from "../hierarchy";
import tree from "../../../examples/tree.json";
import treeInput from "../../../examples/tree-input.json";
import batchInput from "../../../examples/batch-input.json";
import contest from "../../../examples/contest.json";
import question from "../../../examples/question.json";
import ask from "../../../examples/ask.json";
import parallel from "../../../examples/parallel.json";
import loop2 from "../../../examples/fix-loop.v2.json";
import { EdgeInspector } from "../edge";
import {
  recordedWait,
  receiptLabel,
  publicationLabel,
  type Publication,
  type Receipt,
} from "../recovery";
import { QuestionPanel, type QuestionRecord } from "../question";
import {
  Graph,
  project,
  type EdgeSelection,
  icons,
  type Definition,
  type Step,
  type Trace,
} from "../graph";

const reviewProviders = [
  "fixture",
  "local-acp",
  "codex-acp",
  "claude-acp",
  "agy-acp",
];
const allProviders = [...reviewProviders, "codex", "claude", "agy"];

export const Route = createFileRoute("/")({ component: Studio, ssr: false });
type AgentSession = {
  node: string;
  operation: string;
  subject: string;
  identity: {
    harness: string;
    model?: string;
    adapterVersion?: string;
    startedAt: string;
    effort?: string;
    session: string;
    run: string;
  };
  trailer: string;
};

function AgentSessions({ sessions }: { sessions: AgentSession[] }) {
  return (
    <>
      <h4>Agent sessions · {sessions.length}</h4>
      {sessions.map(({ node, operation, subject, identity, trailer }) => (
        <details key={identity.run}>
          <summary>
            {node} · {identity.harness}{" "}
            {identity.model && <code>{identity.model}</code>}
          </summary>
          <p>
            {operation} · {identity.startedAt}
          </p>
          <p>
            Subject · <code>{subject}</code>
          </p>
          {identity.adapterVersion && (
            <p>ACP adapter · {identity.adapterVersion}</p>
          )}
          {trailer ? (
            <pre>{trailer}</pre>
          ) : (
            <>
              <p>
                {identity.harness === "fixture"
                  ? "Local fixture"
                  : "Incomplete identity"}{" "}
                · no trailer
              </p>
              <pre>
                Run · {identity.run}
                {"\n"}Session · {identity.session}
              </pre>
            </>
          )}
        </details>
      ))}
    </>
  );
}

type Run = {
  publication?: Publication;
  receipts?: Receipt[] | null;
  agents?: AgentSession[] | null;
  pull?: {
    question_id?: string;
    number: number;
    head: string;
    generation: number;
    closed: boolean;
    inbox: {
      delivery: string;
      first_step?: number;
      seq: number;
      kind: string;
      disposition: string | null;
      reason?: string;
      repair_id?: string;
      observation_id: string;
      conclusion?: string;
    }[];
    repairs: {
      id: string;
      generation: number;
      status: string;
      proposal?: { status: string; tests?: string };
      delivery?: {
        status: string;
        commit_sha?: string;
        ci_job?: string;
        details: Record<
          string,
          {
            commit: string;
            digest: string;
            tests: string;
            votes: Record<string, { verdict: string; note: string }>;
          }
        >;
      };
    }[];
  };
  question?: QuestionRecord;
  review?: Review;
  id: string;
  name: string;
  created: string;
  status: string;
  detail: string;
  events: Trace[];
  definition: Definition;
  input: unknown;
};
const pretty = (v: unknown) => JSON.stringify(v, null, 2);
async function api(path: string, body?: unknown) {
  const res = await fetch(
    "/api/" + path,
    body === undefined
      ? {}
      : {
          method: "POST",
          body: JSON.stringify(body),
          headers: { "Content-Type": "application/json" },
        },
  );
  if (!res.ok) throw Error(await res.text());
  return res.json();
}
function parseEditor(label: string, source: string) {
  try {
    return JSON.parse(source);
  } catch (e) {
    throw Error(label + " JSON · " + (e as Error).message);
  }
}
function Studio() {
  const [text, replace] = useState(""),
    [past, back] = useState<string[]>([]),
    [future, ahead] = useState<string[]>([]),
    [plan, preview] = useState<Plan>(),
    [cursor, move] = useState<number>(),
    [seed, seedFrom] = useState<ForkSeed & { input: string }>(),
    [drafts, setDrafts] = useState<Record<string, string>>({}),
    [provider, setProvider] = useState("fixture");
  const [streams, setStreams] = useState<Record<string, string>>({});
  const [runs, list] = useState<Run[]>([]),
    [id, setID] = useState(""),
    [run, inspect] = useState<Run>();
  const [edge, inspectEdge] = useState<EdgeSelection>();
  const [selection, setSelection] = useState(""),
    [view, viewAs] = useState("Canvas"),
    [notice, tell] = useState(""),
    [log, stream] = useState(""),
    [live, online] = useState(false);
  const [revisions, history] = useState<
    { id: string; definition: Definition }[]
  >([]);
  const [prompt, steer] = useState(""),
    [pending, busy] = useState(false);
  function write(value: string) {
    if (value === text) return;
    back((old) => [...old.slice(-39), text]);
    ahead([]);
    replace(value);
    preview(undefined);
  }
  function undo(redo: boolean) {
    const stack = redo ? future : past;
    if (!stack.length) return;
    if (redo) {
      back([...past, text]);
      ahead(future.slice(0, -1));
    } else {
      ahead([...future, text]);
      back(past.slice(0, -1));
    }
    replace(stack.at(-1)!);
    select("");
    preview(undefined);
    tell("");
  }
  const [applying, lock] = useState(false);
  async function applyPlan() {
    if (!plan) return;
    lock(true);
    tell("");
    try {
      await api("validate", plan.definition);
      write(pretty(plan.definition));
      select(plan.focus);
    } catch (e) {
      error(e as Error);
    } finally {
      lock(false);
    }
  }
  function error(e: Error) {
    tell(e.message);
  }
  function select(id: string) {
    inspectEdge(undefined);
    setSelection(id);
  }
  function choose(key: string, step?: number, children = false) {
    setID(key);
    const url = new URL(window.location.href);
    url.hash = key
      ? "run/" +
        encodeURIComponent(key) +
        (step ? "/step/" + step + (children ? "/tree" : "") : "")
      : "";
    window.history.replaceState(window.history.state, "", url);
  }
  function load(d: unknown) {
    setProvider("fixture");
    choose("");
    replace(pretty(d));
    back([]);
    ahead([]);
    preview(undefined);
    move(undefined);
    seedFrom(undefined);
    viewAs("Canvas");
    select(project(d).entry);
    tell("");
  }
  useEffect(() => {
    Promise.all([api("example"), api("revisions")])
      .then(([x, rows]) => {
        const link = window.location.hash.match(
          /^#run\/([a-zA-Z0-9_-]+)(?:\/step\/([1-9][0-9]*)(\/tree)?)?$/,
        );
        if (link) {
          replace(pretty(x.definition));
          open(link[1], link[2] ? Number(link[2]) : undefined, !!link[3]);
        } else load(x.definition);
        history(rows);
      })
      .catch(error);
  }, []);
  useEffect(() => {
    let current = true;
    stream("");
    setStreams({});
    inspect(undefined);
    function refresh() {
      api("runs")
        .then((rows) => {
          if (current) list(rows);
        })
        .catch(error);
      if (id)
        api("runs/" + id)
          .then((r) => {
            if (current) inspect(r);
          })
          .catch(error);
    }
    const unsubscribe = subscribe((value) => {
      if (typeof value === "boolean") {
        online(value);
        if (value) refresh();
        return;
      }
      const { subject, data } = JSON.parse(value);
      if (subject === "runs." + id + ".output") stream((s) => s + data);
      const prefix = "runs." + id + ".output-";
      if (subject.startsWith(prefix)) {
        const seat = subject.slice(prefix.length);
        setStreams((old) => ({ ...old, [seat]: (old[seat] ?? "") + data }));
      }
      if (subject.endsWith(".events")) refresh();
    });
    refresh();
    const timer = setInterval(refresh, 5000);
    return () => {
      current = false;
      unsubscribe();
      clearInterval(timer);
    };
  }, [id]);
  const active = id && run?.id === id ? run : undefined;
  const events = active?.events ?? [];
  const chain = new Map<string, { first: number; last: number }>();
  for (const { temporalRun, call } of events) {
    if (temporalRun)
      chain.set(temporalRun, {
        first: chain.get(temporalRun)?.first ?? call.step,
        last: call.step,
      });
  }
  const last = events.at(-1);
  const visits = Array.from(
    new Map(events.map((e) => [e.call.step, e])).values(),
  );
  const at =
    cursor === undefined
      ? visits.length - 1
      : visits.findIndex((e) => e.call.step === cursor);
  const current = visits[at];
  useEffect(() => {
    if (active && cursor !== undefined && at < 0) {
      choose(active.id);
      move(undefined);
      tell("That step is unavailable. Showing the latest visit.");
    }
  }, [active, cursor, at]);
  const visible =
    cursor === undefined ? events : events.filter((e) => e.call.step <= cursor);
  function seek(step?: number, children = view === "Children") {
    choose(id, step, children);
    move(step);
    select("");
    tell("");
  }

  let d: Definition | undefined;
  try {
    const v = project(active?.definition ?? JSON.parse(text));
    if (
      Array.isArray(v.nodes) &&
      v.nodes.every(
        (n: Step) =>
          n?.id &&
          Array.isArray(n.accept) &&
          (!n.routes ||
            (Array.isArray(n.routes) &&
              n.routes.every((r) => typeof r?.to === "string"))),
      )
    )
      d = v;
  } catch {}
  // Keep test data with its entry contract, even across canvas/JSON edits.
  const raw = d ? (active?.definition ?? JSON.parse(text)) : undefined;
  const v2 = d?.version === 2;
  const tag = v2
    ? raw.input
    : (d?.nodes.find((n) => n.id === d.entry)?.accept[0] ?? "");

  const isFactory = v2 && tag === "FactoryIssue";
  const isPanel = v2 && tag === "PanelSubject";
  const providers = !v2
    ? allProviders
    : isFactory
      ? ["fixture", "factory-acp"]
      : isPanel
        ? ["fixture", "panel-acp"]
        : tag === "Subject"
          ? reviewProviders
          : ["fixture"];
  const selectedProvider = providers.includes(provider) ? provider : "fixture";
  const fields = Object.entries(
    (v2 ? raw.types?.[tag]?.record : d?.types?.[tag]) ?? {},
  ).sort(([a], [b]) => a.localeCompare(b));
  const treeDraft = d?.nodes.some((n) => n.kind === "mapreduce");
  const childVisits = visits.filter((t) =>
    d?.nodes.some(
      (n) =>
        n.id === t.call.id && (n.kind === "call" || n.kind === "mapreduce"),
    ),
  );
  const childVisit =
    childVisits.find((t) => t.call.step === cursor) ?? childVisits[0];
  const contract = JSON.stringify([tag, fields, treeDraft]);
  const sample = [
    issue,
    change,
    ask,
    subject,
    panelInput,
    factoryInput,
    selectiveInput,
    iterationInput,
    treeDraft ? treeInput : batchInput,
  ].find((v) => v.tag === tag);
  const defaults: Record<string, unknown> = sample?.data ?? {};
  const data = Object.fromEntries(
    fields.map(([key, type]) => {
      const empty = type === "int" ? 0 : type === "bool" ? false : "";
      return [
        key,
        Array.isArray(defaults[key]) || typeof defaults[key] === typeof empty
          ? defaults[key]
          : empty,
      ];
    }),
  );
  const isPullEvent = v2 && tag === "PullEvent";
  const example = pretty(
    isPullEvent ? pullInputs["Failed job"] : { tag, data },
  );
  const input = drafts[contract] ?? example;
  let panelDraft: typeof panelInput | undefined;
  if (isPanel) {
    try {
      panelDraft = JSON.parse(input);
    } catch {}
  }
  const [validation, feedback] = useState<{
    message: string;
    contracts?: {
      records: Record<string, unknown>;
      nodes: Record<string, unknown>;
    };
  }>();
  useEffect(() => {
    if (id || !text) return;
    let current = true;
    feedback(undefined);
    const timer = setTimeout(async () => {
      try {
        const result = await api("validate?input", {
          definition: parseEditor("Workflow", text),
          input: parseEditor("Input", input),
        });
        if (current)
          feedback({
            message: result.warnings?.join(" · ") ?? "Workflow and input valid",
            contracts: result.contracts,
          });
      } catch (e) {
        if (current) feedback({ message: (e as Error).message });
      }
    }, 350);
    return () => {
      current = false;
      clearTimeout(timer);
    };
  }, [id, text, input]);
  function setInput(value: string) {
    setDrafts((old) => ({ ...old, [contract]: value }));
  }
  const selected = selection || current?.call.id || d?.entry || "";
  const step = d?.nodes.find((n) => n.id === selected);
  function open(key: string, step?: number, children = false) {
    move(step);
    seedFrom(undefined);
    preview(undefined);
    choose(key, step, children);
    select("");
    tell("");
    viewAs(children ? "Children" : "Canvas");
  }
  async function act(action: string) {
    busy(true);
    tell("");
    try {
      if (action === "validate") {
        const result = await api("validate?input", {
          definition: parseEditor("Workflow", text),
          input: parseEditor("Input", input),
        });
        tell(result.warnings?.join(" · ") ?? "Workflow and input valid");
      } else if (action === "save" || action === "run") {
        const value =
          action === "run" ? parseEditor("Input", input) : undefined;
        const { id: revision } = await api(
          "revisions",
          parseEditor("Workflow", text),
        );
        history(await api("revisions"));
        if (action === "run") {
          const result = await api("runs", {
            revision,
            input: value,
            provider: selectedProvider,
          });
          if (
            selectedProvider === "panel-acp" ||
            selectedProvider === "factory-acp"
          )
            setProvider("fixture");
          open(result.id);
        } else tell("Saved revision " + revision.slice(0, 8));
      } else {
        await api(
          "runs/" + id + "/" + (action === "reject" ? "decision" : action),
          action === "decision" || action === "reject"
            ? { step: last?.call.step, approved: action === "decision" }
            : action === "steer"
              ? { prompt }
              : {},
        );
        if (action === "steer") steer("");
      }
    } catch (e) {
      error(e as Error);
    } finally {
      busy(false);
    }
  }
  function add(kind: Step["kind"]) {
    if (!d) return;
    let i = d.nodes.length + 1;
    while (d.nodes.some((n) => n.id === kind + i)) i++;
    const node: Step = {
      id: kind + i,
      kind,
      accept: step?.returns
        ? [step.returns]
        : (step?.accept ?? [Object.keys(d.types)[0]]),
    };
    if (kind === "script") {
      node.returns = node.accept[0];
      node.code = "def run(tag, data):\n    return data";
    }
    write(pretty({ ...d, nodes: [...d.nodes, node] }));
    select(node.id);
  }
  const chooseEdge = (e: EdgeSelection) => {
    setSelection(e.source);
    inspectEdge(e);
  };
  function updateNode(node: Step) {
    const { accept, ...rest } = node;
    write(
      pretty({
        ...raw,
        nodes: raw.nodes.map((n: Step) =>
          n.id === node.id ? (v2 ? rest : node) : n,
        ),
      }),
    );
  }
  function forkHistory() {
    if (!d || !active || !current) return;
    try {
      let start = 0,
        end = visits.length;
      if (active.pull) {
        for (let i = 0; i < visits.length; i++) {
          if (visits[i].call.id !== d.entry) continue;
          if (i <= at) start = i;
          else {
            end = i;
            break;
          }
        }
      }
      const initial = active.pull ? visits[start].call.input : active.input;
      const data = capture(d, visits.slice(start, end), at - start);
      seedFrom({ ...data, input: pretty(initial) });
      viewAs("Verify");
    } catch (e) {
      error(e as Error);
    }
  }
  const wait = active && recordedWait(active.status, last);
  const waiting = active?.status === "waiting" && last?.phase === "waiting";
  async function command(kind: string, value: unknown) {
    try {
      await api("runs/" + id + "/" + kind, value);
      inspect(await api("runs/" + id));
    } catch (e) {
      error(e as Error);
    }
  }
  const selecting =
    active?.status === "selecting" && last?.phase === "selecting"
      ? d?.nodes.find((n) => n.id === last?.call.id)
      : undefined;

  return (
    <main inert={applying}>
      <header>
        <div className="brand">
          <span>
            <LayersIcon width={22} height={22} />
          </span>{" "}
          Interpreter
        </div>
        <div className="crumb">
          Workflows <ChevronRightIcon /> <b>{d?.name ?? "Editor"}</b>
        </div>
        <span className="connection">
          <i className={live ? "on" : ""} />
          {live ? "Live" : "Connecting"}
        </span>
      </header>
      <div className="workspace">
        <aside className="library">
          <h4>Workspace</h4>
          <button
            className={"row " + (!id && view !== "Deliveries" ? "current" : "")}
            onClick={() => open("")}
          >
            <DashboardIcon /> Workflow editor
          </button>
          <button
            className={"row " + (view === "Deliveries" ? "current" : "")}
            onClick={() => {
              viewAs("Deliveries");
              preview(undefined);
            }}
          >
            <LayersIcon />
            GitHub deliveries
          </button>
          <select
            aria-label="Load example"
            value=""
            onChange={(e) => {
              if (e.target.value === "research")
                api("example")
                  .then((x) => load(x.definition))
                  .catch(error);
              else
                load(
                  (
                    {
                      pullEvents,
                      selective,
                      iteration,
                      factory,
                      panel,
                      review,
                      tree,
                      batch,
                      contest,
                      question,
                      parallel,
                      loop: loop2,
                    } as Record<string, unknown>
                  )[e.target.value],
                );
            }}
          >
            <option value="" disabled>
              Examples
            </option>
            <option value="pullEvents">Pull events · v2</option>
            <option value="selective">Selective checks · v2</option>
            <option value="iteration">Loop exits · v2</option>
            <option value="factory">Software factory · v2</option>
            <option value="panel">Parallel review panel · v2</option>
            <option value="review">Versioned review · v2</option>
            <option value="contest">Build and race · v2</option>
            <option value="tree">Score tree · v2</option>
            <option value="batch">Batch release · v2</option>
            <option value="parallel">Parallel checks · v2</option>
            <option value="question">Question · v2</option>
            <option value="loop">CI and review · v2</option>
            <option value="research">Issue research · v1</option>
          </select>
          <select
            aria-label="Load saved revision"
            value=""
            onChange={(e) => {
              const r = revisions.find((x) => x.id === e.target.value);
              if (r) load(r.definition);
            }}
          >
            <option value="">Saved revisions ({revisions.length})</option>
            {revisions.map((r) => (
              <option key={r.id} value={r.id}>
                {r.definition.name} · {r.id.slice(0, 7)}
              </option>
            ))}
          </select>
          <h4>
            <CounterClockwiseClockIcon /> Executions <span>{runs.length}</span>
          </h4>
          {runs.map((r) => (
            <button
              key={r.id}
              className={"row run " + (r.id === id ? "current" : "")}
              onClick={() => open(r.id)}
            >
              <div>
                <b>{r.name}</b>
                <i className={r.status} />
              </div>
              <small>
                {r.id.startsWith("pull-")
                  ? "PR #" + r.id.split("-").at(-1)
                  : r.id.slice(0, 8)}{" "}
                · {r.status}
              </small>
              <time>{new Date(r.created).toLocaleString()}</time>
            </button>
          ))}
          {!runs.length && <p>No executions yet.</p>}
        </aside>
        <section
          className={
            view === "Children" || view === "Verify" || view === "Deliveries"
              ? "verifySection"
              : ""
          }
        >
          {view === "Deliveries" ? (
            <div className="toolbar">
              <b>GitHub deliveries</b>
              <Button
                size="1"
                className="actions"
                variant="soft"
                onClick={() => viewAs("Canvas")}
              >
                Return to canvas
              </Button>
            </div>
          ) : (
            <div className="toolbar">
              <SegmentedControl.Root
                value={view}
                onValueChange={(v) => {
                  viewAs(v);
                  if (v === "Children") seek(childVisit.call.step, true);
                  else if (view === "Children") choose(id, cursor);
                  seedFrom(undefined);
                  preview(undefined);
                }}
              >
                <SegmentedControl.Item value="Canvas">
                  <DashboardIcon /> Canvas
                </SegmentedControl.Item>
                <SegmentedControl.Item value="JSON">
                  <CodeIcon /> JSON
                </SegmentedControl.Item>
                {id && childVisit && (
                  <SegmentedControl.Item value="Children">
                    Children
                  </SegmentedControl.Item>
                )}
                {(!id || view === "Verify") && (
                  <SegmentedControl.Item value="Verify">
                    <CheckCircledIcon /> Verify
                  </SegmentedControl.Item>
                )}
              </SegmentedControl.Root>
              {view !== "Verify" ? (
                <div className="actions">
                  {id ? (
                    <>
                      {view === "Children" && childVisit && (
                        <select
                          aria-label="Child step"
                          value={childVisit.call.step}
                          onChange={(e) => seek(Number(e.target.value))}
                        >
                          {childVisits.map((t) => (
                            <option key={t.call.step} value={t.call.step}>
                              Step {t.call.step} · {t.call.id}
                            </option>
                          ))}
                        </select>
                      )}
                      <Badge color={waiting ? "amber" : "iris"}>
                        {active?.status ?? "loading"}
                      </Badge>
                      <Button variant="soft" onClick={() => open("")}>
                        Back to editor
                      </Button>
                    </>
                  ) : (
                    <>
                      {view === "Canvas" && (
                        <div className="miniBar">
                          <Button
                            size="1"
                            variant="ghost"
                            disabled={!past.length || pending}
                            onClick={() => undo(false)}
                          >
                            Undo
                          </Button>
                          <Button
                            size="1"
                            variant="ghost"
                            disabled={!future.length || pending}
                            onClick={() => undo(true)}
                          >
                            Redo
                          </Button>
                        </div>
                      )}
                      <Button
                        disabled={pending}
                        variant="ghost"
                        onClick={() => act("validate")}
                      >
                        <CheckCircledIcon /> Validate
                      </Button>
                      <Button
                        disabled={pending}
                        variant="outline"
                        onClick={() => act("save")}
                      >
                        Save
                      </Button>
                      <Button disabled={pending} onClick={() => act("run")}>
                        <PlayIcon />{" "}
                        {selectedProvider === "factory-acp"
                          ? "Run live factory"
                          : selectedProvider === "panel-acp"
                            ? "Run live panel"
                            : "Run"}
                      </Button>
                    </>
                  )}
                </div>
              ) : (
                <span className="actions">
                  Offline ·{" "}
                  {id ? (
                    <Button
                      variant="soft"
                      size="1"
                      onClick={() => {
                        seedFrom(undefined);
                        viewAs("Canvas");
                      }}
                    >
                      Return to run
                    </Button>
                  ) : (
                    "virtual time"
                  )}
                </span>
              )}
            </div>
          )}
          {notice && view !== "Deliveries" && (
            <button className="notice" onClick={() => tell("")}>
              {notice} ×
            </button>
          )}
          {plan && !id && (
            <div className="proposal">
              <b>{plan.title}</b>
              <span>{plan.description}</span>
              <div className="miniBar">
                <Button size="1" disabled={pending} onClick={applyPlan}>
                  Validate and apply
                </Button>
                <Button
                  size="1"
                  variant="soft"
                  disabled={pending}
                  onClick={() => preview(undefined)}
                >
                  Dismiss
                </Button>
              </div>
            </div>
          )}
          {view === "Deliveries" ? (
            <Deliveries open={open} />
          ) : view === "Verify" ? (
            d ? (
              <Verify
                key={active ? id : text + input}
                seed={seed}
                draft={active ? pretty(active.definition) : text}
                input={seed?.input ?? input}
                post={api}
              />
            ) : (
              <p>Open JSON to finish the definition.</p>
            )
          ) : (
            <>
              <div className="canvas">
                {view === "Children" ? (
                  d && childVisit ? (
                    <Children
                      key={id + ":" + childVisit.call.step}
                      run={id}
                      def={d}
                      trace={childVisit}
                      live={active?.status === "running"}
                      back={() => {
                        choose(id, cursor);
                        viewAs("Canvas");
                      }}
                    />
                  ) : (
                    <p>
                      {active
                        ? "No child visit available."
                        : "Loading child workflows…"}
                    </p>
                  )
                ) : view === "JSON" ? (
                  <Suspense fallback={<p>Loading JSON editor…</p>}>
                    <CodeMirror
                      value={active ? pretty(active.definition) : text}
                      extensions={[json()]}
                      height="100%"
                      editable={!id}
                      onChange={write}
                    />
                  </Suspense>
                ) : d ? (
                  <Graph
                    key={id || d.name}
                    def={d}
                    selected={selected}
                    events={visible}
                    follow={cursor !== undefined ? true : undefined}
                    votes={
                      cursor === undefined ? active?.review?.votes : undefined
                    }
                    select={(node) => {
                      if (active) {
                        const hit =
                          visible.filter((e) => e.call.id === node).at(-1) ??
                          events.find((e) => e.call.id === node);
                        if (hit) seek(hit.call.step);
                      }
                      select(node);
                    }}
                    edge={edge}
                    inspect={chooseEdge}
                    edit={
                      id
                        ? undefined
                        : (source, key, target) => {
                            const n = d.nodes.find((x) => x.id === source)!;
                            const rows = n.routes ?? [];
                            const i = key
                              ? Number(key.split("/")[1])
                              : rows.length
                                ? rows.length - 1
                                : 0;
                            if (
                              !Number.isInteger(i) ||
                              i < 0 ||
                              i > rows.length ||
                              ["fork", "race", "loop"].includes(n.kind)
                            ) {
                              tell("Choose an ordinary route to reconnect");
                              return;
                            }
                            const routes = rows.slice();
                            routes[i] = { ...rows[i], to: target };
                            preview({
                              title: "Connect",
                              description:
                                source +
                                " → " +
                                target +
                                (rows[i]
                                  ? " · Replaces " +
                                    rows[i].to +
                                    " and keeps its condition and binding."
                                  : ""),
                              definition: {
                                ...raw,
                                nodes: raw.nodes.map((x: Step) =>
                                  x.id === source ? { ...x, routes } : x,
                                ),
                              },
                              focus: source,
                            });
                          }
                    }
                  />
                ) : (
                  <p>Open JSON to finish the definition.</p>
                )}
              </div>
              {current && view === "Canvas" && (
                <div className="scrubber">
                  <div className="miniBar">
                    <Button
                      variant="soft"
                      size="1"
                      disabled={at <= 0}
                      onClick={() => seek(visits[at - 1].call.step)}
                    >
                      Previous
                    </Button>
                    <select
                      aria-label="Execution visit"
                      value={current.call.step}
                      onChange={(e) => seek(+e.target.value)}
                    >
                      {visits.map((t) => (
                        <option value={t.call.step} key={t.call.step}>
                          #{t.call.step} · {t.call.id} · visit {t.call.visit} ·{" "}
                          {t.exit ?? t.phase}
                        </option>
                      ))}
                    </select>
                    <Button
                      variant="soft"
                      size="1"
                      disabled={at >= visits.length - 1}
                      onClick={() => seek(visits[at + 1].call.step)}
                    >
                      Next
                    </Button>
                    <Button variant="ghost" size="1" onClick={() => seek()}>
                      Latest
                    </Button>
                  </div>
                  <div className="visitTrack">
                    {visits.map((t, i) => (
                      <button
                        key={t.call.step}
                        title={"Step " + t.call.step + " · " + t.call.id}
                        aria-current={i === at ? "step" : undefined}
                        onClick={() => seek(t.call.step)}
                        className={i === at ? "now" : i < at ? "passed" : ""}
                      >
                        {t.call.id}
                      </button>
                    ))}
                  </div>
                </div>
              )}
              <footer>
                IR v{d?.version} <span>·</span> {d?.nodes.length} nodes{" "}
                <span>·</span> {d?.budget} step limit
                {!id && (
                  <span className="validation" title={validation?.message}>
                    {validation?.message ?? "Checking…"}
                  </span>
                )}
              </footer>
            </>
          )}
        </section>
        {view !== "Children" && view !== "Verify" && view !== "Deliveries" && (
          <aside
            className="details"
            key={id + "-" + selected + "-" + edge?.key}
          >
            {active && current && d && view === "Canvas" && (
              <>
                {v2 && (
                  <div className="forkRun">
                    {childVisit && (
                      <Button
                        size="1"
                        onClick={() => {
                          seek(childVisit.call.step, true);
                          viewAs("Children");
                        }}
                      >
                        Open execution tree
                      </Button>
                    )}
                    {d.nodes.some((n) => n.activity === "ReadQuestion") ||
                    visits.some((t) =>
                      [
                        "superseded",
                        "resumed",
                        "interrupted",
                        "canceled",
                      ].includes(t.phase),
                    ) ? (
                      <p>
                        This history needs a wake or interruption scenario. Use
                        Verify in the editor.
                      </p>
                    ) : (
                      <>
                        <Button size="1" variant="soft" onClick={forkHistory}>
                          Fork simulation from here
                        </Button>
                        <p>
                          Offline · reuses fixture values.{" "}
                          {active.review && "Activity state is simulated. "}{" "}
                          Review before exporting.
                        </p>
                      </>
                    )}
                  </div>
                )}
                {!edge &&
                  d.nodes
                    .filter(
                      (n) => n.id === current.call.id && selected === n.id,
                    )
                    .map((n) => (
                      <Evidence
                        key={n.id}
                        node={n}
                        t={current}
                        root={active.pull ? undefined : active.input}
                        visits={visits}
                        seek={seek}
                        inspect={chooseEdge}
                      />
                    ))}
              </>
            )}
            {edge && d ? (
              <>
                {!id && v2 && (
                  <WireTools edge={edge} def={d} raw={raw} propose={preview} />
                )}
                <EdgeInspector
                  def={d}
                  edge={edge}
                  raw={raw}
                  propose={preview}
                  root={active?.pull ? undefined : active?.input}
                  visits={visits}
                  seek={seek}
                  trace={visible
                    .filter((e) => e.call.id === edge.source)
                    .at(-1)}
                  select={chooseEdge}
                  write={id ? undefined : updateNode}
                />
              </>
            ) : (
              <>
                {id ? (
                  <>
                    <h4>Run inspector</h4>
                    <code>{id}</code>
                    {active?.detail && <p>{active.detail}</p>}
                    {wait && (
                      <section className="recovery">
                        <strong>Last recorded wait</strong>
                        <p>{wait}</p>
                        <small>
                          Snapshot only. The workflow may already have resumed.
                        </small>
                      </section>
                    )}
                    {active?.review &&
                      active.review.current !== active.review.input.version && (
                        <p role="status">
                          Stale review · input v{active.review.input.version},
                          current v{active.review.current}. Check the latest
                          revision before acting.
                        </p>
                      )}
                    {active?.publication && (
                      <section className="recovery">
                        <strong role="status">
                          {publicationLabel(active.publication)}
                        </strong>
                        <p>Simulated review · {active.publication.intent}</p>
                        <p>
                          Review IDs ·{" "}
                          {active.publication.ids.join(", ") || "None recorded"}
                        </p>
                        <small>
                          Publication evidence only. Approval may have changed.
                        </small>
                        {!active.publication.rejected &&
                          active.publication.ids.length === 0 && (
                            <Button
                              size="1"
                              variant="soft"
                              onClick={() =>
                                command("reconcile", {
                                  intent: active.publication!.intent,
                                })
                              }
                            >
                              Check again without posting
                            </Button>
                          )}
                      </section>
                    )}
                    {active?.receipts?.length ? (
                      <details className="recovery" open>
                        <summary>
                          Command receipts · {active.receipts.length}
                        </summary>
                        <small>
                          Live record by ID. Recorded means received, not
                          necessarily applied.
                        </small>
                        <ul>
                          {active.receipts.map((r) => (
                            <li key={r.id}>
                              <strong>
                                {receiptLabel(
                                  r,
                                  active.question,
                                  active.review,
                                )}
                              </strong>
                              <div>
                                {r.kind}
                                {r.version != null && " · v" + r.version}
                                {r.kind === "answer" && " · base " + r.base}
                              </div>
                              <code>{r.id}</code>
                            </li>
                          ))}
                        </ul>
                      </details>
                    ) : null}
                    {active?.agents?.length ? (
                      <AgentSessions sessions={active.agents} />
                    ) : null}
                    {active?.pull && (
                      <>
                        <h4>
                          Pull #{active.pull.number} ·{" "}
                          {active.pull.closed ? "closed" : "listening"}
                        </h4>
                        <code>
                          {active.pull.head.slice(0, 12)} · generation{" "}
                          {active.pull.generation}
                        </code>
                        {active.pull.question_id && (
                          <Button
                            onClick={() => open(active.pull!.question_id!)}
                          >
                            Open operator Question
                          </Button>
                        )}
                        <h4>Repairs · {active.pull.repairs.length}/2</h4>
                        {active.pull.repairs.map((r) => (
                          <div key={r.id}>
                            <code>{r.id}</code>
                            <p>
                              {r.delivery ? "Reservation" : "Fixture"} ·{" "}
                              {r.status}
                              {!r.delivery &&
                                r.proposal &&
                                " · Codex " + r.proposal.status}
                            </p>
                            {r.proposal?.tests && <pre>{r.proposal.tests}</pre>}
                            {r.delivery && (
                              <>
                                <p>
                                  <b>
                                    Delivery ·{" "}
                                    {r.delivery.status.replaceAll("_", " ")}
                                  </b>{" "}
                                  {r.delivery.ci_job && (
                                    <code>{r.delivery.ci_job}</code>
                                  )}
                                </p>
                                {(r.delivery.status === "publishing" ||
                                  (r.delivery.commit_sha &&
                                    ["blocked", "superseded"].includes(
                                      r.delivery.status,
                                    ))) && (
                                  <div className="recovery">
                                    <strong>Publication unconfirmed</strong>
                                    <p>
                                      Check the remote branch and CI before
                                      retrying.
                                    </p>
                                    <code>{r.delivery.commit_sha}</code>
                                  </div>
                                )}
                                {Object.entries(r.delivery.details).map(
                                  ([round, a]) => (
                                    <div key={round}>
                                      <b>Codex · round {round}</b>{" "}
                                      <code title={a.digest}>
                                        {a.commit.slice(0, 12)}
                                      </code>
                                      <pre>{a.tests}</pre>
                                      {Object.entries(a.votes).map(
                                        ([seat, vote]) => (
                                          <p key={seat}>
                                            <b>
                                              {seat} · {vote.verdict}
                                            </b>{" "}
                                            {vote.note}
                                          </p>
                                        ),
                                      )}
                                    </div>
                                  ),
                                )}
                              </>
                            )}
                          </div>
                        ))}
                        <h4>Recent deliveries</h4>
                        {active.pull.inbox.map((item) => (
                          <p key={item.seq}>
                            <code>{item.delivery}</code>
                            {item.first_step && (
                              <Button
                                variant="ghost"
                                size="1"
                                onClick={() => seek(item.first_step)}
                              >
                                Step {item.first_step}
                              </Button>
                            )}
                            <br />
                            <b>{item.reason ?? item.kind}</b> →{" "}
                            {item.disposition ?? "pending"}
                            <br />
                            {item.conclusion && (
                              <>
                                {" "}
                                <code>{item.observation_id}</code> ·{" "}
                                {item.conclusion}
                                <br />
                              </>
                            )}
                            <code>{item.repair_id}</code>
                          </p>
                        ))}
                      </>
                    )}
                    {cursor !== undefined && at < visits.length - 1 ? (
                      <Button size="1" variant="soft" onClick={() => seek()}>
                        Latest visit and live controls
                      </Button>
                    ) : (
                      <>
                        {active?.review && (
                          <ReviewPanel
                            r={active.review}
                            streams={streams}
                            open={open}
                            advance={() =>
                              command("review", {
                                id: crypto.randomUUID(),
                                version: active.review!.current + 1,
                              })
                            }
                          />
                        )}
                        {active &&
                          d?.on &&
                          ![
                            "failed",
                            "completed",
                            "canceled",
                            "rejected",
                          ].includes(active.status) && (
                            <div className="questionPanel">
                              <h4>Workflow interrupts</h4>
                              {Object.keys(d.on).map((event) => (
                                <Button
                                  size="1"
                                  variant="soft"
                                  color="amber"
                                  key={event}
                                  onClick={() =>
                                    command("interrupt", { event })
                                  }
                                >
                                  {event}
                                </Button>
                              ))}
                            </div>
                          )}
                        {selecting && (
                          <div className="questionPanel">
                            <h4>Waiting for an event</h4>
                            <p>Timeout after {selecting.timeoutSeconds}s</p>
                            {selecting.signals?.map((event) => (
                              <Button
                                size="1"
                                key={event}
                                onClick={() =>
                                  command("selection", {
                                    step: last?.call.step,
                                    event,
                                  })
                                }
                              >
                                {event}
                              </Button>
                            ))}
                          </div>
                        )}
                        {id.startsWith("operator-") && (
                          <Button
                            size="1"
                            variant="soft"
                            onClick={() => open(id.slice(9))}
                          >
                            Return to review
                          </Button>
                        )}
                        {active?.question && (
                          <QuestionPanel
                            key={id + ":" + active.question.version}
                            q={active.question}
                            submit={async (e) => {
                              await api("runs/" + id + "/question", e);
                              inspect(await api("runs/" + id));
                            }}
                          />
                        )}
                        {waiting && (
                          <div className="approval">
                            <b>Approval required</b>
                            <p>
                              Step {last?.call.step} · {last?.call.id}
                            </p>
                            <Button
                              disabled={pending}
                              onClick={() => act("decision")}
                            >
                              Approve
                            </Button>{" "}
                            <Button
                              variant="soft"
                              color="red"
                              disabled={pending}
                              onClick={() => act("reject")}
                            >
                              Reject
                            </Button>
                          </div>
                        )}
                        {active &&
                          !active.question &&
                          !active.pull &&
                          ![
                            "completed",
                            "canceled",
                            "failed",
                            "rejected",
                          ].includes(active.status) && (
                            <Button
                              variant="ghost"
                              color="red"
                              onClick={() => act("cancel")}
                            >
                              Cancel execution
                            </Button>
                          )}
                        {log && (
                          <>
                            <h4>Agent output</h4>
                            <pre>{log}</pre>
                          </>
                        )}
                        {active?.status === "running" &&
                          step?.kind === "agent" && (
                            <form
                              onSubmit={(e) => {
                                e.preventDefault();
                                act("steer");
                              }}
                            >
                              <input
                                value={prompt}
                                placeholder="Next ACP turn"
                                onChange={(e) => steer(e.target.value)}
                              />
                              <Button>Send</Button>
                            </form>
                          )}
                      </>
                    )}
                  </>
                ) : (
                  <>
                    {step && v2 && (step.tree || step.revision) && (
                      <ChildSettings
                        node={step}
                        raw={raw}
                        revisions={revisions}
                        propose={preview}
                      />
                    )}
                    {step && v2 && d && (
                      <GroupSteps
                        key={step.id}
                        def={d}
                        raw={raw}
                        node={step}
                        propose={preview}
                      />
                    )}
                    <h4>Run configuration</h4>
                    {treeDraft && d?.name === "Score tree" && (
                      <div className="miniBar">
                        {(["Normal", "Recover", "Partial"] as const).map(
                          (label, i) => (
                            <Button
                              size="1"
                              variant="soft"
                              key={label}
                              onClick={() => {
                                const v = structuredClone(treeInput);
                                v.data.items[0].score = [1, -1, -2][i];
                                setInput(pretty(v));
                              }}
                            >
                              {label}
                            </Button>
                          ),
                        )}
                      </div>
                    )}
                    {(!v2 || tag === "Subject" || isPanel || isFactory) && (
                      <label>
                        Agent provider
                        <select
                          value={selectedProvider}
                          onChange={(e) => setProvider(e.target.value)}
                        >
                          {providers.map((x) => (
                            <option key={x}>{x}</option>
                          ))}
                        </select>
                      </label>
                    )}
                    {isPullEvent && (
                      <>
                        <label>
                          Event fixture
                          <select
                            value={
                              Object.values(pullInputs).some(
                                (event) => pretty(event) === input,
                              )
                                ? input
                                : ""
                            }
                            onChange={(e) => setInput(e.target.value)}
                          >
                            <option value="" disabled>
                              Custom input
                            </option>
                            {Object.entries(pullInputs).map(([name, event]) => (
                              <option key={name} value={pretty(event)}>
                                {name}
                              </option>
                            ))}
                          </select>
                        </label>
                        <p>
                          Compare Failed job and Changes requested, then try
                          Review during fix. Each run simulates one delivery and
                          stops before launching a repair.
                        </p>
                      </>
                    )}
                    {tag === "Files" && (
                      <p>
                        Open a route on <b>changed</b> to compare first and all
                        matches. Set draft to true to skip both checks and
                        previews. Clear ui and api to run the docs fallback.
                      </p>
                    )}
                    {tag === "Attempt" && (
                      <p>
                        Watch continue, normal return and break on three visits.
                        Set skipUntil and stopAt to 9 to exhaust the loop.
                      </p>
                    )}
                    {isFactory && (
                      <>
                        <p>
                          {selectedProvider === "factory-acp"
                            ? "Live · up to eight paid turns. Codex builds a patch for test issue #1. All three reviewers receive the issue, diff and test results."
                            : "Fixture · the first patch fails the local Node checks. Watch the repair and re-test without calling GitHub or a model."}
                        </p>
                        <p>
                          One repair allowed. Claude and agy must both approve.
                          Codex is advisory. The patch stays local.
                        </p>
                      </>
                    )}
                    {isPanel && (
                      <>
                        <label>
                          Consensus policy
                          <select
                            disabled={!panelDraft?.data?.policy}
                            value={panelDraft?.data?.policy ?? ""}
                            onChange={(e) =>
                              setInput(
                                pretty({
                                  ...panelDraft,
                                  data: {
                                    ...panelDraft?.data,
                                    policy: e.target.value,
                                  },
                                }),
                              )
                            }
                          >
                            <option value="unanimous">
                              Unanimous · 3 of 3
                            </option>
                            <option value="majority">Majority · 2 of 3</option>
                          </select>
                        </label>
                        <p>
                          {selectedProvider === "panel-acp"
                            ? "Live · up to three paid turns. Codex, Claude and agy receive the subject and pinned file manifest."
                            : "Fixture · Codex approves. Claude and agy request changes."}
                        </p>
                        <p>
                          {panelDraft?.data?.policy === "majority"
                            ? "Two matching votes decide. All three must be eligible and respond."
                            : "A split vote opens a Question with all three reviews."}
                        </p>
                      </>
                    )}
                    {tag === "Subject" && (
                      <p>
                        {selectedProvider === "fixture"
                          ? "Fixture review waits 12 seconds. Advance the version while it runs or set maker to fixture to ask the operator."
                          : selectedProvider === "local-acp"
                            ? "Local test double · reads the pinned checkout without using model credits."
                            : "Live review · uses provider credits. Sends the subject and pinned file manifest. A matching maker goes to the operator."}
                      </p>
                    )}
                    <div className="inputHeading">
                      <label htmlFor="workflow-input">Input · {tag}</label>
                      <Button
                        variant="ghost"
                        size="1"
                        onClick={() => {
                          setInput(example);
                          tell("");
                        }}
                      >
                        Reset input
                      </Button>
                    </div>
                    <textarea
                      id="workflow-input"
                      value={input}
                      rows={10}
                      onChange={(e) => setInput(e.target.value)}
                    />
                    {!v2 && (
                      <>
                        {" "}
                        <h4>
                          <PlusIcon /> Add node
                        </h4>
                        <div className="palette">
                          {Object.entries(icons)
                            .filter(([k]) =>
                              [
                                "script",
                                "agent",
                                "branch",
                                "approval",
                                "policy",
                                "end",
                              ].includes(k),
                            )
                            .map(([kind, Icon]) => (
                              <button
                                key={kind}
                                onClick={() => add(kind as Step["kind"])}
                              >
                                <Icon />
                                {kind}
                              </button>
                            ))}
                        </div>
                      </>
                    )}
                  </>
                )}
                {step && (
                  <>
                    <h4>Node inspector</h4>
                    <h3>
                      {step.id} <Badge>{step.kind}</Badge>
                    </h3>
                    {step.kind === "loop" && step.body && (
                      <>
                        <h4>Body exits</h4>
                        {step.body.nodes
                          .filter((n) => n.kind === "end")
                          .map((n) => (
                            <label key={n.id}>
                              {n.id}
                              <select
                                disabled={!!id}
                                aria-label={"Loop exit for " + n.id}
                                value={n.exit ?? ""}
                                onChange={(e) =>
                                  updateNode({
                                    ...step,
                                    body: {
                                      ...step.body!,
                                      nodes: step.body!.nodes.map((x) =>
                                        x === n
                                          ? {
                                              ...x,
                                              exit: (e.target.value ||
                                                undefined) as Step["exit"],
                                            }
                                          : x,
                                      ),
                                    },
                                  })
                                }
                              >
                                <option value="">Return · check guard</option>
                                <option value="continue">
                                  Continue · next visit
                                </option>
                                <option value="break">
                                  Break · leave loop
                                </option>
                              </select>
                            </label>
                          ))}
                        <p>
                          Each exit returns {step.returns}. Continue consumes a
                          visit and respects the limit.
                        </p>
                      </>
                    )}
                    <pre>
                      {pretty(raw.nodes.find((n: Step) => n.id === step.id))}
                    </pre>
                    {!id && validation?.contracts && (
                      <details>
                        <summary>Port contracts · JSON Schema</summary>
                        <pre>{pretty(validation.contracts.nodes[step.id])}</pre>
                        {Array.from(
                          new Set([
                            ...step.accept,
                            ...(step.returns ? [step.returns] : []),
                          ]),
                        ).map((tag) => (
                          <details key={tag}>
                            <summary>{tag}</summary>
                            <pre>
                              {pretty(validation.contracts?.records[tag])}
                            </pre>
                          </details>
                        ))}
                      </details>
                    )}
                  </>
                )}
                {id && (
                  <>
                    {chain.size > 0 && (
                      <details open={chain.size > 1}>
                        <summary>Temporal runs · {chain.size}</summary>
                        {[...chain].map(([run, span], index) => (
                          <div className="miniBar" key={run}>
                            <Button
                              size="1"
                              variant={
                                run === current?.temporalRun ? "soft" : "ghost"
                              }
                              onClick={() => seek(span.first)}
                            >
                              {index + 1} · steps {span.first}–{span.last}
                            </Button>
                            <a
                              title={run}
                              target="_blank"
                              rel="noreferrer"
                              href={
                                "http://127.0.0.1:8233/namespaces/default/workflows/" +
                                encodeURIComponent(id) +
                                "/" +
                                run +
                                "/history"
                              }
                            >
                              {run.slice(0, 8)} ↗
                            </a>
                          </div>
                        ))}
                      </details>
                    )}
                    <h4>Execution trace</h4>
                    {events.map((e) => (
                      <details key={e.call.step + e.phase}>
                        <summary onClick={() => seek(e.call.step)}>
                          {e.call.step} · {e.call.id} / {e.exit ?? e.phase}
                        </summary>
                        <pre>{pretty(e)}</pre>
                      </details>
                    ))}
                  </>
                )}
              </>
            )}{" "}
          </aside>
        )}
      </div>
    </main>
  );
}
