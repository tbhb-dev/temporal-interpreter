# /// script
# requires-python = ">=3.11"
# dependencies = ["tiktoken==0.12.0"]
# ///
"""Replay the port-move retrieval trial with whole lines and a token ceiling."""
from itertools import zip_longest
from pathlib import Path
from subprocess import check_output

import tiktoken

root = Path(__file__).resolve().parents[3]
enc = tiktoken.get_encoding("o200k_base")
groups = {
    "guide": {"README.md:19", "README.md:97", "README.md:98"},
    "cli": {"cmd/flow/main.go:152"},
    "server": {"cmd/server/main.go:68", "cmd/server/main.go:380", "cmd/server/main.go:384"},
    "studio": {"web/vite.config.ts:8", "web/vite.config.ts:14"},
}
required = set.union(*groups.values())


def search(rev, pattern, exclude=False):
    args = ["git", "grep", "-n", "-E", pattern, rev, "--", "README.md", "cmd", "web/src", "web/vite.config.ts"]
    if exclude:
        args.append(":(exclude)*_test.go")
    lines = check_output(args, cwd=root, text=True).splitlines(keepends=True)
    return [line.removeprefix(rev + ":") for line in lines]


def location(line):
    return ":".join(line.split(":", 2)[:2])


def select(lines, budget, cost):
    used = 0
    chosen = set()
    for line in lines:
        if used + cost[line] <= budget:
            chosen.add(location(line))
            used += cost[line]
    complete = {name for name, refs in groups.items() if refs <= chosen}
    return used, required & chosen, complete


baseline = None
for rev in ("07f36a7733bfb14abdbbad7b6e5676596d979ca2", "67e667a822f97db3689d830e452935f02635e98e"):
    combined = search(rev, "5173|8090")
    filtered = search(rev, "5173|8090", exclude=True)
    assert set(map(location, filtered)) == required
    if baseline is None:
        baseline = filtered
    assert filtered == baseline
    split = [line for pair in zip_longest(search(rev, "5173"), search(rev, "8090")) for line in pair if line]
    assert sorted(split) == sorted(combined)
    cost = {line: len(enc.encode_ordinary(line)) for line in combined}
    assert len(cost) == len(combined)
    print(rev[:8], "lines", len(combined), "tokens", sum(cost.values()))
    for label, lines in (("combined", combined), ("alternating", split),
                         ("shortest", sorted(combined, key=cost.get)), ("filtered", filtered)):
        first = None
        stable = 0
        drops = 0
        previous = set()
        for budget in range(sum(cost.values()) + 1):
            used, hits, ready = select(lines, budget, cost)
            if len(ready) < len(groups):
                stable = budget + 1
            if label == "filtered" and budget in (280, 281):
                print(label, budget, "missing", sorted(required - hits))
            if previous - ready:
                drops += 1
            previous = ready
            if len(ready) == len(groups) and first is None:
                first = budget
            if budget in (128, 256, 384, 512):
                print(label, budget, used, len(hits), sorted(ready))
        assert first is not None
        print(label, "first full", first, "stable", stable, "losses", drops)
        if label == "filtered":
            assert (first, stable, drops) == (321, 321, 1)
