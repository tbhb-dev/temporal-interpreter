# /// script
# requires-python = ">=3.11"
# dependencies = ["tiktoken==0.12.0"]
# ///
"""Replay the port-move retrieval trial with whole lines and a token ceiling."""
from itertools import combinations, zip_longest
from pathlib import Path
from re import findall, sub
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


# Change only the lines a plan cites. The connections below are a separate
# rubric, evaluated after selection without ranking candidates by the paths.
def connections(chosen, sources, targets=None):
    def port(site, old):
        line = sources[site]
        assert str(old) in line
        if site in chosen:
            line = line.replace(str(old), str(targets[old] if targets else old + 1))
        values = set(findall(r"\b(?:517[34]|809[01])\b", line))
        assert len(values) == 1, (site, values)
        return int(values.pop())

    listen = port("cmd/server/main.go:68", 8090)
    host = port("cmd/server/main.go:380", 8090)
    origin = port("cmd/server/main.go:384", 5173)
    cli = port("cmd/flow/main.go:152", 8090)
    vite = port("web/vite.config.ts:8", 5173)
    proxy = port("web/vite.config.ts:14", 8090)
    link = port("README.md:19", 5173)
    same_api = listen == host
    return {
        "cli": same_api and cli == listen,
        "studio": same_api and proxy == listen and vite == origin,
        "link": link == vite,
        "table": port("README.md:97", 5173) == vite and port("README.md:98", 8090) == listen,
    }


baseline = None
for rev in ("07f36a7733bfb14abdbbad7b6e5676596d979ca2", "67e667a822f97db3689d830e452935f02635e98e"):
    combined = search(rev, "5173|8090")
    filtered = search(rev, "5173|8090", exclude=True)
    assert set(map(location, filtered)) == required
    if baseline is None:
        baseline = filtered
    assert filtered == baseline
    sources = {location(line): line.split(":", 2)[2] for line in filtered}
    # A coherent partial move must leave one whole port unchanged.
    coherent = []
    scores = {}
    for n in range(len(required) + 1):
        for sites in combinations(sorted(required), n):
            chosen = set(sites)
            missing = {k for k, ok in connections(chosen, sources).items() if not ok}
            complete = sum(refs <= chosen for refs in groups.values())
            scores.setdefault((n, complete), set()).add(len(missing))
            if not missing:
                coherent.append(chosen)
    studio = {site for site, line in sources.items() if "5173" in line}
    assert coherent == [set(), studio, required - studio, required]
    assert scores[7, 2] == {1, 2, 3, 4}
    print("coherent subsets", list(map(len, coherent)), "failures at 7/2", sorted(scores[7, 2]))
    split = [line for pair in zip_longest(search(rev, "5173"), search(rev, "8090")) for line in pair if line]
    assert sorted(split) == sorted(combined)
    cost = {line: len(enc.encode_ordinary(line)) for line in combined}
    assert len(cost) == len(combined)
    # Select each filtered query as a whole. Do not use the rubric to group or order hits.
    batches = [search(rev, port, exclude=True) for port in ("5173", "8090")]
    assert sorted(batches[0] + batches[1]) == sorted(filtered)
    for order in (batches, batches[::-1]):
        for budget in range(322):
            kept = set()
            used = 0
            for batch in order:
                size = sum(cost[line] for line in batch)
                if used + size <= budget:
                    kept.update(map(location, batch))
                    used += size
            assert all(connections(kept, sources).values())
            assert (kept == required) == (budget >= 321)
            if budget in (137, 138, 182, 183, 280, 281, 320, 321):
                print("whole queries", rev[:8], "first", location(order[0][0]), budget, used, len(kept))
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
            if budget in (280, 281, 321, 384):
                paths = connections(hits, sources)
                print("paths", rev[:8], label, budget, used, len(hits), len(ready),
                      sorted(k for k, ok in paths.items() if not ok))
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


