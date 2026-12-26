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
| `logsURL` | empty | A template for the logs link put in every comment and pull request body. See [Configuration](configuration.md). |
| `labContext` | empty | The `owner/name` of the lab's shared context repository. Every run is given a read-only copy of its files. Empty turns this off. See [Configuration](configuration.md). |
| `logLevel` | `info` | The controller's log level: `debug`, `info`, `warn` or `error`. |

## Deployment

| Value | Meaning |
| --- | --- |
| `resources` | The controller pod's resource requests and limits. |
| `networkPolicy` | Default-deny CiliumNetworkPolicies for the controller and the agents. `networkPolicy.enabled` turns them on (default `true`). `networkPolicy.agentFQDNs` lists the hosts agents may reach on 443, besides GitHub and the Claude API, and `networkPolicy.extraAgentFQDNs` adds more. |
| `metrics` | The controller serves Prometheus metrics on `metrics.port` (default `9090`) at `/metrics`, and its pod carries the `prometheus.io/*` annotations that Alloy discovers. `metrics.podMonitor.enabled` also renders a PodMonitor. The network policy denies ingress by default, so list the scrapers in `metrics.scrapeFrom` as Cilium endpoint selectors. |

The network policies need Cilium. Set `networkPolicy.enabled` to `false` on a
cluster without it, and restrict egress by other means.
