# Decisions

These are the choices that shape orthanc and that the code doesn't explain on
its own. Each entry says what was chosen, why, and what it rules out. When a
decision changes, edit its entry. Git history keeps the old wording. The design
these come from is in issue #1.

## GitHub is the interface and the only state

- People work entirely in GitHub: issues, a Projects board, comments, pull
  requests and reviews. orthanc has no UI of its own.
- The controller stores nothing. A card's lane is its Status field. Run history,
  the lane an issue was blocked from, and similar bookkeeping live in hidden
  HTML-comment markers on the issue. A restarted controller rebuilds its view
  from these.
- A finished run's Job is the record that its result still needs handling.
  The engine posts the result first, then moves the card, and deletes the Job
  last. If any step fails, the Job remains and the next poll repeats the steps.
  Each comment carries its run ID, so a repeated post is skipped.
- Run details stay out of GitHub. Each run's transcript goes to the Job's logs,
  which reach Loki. Metrics go to Prometheus. A failure comment links to its
  run in Grafana. The link is a template from the Helm values, URL-encoded
  already, whose `{job}`, `{from}` and `{to}` tokens orthanc fills with the
  Job name and the run's time range, and nothing else.

**Why.** Reviews already happen in GitHub, so the tickets live next to the code
they produce. With no store, there is nothing to back up or migrate, and
nothing to fall out of sync with what the human sees.

**Rules out.** A database, a persistent volume for the controller, and a web
UI.

## The Status field is the lane; labels are settings

- A card's column on the board is the issue's lane. Dragging the card is a
  transition.
- Labels only adjust how an issue is handled and never move it:
  `orthanc:paused` skips the issue, and `model:<name>` overrides the model.

**Why.** A Projects board can only make columns from a single-select field or
an iteration, never from labels. One source of truth avoids two-way
label-to-field sync and its conflicts.

**Rules out.** Lane labels such as `state:building`.

## orthanc polls GitHub

- Every 30 to 60 seconds the controller reads the boards, issues, pull requests
  and checks through the API. It uses conditional requests to save rate limit.

**Why.** Polling needs no endpoint reachable from the internet. Agent runs take
minutes, so up to a minute of delay doesn't matter. Board-item webhooks exist
only for organization projects. Polling therefore works wherever the board
lives.

**Rules out.** An inbound webhook endpoint for now. Intake sits behind an
interface so webhooks can be added later.

## orthanc is a GitHub App in an organization

- orthanc acts as its own App (`orthanc[bot]`). Repositories and boards live in
  the `petebeegle-lab` organization.

**Why.** The App's pull requests are authored by the bot, so the human can
approve them and branch protection's review requirement holds. GitHub Apps
reach Projects only through an organization permission. Fine-grained tokens
can't reach boards owned by a user account at all. A personal account would
force a classic token with broad, long-lived scopes.

**Rules out.** Running as a personal access token, and boards owned by a user
account.

## Each run is a Job, and the agent only changes code

- Every agent run is a Kubernetes Job in orthanc's namespace. It uses the
  `orthanc-agent` image, or a repo's own image built `FROM` it. The Job has no
  service-account token, runs as non-root under resource limits, and sits
  behind a default-deny egress policy. The policy allows only DNS, GitHub,
  `api.anthropic.com`, the Go module proxy and GHCR.
- The Job's pod runs its steps in order, and only the last one holds a token:
  1. Clone the repository and write the context: the issue, its comments, the
     plan, the PR diff and the review threads.
  2. Run Claude. The agent edits, commits, and writes a result file: a
     summary, a plan or a question. It never holds a GitHub token.
  3. Push. This container alone gets an installation token for that one
     repository. It pushes exactly `HEAD:refs/heads/orthanc/<issue>-<slug>`,
     a branch name the controller chose, with git hooks disabled.
- Push trusts nothing in the workspace. It creates a fresh bare repository,
  fetches the remote's current tip and the agent's HEAD into it, and pushes
  from there. The agent's git config, hooks and URL rewrites never run. It
  refuses a push that rewrites the branch's history, or whose commits contain
  one of the run's credentials, as written or base64-encoded.
