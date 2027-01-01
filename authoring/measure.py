# /// script
# requires-python = ">=3.11"
# dependencies = ["tiktoken==0.12.0"]
# ///
"""Static size of the source and complete lines replaced by each edit."""
import difflib
import json
from pathlib import Path

import tiktoken

root = Path(__file__).parent
edits = json.loads((root / "edits.json").read_text())
enc = tiktoken.get_encoding("o200k_base")


def tokens(text):
    return len(enc.encode_ordinary(text))


for lang in ("json", "cue", "jsonnet", "hcl", "pkl", "dhall"):
    source = (root / f"waits.{lang}").read_text()
    print(lang, "full input", tokens(source))
    for name, changes in edits.items():
        old, new = changes[lang]
        assert old in source
        output = source.replace(old, new)
        a = source.splitlines(keepends=True)
        b = output.splitlines(keepends=True)
        removed = added = 0
        for tag, i, j, k, n in difflib.SequenceMatcher(None, a, b, autojunk=False).get_opcodes():
            if tag != "equal":
                removed += tokens("".join(a[i:j]))
                added += tokens("".join(b[k:n]))
        print(name, "removed", removed, "added", added, "full output", tokens(output))
    start = source.rindex("\n", 0, source.index("retry")) + 1
    end = source.index('    "checkRevision":', start) if lang == "json" else source.index("\n", start) + 1
    extra = source[start:end].replace("5", "9")
    print("conflict input", tokens(source[:end] + extra + source[end:]), "repair removed", tokens(extra))
