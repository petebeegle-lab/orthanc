---
id: configuration
title: Configuration
sidebar_position: 5
---

The controller reads one JSON file, given to `orthanc run` by `--config`. The
Helm chart renders it from its [values](helm.md), so you rarely write it by
hand. An unknown key is an error, so a misspelt key fails at start.

## Top-level keys

| Key | Default | Meaning |
| --- | --- | --- |
| `appID` | none (required) | The GitHub App's numeric ID. |
| `privateKeyPath` | none (required) | The path to the App's private key (PEM). |
| `pollInterval` | `45s` | How often to read the boards. Not below `15s`. |
| `maxConcurrentRuns` | `2` | The most agent Jobs active at once, across every board. At least 1. |
| `usageLimitBackoff` | `30m` | How long a run that hit the Claude usage limit waits when Claude gave no reset time. |
| `allowlist` | none (required) | GitHub users whose words and card moves orthanc acts on. At least one. |
| `boards` | none (required) | The boards to watch. See below. |
| `agent` | none (required) | How agent Jobs run. See below. |
| `logsURL` | empty | A template for the link to a run's logs in pull requests and in the comments written once a run has stopped. See below. |
| `liveURL` | empty | A template for the link to a run's logs in the comment written when it starts. See below. |
| `labContext` | empty | A repository, as `owner/name`, whose files every run is given. Empty turns it off. See below. |
| `tiers` | see below | The model and effort that each build tier runs on. See below. |
| `retro` | off | A run that looks back over each finished card's runs. See below. |

## `boards`

A list. Each entry is one Projects board.

| Key | Meaning |
| --- | --- |
| `boards[].owner` | The organization that owns the board and the repository. |
| `boards[].project` | The board's number. |
| `boards[].repos` | The repository, as a bare name in the owner. A board holds exactly one repository for now. |

## `agent`

