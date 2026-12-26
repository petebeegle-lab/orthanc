# Commands for working on orthanc. `make help` lists them.

VERSION        ?= dev
KO_DOCKER_REPO ?= ghcr.io/petebeegle-lab
export VERSION KO_DOCKER_REPO

LDFLAGS := -s -w -X github.com/petebeegle-lab/orthanc/internal/version.Version=$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help test lint build image agent-image agent-image-check chart check check-scripts docs docs-build

help: ## List the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-17s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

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

# The agent pod has no Docker, so a person runs this. It runs the image as the
# Job does: uid 1000, a read-only root filesystem, and writable /tmp and home.
# Docker mounts a --tmpfs noexec by default, and Go runs test binaries from /tmp.
agent-image-check: agent-image ## Run the tests and chart checks inside the agent image, with docker
	docker run --rm --read-only --user 1000:1000 \
	  --tmpfs /tmp:exec --tmpfs /home/agent:exec -e HOME=/home/agent \
	  -v "$(CURDIR)":/workspace -w /workspace --entrypoint make \
	  $(KO_DOCKER_REPO)/orthanc-agent:$(VERSION) test chart

chart: ## Lint and render the Helm chart with the CI values
	helm lint charts/orthanc --values charts/orthanc/ci/test-values.yaml
	helm template orthanc charts/orthanc --namespace orthanc --values charts/orthanc/ci/test-values.yaml > /dev/null

# CI runs these in parallel jobs, gated by its check job; a test in
# internal/docscheck fails if CI gains one that is missing here. The image
# builds stay out: agent-image needs Docker, and image pulls its base from a
# registry.
check: test chart lint ## Run what CI's jobs run, minus the image builds
	@if curl -fsS -m 5 -o /dev/null https://registry.npmjs.org/; then \
	  $(MAKE) docs-build; \
	else \
	  echo "make check: SKIPPED docs-build: the npm registry is unreachable from here. CI builds the docs."; \
	fi

check-scripts: ## Syntax-check the agent image's shell scripts (and shellcheck them if present)
	bash -n build/agent/setup.sh
	@if command -v shellcheck >/dev/null; then shellcheck build/agent/setup.sh; fi

docs: ## Start the documentation site on http://localhost:3000
	cd website && npm ci && npm run start

docs-build: ## Build the documentation site; broken links fail
	cd website && npm ci && npm run build
