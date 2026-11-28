BIN := bin/agentpulse
STATICCHECK := $(or $(shell command -v staticcheck),$(shell go env GOPATH)/bin/staticcheck)

.PHONY: build test lint

build:
	CGO_ENABLED=0 go build -trimpath -o $(BIN) ./cmd/agentpulse

test:
	go test -race ./...

lint:
	go vet ./...
	$(STATICCHECK) ./...
