---
id: cli
title: Commands
sidebar_position: 7
---

The `orthanc` binary has four commands. The Helm chart runs `orthanc run` for
you. You run `orthanc setup` yourself.

```text
orthanc <command> [flags]
```

## `run`

Runs the controller.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--config` | none (required) | The path to the controller's JSON [configuration](configuration.md). |
| `--log-level` | `info` | `debug`, `info`, `warn` or `error`. |
| `--metrics-addr` | `:9090` | The address that serves `/metrics` and `/healthz`. Empty turns them off. |

The controller logs JSON to stderr. It reads the Kubernetes API from the
cluster it runs in, or from `KUBECONFIG` when run elsewhere.

## `setup`

Prepares a board and its repository: it adds the missing `Status` options (the
[lanes](lanes.md)) and the missing [labels](labels.md). It leaves other
options alone. With no `--project`, it creates a board first.

| Flag | Default | Meaning |
| --- | --- | --- |
| `--repo` | none (required) | The repository, as `owner/name`. |
| `--project` | `0` | The board's number. Leave it out to create a board. |

It prints what it changed, and the board entry to put in the Helm values.

`setup` signs in with `GITHUB_TOKEN` if it is set. Otherwise it signs in as the
GitHub App named by `ORTHANC_APP_ID` and `ORTHANC_PRIVATE_KEY_PATH`.

| Variable | Meaning |
| --- | --- |
| `GITHUB_TOKEN` | A token that can write the board and the repository's labels. |
| `ORTHANC_APP_ID` | The GitHub App's numeric ID. |
| `ORTHANC_PRIVATE_KEY_PATH` | The path to the App's private key (PEM). |

## `version`

Prints the build version.

## `help`

Prints the usage. `-h` and `--help` do the same.

## Exit codes

`0` for success, `1` for a failure, and `2` for a usage error such as a missing
flag.
