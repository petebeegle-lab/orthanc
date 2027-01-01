---
id: metrics
title: Metrics
sidebar_position: 8
---

The controller serves Prometheus metrics on `:9090/metrics` (`--metrics-addr`,
Helm value `metrics.port`). They are counted in memory and start again at zero
when the controller restarts. Prometheus's `rate` and `increase` allow for that.

The chart's pod annotations (`prometheus.io/scrape`, `port`, `path`) make the
controller discoverable. Set `metrics.podMonitor.enabled` for a `PodMonitor`,
and `metrics.scrapeFrom` to the endpoints allowed past the default-deny network
policy.

Every cost here is Claude Code's estimate at API prices. On a subscription it
shows how fast runs use up the limit, not money spent.

## Runs

A run is counted once its result is handled and its Job marked as handled, or, if
it was cancelled, once its Job is deleted. A handled Job then stays for up to five
minutes, which changes none of these metrics.

| Metric | Type | Labels |
|---|---|---|
| `orthanc_runs_total` | counter | `lane`, `tier`, `outcome` |
| `orthanc_run_duration_seconds` | histogram | `lane`, `tier`, `outcome` |
| `orthanc_run_queue_seconds` | histogram | `lane` |
| `orthanc_run_tokens_total` | counter | `lane`, `tier`, `model`, `kind` |
| `orthanc_run_cost_usd_total` | counter | `lane`, `tier`, `model` |
| `orthanc_run_start_timestamp_seconds` | gauge | `repo`, `issue`, `lane`, `job_name` |
| `orthanc_run_deadline_timestamp_seconds` | gauge | `repo`, `issue`, `lane`, `job_name` |

- `tier` is the [build tier](lanes.md#the-build-tier) the run ran at, so a retry has a
  higher one than its plan chose. Only `Building` has it: for other lanes it is empty,
  which Prometheus treats as no label.
- `outcome` is `plan`, `tickets`, `refinement`, `summary`, `question`,
  `no_changes`, `failed`, `timed_out`, `usage_limit` or `cancelled`.
  The chart's package holds the same list as `outcomes.json`. If a dashboard of yours
  sorts outcomes into groups, check it against the file when you upgrade.
- `kind` is `input`, `output`, `cache_read` or `cache_creation`.
- The two gauges have one series for each run that hasn't finished. The
  [live dashboard](dashboard.md) reads them.

## Cards

One card can take several runs: plans, builds, a retry, rebuilds after review.
These metrics add them up. A card is counted when its issue closes, at the same
time as orthanc [comments with its total](lanes.md#what-a-card-cost).

| Metric | Type | Labels |
|---|---|---|
| `orthanc_cards_total` | counter | `result`, `model`, `tier`, `usage` |
| `orthanc_card_runs_total` | counter | `result`, `model`, `tier`, `usage`, `phase` |
| `orthanc_card_run_seconds_total` | counter | `result`, `model`, `tier`, `usage`, `phase` |
| `orthanc_card_cost_usd_total` | counter | `result`, `model`, `tier`, `usage`, `phase` |
| `orthanc_card_tokens_total` | counter | `result`, `model`, `tier`, `usage`, `phase`, `kind` |

- `result` is `merged` if a pull request from one of the card's branches was
  merged, else `closed`.
- `model` is the model that built the card, counting every run in `Building`,
  failed ones too. It is `mixed` if there were several, `none` if the card was
  never built, and `unknown` if one of them can't be told. The card's plans may
  have used another model, and their cost is included.
- `tier` is the build tier the plan chose, not the one that finished the card. A `small`
  build that fails and is retried at `normal` counts as `small`, though its `model` may be
  `mixed`. The tier is `mixed` if it changed between builds, by an edit or a new plan,
  `none` if the card was never built, and `unknown` if one of its builds didn't record a
  tier.
- `usage` is `complete`, or `partial` if what any of the card's runs used is
  unknown. The unknown part isn't in the cost and tokens.
- `phase` is one of these:
  - `refining`, `planning` or `building`: a run in that lane that is none of the
    ones below.
  - `retry`: the run orthanc started by itself after a failure, in any lane.
  - `rebuild`: a run in `Building` after an earlier one had pushed commits.
  - A run that starts again after the Claude usage limit has the phase of the run
    that was held.

Retros aren't part of a card's total. They are in the run metrics, with the lane
`retro`.

### Compare the tiers

The average cost of a merged card, by the build tier its plan chose, with
its failed builds and retries:

```promql
sum by (tier) (increase(orthanc_card_cost_usd_total{result="merged", usage="complete"}[30d]))
/
(sum by (tier) (increase(orthanc_cards_total{result="merged", usage="complete"}[30d])) > 0)
```

To compare the models that built, use `model` in place of `tier`, or `tier, model` for
both. After you change what a tier runs on, use both.

How many retries each merged card needed, by tier, which counts those of plans too:

```promql
sum by (tier) (increase(orthanc_card_runs_total{result="merged", phase="retry"}[30d]))
/
(sum by (tier) (increase(orthanc_cards_total{result="merged"}[30d])) > 0)
```

Read it with care:

- **It doesn't prove that a tier or a model is better.** Cards differ in size, and a few
  big ones move the average. A `small` card is meant to cost less than a `hard` one.
- **A cancelled run's usage is always unknown,** because Claude reports it only at
  the end. The card is then `partial`, and the query leaves it out. That favours a
  tier or model whose runs are cancelled less often. A run that crashed without
  reporting its usage does the same, so a tier that fails often can look cheap here:
  check its retries too. To see how many cards are left out,
  compare `orthanc_cards_total` by `usage`.
- **A card can be missing here and still have its comment,** if the controller
  stopped between the two, or restarted and counted the card before Prometheus's
  next scrape.
- **A card that closed without a merge, was reopened and then merged** is counted
  under both results. The second count holds all of its runs.
- **An issue that was split** counts as `closed` when you close it. What its
  planning cost isn't shared among its tickets.
- **A pull request from a branch that orthanc didn't name** isn't seen, so its card
  counts as `closed`.

No label holds an issue number. For one card's exact figures, read its comment or
the controller's `card finished` log line. That line has the repository, issue,
result, model, tier, runs, runs with unknown usage, seconds, cost and tokens. If a card
is reopened and closed again after more runs, there is a second line, which
replaces the first.

## Settings

| Metric | Type | Labels |
|---|---|---|
| `orthanc_repo_config_valid` | gauge | `repo` |

It is 1 when the repository's settings file, `.github/orthanc.yaml`, is valid or
absent, and 0 when it is invalid and new runs wait.
