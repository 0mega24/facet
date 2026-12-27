# facet Makefile. `make` or `make help` lists the targets.

SHELL := bash
.SHELLFLAGS := -euo pipefail -c
.DELETE_ON_ERROR:
.DEFAULT_GOAL := help
.SUFFIXES:
MAKEFLAGS += --warn-undefined-variables --no-builtin-rules --no-print-directory

# Every build and test runs at low CPU and IO priority, so the desktop stays usable while
# worktrees build. LOWPRIO=0 turns it off (benchmarks).
LOWPRIO ?= 1
ifeq ($(LOWPRIO)$(filter live,$(MAKECMDGOALS)),1)
$(shell renice -n 19 -p $$PPID >/dev/null 2>&1; ionice -c 3 -p $$PPID >/dev/null 2>&1)
endif
# Use the dev shell when not in it already.
IN_NIX_SHELL ?=
ifeq ($(IN_NIX_SHELL),)
DEV ?= nix develop -c
else
DEV ?=
endif

ARGS ?=
RUN ?=
export CGO_ENABLED ?= 0
NIX_FILES = git ls-files -z '*.nix'

# `make <verb> <noun>`, for example `make check full`: a verb runs the target <verb>/<noun>.
NOUNS = format full nix go actions race deck
NOUN := $(firstword $(filter $(NOUNS),$(MAKECMDGOALS)))
.PHONY: $(NOUNS)
$(NOUNS): ; @:
%/: ; @echo "usage: make $* <noun>; make help lists them"; exit 2

.PHONY: help
help: ## Show this help
	@awk 'BEGIN {FS = ":.*?## "; printf "Usage: make <verb> [<noun>] [VAR=value]\n"} \
	  /^##@/ {printf "\n\033[1m%s\033[0m\n", substr($$0, 5)} \
	  /^[a-z0-9\/]+:.*?## / {sub("/", " ", $$1); printf "  \033[36m%-14s\033[0m %s\n", $$1, $$2}' $(MAKEFILE_LIST)

##@ Build
.PHONY: build run live clean
build: ## Build bin/facet and bin/fakedeck
	$(DEV) go build -trimpath -o bin/ ./cmd/...

run: ## Run facet with ARGS, for example ARGS=sim
	$(DEV) go run ./cmd/facet $(ARGS)

live: ## Run this checkout on your real deck in place of the service, until Ctrl+C
	$(DEV) go build -trimpath -o bin/ ./cmd/facet
	trap 'systemctl --user start facet' EXIT; systemctl --user stop facet; bin/facet $(ARGS)

clean: ## Remove build output
	rm -rf bin result result-*

##@ Quality
.PHONY: fmt check/format typos tidy lint lint/go lint/nix lint/actions fix
fmt: ## Format Go and Nix files
	$(DEV) golangci-lint fmt
	$(NIX_FILES) | xargs -0r $(DEV) nixfmt

check/format: ## Fail if a Go or Nix file needs formatting
	$(DEV) golangci-lint fmt --diff
	$(NIX_FILES) | xargs -0r $(DEV) nixfmt --check

typos: ## Spelling
	$(DEV) typos

tidy: ## Fail if go.mod is not tidy
	$(DEV) go mod tidy -diff

ifeq ($(NOUN),)
lint: lint/go lint/nix lint/actions ## All linters
else
lint: lint/$(NOUN)
endif

lint/go: ## golangci-lint
	$(DEV) golangci-lint run ./...

lint/nix: ## statix (anti-patterns) and deadnix (unused code)
	$(DEV) statix check .
	$(DEV) deadnix --fail .

lint/actions: ## actionlint and zizmor on the workflows
	$(DEV) actionlint
	$(DEV) zizmor --offline --quiet .github/workflows

fix: ## Apply every automatic fix
	$(DEV) golangci-lint run --fix ./...
	$(MAKE) fmt
	$(DEV) typos --write-changes
	$(DEV) go mod tidy
	@echo "Review the changes with 'git diff'."

##@ Tests
.PHONY: test test/race test/deck
ifeq ($(NOUN),)
test: ## Fast tests on a fake deck in the process; RUN=<regex>
	$(DEV) go test $(if $(RUN),-run '$(RUN)') ./...
else
test: test/$(NOUN)
endif

test/race: ## The same with the race detector
	CGO_ENABLED=1 $(DEV) go test -race ./...

test/deck: ## The package in a VM, on a fake deck that the kernel shows as USB; needs KVM
	nix build -L .#checks.x86_64-linux.deck

##@ Aggregate
.PHONY: quick check check/full audit
quick: ## Checks without a build: format, spelling, tidy modules
	$(MAKE) -j3 --output-sync=target check/format typos tidy

ifeq ($(filter format full,$(NOUN)),)
check: quick ## The merge gate
	$(MAKE) -j3 --output-sync=target lint test build
else
check: check/$(NOUN)
endif

check/full: ## check, and every slow test
	$(MAKE) check NOUN=
	$(MAKE) test/race
	$(MAKE) test/deck

audit: ## Known faults in the dependencies
	$(DEV) govulncheck ./...
