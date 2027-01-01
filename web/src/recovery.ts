export type Receipt = {
  id: string;
  kind: string;
  version?: number;
  base?: number;
  outcome?: "pending" | "applied" | "rejected" | "withdrawn" | null;
  answerVersion?: number | null;
};

export function receiptLabel(
  r: Receipt,
  question?: { version: number; answerVersion: number },
  review?: { current: number },
) {
  if (r.kind === "advance")
    return r.version !== undefined && review && r.version < review.current
      ? "Superseded revision"
      : "Recorded";
  if (r.kind !== "answer") return "Recorded";
  if (r.outcome === "applied" && r.answerVersion && question)
    return r.answerVersion < question.answerVersion
      ? "Replaced · answer " + r.answerVersion
      : "Applied · answer " + r.answerVersion;
  if (r.outcome === "pending" && question && r.version !== question.version)
    return "Pending · stale subject";
  if (!r.outcome) return "Outcome unknown";
  return {
    pending: "Checking",
    rejected: "Rejected",
    withdrawn: "Withdrawn",
    applied: "Applied",
  }[r.outcome];
}

export function recordedWait(
  status: string,
  last?: { phase: string; call: { id: string; step: number } },
) {
  const kind = new Map([
    ["waiting", "Approval"],
    ["selecting", "Event"],
    ["sleeping", "Wake or timer"],
  ]).get(status);
  if (!kind) return;
  if (!last || last.phase !== status)
    return "Wait state disagrees with the latest trace";
  return kind + " · " + last.call.id + " · step " + last.call.step;
}

export type Publication = {
  intent: string;
  ids: string[];
  rejected?: boolean;
  dismissed?: boolean;
  checked?: boolean;
};

export function publicationLabel(p: Publication) {
  if (p.ids.length > 1 || (p.rejected && p.ids.length))
    return "Conflicting publication evidence";
  if (p.ids.length && p.dismissed) return "Review published · dismissed";
  if (p.ids.length) return "Review published";
  if (p.rejected) return "Publication failed · request rejected";
  return p.checked
    ? "Publication unconfirmed · no matching review visible"
    : "Publication unconfirmed";
}
