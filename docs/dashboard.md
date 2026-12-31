---
id: dashboard
title: Live dashboard
sidebar_position: 7
---

orthanc ships a Grafana dashboard, `charts/orthanc/dashboards/live.json`, for
watching runs while they work. It shows:

- **Active runs**: each run's card, lane, Job, start time and the time left before
  its limit. Click a row to follow that run.
- **Outcome**: how orthanc counted the run, such as `summary` or `timed_out`.
- **Result**: the tokens, the cost at API prices and the turns that Claude
  reported, and why it stopped.
- **Live feed**: what the agent writes and each tool it calls, with the call's
  description, file, search pattern or command. The newest is first, and a
  subagent's lines are indented.

The dashboard only reads. The board on GitHub still decides everything.

## What it needs

- **Loki 3.5.3 or newer**, holding the logs of orthanc's namespace as Kubernetes
  wrote them, with the stream labels `namespace`, `pod` and `container`.
- **A log collector that starts reading a container's log within five minutes of
  the run's end.** orthanc handles a finished run at once, but keeps its Job and pod
  that long so that the last step, `finish`, can be read. A collector that is down
  for all of it misses that output. So does one that starts late on a run stopped by
  its Job's deadline, because Kubernetes removes that pod at once.
- **Prometheus**, scraping the controller. See `metrics` in
  [Helm values](helm.md#deployment). The table reads
  `orthanc_run_start_timestamp_seconds` and
  `orthanc_run_deadline_timestamp_seconds`.
- **The controller's `logLevel` at `info` or `debug`.** The outcome is an `info`
  line.

## Install it

The file is in the chart's package, but the chart doesn't install it. Get the one
that matches your release:

```sh
helm pull oci://ghcr.io/petebeegle-lab/charts/orthanc --version <version> --untar
```

Then load `orthanc/dashboards/live.json` into Grafana, with **Dashboards > New >
Import** or with however you provision dashboards. Keep its uid, `orthanc-live`:
the links below use it.

At the top of the dashboard, pick the Prometheus and Loki data sources, and set
the namespace if it isn't `orthanc`.

## Link to it from GitHub

`liveURL` is the link orthanc posts when a run starts, and `logsURL` the one it
posts once a run has ended. Set both in the Helm values, with your Grafana's
address:

```yaml
liveURL: https://grafana.example.com/d/orthanc-live/live?var-job={job}&from={from}&to=now
logsURL: https://grafana.example.com/d/orthanc-live/live?var-job={job}&from={from}&to={to}
```

If Grafana's first Loki data source isn't the right one, or the namespace isn't
`orthanc`, add `&var-loki=<uid>` or `&var-namespace=<namespace>` to both.
[Configuration](configuration.md#logsurl) explains the tokens.

## What it can miss

- **The table can be stale.** If a poll can't read the board or list the Jobs, the
  table keeps its last values, so a finished run can stay in it until a poll
  succeeds. Otherwise a run appears or leaves within one poll and one scrape.
- **A very large event**, such as writing a big file, can be over Loki's line limit
  and missing from the feed.
- **A run that timed out or was cancelled** may have an outcome and no result.
- **An outcome can be late or lost.** It is logged once the run is handled: after its
  comment is posted and its Job marked. If that takes more than a minute after the
  comment, widen the time range to see it. If the controller stops in between, the
  line is never logged.
- **The `finish` step's output can be late.** It holds the run's `ORTHANC-OUTCOME`
  line and any error from the push. It can reach Loki about a minute after the
  comment, so if the logs link doesn't show it yet, reload.
- **An `ORTHANC-OUTCOME` line longer than Loki's line limit** is still lost. orthanc
  itself reads that line from Kubernetes, so the result is handled as usual.
- **A new version of Claude Code** can change its events. The queries are tested
  against samples of them, not against Claude Code itself.
