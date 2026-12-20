---
id: labels
title: Labels
sidebar_position: 4
---

Labels never move a card. The lane is the `Status` field, and a label only
adjusts how orthanc handles an issue. `orthanc setup` creates these labels in
the repository.

| Label | Purpose |
| --- | --- |
| `orthanc:paused` | orthanc skips the issue. |
| `model:opus` | Run the issue's agents on Opus. |
| `model:sonnet` | Run the issue's agents on Sonnet. |

:::caution Not yet read by the controller
`orthanc setup` creates the labels and the controller checks that they exist,
but the controller doesn't act on them yet. Every run uses the default models:
Opus for `Planning` and Sonnet for `Building`.
:::
