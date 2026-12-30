import { Button, Badge } from "@radix-ui/themes";
import { useState } from "react";

export type Review = {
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
  open,
  advance,
}: {
  r: Review;
  open: (id: string) => void;
  advance: () => Promise<void>;
}) {
  const [busy, setBusy] = useState(false);
  const retired = r.stage === "Outdated";
  return (
    <div className="questionPanel">
      <h4>
        Review{" "}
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
    </div>
  );
}
