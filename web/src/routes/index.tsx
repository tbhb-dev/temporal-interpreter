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
import batchInput from "../../../examples/batch-input.json";
import contest from "../../../examples/contest.json";
import question from "../../../examples/question.json";
import ask from "../../../examples/ask.json";
import parallel from "../../../examples/parallel.json";
import loop2 from "../../../examples/fix-loop.v2.json";
import { EdgeInspector } from "../edge";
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
  agents?: AgentSession[] | null;
  pull?: {
    question_id?: string;
    number: number;
    head: string;
    generation: number;
    closed: boolean;
    inbox: {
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
  const [text, write] = useState(""),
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
  function error(e: Error) {
    tell(e.message);
  }
  function select(id: string) {
    inspectEdge(undefined);
    setSelection(id);
  }
  function choose(key: string) {
    setID(key);
    const url = new URL(window.location.href);
    url.hash = key ? "run/" + encodeURIComponent(key) : "";
    window.history.replaceState(window.history.state, "", url);
  }
  function load(d: unknown) {
    setProvider("fixture");
    choose("");
    write(pretty(d));
    select(project(d).entry);
    tell("");
  }
  useEffect(() => {
    Promise.all([api("example"), api("revisions")])
      .then(([x, rows]) => {
        const link = window.location.hash.match(/^#run\/([a-zA-Z0-9_-]+)$/);
        if (link) {
          write(pretty(x.definition));
          open(link[1]);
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
  const last = events.at(-1);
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
  const contract = JSON.stringify([tag, fields]);
  const sample = [
    issue,
    change,
    ask,
    subject,
    panelInput,
    factoryInput,
    selectiveInput,
    iterationInput,
    batchInput,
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
  const selected = selection || last?.call.id || d?.entry || "";
  const step = d?.nodes.find((n) => n.id === selected);
  function open(key: string) {
    choose(key);
    select("");
    tell("");
    viewAs("Canvas");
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
  const waiting = active?.status === "waiting";
  async function command(kind: string, value: unknown) {
    try {
      await api("runs/" + id + "/" + kind, value);
      inspect(await api("runs/" + id));
    } catch (e) {
      error(e as Error);
    }
  }
  const selecting =
    active?.status === "selecting"
      ? d?.nodes.find((n) => n.id === last?.call.id)
      : undefined;

  return (
    <main>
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
            className={"row " + (!id ? "current" : "")}
            onClick={() => open("")}
          >
            <DashboardIcon /> Workflow editor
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
        <section className={view === "Verify" ? "verifySection" : ""}>
          <div className="toolbar">
            <SegmentedControl.Root value={view} onValueChange={viewAs}>
              <SegmentedControl.Item value="Canvas">
                <DashboardIcon /> Canvas
              </SegmentedControl.Item>
              <SegmentedControl.Item value="JSON">
                <CodeIcon /> JSON
              </SegmentedControl.Item>
              {!id && (
                <SegmentedControl.Item value="Verify">
                  <CheckCircledIcon /> Verify
                </SegmentedControl.Item>
              )}
            </SegmentedControl.Root>
            {view !== "Verify" ? (
              <div className="actions">
                {id ? (
                  <>
                    <Badge color={waiting ? "amber" : "iris"}>
                      {active?.status ?? "loading"}
                    </Badge>
                    <Button variant="soft" onClick={() => open("")}>
                      Back to editor
                    </Button>
                  </>
                ) : (
                  <>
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
              <span className="actions">Offline · virtual time</span>
            )}
          </div>
          {notice && (
            <button className="notice" onClick={() => tell("")}>
              {notice} ×
            </button>
          )}
          {view === "Verify" ? (
            d ? (
              <Verify
                key={text + input}
                draft={text}
                input={input}
                post={api}
              />
            ) : (
              <p>Open JSON to finish the definition.</p>
            )
          ) : (
            <>
              <div className="canvas">
                {view === "JSON" ? (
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
                    events={events}
                    votes={active?.review?.votes}
                    select={select}
                    edge={edge}
                    inspect={chooseEdge}
                    edit={id || v2 ? undefined : (next) => write(pretty(next))}
                  />
                ) : (
                  <p>Open JSON to finish the definition.</p>
                )}
              </div>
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
        {view !== "Verify" && (
          <aside className="details">
            {edge && d ? (
              <EdgeInspector
                def={d}
                edge={edge}
                trace={events
                  .filter((e) => e.call.id === edge.source && !!e.next)
                  .at(-1)}
                select={chooseEdge}
                write={id ? undefined : updateNode}
              />
            ) : (
              <>
                {id ? (
                  <>
                    <h4>Run inspector</h4>
                    <code>{id}</code>
                    {active?.detail && <p>{active.detail}</p>}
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
                      !["failed", "completed", "canceled", "rejected"].includes(
                        active.status,
                      ) && (
                        <div className="questionPanel">
                          <h4>Workflow interrupts</h4>
                          {Object.keys(d.on).map((event) => (
                            <Button
                              size="1"
                              variant="soft"
                              color="amber"
                              key={event}
                              onClick={() => command("interrupt", { event })}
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
                      !["completed", "canceled", "failed", "rejected"].includes(
                        active.status,
                      ) && (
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
                    {active?.status === "running" && step?.kind === "agent" && (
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
                ) : (
                  <>
                    <h4>Run configuration</h4>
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
                    <h4>Execution trace</h4>
                    {events.map((e) => (
                      <details key={e.call.step + e.phase}>
                        <summary onClick={() => select(e.call.id)}>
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
