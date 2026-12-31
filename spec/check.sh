#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
jar="$PWD/.local/tla2tools.jar"
mkdir -p .local
work=$(mktemp -d "$PWD/.local/tlc.XXXXXX")
if [ ! -f "$jar" ]; then
  curl -fsSL https://github.com/tlaplus/tlaplus/releases/download/v1.8.0/tla2tools.jar -o "$work/tools"
  mv "$work/tools" "$jar"
fi
printf '%s  %s\n' 660e7b331afbf57249801377f8352d12d953c838bf94e1dedd6b4c42bc6766c8 "$jar" | shasum -a 256 -c -
cp spec/*.cfg spec/*.tla "$work"
tlc() (
  cd "$work"
  java -XX:+UseParallelGC -Xmx384m -cp "$jar" tlc2.TLC -workers 1 "$@"
)
tlc -dump graph Interpreter
TLC_STATES="$work/graph.dump" go test -count=1 ./internal/engine -run TestInterpreterConformance -v
tlc -dump v2 V2
TLC_V2="$work/v2.dump" go test -count=1 ./internal/review -run TestV2Conformance -v
tlc Lifecycle
tlc Merge
if tlc -config Withdrawal.cfg Merge > "$work/negative.log" 2>&1; then
  echo 'Expected the asynchronous withdrawal invariant to fail' >&2
  exit 1
fi
grep 'Invariant Fresh is violated' "$work/negative.log" || { cat "$work/negative.log"; exit 1; }
echo "Expected counterexample and state dumps in $work"
go build -o "$work/flow" ./cmd/flow
for name in question parallel fix-loop.v2 review contest batch factory selective iteration; do
  input=change
  case "$name" in
    question) input=ask ;;
    review) input=subject ;;
    batch|factory|iteration|selective) input="$name-input" ;;
  esac
  "$work/flow" model "examples/scenarios/$name.json" "examples/$name.json" "examples/$input.json" > "$work/Generated.tla"
  tlc Generated
  cp "$work/Generated.tla" "$work/$name.generated.txt"
done
