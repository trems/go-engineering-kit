# go-engineering-kit — development entry points.
#
# The root go.mod builds the `gek` CLI (kit/cmd/gek). archcheck/, examples/,
# and fixtures/* are separate modules with their own go.mod.

GO ?= go
GEK_BIN ?= bin/gek
ARCHCHECK_BIN ?= bin/archcheck
PROFILES := minimal standard strict
FIXTURES := small-cli layered-service brownfield-legacy nonstandard-layout
RELEASE_VERSION ?= 0.4.0-dev
RELEASE_OUT ?= dist
RELEASE_COMMIT ?= unknown
RELEASE_DATE ?= 1970-01-01T00:00:00Z

.PHONY: help build-gek test-gek build-archcheck test-archcheck \
	verify-profiles dogfood test-examples test-fixtures test-brownfield test-negative \
	test-gate-integrity test-s38 test-makefile-ci release-artifacts verify-all clean

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-20s %s\n", $$1, $$2}'

build-gek: ## Build the gek CLI into bin/
	$(GO) build -o $(GEK_BIN) ./kit/cmd/gek

test-gek: ## Run gek/root module tests (vet + race)
	$(GO) vet ./... && $(GO) test -race -count=1 ./...

build-archcheck: ## Build the archcheck binary into bin/
	cd archcheck && $(GO) build -o ../$(ARCHCHECK_BIN) ./cmd/archcheck

test-archcheck: ## Run archcheck module tests
	cd archcheck && $(GO) vet ./... && $(GO) test ./...

verify-profiles: ## Verify all golangci-lint profile configs
	@for p in $(PROFILES); do \
		echo "== profile $$p"; \
		golangci-lint config verify -c profiles/$$p/.golangci.yml || exit 1; \
	done

dogfood: ## Run the kit's strict profile against the root module and archcheck/
	golangci-lint run -c profiles/strict/.golangci.yml . ./kit/...
	cd archcheck && golangci-lint run -c ../profiles/strict/.golangci.yml ./...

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

test-makefile-ci: ## Run Makefile.kit, CI YAML, and verify_all skip tests
	sh tests/test_makefile_and_ci.sh

release-artifacts: ## Build reproducible release archives + SHA256SUMS into $(RELEASE_OUT)
	$(GO) run ./kit/cmd/release --version "$(RELEASE_VERSION)" --commit "$(RELEASE_COMMIT)" --date "$(RELEASE_DATE)" --out "$(RELEASE_OUT)" --verify

verify-all: ## Run every suite with timing summary
	sh tests/verify_all.sh

clean: ## Remove build artifacts
	rm -rf bin
