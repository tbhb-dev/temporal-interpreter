import { Button, Badge } from "@radix-ui/themes";
import { useState } from "react";

type Votes = Record<
  string,
  { verdict: "approve" | "changes" | "unavailable" | "pending"; note: string }
>;
type Factory = {
  number: number;
  body: string;
  fetchAttempts: number;
  rounds:
    | {
        digest: string;
        tests: string;
        patch: string;
        passed: boolean;
        votes?: Votes;
      }[]
    | null;
};

function FactoryEvidence({
  factory,
  fixture,
}: {
  factory: Factory;
  fixture: boolean;
}) {
  const { number, body, fetchAttempts, rounds } = factory;
  return (
    <>
      <details>
        <summary>
          Test issue #{number} ·{" "}
          {fixture
            ? "fixture"
            : fetchAttempts
              ? `${fetchAttempts} fetch attempt${fetchAttempts === 1 ? "" : "s"}`
              : "not fetched"}
        </summary>
        <pre>{body}</pre>
        <a
          href={`https://github.com/tbhb-dev/temporal-interpreter-test/issues/${number}`}
          target="_blank"
          rel="noreferrer"
        >
          View on GitHub
        </a>
      </details>
      <section className="ballot">
        {rounds?.map((round, i) => (
          <article key={i}>
            <div className="panelSummary">
              <strong>
                {i ? "Repair" : "Build"} · {round.digest.slice(0, 10)}
              </strong>
              <Badge
                color={round.passed ? "green" : round.tests ? "red" : "gray"}
              >
                {round.passed
                  ? round.tests.trim()
                  : round.tests
                    ? "Failed"
                    : "Testing"}
              </Badge>
            </div>
            {round.tests && !round.passed && (
              <details>
                <summary>Test failure</summary>
                <pre>{round.tests}</pre>
              </details>
            )}
            {round.votes && i < rounds.length - 1 && (
              <details>
                <summary>Earlier reviews</summary>
                {Object.entries(round.votes).map(([seat, v]) => (
                  <p key={seat}>
                    {seat} · {v.verdict} — {v.note}
                  </p>
                ))}
              </details>
            )}
            <details>
              <summary>View patch</summary>
              <pre>{round.patch}</pre>
            </details>
            <Button size="1" variant="soft" asChild>
              <a
                download={`issue-${number}-${round.digest.slice(0, 10)}.patch`}
                href={
                  "data:text/plain;charset=utf-8," +
                  encodeURIComponent(round.patch)
                }
              >
                Download patch
              </a>
            </Button>
          </article>
        ))}
      </section>
    </>
  );
}

export type Review = {
  policy?: "unanimous" | "majority" | "independent";
  provider: string;
  factory?: Factory;
  votes?: Votes;
  stage: string;
  input: { subject: string; version: number; maker: string };
  current: number;
  note?: string;
  head?: string;
  verdict: string;
  reviewer: string;
  counted: boolean;
  question?: string;
};

export function ReviewPanel({
  r,
  streams,
  open,
  advance,
}: {
  r: Review;
  streams: Record<string, string>;
  open: (id: string) => void;
  advance: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const retired = r.stage === "Outdated";
  return (
    <div className="questionPanel">
      <h4>
        {r.factory ? "Software factory" : r.policy ? "Review panel" : "Review"}{" "}
        <Badge color={retired ? "amber" : r.counted ? "green" : "iris"}>
          {r.factory && r.counted ? "Ready for handoff" : r.stage}
        </Badge>
      </h4>
      {r.factory ? (
        <b>{r.input.subject}</b>
      ) : (
        <b>
          v{r.input.version} · {r.input.maker || "Unknown maker"} →{" "}
          {r.reviewer || "Choosing"}
        </b>
      )}
      {r.head && (
        <p>
          Commit <code>{r.head.slice(0, 10)}</code>
        </p>
      )}
      {retired && (
        <p>
          v{r.current} superseded this review. Late replies are kept for audit.
        </p>
      )}
      {r.factory && (
        <FactoryEvidence
          factory={r.factory}
          fixture={r.provider === "fixture"}
        />
      )}
      {!r.factory && r.verdict && (
        <p>
          <strong>{r.verdict}</strong> · {r.counted ? "Counted" : "Not counted"}
        </p>
      )}
      {r.note && <p>{r.note}</p>}
      {r.question && (
        <Button size="1" variant="soft" onClick={() => open(r.question!)}>
          Open operator question
        </Button>
      )}
      {!["Outdated", "Finished", "Withdrawn"].includes(r.stage) && (
        <Button
          size="1"
          disabled={busy}
          onClick={async () => {
            setBusy(true);
            try {
              await advance();
            } finally {
              setBusy(false);
            }
          }}
        >
          Advance to v{r.current + 1}
        </Button>
      )}
      {r.policy && (!r.factory || r.votes) && (
        <section className="ballot">
          <div className="panelSummary">
            <Badge color="iris">
              {r.factory
                ? "Requires Claude + agy"
                : r.policy === "unanimous"
                  ? "Requires 3 of 3"
                  : "Requires 2 of 3"}
            </Badge>
            <Badge color="gray">
              {r.provider === "fixture" ? "Fixture" : "Live ACP"}
            </Badge>
          </div>
          {["codex", "claude", "agy"].map((seat) => {
            const vote = r.votes?.[seat];
            const decision = vote?.verdict;
            return (
              <article key={seat}>
                <div className="panelSummary">
                  <strong>
                    {{ codex: "Codex", claude: "Claude", agy: "agy" }[seat]}
                    {r.factory && seat === "codex" && " · advisory"}
                  </strong>
                  <Badge
                    color={
                      decision === "approve"
                        ? "green"
                        : decision === "changes"
                          ? "amber"
                          : decision === "unavailable"
                            ? "red"
                            : "gray"
                    }
                  >
                    {decision ?? (retired ? "skipped" : "queued")}
                  </Badge>
                </div>
                {vote?.note && <p>{vote.note}</p>}
                {streams[seat] && decision === "pending" && (
                  <pre>{streams[seat]}</pre>
                )}
              </article>
            );
          })}
        </section>
      )}
    </div>
  );
}
