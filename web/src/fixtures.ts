import type { Definition, Trace } from "./graph";
export type Value = { tag: string; data: Record<string, unknown> };
export type Fixture = {
  visit: number;
  output?: unknown;
  winner?: string;
  branches?: Record<string, Value>;
  childExit?: string;
  signal?: string;
  fail?: boolean;
  passed?: boolean;
  reply?: { verdict: string; note: string };
  reject?: boolean;
};
export type ForkSeed = {
  source: string;
  index: number;
  origin: string;
  expected: string[];
};
export const effectKinds = [
  "script",
  "stage",
  "foreach",
  "loop",
  "try",
  "fork",
  "race",
];
const pretty = (v: unknown) => JSON.stringify(v, null, 2);

// A pinned aggregate is converted back into the verifier's typed branch
// completions. The interpreter recomputes selection, joins and guards.
export function fixture(graph: Definition, t: Trace, output: unknown): Fixture {
  const { visit, id } = t.call;
  const node = graph.nodes.find((n) => n.id === id)!;
  const v = output as Value;
  if (!v?.tag || !v.data || typeof v.data !== "object")
    throw Error("Expected a tagged output with data");
  if (node.kind === "fork") {
    const branches: Record<string, Value> = Object.create(null);
    const record = graph.types[node.returns!].record as unknown as Record<
      string,
      string | { outcome: string }
    >;
    if (
      v.tag !== node.returns ||
      Object.keys(v.data).length !== Object.keys(record).length
    )
      throw Error("Expected the complete fork record");
    for (const [key, type] of Object.entries(record)) {
      const part = v.data[key] as Value;
      if (!Object.hasOwn(v.data, key) || !part) throw Error("Missing " + key);
      if (typeof type === "string")
        branches[key] = { tag: type, data: part as unknown as Value["data"] };
      else if (part.tag === "Completed")
        branches[key] = { tag: type.outcome, data: part.data };
      else if (part.tag !== "Skipped")
        throw Error("Expected Completed or Skipped for " + key);
      const decision = t.decisions?.find((d) => d.to === key);
      if (
        decision &&
        (decision.reason === "matched") !== Object.hasOwn(branches, key)
      )
        throw Error("Cannot change branch eligibility with an output pin");
    }
    return { visit, branches };
  }
  if (node.kind === "race") {
    const winner = graph.nodes.find((n) => n.id === t.winner);
    if (!winner) throw Error("No recorded race winner");
    if (typeof node.returns === "object" && v.tag !== "Completed")
      throw Error("Expected the winning outcome");
    return {
      visit,
      winner: winner.id,
      output:
        typeof node.returns === "object"
          ? { tag: winner.returns, data: v.data }
          : v,
    };
  }
  if (node.kind === "loop") return { visit, output, childExit: t.exit ?? "" };
  return { visit, output };
}

export function capture(
  graph: Definition,
  visits: Trace[],
  index: number,
): ForkSeed {
  const effects: Record<string, Fixture[]> = Object.create(null);
  for (const t of visits) {
    const n = graph.nodes.find((n) => n.id === t.call.id);
    if (!n || t.call.exhausted || t.phase === "exhausted") continue;
    const visit = t.call.visit;
    const result = (t.output as Value | undefined)?.data;
    if (n.activity === "TestPatch" && typeof result?.passed === "boolean")
      (effects[n.id] ??= []).push({ visit, passed: result.passed });
    if (n.activity === "Judge" && typeof result?.verdict === "string")
      (effects[n.id] ??= []).push({
        visit,
        reply: { verdict: result.verdict, note: "Captured verdict" },
      });
    if (n.kind === "approval" && (t.next || t.phase === "rejected"))
      (effects[n.id] ??= []).push({ visit, reject: t.phase === "rejected" });
    if (n.kind === "select" && t.output) {
      const event = (t.output as Value).data.event;
      if (typeof event === "string")
        (effects[n.id] ??= []).push({ visit: t.call.visit, signal: event });
    }
    if (!effectKinds.includes(n.kind) || (n.kind === "race" && !t.winner))
      continue;
    if (!t.output && n.kind === "try" && t.next === n.failure?.to)
      (effects[n.id] ??= []).push({ visit: t.call.visit, fail: true });
    else if (t.output) (effects[n.id] ??= []).push(fixture(graph, t, t.output));
  }
  return {
    source: pretty({ effects }),
    expected: visits.map((t) => t.call.id),
    index,
    origin: "Step " + visits[index].call.step + " · " + visits[index].call.id,
  };
}