- The push Secret and the context ConfigMap are owned by the Job, so deleting
  the Job deletes them. The Job is created suspended and released only once
  both exist.
- The Job reports back with one `ORTHANC-OUTCOME {json}` line in the push
  step's logs: the agent's result, whether it pushed, and any error. A run
  with no such line has failed.
- Then the controller posts the result, opens or updates the PR
  (`Closes #N`), and moves the card.
- Claude Code runs with permission prompts off. The pod is the fence.
- A run is capped at 45 minutes by default, set per lane, and never above 50:
  the cap sits under the one-hour life of an installation token.

**Why.** Each run gets a fresh workspace, and a crashed agent can't take the
controller down. An agent misled by text in an issue can change only what
lands on its own branch: it can't push elsewhere, move cards, post comments,
or reach other repositories. Branch protection alone would not stop a push to
another branch, but keeping the token away from the agent does.

**Rules out.** Running agents inside the controller pod, and handing any
GitHub token to the container Claude runs in.

## A failed run is retried once, then blocked

- A run fails when it crashes, times out, or ends with no result (no outcome
  line, no result, or an error in the outcome). A question, or a build that
  committed nothing, is a result, not a failure, and is never retried.
- The first failure in a lane is retried at once: orthanc comments the reason
  and a link to the logs, deletes the failed Job, and launches a new run in
  the same lane on the same branch. The second failure posts the error and the
  logs link, and moves the card to **Blocked**.
- The count lives in a `retry` marker in that comment. It names the lane and
  the failed run. A failure is the second when orthanc's own comment carries a
  marker for the same lane, posted after the card's last move, naming a
  different run. Markers by anyone else are ignored. A marker naming the run
  now failing means the controller crashed between the comment and the new
  Job, so the retry is still owed.
- A human dragging the card back into the lane is a new move, which resets
  the count: they get a fresh retry.
- A run that fails after the card has moved is reported as a comment and
  isn't retried, since the human's move wins.
- Timeouts are set per lane. The default is 45 minutes and the cap is 50,
  under the life of the push token; a larger setting is clamped.

**Why.** Most failures are transient: a pod evicted, an API blip. One retry
absorbs those without a human. A second failure in a row is more likely to
need a person, and retrying again would burn subscription quota on a run that
keeps failing. Keeping the count in a comment keeps GitHub the only state.

**Rules out.** Unlimited retries, retrying questions and empty builds, and a
retry counter held in the controller's memory.

## Claude Code headless, on a subscription token

- The agent is `claude -p` with stream-json output. There is no
  runner abstraction for other agents.
- It signs in with a long-lived OAuth token from `claude setup-token`, kept in
  1Password. Hitting a usage limit puts the run on hold and retries it later.
  It doesn't count as a failure.
- Default models: Opus for Planning, Sonnet for Building. A lane's config or a
  `model:` label overrides them.

**Why.** Claude Code already honours each repo's `AGENTS.md`, skills and MCP
configuration. A subscription is a flat cost. An interface for other agents
would serve only a need nobody has yet.

**Rules out.** A custom agent loop on the raw API. Switching to an API key
needs only a different secret.

## Every run starts a fresh session

- Feedback on a plan or PR starts a new Claude session. The context is rebuilt
  from GitHub: the issue, the plan comment, the PR diff and the review threads.

**Why.** It keeps GitHub as the only memory. Context stays bounded instead of
growing with every round.

**Rules out.** `--resume` and storing transcripts on a volume.

## The human's move wins

- Dragging a card out of an agent lane mid-run cancels the Job and discards its
  work.
- If the card moved while a run was finishing, the result is posted as a
  comment and the card stays where the human put it.
- A human may drag a card straight into an agent lane. Building with no plan
  builds from the issue body alone.

**Why.** The board is the human's control surface. An agent overriding it
would make the board untrustworthy.

