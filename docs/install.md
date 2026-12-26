---
id: install
title: Install
sidebar_position: 2
---

You need a Kubernetes cluster, Helm, a GitHub organization, and a Claude
subscription. orthanc acts as a GitHub App, so the repositories and the board
must belong to an organization. [Decisions](decisions.md) says why.

## 1. Create the GitHub App

Create a GitHub App in your organization and install it on the repository
orthanc will work on. It needs read and write access to the repository's
issues, pull requests and contents, and to the organization's Projects. Note
the App's numeric ID, and generate a private key (a PEM file).

If you set `labContext`, install the App on that repository too. The
[retro](configuration.md#retro) opens pull requests there, so it needs the same
read and write access to contents and pull requests.

## 2. Create the Secrets

orthanc reads two Secrets, which you create in the namespace you install into.
The chart refers to them by name and never holds their values.

```sh
kubectl create namespace orthanc
kubectl --namespace orthanc create secret generic orthanc-github-app \
  --from-file=private-key=./private-key.pem
claude setup-token   # prints a long-lived OAuth token
kubectl --namespace orthanc create secret generic orthanc-claude-token \
  --from-literal=token=<the token>
```

The Secret names and keys are the defaults of `github.appKeySecret` and
`claude.tokenSecret`. [Helm values](helm.md) lists how to change them.

## 3. Prepare a board

`orthanc setup` creates the lanes a board needs. It creates the
board too, if you give no project number. See [Commands](cli.md) for its flags
and credentials.

```sh
GITHUB_TOKEN=<a token that can write the board> \
  orthanc setup --repo <owner>/<name>
```

It prints the board entry to paste into the Helm values. Running it again is
safe: it adds only what is missing.

## 4. Install the chart

Write a values file. The required values are the App ID, the allowlist, and
the boards.

```yaml
github:
  appID: 123456
allowlist: [your-github-login]
boards:
  - owner: your-org
    project: 1
    repos: [your-repo]
```

Then install a release. Pin an exact chart version.

```sh
helm install orthanc oci://ghcr.io/petebeegle-lab/charts/orthanc \
  --version <version> --namespace orthanc --values values.yaml
```

The chart renders the controller's [configuration](configuration.md) from your
values. At start the controller checks that every board has the lanes it
needs, and says what is missing if not.

## 5. Try it

Open an issue in the repository and drag its card to `Ready`. Within a poll
interval the card moves to `Planning`, and a run starts.
