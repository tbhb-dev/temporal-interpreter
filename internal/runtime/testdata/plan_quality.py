# /// script
# requires-python = ">=3.11,<3.15"
# dependencies = ["tiktoken==0.12.0"]
# ///
"""Compare scoped edit plans. The runner never modifies the pinned sources."""

from functools import cache
from itertools import zip_longest
from pathlib import Path
from subprocess import check_output

import tiktoken

root = Path(__file__).resolve().parents[3]
encoding = tiktoken.get_encoding("o200k_base")
revisions = [
    "07f36a7733bfb14abdbbad7b6e5676596d979ca2",
    "67e667a822f97db3689d830e452935f02635e98e",
    "6444a3d46fe2d390322a874885a6dcc4b0ea8d5d",
]


def search(rev, query, paths, filtered):
    args = ["git", "grep", "-nE", query, rev, "--", *paths]
    if filtered:
        args.append(":(exclude)*_test.go")
    raw = check_output(args, cwd=root, text=True)
    return [line.removeprefix(rev + ":") for line in raw.splitlines(keepends=True)]


def edits(lines, changes):
    return {
        (path, int(number), old)
        for line in lines
        for path, number, text in [line.split(":", 2)]
        for old in changes
        if old in text
    }


@cache
def tokens(line):
    return len(encoding.encode_ordinary(line))


def plan(groups, changes, budget, whole):
    # Count shared source lines once, but keep both substitutions on them.
    if not whole:
        groups = [[line] for row in zip_longest(*groups) for line in row if line]
    seen = set()
    proposed = set()
    for i, group in enumerate(groups):
        new = set(group) - seen
        cost = sum(tokens(line) for line in new)
        if cost <= budget:
            seen.update(new)
            budget -= cost
            # Shared lines are paid for once. Only propose the selected
            # query's substitution when committing a whole group.
            proposed.update(edits(group, [changes[i]] if whole else changes))
    return proposed, sum(tokens(line) for line in seen)


def measure(rev, task, paths, changes, rubric):
    union = search(rev, "|".join(changes), paths, True)
    split = [search(rev, key, paths, True) for key in changes]
    grouped = [[line for line in union if key in line.split(":", 2)[2]] for key in changes]
    assert grouped == split
    assert edits(union, changes) == rubric
    ceiling = sum(tokens(line) for line in union)
    print(task, rev[:7], "ceiling", ceiling)
    for label, groups, whole in [
        ("raw", [search(rev, "|".join(changes), paths, False)], False),
        ("filtered", [union], False),
        ("independent", split, False),
        ("grouped", [union], True),
        ("synthesis", split, True),
        ("reverse", split[::-1], True),
    ]:
        finished = mixed = empty = unsupported = written = read = 0
        batches = grouped if label == "grouped" else groups
        keys = list(reversed(changes)) if label == "reverse" else list(changes)
        for budget in range(1, ceiling + 1):
            proposed, used = plan(batches, keys, budget, whole)
            read += used
            unsupported += len(proposed - rubric)
            counts = []
            for key in changes:
                required = {site for site in rubric if site[2] == key}
                counts.append(len(proposed & required) / len(required))
            finished += counts.count(1)
            mixed += any(0 < fraction < 1 for fraction in counts)
            empty += not proposed
            output = "".join(f"{p}:{n} {k} -> {changes[k]}\n" for p, n, k in sorted(proposed))
            written += len(encoding.encode_ordinary(output))
            if whole:
                assert all(v in (0, 1) for v in counts)
            if budget == ceiling and label != "raw":
                assert proposed == rubric
        print(
            label,
            "queries",
            len(groups),
            "scanned",
            sum(map(len, groups)),
            "complete",
            finished,
            "mixed",
            mixed,
            "empty",
            empty,
            "unsupported",
            unsupported,
            "mean input/output",
            round(read / ceiling, 1),
            round(written / ceiling, 1),
        )


for rev in revisions:
    shift = 8 if rev == revisions[-1] else 0
    measure(
        rev,
        "ports",
        ["README.md", "cmd", "web/src", "web/vite.config.ts"],
        {"5173": "5174", "8090": "8091"},
        {
            ("README.md", 19, "5173"),
            ("README.md", 97, "5173"),
            ("README.md", 98, "8090"),
            ("cmd/flow/main.go", 152, "8090"),
            ("cmd/server/main.go", 68, "8090"),
            ("cmd/server/main.go", 380 + shift, "8090"),
            ("cmd/server/main.go", 384 + shift, "5173"),
            ("web/vite.config.ts", 8, "5173"),
            ("web/vite.config.ts", 14, "8090"),
        },
    )
    measure(
        rev,
        "activities",
        ["examples", "internal", "cmd", "web/src"],
        {"SendQuestion": "DispatchQuestion", "AcceptAnswer": "ValidateAnswer"},
        {
            ("examples/question.json", 25, "SendQuestion"),
            ("examples/question.json", 27, "AcceptAnswer"),
            ("internal/question/question.go", 62, "SendQuestion"),
            ("internal/question/question.go", 62, "AcceptAnswer"),
            ("internal/question/question.go", 170, "SendQuestion"),
            ("internal/question/question.go", 183, "AcceptAnswer"),
        },
    )
