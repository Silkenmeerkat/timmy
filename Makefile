# Timmy developer tasks. Tools are pinned in tools/go.mod and run with `go tool`.
GO       ?= go
TOOL     := $(GO) tool -modfile=tools/go.mod
MODULE   := github.com/Silkenmeerkat/timmy
COVERDIR := $(CURDIR)/coverage
VERSION  ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT   ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
PKG      ?= .
RUN      ?= .

.PHONY: help test test-integration cover mutate lint vuln build ci clean demo

help: ## list targets
	@grep -E '^[a-z-]+:.*## ' $(MAKEFILE_LIST) | awk -F':.*## ' '{printf "  %-18s %s\n", $$1, $$2}'

test: ## unit tests (offline, race detector)
	$(GO) test -race -count=1 ./...

test-integration: ## integration tests against the real binary (Docker for some); RUN=regex
	$(GO) test -count=1 -tags integration -run '$(RUN)' ./test/integration/...

demo: ## offline feature demo: a real `timmy scan` of a Terraform plan; prints the HTML report path
	./demo/run.sh

cover: ## merged unit+integration coverage, gated at 100%
	rm -rf $(COVERDIR) && mkdir -p $(COVERDIR)/unit $(COVERDIR)/integration
	$(GO) test -count=1 -covermode=atomic -coverpkg=./... ./... -args -test.gocoverdir=$(COVERDIR)/unit
	TIMMY_GOCOVERDIR=$(COVERDIR)/integration $(GO) test -count=1 -tags integration -covermode=atomic -coverpkg=./... ./test/integration/... -args -test.gocoverdir=$(COVERDIR)/integration
	$(GO) tool covdata textfmt -i=$(COVERDIR)/unit,$(COVERDIR)/integration -o $(COVERDIR)/merged.out
	$(GO) tool covdata percent -i=$(COVERDIR)/unit,$(COVERDIR)/integration
	$(TOOL) go-test-coverage --config=.testcoverage.yml

# Parallel mutants; each builds the package, so keep it low on small machines (0 = one per CPU).
WORKERS ?= 2

mutate: ## mutation testing; PKG=./internal/foo (no /...), WORKERS=n; efficacy must be >= 90%
	$(TOOL) gremlins unleash --workers $(WORKERS) --timeout-coefficient 30 --threshold-efficacy 90 $(PKG)

lint: ## formatting, vet and golangci-lint
	$(GO) vet ./...
	$(GO) vet -tags integration ./test/...
	$(TOOL) golangci-lint run ./...
	$(TOOL) golangci-lint run --build-tags integration ./test/...

vuln: ## known-vulnerability scan
	$(TOOL) govulncheck ./...

build: ## static binary in bin/
	CGO_ENABLED=0 $(GO) build -trimpath \
	  -ldflags "-s -w -X $(MODULE)/internal/version.Version=$(VERSION) -X $(MODULE)/internal/version.Commit=$(COMMIT)" \
	  -o bin/timmy ./cmd/timmy

ci: lint test cover vuln build ## everything CI runs (except mutation, which runs per package)

clean:
	rm -rf bin coverage .gremlins