**Rules out.** Locks that stop a human from moving a card.

## Only allowlisted authors reach an agent

- Issue bodies, comments and reviews reach an agent only when an allowlisted
  GitHub user wrote them. Card moves by anyone else are ignored.

**Why.** Text is the only way to steer an agent, so text from strangers is
prompt injection. The rule holds even if a repo becomes public.

**Rules out.** Acting on outside contributors' issues without a human first
copying or restating them.

## Config and prompts come from the default branch

- Each target repo can carry `.github/orthanc.yaml`, which lists its lanes, the
  agent lanes' prompt files, models and timeouts. orthanc reads it, and the
  prompts, only from the default branch. Built-in defaults apply when the file
  or a prompt is missing.

**Why.** If config were read from the agent's branch, an agent could rewrite
its own instructions in its own pull request.

**Rules out.** Per-branch or per-PR config.

## One repository per board, with values keyed by board

- The Helm values list boards, each with a list of repos. For now a board may
  list only one repo.

**Why.** Lanes come from each repo's config, so a board shared by repos with
different lanes would conflict. Keying the values by board lets shared boards
arrive as a code change, not a config break.

**Rules out.** Shared boards until their lanes are defined per board.

## Development watches a sandbox repository

- The development cluster's orthanc watches `orthanc-sandbox` and its own
  board. Production watches the real repositories.

**Why.** Two controllers polling one board would fight over its cards. Changes
to orthanc are proven in development first, from an issue in Ready to a merged
PR.

**Rules out.** Pointing development at a production board, even to read it.

## orthanc is public

- The repository, its images and its chart are public. `main` is protected: it
  takes changes only through a pull request with one approval, force pushes
  and deletion are blocked, and the CI check is required once it exists. Admin
  bypass stays on, so the human can merge pull requests they wrote themselves.
  orthanc's own pull requests come from the App, which can't bypass anything.
- CI runs only on GitHub-hosted runners.

**Why.** GitHub's free plan protects branches only in public repositories.
Nothing secret lives in the repository, since secrets are in 1Password. Public
images also let homelab pull them without a pull secret. Strangers' issues and
comments are already ignored by the allowlist.

**Rules out.** Self-hosted runners for this repository: a pull request from a
fork could run code on them. Also rules out secrets or homelab-private details
in code, issues or logs.

## Releases come from release-please

- Commit messages follow Conventional Commits. release-please keeps a release
  PR open on `main`. Merging it tags `vX.Y.Z` and publishes, all at version
  `X.Y.Z`:
  - the controller image, `ghcr.io/petebeegle-lab/orthanc` (built with ko);
  - the agent image, `ghcr.io/petebeegle-lab/orthanc-agent`;
  - the chart, `oci://ghcr.io/petebeegle-lab/charts/orthanc`.
  release-please keeps the chart's `version` and `appVersion` in step with the
  release. Homelab pins an exact chart version.
- The release PR is opened by GitHub Actions. PRs opened with a workflow's
  token don't trigger other workflows, so it never gets the `check` run, and
  the human merges it with admin bypass. It only changes the changelog and
  version files.

**Why.** Versions and changelogs come from the commits, so nobody has to tag
releases by hand. Opening the release PR as the Actions bot keeps the App's
private key out of Actions secrets.

**Rules out.** Hand-made tags, and deploying from `:latest`.

## Card moves are attributed from the issue timeline

- The board doesn't record who set an item's Status. Each issue's timeline
  does: a `ProjectV2ItemStatusChangedEvent` with the actor, the old and new
  Status, and the project. The poller reads the latest such event for this
  board in the same query as the board.
- A card with no recorded move is treated as untrusted. That covers a card
  added straight into a lane, where no Status change happened. It waits until
  an allowlisted person moves it.

**Why.** The allowlist has to cover card moves as well as text, otherwise
anyone with write access could start an agent by dragging a card. Polling
means there is no webhook `sender` to read, but the timeline gives the same
information.

**Rules out.** Acting on a card's lane without knowing who put it there.
