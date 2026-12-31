import { useState, useEffect } from "react";
import { Badge, Button } from "@radix-ui/themes";

type Delivery = {
  received: string | null;
  delivery: string;
  seq: number | null;
  run_id: string | null;
  kind: string;
  observation: string;
  disposition: string;
  first_step: number | null;
  reason: string | null;
  repeats: number;
  conflicts: number;
  sha: string | null;
  job: string;
  conclusion: string;
  head: string | null;
  repair_id: string;
  generation: number | null;
};
export function Deliveries({
  open,
}: {
  open: (id: string, step?: number) => void;
}) {
  const [rows, show] = useState<Delivery[]>();
  const [query, search] = useState("");
  const [error, tell] = useState("");
  const [filter, choose] = useState("");
  useEffect(() => {
    const controller = new AbortController();
    let next: number;
    async function refresh() {
      try {
        const response = await fetch("/api/deliveries", {
          signal: controller.signal,
        });
        if (!response.ok) throw Error(await response.text());
        show(await response.json());
        tell("");
      } catch (e) {
        if (!controller.signal.aborted) tell((e as Error).message);
      }
      if (!controller.signal.aborted) next = window.setTimeout(refresh, 5000);
    }
    refresh();
    return () => {
      controller.abort();
      clearTimeout(next);
    };
  }, []);
  const list = rows?.filter(
    (d) =>
      (!filter ||
        (filter === "none"
          ? !d.run_id
          : filter === "duplicate"
            ? d.repeats || d.disposition === "duplicate"
            : d.conflicts)) &&
      Object.values(d)
        .join(" ")
        .toLowerCase()
        .includes(query.trim().toLowerCase()),
  );
  return (
    <div className="deliveries">
      <div className="searchbar">
        <input
          type="search"
          aria-label="Search deliveries"
          placeholder="Search delivery, commit, run or outcome…"
          value={query}
          onChange={(e) => search(e.target.value)}
        />
        <select
          aria-label="Delivery filter"
          value={filter}
          onChange={(e) => choose(e.target.value)}
        >
          <option value="">All outcomes</option>
          <option value="none">No run</option>
          <option value="duplicate">Duplicates</option>
          <option value="conflict">Conflicts</option>
        </select>
      </div>
      <p>
        {list?.length ?? 0} of {rows?.length ?? 0} recent targets · Signed
        GitHub events · Refreshes every 5s
      </p>
      {error && <p role="alert">{error}</p>}
      {!error && !rows && <p>Loading receipts…</p>}
      {list?.length === 0 && <p>No matching deliveries.</p>}
      {list?.map((d) => (
        <article key={[d.delivery, d.seq, d.run_id, d.received].join("/")}>
          <div className="miniBar">
            <b>{d.kind}</b>
            <Badge color={d.run_id ? "iris" : "gray"}>{d.disposition}</Badge>
            {d.repeats > 0 && (
              <Badge color="amber">{d.repeats} duplicate</Badge>
            )}
            {d.conflicts > 0 && (
              <Badge color="red">{d.conflicts} conflicting</Badge>
            )}
            <time>
              {d.received
                ? new Date(d.received).toLocaleString()
                : "Legacy receipt"}
            </time>
          </div>
          <div className="miniBar">
            <code>{d.delivery || "No delivery ID"}</code>
            {d.run_id ? (
              <Button
                size="1"
                variant="soft"
                onClick={() => open(d.run_id!, d.first_step ?? undefined)}
              >
                {d.run_id}
                {d.first_step ? " · step " + d.first_step : ""} →
              </Button>
            ) : (
              <span>No linked run</span>
            )}
          </div>
          <p>
            {[d.observation, d.job, d.conclusion, d.reason, d.repair_id]
              .filter(Boolean)
              .join(" · ")}
          </p>
          {d.sha && (
            <details>
              <summary>
                Observed {d.sha.slice(0, 10)}{" "}
                {d.head && d.head !== d.sha ? " · different from head" : ""}
              </summary>
              <pre>
                {d.sha}
                {"\n"}Head · {d.head ?? "unknown"}
                {"\n"}Generation · {d.generation ?? "—"}
              </pre>
            </details>
          )}
        </article>
      ))}
    </div>
  );
}
