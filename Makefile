# Commands for working on orthanc. `make help` lists them.

VERSION        ?= dev
KO_DOCKER_REPO ?= ghcr.io/petebeegle-lab
export VERSION KO_DOCKER_REPO

LDFLAGS := -s -w -X github.com/petebeegle-lab/orthanc/internal/version.Version=$(VERSION)

# Everything the documentation site is built from. If the site starts to read
# another path, add it here, or `make check` will skip builds it should run.
SITE := docs website

# The dashboard's queries are tested with the oldest Loki that docs/dashboard.md
# promises, which only a person raises, and with the newest.
LOGCLI_MIN_VERSION := v3.5.3
# renovate: datasource=github-releases depName=grafana/loki
LOGCLI_VERSION := v3.7.11
LOGCLIS := bin/logcli-$(LOGCLI_MIN_VERSION) bin/logcli-$(LOGCLI_VERSION)

.DEFAULT_GOAL := help
.PHONY: help test lint build image agent-image agent-image-check chart dashboard check check-scripts docs docs-build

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

# Runs the agent image as the Job does: uid 1000, a read-only root filesystem,
# and writable /tmp and home. Docker mounts a --tmpfs noexec by default, and Go
# runs test binaries from /tmp.
AGENT_RUN = docker run --rm --read-only --user 1000:1000 \
  --tmpfs /tmp:exec --tmpfs /home/agent:exec -e HOME=/home/agent \
  -v "$(CURDIR)":/workspace/repo -w /workspace/repo

# The second command fails if a run would still compile the dependencies. It is
# here, not in a target of its own, so that CI's agent-image job runs it.
agent-image: ## Build the agent image with docker, without pushing, and check its Go build cache
	docker build --file build/agent/Dockerfile --build-arg VERSION=$(VERSION) \
	  --tag $(KO_DOCKER_REPO)/orthanc-agent:$(VERSION) .
	$(AGENT_RUN) --entrypoint bash \
	  $(KO_DOCKER_REPO)/orthanc-agent:$(VERSION) build/agent/check-cache.sh

# The agent pod has no Docker, so a person runs this.
agent-image-check: agent-image ## Run the tests and chart checks inside the agent image, with docker
	$(AGENT_RUN) --entrypoint make \
	  $(KO_DOCKER_REPO)/orthanc-agent:$(VERSION) test chart

chart: ## Lint and render the Helm chart with the CI values
	helm lint charts/orthanc --values charts/orthanc/ci/test-values.yaml
	helm template orthanc charts/orthanc --namespace orthanc --values charts/orthanc/ci/test-values.yaml > /dev/null

dashboard: $(LOGCLIS) ## Run the Grafana dashboard's Loki queries over sample events, with logcli
	LOGCLI="$(CURDIR)/bin/logcli-$(LOGCLI_MIN_VERSION):$(CURDIR)/bin/logcli-$(LOGCLI_VERSION)" go test -count=1 ./internal/dashboard

# The checksums come from the same release, as in build/agent/Dockerfile.
# python3 unpacks the zip because the agent image has no unzip.
bin/logcli-%:
	@set -eu; tmp=$$(mktemp -d); trap 'rm -rf "$$tmp"' EXIT; \
	name="logcli-$$(go env GOOS)-$$(go env GOARCH)"; \
	base="https://github.com/grafana/loki/releases/download/$*"; \
	echo "downloading $$name $*"; \
	curl -fsSL --retry 3 -o "$$tmp/$$name.zip" "$$base/$$name.zip" -o "$$tmp/SHA256SUMS" "$$base/SHA256SUMS"; \
	(cd "$$tmp" && grep "  $$name.zip$$" SHA256SUMS | sha256sum --check -); \
	python3 -I -m zipfile -e "$$tmp/$$name.zip" "$$tmp/out"; \
	chmod +x "$$tmp/out/$$name"; mkdir -p bin; mv "$$tmp/out/$$name" "$@"

# CI runs these in parallel jobs, gated by its check job; a test in
# internal/docscheck fails if CI gains one that is missing here. The image
# builds stay out: agent-image needs Docker, and image pulls its base from a
# registry.
#
# The docs build is slow, so it is skipped when nothing in SITE has changed since
# the branch left origin/main, counting changes that aren't committed. If any git
# command fails, we can't tell, so it builds.
#
# The dashboard's tests need logcli from GitHub, until it is in bin/.
check: test chart lint ## Run what CI's jobs run, minus the image builds
	@if { [ -e bin/logcli-$(LOGCLI_MIN_VERSION) ] && [ -e bin/logcli-$(LOGCLI_VERSION) ]; } || \
	    curl -fsS -m 5 -o /dev/null https://github.com/; then \
	  $(MAKE) dashboard; \
	else \
	  echo "make check: SKIPPED dashboard: GitHub is unreachable from here, and logcli isn't in bin/."; \
	fi
	@if base=$$(git merge-base HEAD origin/main 2>/dev/null) && \
	    git diff --quiet "$$base" -- $(SITE) && \
	    new=$$(git ls-files --others --exclude-standard -- $(SITE)) && [ -z "$$new" ]; then \
	  echo "make check: SKIPPED docs-build: nothing in docs/ or website/ changed since this branch left origin/main. CI builds the docs."; \
	elif curl -fsS -m 5 -o /dev/null https://registry.npmjs.org/; then \
	  $(MAKE) docs-build; \
	else \
	  echo "make check: SKIPPED docs-build: the npm registry is unreachable from here. CI builds the docs."; \
	fi

check-scripts: ## Syntax-check the agent image's shell scripts (and shellcheck them if present)
	@for script in build/agent/*.sh; do \
	  echo "bash -n $$script"; bash -n "$$script" || exit 1; \
	  if command -v shellcheck >/dev/null; then shellcheck "$$script" || exit 1; fi; \
	done

docs: ## Start the documentation site on http://localhost:3000
	cd website && npm ci && npm run start

docs-build: ## Build the documentation site; broken links fail
	cd website && npm ci && npm run build
