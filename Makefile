.DEFAULT_GOAL := help
.PHONY: build test vet lint test-386 test-wasm check help

EXE :=
ifeq ($(OS),Windows_NT)
EXE := .exe
endif

GOLANGCI_LINT_VERSION := v2.15.0

build: ## Build cx-chain into ./bin
	go build -o ./bin/cx-chain$(EXE) .

test: ## Run the Go tests
	go test -count=1 ./...

vet: ## go vet
	go vet ./...

lint: ## golangci-lint with .golangci.yml
	go run github.com/golangci/golangci-lint/v2/cmd/golangci-lint@$(GOLANGCI_LINT_VERSION) run -c .golangci.yml ./...

test-386: build ## Check that a GOARCH=386 cx-chain publishes the examples with the step counts and hashes of the native one (check-chain-386.sh). linux/amd64 only
	@case "$$(go env GOHOSTOS)/$$(go env GOHOSTARCH)" in linux/amd64) ;; *) echo "test-386: skipped on $$(go env GOHOSTOS)/$$(go env GOHOSTARCH)"; exit 0;; esac; \
	set -e; \
	GOARCH=386 go build -o ./bin/cx-chain-386 .; \
	./check-chain-386.sh ./bin/cx-chain ./bin/cx-chain-386

test-wasm: build ## Replay the logs of the native cx-chain with cx-chain.wasm under Node (check-chain-wasm.sh)
	GOOS=js GOARCH=wasm go build -o ./bin/cx-chain.wasm .
	./check-chain-wasm.sh ./bin/cx-chain ./bin/cx-chain.wasm

check: vet test test-386 test-wasm ## vet, the tests and the 386 and wasm checks

help:
	@grep -E '^[a-zA-Z0-9_-]+:.*?## .*$$' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "%-10s %s\n", $$1, $$2}'
