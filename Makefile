# go-engineering-kit — development entry points.
#
# The root go.mod builds the `gek` CLI (kit/cmd/gek), which embeds the
# archcheck analyzers (`gek archcheck`), linter profiles, and templates.
# examples/ and fixtures/* are separate modules with their own go.mod.

GO ?= go
GEK_BIN ?= bin/gek
PROFILES := minimal standard strict
FIXTURES := small-cli layered-service brownfield-legacy nonstandard-layout

.PHONY: help build-gek test-gek verify-profiles dogfood test-examples \
	test-fixtures test-brownfield test-negative test-gate-integrity \
	test-s38 test-makefile-ci verify-all benchmark clean

help: ## Show this help
	@grep -E '^[a-zA-Z_-]+:.*?## ' $(MAKEFILE_LIST) | awk 'BEGIN {FS = ":.*?## "}; {printf "  %-20s %s\n", $$1, $$2}'

build-gek: ## Build the gek CLI into bin/
	$(GO) build -o $(GEK_BIN) ./kit/cmd/gek

test-gek: ## Run root module tests including archcheck/ (vet + race)
	$(GO) vet ./... && $(GO) test -race -count=1 ./...

verify-profiles: ## Verify all golangci-lint profile configs
	@for p in $(PROFILES); do \
		echo "== profile $$p"; \
		golangci-lint config verify -c profiles/$$p/.golangci.yml || exit 1; \
	done

dogfood: ## Run the kit's strict profile against the unified root module (kit + archcheck)
	golangci-lint run -c profiles/strict/.golangci.yml ./...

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

verify-all: ## Run every suite with timing summary
	sh tests/verify_all.sh

benchmark: ## Opt-in perf benchmarks; NOT part of verify-all (requires GEK_BENCH_BIN)
	@if [ -z "$(GEK_BENCH_BIN)" ]; then \
		echo "benchmark: GEK_BENCH_BIN is empty — build the CLI first:"; \
		echo "  go build -o /tmp/gek-benchmark ./kit/cmd/gek && make benchmark GEK_BENCH_BIN=/tmp/gek-benchmark"; \
		exit 2; \
	fi
	GO="$(GO)" GEK_BENCH_BIN="$(GEK_BENCH_BIN)" $(GO) test -v ./tests/benchmarks -run '^$$' \
		-bench "$${GEK_BENCH_PATTERN:-^BenchmarkGEK/}" \
		-benchtime="$${GEK_BENCH_TIME:-1x}" -count="$${GEK_BENCH_COUNT:-5}"

clean: ## Remove build artifacts
	rm -rf bin
