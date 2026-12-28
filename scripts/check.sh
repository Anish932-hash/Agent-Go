#!/bin/sh
# Full local gate: formatting, vet, tests, build, CLI smokes.
# Requires: go on PATH and gcc (the SQLite driver is a cgo package).
# The module's one external dependency (github.com/mattn/go-sqlite3) must be
# in the module cache — first run needs network (`go mod download`);
# afterwards everything builds offline. GOTOOLCHAIN=local prevents the go
# command from downloading a different toolchain than the installed one.
set -eu
cd "$(dirname "$0")/.."
export GOTOOLCHAIN=local
export CGO_ENABLED=1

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

echo "==> smoke: mock runs with JSON and SQLite memory"
ws=$(mktemp -d)
trap 'rm -rf "$ws"' EXIT INT TERM
printf 'module example.com/smoke\n\ngo 1.27\n' > "$ws/go.mod"
printf 'package smoke\n' > "$ws/smoke.go"
./bin/agent-go run --provider mock --workspace "$ws" --memory-path "$ws/mem.json" --task "json smoke" --json >/dev/null
./bin/agent-go run --provider mock --workspace "$ws" --memory-path "$ws/mem.db" --shell --task "sqlite smoke" --json >/dev/null
test -f "$ws/mem.json"
test -f "$ws/mem.db"
# Reflexion + parallel flags smoke (mock mode; flags wired, ADR-014/015).
./bin/agent-go eval --provider mock --reflexion --parallel-tools 2 --filter create-text-file >/dev/null

# Routing smoke (mock-oracle phased tier attribution, ADR-013).
OUT=$(./bin/agent-go eval --provider mock --routing phased --filter create-text-file 2>/dev/null)
echo "$OUT" | grep -q "Tier usage:" || { echo "FAIL: phased routing eval missing tier usage"; exit 1; }

./bin/agent-go eval --provider mock --filter create-text-file >/dev/null

echo "OK: all checks passed"
