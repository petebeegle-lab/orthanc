# Commands for working on orthanc. `make help` lists them.

VERSION        ?= dev
KO_DOCKER_REPO ?= ghcr.io/petebeegle-lab
export VERSION KO_DOCKER_REPO

LDFLAGS := -s -w -X github.com/petebeegle-lab/orthanc/internal/version.Version=$(VERSION)

.DEFAULT_GOAL := help
.PHONY: help test lint build image

help: ## List the targets
	@awk 'BEGIN {FS = ":.*## "} /^[a-z-]+:.*## / {printf "  %-8s %s\n", $$1, $$2}' $(MAKEFILE_LIST)

test: ## Run the tests with the race detector
	go test -race ./...

lint: ## Run golangci-lint (config in .golangci.yml)
	golangci-lint run

build: ## Build bin/orthanc
	go build -ldflags "$(LDFLAGS)" -o bin/orthanc ./cmd/orthanc

image: ## Build the controller image with ko, without pushing
	ko build --bare=false --base-import-paths --push=false ./cmd/orthanc
