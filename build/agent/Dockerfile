# The agent image: Claude Code, git, and the orthanc-agent steps (prepare,
# setup, claude, finish). It also carries Go, golangci-lint and ko, because the
# first repository orthanc works on is orthanc itself; per-repo images come with
# .github/orthanc.yaml (#12).

FROM golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS tools
# Only the pinned base and versions feed this stage, so source changes never
# rebuild it. To bump a tool, change its version: the checksums come from the
# same release, and an archive that doesn't match them fails the build.
ARG GOLANGCI_LINT_VERSION=2.16.0
ARG KO_VERSION=0.19.2
RUN set -eu; \
    mkdir -p /out /tmp/golangci-lint /tmp/ko; \
    cd /tmp/golangci-lint; \
    base="https://github.com/golangci/golangci-lint/releases/download/v${GOLANGCI_LINT_VERSION}"; \
    name="golangci-lint-${GOLANGCI_LINT_VERSION}-linux-amd64"; \
    sums="golangci-lint-${GOLANGCI_LINT_VERSION}-checksums.txt"; \
    curl -fsSL --retry 3 -O "$base/$name.tar.gz" -O "$base/$sums"; \
    sha256sum --check --ignore-missing "$sums"; \
    tar -xzf "$name.tar.gz" -C /out --strip-components=1 "$name/golangci-lint"; \
    cd /tmp/ko; \
    base="https://github.com/ko-build/ko/releases/download/v${KO_VERSION}"; \
    name="ko_${KO_VERSION}_Linux_x86_64"; \
    curl -fsSL --retry 3 -O "$base/$name.tar.gz" -O "$base/checksums.txt"; \
    sha256sum --check --ignore-missing checksums.txt; \
    tar -xzf "$name.tar.gz" -C /out ko

FROM golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    go mod download
COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    CGO_ENABLED=0 go build -trimpath \
      -ldflags "-s -w -X github.com/petebeegle-lab/orthanc/internal/version.Version=${VERSION}" \
      -o /out/orthanc-agent ./cmd/orthanc-agent

FROM node:26-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e
ARG CLAUDE_CODE_VERSION=2.1.353
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git jq make \
 && rm -rf /var/lib/apt/lists/* \
 && npm install --global "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
 && npm cache clean --force
COPY --from=build /usr/local/go /usr/local/go
COPY --from=tools /out/ /usr/local/bin/
# Fails the build if either binary can't run here, and logs the versions.
RUN golangci-lint version && ko version
COPY --from=build /out/ /usr/local/bin/
COPY build/agent/setup.sh /usr/local/lib/orthanc/setup.sh
ENV PATH=/usr/local/go/bin:$PATH \
    DISABLE_AUTOUPDATER=1
LABEL org.opencontainers.image.source=https://github.com/petebeegle-lab/orthanc
# uid 1000 is the image's "node" user; the Job runs as it.
USER 1000:1000
WORKDIR /workspace
ENTRYPOINT ["/usr/local/bin/orthanc-agent"]
