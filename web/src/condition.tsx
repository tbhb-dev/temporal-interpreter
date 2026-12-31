import { Button } from "@radix-ui/themes";
import { describe, type Condition } from "./graph";

// A leaf stays a CEL string. Grouping preserves that string as one operand.
export function Predicate({
  value,
  write,
}: {
  value: Condition;
  write?: (c: Condition) => void;
}) {
  const leaf = typeof value === "string";
  if (!leaf && (!value || typeof value !== "object"))
    return <p>Invalid condition</p>;
  const op = leaf
    ? "CEL"
    : "not" in value
      ? "NOT"
      : "and" in value
        ? "AND"
        : "OR";
  const children = leaf
    ? [value]
    : "not" in value
      ? [value.not]
      : "and" in value
        ? value.and
        : value.or;
  if (!Array.isArray(children)) return <p>Invalid condition</p>;
  function replace(items: Condition[]) {
    if (items.length === 1 && op !== "NOT") write?.(items[0]);
    else
      write?.(
        op === "NOT"
          ? { not: items[0] }
          : op === "AND"
            ? { and: items }
            : { or: items },
      );
  }
  return (
    <div className="predicate">
      <select
        aria-label="Condition operator"
        value={op}
        disabled={!write}
        onChange={(e) => {
          const next = e.target.value;
          if (next === "CEL") write?.(describe(value, true));
          else if (next === "NOT") write?.({ not: value });
          else {
            const terms =
              children.length > 1
                ? children
                : [value, next === "AND" ? "true" : "false"];
            write?.(next === "AND" ? { and: terms } : { or: terms });
          }
        }}
      >
        <option>CEL</option>
        <option>AND</option>
        <option>OR</option>
        <option>NOT</option>
      </select>
      {leaf ? (
        <textarea
          aria-label="CEL condition"
          rows={2}
          readOnly={!write}
          value={value}
          onChange={(e) => write?.(e.target.value)}
        />
      ) : (
        children.map((child, i) => (
          <div key={i}>
            <Predicate
              value={child}
              write={
                write
                  ? (next) =>
                      replace(children.map((v, j) => (i === j ? next : v)))
                  : undefined
              }
            />
            {write && children.length > 1 && (
              <Button
                size="1"
                variant="ghost"
                onClick={() => replace(children.filter((_, j) => j !== i))}
              >
                Remove operand
              </Button>
            )}
          </div>
        ))
      )}
      {write && !leaf && op !== "NOT" && (
        <Button
          size="1"
          variant="soft"
          onClick={() =>
            replace([...children, op === "AND" ? "true" : "false"])
          }
        >
          Add operand
        </Button>
      )}
      {write && op === "NOT" && (
        <Button size="1" variant="soft" onClick={() => write(children[0])}>
          Remove NOT
        </Button>
      )}
    </div>
  );
}
