# Build the tau binary. Override the output with `make OUT=path`.
OUT ?= tau

.PHONY: build test vet

build:
	go build -o $(OUT) ./cmd/tau

# The Pi extensions' types and test libraries.
node_modules: package.json pnpm-lock.yaml
	pnpm install --frozen-lockfile
	touch node_modules

test: node_modules
	go test -race ./...
	node --test test/*.test.ts pi-config/agent/extensions/*/*.test.ts

vet: node_modules
	gofmt -l . | (! grep .)
	go vet ./...
	pnpm exec tsc -p .
