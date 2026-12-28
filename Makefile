.PHONY: check fmt vet test build run-demo clean

GO ?= go

check: fmt vet test build

fmt:
	@test -z "$$($(GO) fmt ./... 2>/dev/null)" || (echo "gofmt needed:"; $(GO) fmt ./...; exit 1)

vet:
	$(GO) vet ./...

test:
	$(GO) test ./...

build:
	$(GO) build -o bin/agent-go ./cmd/agent-go

run-demo: build
	./bin/agent-go run --provider mock --task "say hello"

clean:
	rm -rf bin/
