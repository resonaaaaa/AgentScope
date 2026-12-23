#!/usr/bin/env bash
# Linux release gate. Run at repository root, without service credentials.
set -euo pipefail
unset AGENTSCOPE_MYSQL_TEST_DSN AGENTSCOPE_LIVE_E2E AGENTSCOPE_TEST_DEEPSEEK
export GOWORK=off
sha256sum -c testdata/fixtures.sha256
go list -deps ./... > /dev/null
if go list -deps ./agentscope | grep -E '^github.com/cloudwego/eino|^go.opentelemetry.io/'; then exit 1; fi
for dir in . integrations/eino examples/eino observability/otel examples/otel experiments/eino-spike; do
  echo "checking $dir"
  (
    cd "$dir"
    go mod verify
    go build -o /dev/null ./...
    go vet ./...
    go test -count=1 -timeout 240s ./...
    go test -race -count=1 -timeout 240s ./...
  )
done
go test -race -count=20 -run 'Stream|Observer|Finish' ./agentscope
go test -race -count=20 -run TestTwoRounds ./examples/custom-agent
export GOWORK=auto
packages=(./... ./integrations/eino/... ./examples/eino/... ./observability/otel/... ./examples/otel/...)
go vet "${packages[@]}"
go test -count=1 -timeout 240s "${packages[@]}"
go run ./examples/otel
go run ./examples/eino -mode live
bash testdata/consumer/cli.sh
