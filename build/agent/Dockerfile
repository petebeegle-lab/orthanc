# The agent image: Claude Code, git, and the orthanc-agent steps (prepare,
# setup, claude, finish). It also carries what orthanc's own `make check` needs,
# because the first repository orthanc works on is orthanc itself: Go, gcc and
# libc6-dev (for `go test -race`), golangci-lint and helm. ko and python3 come
# along too. Other repositories can use their own image, built FROM this one.
# It also carries orthanc's dependencies already compiled: see the warm stage.

FROM golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS tools
# Only the pinned base and versions feed this stage, so source changes never
# rebuild it. To bump a tool, change its version: the checksums come from the
# same release, and an archive that doesn't match them fails the build.
# renovate: datasource=github-releases depName=golangci/golangci-lint
ARG GOLANGCI_LINT_VERSION=2.16.0
# renovate: datasource=github-releases depName=ko-build/ko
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

FROM golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS helm
# Like tools, this stage has no source inputs. The checksums are pinned here, so
# a version bump changes them too.
ARG TARGETARCH
# renovate: datasource=github-releases depName=helm/helm
ARG HELM_VERSION=v4.3.3
ARG HELM_SHA256_amd64=6cdf79e68da335e67f615c89c9ff090ff4733dbfef5ee8fd5f93ffbdd7460656
ARG HELM_SHA256_arm64=4df87b2eb63600185b960efb3eb16524e4cc50a0165555943639fae4ca462637
RUN set -eu; \
    case "$TARGETARCH" in \
      amd64) sum="$HELM_SHA256_amd64" ;; \
      arm64) sum="$HELM_SHA256_arm64" ;; \
      *) echo "no helm checksum is pinned for '$TARGETARCH'" >&2; exit 1 ;; \
    esac; \
    mkdir -p /out /tmp/helm; \
    cd /tmp/helm; \
    curl -fsSL --retry 3 -o helm.tar.gz "https://get.helm.sh/helm-${HELM_VERSION}-linux-${TARGETARCH}.tar.gz"; \
    echo "$sum  helm.tar.gz" | sha256sum --check -; \
    tar -xzf helm.tar.gz -C /out --strip-components=1 "linux-${TARGETARCH}/helm"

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

FROM node:26-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS base
# renovate: datasource=npm depName=@anthropic-ai/claude-code
ARG CLAUDE_CODE_VERSION=2.1.353
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl gcc git jq libc6-dev make python3 \
 && rm -rf /var/lib/apt/lists/* \
 && npm install --global "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
 && npm cache clean --force
COPY --from=build /usr/local/go /usr/local/go
COPY --from=tools /out/ /usr/local/bin/
COPY --from=helm /out/ /usr/local/bin/
# Fails the build if any of these can't run here, and logs the versions.
RUN golangci-lint version && ko version && helm version
ENV PATH=/usr/local/go/bin:$PATH \
    DISABLE_AUTOUPDATER=1

# Compiles orthanc's dependencies, so that runs don't. Go reuses a compiled
# package only if the toolchain, gcc and the module's path are the same, so this
# builds on the agent's own base, with the agent's home and clone path. The race
# detector's builds share almost nothing with plain ones, hence both. No test
# matches ^$, so the tests are compiled but not run.
FROM base AS warm
ENV HOME=/home/agent
WORKDIR /workspace/repo
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN go test -race -run '^$' ./... && go test -run '^$' ./...

FROM base
COPY --from=build /out/ /usr/local/bin/
# setup.sh copies this into the run's home. It can't be baked there: the Job
# mounts an empty volume over /home/agent.
COPY --from=warm /home/agent/.cache/go-build /usr/local/share/orthanc/go-build
COPY build/agent/setup.sh /usr/local/lib/orthanc/setup.sh
LABEL org.opencontainers.image.source=https://github.com/petebeegle-lab/orthanc
# uid 1000 is the image's "node" user; the Job runs as it.
USER 1000:1000
WORKDIR /workspace
ENTRYPOINT ["/usr/local/bin/orthanc-agent"]
