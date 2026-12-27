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

The controller serves Prometheus metrics on `:9090/metrics` (`--metrics-addr`,
Helm value `metrics.port`). They are counted in memory and start again at zero
when the controller restarts.

| Metric | Type | Labels |
|---|---|---|
| `orthanc_runs_total` | counter | `lane`, `outcome` |
| `orthanc_run_duration_seconds` | histogram | `lane`, `outcome` |
| `orthanc_run_queue_seconds` | histogram | `lane` |
| `orthanc_run_tokens_total` | counter | `lane`, `model`, `kind` |
| `orthanc_run_cost_usd_total` | counter | `lane`, `model` |

`outcome` is `plan`, `tickets`, `refinement`, `summary`, `question`, `no_changes`, `failed`,
`timed_out`, `usage_limit` or `cancelled`. `kind` is `input`, `output`,
`cache_read` or `cache_creation`. The cost is Claude Code's estimate at API
prices, not money spent on a subscription.

The chart's pod annotations (`prometheus.io/scrape`, `port`, `path`) make the
controller discoverable. Set `metrics.podMonitor.enabled` for a `PodMonitor`,
and `metrics.scrapeFrom` to the endpoints allowed past the default-deny
network policy.

`orthanc_repo_config_valid{repo}` is a gauge: 1 when the repo's settings file is
valid or absent, 0 when it is invalid and new runs wait.

`orthanc_run_start_timestamp_seconds{repo,issue,lane,job_name}` and
`orthanc_run_deadline_timestamp_seconds`, with the same labels, are gauges with
one series for each run that hasn't finished. The Grafana dashboard for watching
runs, [docs/dashboard.md](docs/dashboard.md), reads them.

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
