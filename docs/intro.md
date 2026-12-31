---
id: intro
slug: /
title: What orthanc is
sidebar_position: 1
---

orthanc runs Claude Code agents from a GitHub Projects board. Each issue's card
sits in a lane, given by the board's `Status` field. Agents work the cards in
their lanes. A human works the review lanes and moves the cards.

orthanc is a Go controller that runs on Kubernetes. It polls GitHub, and each
agent run is its own Kubernetes Job. GitHub is the only state: the controller
has no database, so a restart loses nothing.

## How a card moves

1. You write an issue and drag its card to `Ready`.
2. orthanc moves it to `Planning` and starts an agent. The agent posts a plan
   as a comment, and the card moves to `Plan Review`.
3. You read the plan. Comment to ask for changes, then drag the card back to
   `Planning`. When you approve it, drag the card to `Building`.
4. The agent builds the change on a branch, orthanc opens a pull request, and the
   card moves to `PR Review`.
5. You review and merge the pull request. That closes the issue, and the card ends in
   `Done`. If the pull request lists [checks to do after the
   merge](lanes.md#when-a-check-remains-after-the-merge), the issue stays open until you
   have done them and closed it.

If an issue is too thin to plan from, drag its card to `Refining` first. An agent
proposes a fuller description in a comment, and the card goes back to `Backlog`.
Drag it to `Ready` to have it planned: the planning agent gets the proposal, and
what you write in the issue wins over it.

If an issue is too big for one pull request, the agent may propose smaller tickets
in place of a plan. When you drag the card to `Building`, orthanc creates them as
sub-issues in `Backlog`, each with its own plan.

If an agent needs an answer, or a run fails twice, the card moves to
`Blocked` with a comment that says why. [Lanes](lanes.md) describes every lane.

## What agents can and can't do

- An agent edits code, commits, and writes a result. It never holds a GitHub
  token. A separate step pushes the one branch orthanc named.
- orthanc does every other GitHub write: comments, pull requests, card moves, and
  the tickets of a split you approved.
- Only users on the [allowlist](configuration.md) reach an agent. Text from
  anyone else never enters an agent's context, and their card moves are ignored.
  The tickets orthanc creates from a split you approved count as yours.
- Your move wins. If you drag a card while a run is going, the run's result
  becomes a comment and the card stays where you put it.

[Decisions](decisions.md) explains why.

## Where to go next

- [Install](install.md) orthanc and prepare a board.
- Read about the [lanes](lanes.md).
- Look up a [configuration](configuration.md) key, a [Helm](helm.md) value, or
  a [command](cli.md).
