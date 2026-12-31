---
id: helm
title: Helm values
sidebar_position: 6
---

The chart is published at `oci://ghcr.io/petebeegle-lab/charts/orthanc`. This
page lists each top-level value in its `values.yaml`. The chart renders the
controller's [configuration](configuration.md) from them, and its schema
rejects values of the wrong type.

## Required

| Value | Meaning |
| --- | --- |
| `github` | `github.appID` is the GitHub App's numeric ID. `github.appKeySecret` names the Secret (`name`, and the `key` holding the PEM) with its private key. The defaults are `orthanc-github-app` and `private-key`. |
| `allowlist` | GitHub users whose words and card moves orthanc acts on. |
| `boards` | The boards to watch: `owner`, `project` and `repos` for each. Each holds one repository for now. |

## Images and Secrets

| Value | Meaning |
| --- | --- |
| `image` | The controller image: `repository`, `tag`, `digest` and `pullPolicy`. The tag defaults to the chart's `appVersion`. A `digest` pins the image. |
| `agent` | The agent image (`agent.image`, with the same `repository`, `tag` and `digest`), and the limits for the step that runs Claude: `agent.cpu` (default `2`) and `agent.memory` (default `4Gi`). `agent.affinity` chooses which nodes runs may use; see [Choosing nodes for runs](#choosing-nodes-for-runs). |
| `claude` | `claude.tokenSecret` names the Secret (`name`, and the `key`) that holds the OAuth token from `claude setup-token`. The defaults are `orthanc-claude-token` and `token`. |

## Choosing nodes for runs

The scheduler places a run by the CPU it requests (500m), not by the CPU it uses
or how fast the node is, so a small, slow node can look like the best fit. If
your nodes differ in speed, use `agent.affinity` to keep runs off the slow ones:

```yaml
agent:
  affinity:
    nodeAffinity:
      requiredDuringSchedulingIgnoredDuringExecution:
        nodeSelectorTerms:
          - matchExpressions:
              - {key: kubernetes.io/hostname, operator: NotIn, values: [slow-node]}
```

With a `required` rule, a run that no node can take waits, and that wait counts
against its time limit. A `preferred` rule falls back to the other nodes.

## Behaviour

| Value | Default | Meaning |
| --- | --- | --- |
| `pollInterval` | `45s` | How often to read the boards. Not below `15s`. |
| `maxConcurrentRuns` | `2` | The most agent Jobs active at once, across every board. |
| `usageLimitBackoff` | `30m` | How long a usage-limited run waits when Claude gave no reset time. |
| `logsURL` | empty | A template for the logs link in pull request bodies and in every comment written once a run has stopped. See [Configuration](configuration.md#logsurl), and [Live dashboard](dashboard.md) for one that opens orthanc's own. |
| `liveURL` | empty | A template for the link in the comment written when a run starts, for following its logs while it works. See [Configuration](configuration.md#liveurl). |
| `labContext` | empty | The `owner/name` of the lab's shared context repository. Every run is given a read-only copy of its files. Empty turns this off. See [Configuration](configuration.md). |
| `retro` | off | `retro.enabled` runs a [retro](lanes.md#the-retro) on each finished card, and keeps runs' transcripts for it. It needs `labContext`. See [The retro](#the-retro). |
| `tiers` | built in | What each build tier runs on: `tiers.<tier>.model` and `tiers.<tier>.effort` for `hard`, `normal`, `small` and `mechanical`. A field you don't set keeps its default. Upgrade to a chart that has `tiers` before you set it: an older one rejects the value. See [Configuration](configuration.md#tiers). |
| `logLevel` | `info` | The controller's log level: `debug`, `info`, `warn` or `error`. |

## The retro

Set `labContext`, and `retro.enabled` to `true`. [Configuration](configuration.md#retro)
lists what the context repository needs. Cards that are already in Done with saved
transcripts get a retro too, one at a time, starting straight away.

One retro runs at a time, so one that can't be finished blocks the rest, but never
a card. There are two ways to get there:

- **orthanc can't open the pull request**, or can't comment on the issue. The log
  repeats `handle the retro` with the cause on every poll. Fix the cause, such as
  the App's access, and the retro finishes by itself.
- **Its board was removed from `boards`** while its Job existed. Nothing handles
  it, so delete the Job by hand:

```sh
kubectl -n orthanc get jobs -l orthanc.dev/lane=retro \
  -o custom-columns='NAME:.metadata.name,HANDLED:.metadata.annotations.orthanc\.dev/handled'
kubectl -n orthanc delete job orthanc-7-abcd1234
```

Leave a Job that says `true` under `HANDLED`. It has the annotation
`orthanc.dev/handled`, so its retro is over and blocks nothing, and Kubernetes
deletes it within five minutes of the retro's end. A retro's Job without the
annotation doesn't expire. A card's does, 24 hours after its run ended.

## Finished Jobs

Once a run's result is handled, its Job and pod stay until five minutes after the run
ended, so that a log collector can read the last step's output. They have the
annotation `orthanc.dev/handled`, use no CPU or memory, and take no slot. The run's
push Secret stays as long; its token expires within an hour of the launch. See
[Live dashboard](dashboard.md#what-it-needs) for what a collector must do.

## Keeping transcripts

A run's log is deleted with its Job. With `retro.enabled` set to `true`, the
controller first copies the transcript into a ConfigMap named
`<job name>-transcript`, for the retro on the card's runs.

- **Who can read them.** Anyone who can read ConfigMaps in the release's
  namespace. A transcript can quote the `labContext` files, or a credential the
  agent printed.
- **Permissions.** The controller's Role gains `list` and `delete` on every
  ConfigMap in the namespace, because RBAC can't filter by label.
- **Size.** Each is at most 900 KiB, and there is no limit on the total. A longer
  transcript keeps its start.
- **How long they stay.** Until the card's retro has ended, or the card has been
  removed from the board or archived for 80 usable reads in a row, about an hour at
  the default `pollInterval`. A read isn't usable if it fails, the board changes
  while it is read, or it holds items the App can't see. The count starts again when
  the controller restarts. Transcripts also go when 80 lookups in a row find that a
  card in Done has no merged pull request and none open. That takes about an hour if
  slots are free, and this count starts again after a restart too.

A run that times out usually leaves only a record that its log is missing. The
[decision](decisions.md#transcripts-are-kept-in-the-cluster-for-the-retro) lists
what else can be lost.

List the transcripts of issue 7, and read one:

```sh
kubectl -n orthanc get configmaps -l orthanc.dev/kind=transcript,orthanc.dev/issue=7
kubectl -n orthanc get configmap orthanc-7-abcd1234-transcript \
  -o jsonpath='{.binaryData.transcript\.jsonl\.gz}' | base64 -d | gunzip
```

An empty result means nothing could be read. The annotations
`orthanc.dev/transcript-error` and `orthanc.dev/transcript-cut` say why a
transcript is missing or incomplete.

Removing a board from `boards`, turning the value off, or uninstalling the chart
leaves the transcripts behind. Delete one board's, or all of them, by label:

```sh
kubectl -n orthanc delete configmaps -l orthanc.dev/kind=transcript,orthanc.dev/owner=petebeegle-lab,orthanc.dev/project=1
kubectl -n orthanc delete configmaps -l orthanc.dev/kind=transcript
```

## Deployment

| Value | Meaning |
| --- | --- |
| `resources` | The controller pod's resource requests and limits. |
| `networkPolicy` | Default-deny CiliumNetworkPolicies for the controller and the agents. `networkPolicy.enabled` turns them on (default `true`). `networkPolicy.agentFQDNs` lists the hosts agents may reach on 443, besides GitHub and the Claude API, and `networkPolicy.extraAgentFQDNs` adds more. |
| `metrics` | The controller serves Prometheus metrics on `metrics.port` (default `9090`) at `/metrics`, and its pod carries the `prometheus.io/*` annotations that Alloy discovers. `metrics.podMonitor.enabled` also renders a PodMonitor. The network policy denies ingress by default, so list the scrapers in `metrics.scrapeFrom` as Cilium endpoint selectors. The [live dashboard](dashboard.md) reads them. |

The network policies need Cilium. Set `networkPolicy.enabled` to `false` on a
cluster without it, and restrict egress by other means.
