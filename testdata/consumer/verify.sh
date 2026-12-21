#!/usr/bin/env bash
# Run in a clean Linux checkout. Third-party dependencies use the caller's proxy.
set -euo pipefail
export GOWORK=off
root=$(pwd)
work=$(mktemp -d)
cleanup() {
  # Go makes extracted module directories read-only. A non-root runner needs
  # write permission on their parent directories to unlink the cached files.
  find "$work" -type d -exec chmod u+w {} +
  rm -rf -- "$work"
}
trap cleanup EXIT
mod=github.com/resonaaaaa/AgentScope
v=v0.3.0-rc.1
sha=$(git rev-parse HEAD)
git diff --exit-code "$sha" --quiet
echo "candidate=$sha version=$v"
proxy=$work/proxy
go build -o "$work/modzip" "$(dirname "$0")/modzip/main.go"
for part in '' /integrations/eino /observability/otel; do
  path="$proxy/github.com/resonaaaaa/!agent!scope$part/@v"
  mkdir -p "$path"
  echo "$v" > "$path/list"
  printf '{"Version":"%s","Time":"%s"}\n' "$v" "$(git show -s --format=%cI "$sha")" > "$path/$v.info"
  cp ".$part/go.mod" "$path/$v.mod"
  tree=$sha
  excludes=()
  if [[ -n $part ]]; then
    tree="$sha:${part#/}"
  else
    for dir in integrations/eino observability/otel examples/eino examples/otel experiments/eino-spike; do
      excludes+=(":(exclude)$dir")
    done
  fi
  git archive --format=tar --prefix="$mod$part@$v/" "$tree" -- . "${excludes[@]}" | "$work/modzip" > "$path/$v.zip"
done
external=$(go env GOPROXY)
for method in source candidate; do
  if [[ $method == candidate ]]; then
    export GONOSUMDB="$mod"
    export GOPROXY="file://$proxy,$external"
  fi
  for variant in core eino otel both; do
    if [[ $method == candidate ]]; then export GOMODCACHE="$work/cache-$variant"; fi
    dir="$work/$method-$variant"
    mkdir "$dir"
    cd "$dir"
    cp "$root/examples/custom-agent/main.go" .
    parts=('')
    if [[ $variant == eino || $variant == both ]]; then
      parts+=(/integrations/eino)
      cp "$root/testdata/consumer/consumer_test.go" .
    fi
    if [[ $variant == otel || $variant == both ]]; then
      parts+=(/observability/otel)
      cp "$root/testdata/consumer/otel_test.go" .
    fi
    go mod init example.org/agent
    # Only use known checksums for external dependencies in the offline exercise.
    cat "$root"/{,integrations/eino/,observability/otel/}go.sum | sort -u > go.sum
    for part in "${parts[@]}"; do
      go mod edit -require="$mod$part@$v"
      if [[ $method == source ]]; then go mod edit -replace="$mod$part=$root$part"; fi
    done
    go mod tidy
    go list -m all > modules
    if [[ $method == candidate ]]; then
      ! grep -q '=>' modules || exit 1
      for part in "${parts[@]}"; do
        grep -Fx "$mod$part $v" modules
        grep -F "$mod$part $v h1:" go.sum
      done
    fi
    if grep -q '/internal/' ./*.go; then exit 1; fi
    go mod verify
    go build -o agent .
    if [[ $variant != core ]]; then go test -count=1 ./...; fi
    echo "$method/$variant"
    ./agent -lifecycle | grep -F 'events=2 answer=1,4'
    ./agent -record baseline.json | grep -F 'events=13 answer=1,4 frames=3 model_exec=2 tool_exec=2'
    ./agent -replay baseline.json -reverse | grep -F 'answer=1,4 frames=3 model_exec=0 tool_exec=0'
  done
done
