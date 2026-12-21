#!/usr/bin/env bash
set -euo pipefail
export GOWORK=off
root=$(pwd)
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go build -o "$tmp/agent" ./examples/custom-agent
go build -o "$tmp/cli" ./cmd/agentscope
cd "$tmp"
run() {
  local want=$1 code=0
  shift
  ./cli "$@" >result 2>diagnostic || code=$?
  echo "exit=$code $*"
  if [[ $code != "$want" ]] || grep -q PRIVATE_MARKER result diagnostic; then exit 1; fi
}
./agent -record baseline.json
./agent -registry -reverse -record candidate.json
./agent -split -record split.json
./agent -changed -record changed.json
./agent -replay baseline.json -reverse
./agent -replay split.json
./agent -replay changed.json -changed
run 0 inspect sdk-snapshot baseline.json --json
grep -F '"Frames":[3,4,5]' result
grep -q '"Confirmed":10' result
run 0 diff sdk-snapshot baseline.json sdk-snapshot candidate.json --json
test "$(grep -o '"Changes":null' result | wc -l)" -eq 4
run 0 diff sdk-snapshot baseline.json sdk-snapshot split.json --json
grep -F '"Changes":["frames"]' result
run 0 diff sdk-snapshot baseline.json sdk-snapshot changed.json --json
grep -F '"Changes":["input","result"]' result
echo '{"max_models":2,"max_tools":2,"max_tokens":10}' >budget.json
run 0 eval sdk-snapshot baseline.json --rules budget.json --json
for pair in max_models:1 max_tools:1 max_tokens:9; do
  printf '{"%s":%s}' "${pair%:*}" "${pair#*:}" >budget.json
  run 1 eval sdk-snapshot baseline.json --rules budget.json --json
  grep -q '"Status":"failed"' result
done
cp "$root/testdata/snapshots/v2-partial.json" partial.json
cat >suite.json <<'JSON'
{"schema_version":"trace-budget/1","cases":[
{"kind":"sdk-snapshot","reference":"baseline.json","budget":{"max_tokens":10}},
{"kind":"sdk-snapshot","reference":"candidate.json","budget":{"max_tools":1}},
{"kind":"sdk-snapshot","reference":"partial.json","budget":{"max_models":99}}]}
JSON
run 1 test --trace-suite suite.json --json
grep -E '"Status":"passed".*"Status":"failed".*"Status":"insufficient_evidence"' result
run 1 test --trace-suite "$root/testdata/regression/trace-suite.json" --json
run 2 diff sdk-snapshot baseline.json snapshot partial.json
printf 'PRIVATE_MARKER' > malformed.json
run 3 inspect sdk-snapshot malformed.json --json