# Controlled edit of the identical filtered inputs. One Markdown line now
# carries two decisions, so a citation alone no longer identifies the edit.
shared = "README.md:19"
lines = {location(line): line for line in baseline}
lines[shared] = lines[shared].rstrip() + " · API http://127.0.0.1:8090/api\n"
ports = ("5173", "8090")
hits = {port: {site for site, line in lines.items() if port in line} for port in ports}
assert hits["5173"] & hits["8090"] == {shared}
cost = {site: len(enc.encode_ordinary(line)) for site, line in lines.items()}
union = sum(cost.values())
print("shared", cost[shared], "distinct", union, "separate", union + cost[shared])
for first, second in (ports, ports[::-1]):
    one = sum(cost[site] for site in hits[first])
    print("first", first, "cost", one)
    for plan in ("line", "match", "first owner", "both"):
        edits = {first: hits[first], second: set()}
        if plan == "line":
            edits[second] = {shared}
        elif plan == "first owner":
            edits[second] = hits[second] - {shared}
        elif plan == "both":
            edits[second] = hits[second]
        text = lines.copy()
        for port, sites in edits.items():
            for site in sites:
                text[site] = text[site].replace(port, str(int(port) + 1))
        stale = {port: {site for site in hits[port] if port in text[site]} for port in ports}
        mixed = [port for port in ports if stale[port] and stale[port] != hits[port]]
        finished = [port for port in ports if not stale[port]]
        if plan == "both":
            expected = text[shared]
        print(plan, "mixed", mixed, "finished", finished)
        assert mixed == ([second] if plan in ("line", "first owner") else [])
        assert len(finished) == (2 if plan == "both" else 1)

    # Two independent edits computed from the same original line. Compare
    # replacing the line twice with combining the two disjoint matches.
    original = lines[shared]
    proposals = [original.replace(p, str(int(p) + 1)) for p in (first, second)]
    assert first not in proposals[0] and second in proposals[0]
    assert first in proposals[1] and second not in proposals[1]
    merged = original
    for port in (first, second):
        assert merged.count(port) == 1
        merged = merged.replace(port, str(int(port) + 1))
    assert merged == expected and all(port not in merged for port in ports)
    print("last full line lost", first, "combined", merged == expected)

# Keep retrieval fixed. A complete query can occupy the other listener's port.
api = required - studio
for name, targets, expected_sizes in (
    ("free", {5173: 5174, 8090: 8091}, [0, 4, 5, 9]),
    ("chain", {5173: 8090, 8090: 8091}, [0, 5, 9]),
    ("swap", {5173: 8090, 8090: 5173}, [0, 9]),
):
    consistent = []
    for n in range(len(required) + 1):
        for subset in combinations(sorted(required), n):
            chosen = set(subset)
            if not all(connections(chosen, sources, targets).values()):
                continue
            ui = targets[5173] if "web/vite.config.ts:8" in chosen else 5173
            server = targets[8090] if "cmd/server/main.go:68" in chosen else 8090
            if ui != server:
                consistent.append(chosen)
    assert list(map(len, consistent)) == expected_sizes
    assert all(s in (set(), studio, api, required) for s in consistent)
    print("consistent", name, list(map(len, consistent)))

    # Each edit refers to the original occurrence on the shared guide line.
    mapped = {str(old): str(new) for old, new in targets.items()}
    simultaneous = sub(r"\b(?:5173|8090)\b", lambda m: mapped[m[0]], original)
    assert findall(r"127\.0\.0\.1:(517[34]|809[01])", simultaneous) == list(mapped.values())
    correct_orders = []
    for order in (ports, ports[::-1]):
        rewritten = original
        for old in order:
            rewritten = rewritten.replace(old, mapped[old])
        if rewritten == simultaneous:
            correct_orders.append(order)
    print("sequential", name, correct_orders)
    assert correct_orders == {"free": [ports, ports[::-1]], "chain": [ports[::-1]], "swap": []}[name]
