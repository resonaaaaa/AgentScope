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
run 0 inspect snapshot baseline.json --json
grep -F '"Frames":[3,4,5]' result
grep -q '"Confirmed":10' result
run 0 diff snapshot baseline.json snapshot candidate.json --json
grep -q '"Match":"stable"' result
run 0 diff snapshot baseline.json snapshot split.json --json
grep -F '"Changes":["frames[0]"]' result
run 0 diff snapshot baseline.json snapshot changed.json --json
grep -F '"tool.arguments"' result
echo '{"max_models":2,"max_tools":2,"max_tokens":10}' >budget.json
run 0 eval snapshot baseline.json --rules budget.json --json
for pair in max_models:1 max_tools:1 max_tokens:9; do
  printf '{"%s":%s}' "${pair%:*}" "${pair#*:}" >budget.json
  run 1 eval snapshot baseline.json --rules budget.json --json
  grep -q '"reason":"assertion_failed"' result
done

run 1 test --suite "$root/testdata/regression/suite.json" --json
grep -q 'insufficient_evidence' result
run 2 diff sdk-snapshot baseline.json snapshot baseline.json
printf 'PRIVATE_MARKER' > malformed.json
run 3 inspect snapshot malformed.json --json
