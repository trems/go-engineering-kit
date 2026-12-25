# go-engineering-kit — development entry points.
#
# The kit is a collection of Go modules and tooling; there is no root go.mod.
# Each target builds/tests in its own directory.

GO ?= go
ARCHCHECK_BIN ?= bin/archcheck
KIT_ENGINE_BIN ?= bin/kit-engine
PROFILES := minimal standard strict
FIXTURES := small-cli layered-service brownfield-legacy nonstandard-layout

.PHONY: help build-archcheck test-archcheck build-kit-engine test-kit-engine \
	verify-profiles dogfood test-examples test-fixtures test-brownfield test-negative \
	test-gate-integrity test-s38 test-makefile-ci verify-all clean

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-20s %s\n", $$1, $$2}'

build-archcheck: ## Build the archcheck binary into bin/
	cd archcheck && $(GO) build -o ../$(ARCHCHECK_BIN) ./cmd/archcheck

test-archcheck: ## Run archcheck module tests
	cd archcheck && $(GO) vet ./... && $(GO) test ./...

build-kit-engine: ## Build the kit-engine Go core into bin/ (requires kit/)
	cd kit && $(GO) build -o ../$(KIT_ENGINE_BIN) ./cmd/kit-engine

test-kit-engine: ## Run kit-engine module tests (vet + race)
	cd kit && $(GO) vet ./... && $(GO) test -race -count=1 ./...

verify-profiles: ## Verify all golangci-lint profile configs
	@for p in $(PROFILES); do \
		echo "== profile $$p"; \
		golangci-lint config verify -c profiles/$$p/.golangci.yml || exit 1; \
	done

dogfood: ## Run the kit's strict profile against archcheck/ and kit/
	cd archcheck && golangci-lint run -c ../profiles/strict/.golangci.yml ./...
	cd kit && golangci-lint run -c ../profiles/strict/.golangci.yml ./...

test-examples: ## Test examples module (race) + compile antipatterns
	cd examples && $(GO) vet ./...
	cd examples && $(GO) test -race ./...
	cd examples && $(GO) build -tags antipattern ./...

test-fixtures: ## Test all fixtures (race)
	@for f in $(FIXTURES); do \
		echo "== fixture $$f"; \
		(cd fixtures/$$f && $(GO) vet ./... && $(GO) test -race ./...) || exit 1; \
	done

test-brownfield: ## Run brownfield incremental-enforcement suite
	sh tests/test_brownfield.sh

test-negative: ## Run negative-safety suite (violations must be caught)
	sh tests/test_negative_safety.sh

test-gate-integrity: ## Run gate-integrity suite
	sh tests/test_gate_integrity.sh

test-s38: ## Run S38 semantic contract suite
	sh tests/test_s38_semantic.sh

test-makefile-ci: ## Run Makefile.kit fallback, CI YAML, and verify_all skip tests
	sh tests/test_makefile_and_ci.sh

verify-all: ## Run every suite with timing summary
	sh tests/verify_all.sh

clean: ## Remove build artifacts
	rm -rf bin
