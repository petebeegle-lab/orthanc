# The agent image: Claude Code, git, and the orthanc-agent steps (prepare,
# setup, claude, finish). It also carries Go, golangci-lint and ko, because the
# first repository orthanc works on is orthanc itself; per-repo images come with
# .github/orthanc.yaml (#12).

FROM golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50 AS tools
# Only the pinned base and versions feed this stage, so source changes never
# rebuild the tools. Bump a version here and the layer rebuilds.
RUN --mount=type=cache,target=/root/.cache/go-build \
    --mount=type=cache,target=/go/pkg/mod \
    GOBIN=/out go install github.com/golangci/golangci-lint/v2/cmd/golangci-lint@v2.16.0 \
 && GOBIN=/out go install github.com/google/ko@v0.19.2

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
# mattpocock/skills, pinned: the skills enter the agent's context, so a bump is a
# reviewed change. Raise both together: the checksum is of the codeload tarball.
ARG POCOCK_SKILLS_REF=688f28b1fffc493a91d0d92f4a41ec1a8a853194
ARG POCOCK_SKILLS_SHA256=2b40de07b0385c6eca079239d360d7787b3f6fb47a0e4cdfc53631b2065dbc4a
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates curl git jq make \
 && rm -rf /var/lib/apt/lists/* \
 && npm install --global "@anthropic-ai/claude-code@${CLAUDE_CODE_VERSION}" \
 && npm cache clean --force
COPY --from=build /usr/local/go /usr/local/go
COPY --from=tools /out/ /usr/local/bin/
COPY --from=build /out/ /usr/local/bin/
COPY build/agent/setup.sh /usr/local/lib/orthanc/setup.sh
ENV POCOCK_SKILLS_REF=${POCOCK_SKILLS_REF} \
    POCOCK_SKILLS_SHA256=${POCOCK_SKILLS_SHA256} \
    PATH=/usr/local/go/bin:$PATH \
    DISABLE_AUTOUPDATER=1
LABEL org.opencontainers.image.source=https://github.com/petebeegle-lab/orthanc
# uid 1000 is the image's "node" user; the Job runs as it.
USER 1000:1000
WORKDIR /workspace
ENTRYPOINT ["/usr/local/bin/orthanc-agent"]
