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
| `logsURL` | empty | A template for the link to a run's logs in failure comments. See below. |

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
| `agent.cpu` | `2` | The CPU limit for the step that runs Claude. |
| `agent.memory` | `4Gi` | The memory limit for that step. The memory request equals it. |

## `logsURL`

An optional link template for failure comments. It must start with `http://` or
`https://` and contain `{job}`. Three tokens are filled in:

- `{job}`: the Job's name.
- `{from}`: the Job's creation time minus a minute, in epoch milliseconds.
- `{to}`: when the comment is written, in epoch milliseconds.

Store the template already URL-encoded, apart from those tokens. orthanc
replaces exactly them and encodes nothing. With no `logsURL`, comments name the
Job and its namespace instead.
