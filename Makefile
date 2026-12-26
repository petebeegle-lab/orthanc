# Commands for working on orthanc. `make help` lists them.

VERSION        ?= dev
KO_DOCKER_REPO ?= ghcr.io/petebeegle-lab
export VERSION KO_DOCKER_REPO

LDFLAGS := -s -w -X github.com/petebeegle-lab/orthanc/internal/version.Version=$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help test lint build image agent-image chart check-scripts docs docs-build

help: ## List the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-12s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

test: ## Run the tests with the race detector
	go test -race ./...
	$(MAKE) check-scripts

lint: ## Run golangci-lint (config in .golangci.yml)
	golangci-lint run

build: ## Build bin/orthanc
	go build -ldflags "$(LDFLAGS)" -o bin/orthanc ./cmd/orthanc

image: ## Build the controller image with ko, without pushing
	ko build --bare=false --base-import-paths --push=false ./cmd/orthanc

agent-image: ## Build the agent image with docker, without pushing
	docker build --file build/agent/Dockerfile --build-arg VERSION=$(VERSION) \
	  --tag $(KO_DOCKER_REPO)/orthanc-agent:$(VERSION) .

chart: ## Lint and render the Helm chart with the CI values
	helm lint charts/orthanc --values charts/orthanc/ci/test-values.yaml
	helm template orthanc charts/orthanc --namespace orthanc --values charts/orthanc/ci/test-values.yaml > /dev/null

check-scripts: ## Syntax-check the agent image's shell scripts (and shellcheck them if present)
	bash -n build/agent/setup.sh
	@if command -v shellcheck >/dev/null; then shellcheck build/agent/setup.sh; fi

docs: ## Start the documentation site on http://localhost:3000
	cd website && npm ci && npm run start

docs-build: ## Build the documentation site; broken links fail
	cd website && npm ci && npm run build
