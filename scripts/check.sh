#!/bin/sh
# Full local gate: formatting, vet, tests, build. No network needed
# (GOTOOLCHAIN=local, and the module has zero external dependencies).
set -eu
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
export CGO_ENABLED=0

echo "==> gofmt"
unformatted=$(gofmt -l cmd internal)
if [ -n "$unformatted" ]; then
  echo "needs gofmt:"; echo "$unformatted"; exit 1
fi

echo "==> go vet"
go vet ./...

echo "==> go test"
go test ./...

echo "==> go build"
mkdir -p bin
go build -o bin/agent-go ./cmd/agent-go

echo "==> smoke: mock run"
./bin/agent-go run --provider mock --workspace . --task "smoke test" --json >/dev/null

echo "OK: all checks passed"
