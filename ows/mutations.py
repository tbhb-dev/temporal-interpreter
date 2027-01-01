"""Verify two deliberately incorrect interpreter edits via temporary Go overlays."""
import json
from pathlib import Path
import subprocess
import tempfile

engine = Path(__file__).resolve().with_name("engine_test.go")
source = engine.read_text()
guard = source.index("\tif guard, ok :=")
transform = source.index("\tinput, err := m.transform", guard)
bound = source.index("\tm.Visits[index].Bound", transform)
reversed_order = (source[:guard] + source[transform:bound]
                  + source[guard:transform] + source[bound:])
append = "values = append(values, v)"
assert source.count(append) == 1
first = source.replace(append, append + "\n\t\tbreak")


def run(name, overlay=None):
    args = ["go", "test", "-count=1", "-run", "^" + name + "$"]
    if overlay:
        args.append("-overlay=" + str(overlay))
    return subprocess.run(args + ["."], cwd=engine.parent, text=True,
                          stdout=subprocess.PIPE, stderr=subprocess.STDOUT)


with tempfile.TemporaryDirectory() as directory:
    replacement = Path(directory, engine.name)
    overlay = Path(directory, "overlay.json")
    overlay.write_text(json.dumps({"Replace": {str(engine): str(replacement)}}))
    for name, mutant, witness in [
        ("TestRawGuard", reversed_order, "guard trace enabled=false"),
        ("TestStreamOracle", first, "late error lost"),
    ]:
        baseline = run(name)
        if baseline.returncode or "no tests to run" in baseline.stdout:
            raise SystemExit(baseline.stdout)
        replacement.write_text(mutant)
        trial = run(name, overlay)
        if (trial.returncode != 1 or "--- FAIL: " + name not in trial.stdout
                or witness not in trial.stdout):
            raise SystemExit("missing witness\n" + trial.stdout)
        print(name, next(line.strip() for line in trial.stdout.splitlines() if witness in line))
