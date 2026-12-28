# orthanc

orthanc runs Claude Code agents from a GitHub Projects board. Each issue's
card sits in a lane. Agents work the issues in their lanes, and a human reviews
the issues in theirs: the plan, the pull request, and any questions the agents
ask.

It runs as a Go controller on Kubernetes. Each agent run is its own Job. The
build produces two container images (`orthanc` and `orthanc-agent`) and a Helm
chart, all published to GHCR.

Documentation is in `docs/` and builds as a Docusaurus site: run `make docs`
to view it.

Status: being designed and built. See the issues.

## Metrics and logs

The controller serves Prometheus metrics on `:9090/metrics`, about runs and about
what each finished card cost. [docs/metrics.md](docs/metrics.md) lists them. The
Grafana dashboard for watching runs is in [docs/dashboard.md](docs/dashboard.md).

Per-repo settings are in `.github/orthanc.yaml`; see [docs/config.md](docs/config.md).

When a run starts, orthanc comments with a link to follow its logs, from the
Helm value `liveURL`. Pull request bodies and the comments written once a run
has stopped link to its logs with `logsURL`. Without the value, each names the
Job and namespace instead.

## Setup step

Each run's Job runs `setup` between cloning and Claude. It runs
`/usr/local/lib/orthanc/setup.sh` from the agent image with no tokens. When the
repo has a `go.mod`, it copies the image's compiled Go dependencies into Go's
build cache, then runs `go mod download`. A repo's own image built
`FROM orthanc-agent` overrides the script by replacing that file. To keep the
script and [supply a build cache](docs/config.md#a-go-build-cache-for-your-repo),
replace the cache instead.
