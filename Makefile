BIN := bin/agentpulse
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
STATICCHECK := $(or $(shell command -v staticcheck),$(shell go env GOPATH)/bin/staticcheck)

.PHONY: build web test lint e2e

# The dashboard is embedded in the binary, so it is built first.
web:
	cd web && npm ci --no-audit --no-fund && npm run build

build: web
	CGO_ENABLED=0 go build -trimpath -ldflags "-X github.com/aptnrg007/AgentPulse/internal/cli.Version=$(VERSION)" -o $(BIN) ./cmd/agentpulse

test:
	go test -race ./...

lint:
	go vet ./...
	$(STATICCHECK) ./...

e2e:
	./scripts/e2e.sh
