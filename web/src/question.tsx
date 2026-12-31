import { Button, Badge } from "@radix-ui/themes";
import { useState } from "react";

export type QuestionRecord = {
  stage: string;
  version: number;
  answerVersion: number;
  answer: string;
  reason: string;
  reminders: number;
  pending: boolean;
  prior: string;
  launch: boolean;
  ask: { text: string; subject: string; assignee: string; reserved: boolean };
};
export function QuestionPanel({
  q,
  submit,
}: {
  q: QuestionRecord;
  submit: (event: unknown) => Promise<void>;
}) {
  const [text, write] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, tell] = useState("");
  const [present, attest] = useState(false);
  async function send(kind: string) {
    setBusy(true);
    tell("");
    try {
      await submit({
        id: crypto.randomUUID(),
        kind,
        author: q.ask.assignee,
        version: q.version,
        base: q.answerVersion,
        text,
        source: "local",
        present,
      });
      write("");
      attest(false);
    } catch (e) {
      tell((e as Error).message);
    } finally {
      setBusy(false);
    }
  }
  const action = (kind: string, label: string) => (
    <Button
      variant="soft"
      size="1"
      disabled={busy || q.pending}
      onClick={() => send(kind)}
    >
      {label}
    </Button>
  );
  return (
    <div className="questionPanel">
      <h4>
        Question <Badge>{q.pending ? "Checking" : q.stage}</Badge>
      </h4>
      <b style={{ whiteSpace: "pre-line", overflowWrap: "anywhere" }}>
        {q.ask.text}
      </b>
      <p>
        {q.ask.subject} · v{q.version} · {q.ask.assignee}
      </p>
      {q.prior && <p>Earlier answer · {q.prior}</p>}
      {q.answer && (
        <pre>
          Answer {q.answerVersion} · {q.answer}
        </pre>
      )}
      {q.reason && <p>{q.reason}</p>}
      {q.reminders > 0 && <p>Late · {q.reminders} reminders</p>}
      {q.stage === "Offering" && (
        <div className="labBar">
          {action("enough", "Earlier answer fits")}
          {action("ask", "Ask anyway")}
        </div>
      )}
      {["Open", "Answered"].includes(q.stage) && (
        <>
          <textarea
            aria-label="Your answer"
            placeholder="Your answer"
            value={text}
            rows={3}
            onChange={(e) => write(e.target.value)}
          />
          {q.ask.reserved && (
            <label>
              <input
                type="checkbox"
                style={{ width: "auto" }}
                checked={present}
                onChange={(e) => attest(e.target.checked)}
              />{" "}
              Simulate local presence
            </label>
          )}
          <Button
            disabled={busy || q.pending || !text.trim()}
            onClick={() => send("answer")}
          >
            {q.answer ? "Replace answer" : "Answer"}
          </Button>
        </>
      )}
      {["Open", "Offering"].includes(q.stage) && (
        <div className="labBar">
          {action("edit", "Change subject")}
          {action("drop", "End waiting work")}
        </div>
      )}
      {error && <p role="alert">{error}</p>}
    </div>
  );
}
