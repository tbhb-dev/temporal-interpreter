import { Button, Badge } from "@radix-ui/themes";
import { useState } from "react";

export type Review = {
  policy?: "unanimous" | "majority";
  provider: string;
  votes?: Record<
    string,
    { verdict: "approve" | "changes" | "unavailable" | "pending"; note: string }
  >;
  stage: string;
  input: { version: number; maker: string };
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
        {r.policy ? "Review panel" : "Review"}{" "}
        <Badge color={retired ? "amber" : r.counted ? "green" : "iris"}>
          {r.stage}
        </Badge>
      </h4>
      <b>
        v{r.input.version} · {r.input.maker || "Unknown maker"} →{" "}
        {r.reviewer || "Choosing"}
      </b>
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
      {r.verdict && (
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
      {r.policy && (
        <section className="ballot">
          <div className="panelSummary">
            <Badge color="iris">
              {r.policy === "unanimous" ? "Requires 3 of 3" : "Requires 2 of 3"}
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