| Key | Default | Meaning |
| --- | --- | --- |
| `agent.namespace` | none (required) | The namespace where Jobs are created. The chart sets it to the release's namespace. |
| `agent.image` | none (required) | The agent image each run uses. |
| `agent.claudeTokenSecret` | none (required) | The Secret that holds the Claude OAuth token. |
| `agent.claudeTokenKey` | `token` | The key in that Secret. |
| `agent.cpu` | `2` | The CPU limit for the step that runs Claude. Each run in an agent lane is told it. |
| `agent.memory` | `4Gi` | The memory limit for that step. The memory request equals it. |
| `agent.affinity` | none | A Kubernetes [affinity](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/#affinity-and-anti-affinity) for the agent pods, to choose which nodes runs may use. Empty leaves the choice to the scheduler. A misspelt field stops the controller at startup. |

## `labContext`

The lab's shared context repository, such as `petebeegle-lab/context`. At launch
orthanc reads its default branch through the App, so the App must be able to
read it, and gives the run a read-only copy:

- the Markdown files at the root go to `/context/lab/`;
- the directory named after the target repo (the match ignores case) goes to
  `/context/lab/<repo>/`, except its `retros/`;
- `skills/` goes to `~/.claude/skills`, where Claude Code loads user skills.

Other repositories' directories are left out. Only the `claude` step sees the
files. The commit they were read at is the Job's `orthanc.dev/context-sha`
annotation.

`<repo>/retros/` holds the dated pages that [retros](lanes.md#the-retro) write.
They are for later retros and for you: no other run is given anything in that
directory, so keep nothing else there. To give a lesson to every run, put it on
a page in `<repo>/` outside `retros/`.

The files a run is given are at most 256 KiB in all. Dated pages don't count. If
the files are over that, or the repository cannot be read, no run starts in that
repository until that is fixed, and the cards wait in their lane. To get back
under 256 KiB, shorten the files that are given.

When `/context/lab/AGENTS.md` exists, the
built-in prompts for the agent lanes tell the agent to read it first, and to
restate what it needs rather than quote it, since the context repository is
private and the target repository may be public. Those prompts also say to carry
on without a dated retro page that another page links to.

The built-in prompts say when to use three skills by name, `tdd`,
`codebase-design` and `diagnosing-bugs`, and work without them.

Every run is shown up to 80,000 characters of a command's output. Longer output is
replaced by a short preview and the path of a file that holds it. This overrides
`bashOutputMaxChars` in the repository's own `.claude/settings.json`. A failed
command's output is cut to about 10,000 characters whatever the limit, so the
built-in prompts tell the agent to read large files in parts, and to send a long
check's output to a file.

## `tiers`

A plan names a [tier](lanes.md#the-build-tier) for its build, and never a model. This
setting says what each tier runs on. A field you don't set keeps its default.

| Tier | Default model | Default effort |
| --- | --- | --- |
| `hard` | `claude-opus-5-6` | `high` |
| `normal` | `claude-opus-5-6` | `medium` |
| `small` | `claude-sonnet-5-6` | `medium` |
| `mechanical` | `claude-haiku-5-5` | `medium` |

| Key | Meaning |
| --- | --- |
| `tiers.<tier>.model` | Passed to `claude --model`: an alias or a full model ID. |
| `tiers.<tier>.effort` | Passed to `claude --effort`: `low`, `medium`, `high`, `xhigh` or `max`. |

For example, to compare Opus at low effort for small builds:

```json
{"tiers": {"small": {"model": "claude-opus-5-6", "effort": "low"}}}
```

An unknown tier or effort, or a model with characters that can't be in a name, stops
the controller at startup. orthanc can't check that a model exists: with a wrong name,
each build at that tier fails once and is retried one tier up.

A model or effort for `building` in a repository's
[`.github/orthanc.yaml`](config.md) goes before the tier's. Only builds have tiers.

## `retro`

| Key | Default | Meaning |
| --- | --- | --- |
| `retro.enabled` | `false` | Run a [retro](lanes.md#the-retro) on each card in `Done` whose pull request is merged. Until then, keep a compressed copy of each run's transcript in the cluster, in a ConfigMap in `agent.namespace`. The controller then also needs to `list` and `delete` ConfigMaps there, which the chart grants. See [Helm values](helm.md#keeping-transcripts). |

`retro.enabled` needs `labContext`: without it, the controller stops at startup.
The App must be able to write to that repository's contents and pull requests, and
to issues in the card's repository. The `labContext` repository must hold the skills
`skills/retro/` and `skills/writing-for-agents/`. While one is missing no retro starts,
and the controller logs which, once.

A retro uses the built-in model, effort and image and a 45-minute limit. The card
repository's `.github/orthanc.yaml` doesn't apply to it.

Turning it off starts no more retros and keeps the saved transcripts, but saves no
new ones. A retro already running is still finished. No issue is created from a
[retro's proposals](lanes.md#what-a-retro-proposes) while it is off: those in pull
requests merged meanwhile are created once it is on again.

## `logsURL`

An optional template for the link to a run's logs in pull request bodies and in
every comment written once a run has stopped. It must start with `http://` or
`https://` and contain `{job}`. Three tokens are filled in:

- `{job}`: the Job's name.
- `{from}`: the Job's creation time minus a minute, in epoch milliseconds.
- `{to}`: a minute after the comment is written, in epoch milliseconds, so that the
  range includes the line the controller logs once it has handled the run.

Store the template already URL-encoded, apart from those tokens. orthanc
replaces exactly them and encodes nothing. With no `logsURL`, comments name the
Job and its namespace instead.

To link to orthanc's own Grafana dashboard, see [Live dashboard](dashboard.md).

## `liveURL`

An optional template for the link in the [comment written when a run
starts](lanes.md#when-a-run-starts), for following its logs while it works. The
rules are those of `logsURL`, but only two tokens are filled in:

- `{job}` (required): the Job's name.
- `{from}`: the launch time minus a minute, in epoch milliseconds.

`{to}` is refused, because the run hasn't ended. Write the end time in the
template instead. In Grafana, `now` keeps up with the run, so a Grafana `liveURL`
can be your `logsURL` with `now` in place of `{to}`. [Live
dashboard](dashboard.md) has both, for the dashboard orthanc ships.

With no `liveURL`, the comment names the Job and its namespace, even if `logsURL`
is set. The link may show nothing until the run's pod has started and its first
logs have been collected.

With Helm, upgrade to a chart that has `liveURL` before you set it. An older one
rejects the value.
