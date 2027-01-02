---
id: decisions
title: Decisions
sidebar_position: 10
---

# Decisions

These are the choices that shape orthanc and that the code doesn't explain on
its own. Each entry says what was chosen, why, and what it rules out. When a
decision changes, edit its entry. Git history keeps the old wording. The design
these come from is in issue #1.

## GitHub is the interface and the only state

- People work entirely in GitHub: issues, a Projects board, comments, pull
  requests and reviews. orthanc has no UI of its own.
- The controller stores nothing it decides from. A card's lane is its Status field. Run history
  and similar bookkeeping live in hidden HTML-comment markers on the issue. A
  restarted controller rebuilds its view from these.
- A finished run's Job is the record that its result still needs handling.
  The engine posts the result first, then moves the card, and marks the Job as
  handled last, with the annotation `orthanc.dev/handled`. If any step fails, the
  Job has no mark and the next poll repeats the steps. A marked Job stays for up to
  five minutes, for its logs, and counts as gone.
  Each comment carries its run ID, so a repeated post is skipped.
- **A write that GitHub refuses for good holds up only what depends on it.** If the
  run's result or the next lane depends on the write, the card waits: it stays in its
  lane with its Job, starts no other run, and each poll tries again. This covers a
  plan, a pull request, the comment that announces a retry, and every card move but
  the one to Done. A write that nothing depends on is logged and passed over: a run's
  start comment, its numbers and the card's total. A refused change to a pull request's
  description, for its list of remaining checks, is passed over too, and the comment
  about the run says so. The summary of a build whose pull request is open goes on the
  issue instead when the pull request refuses it, on a locked one for example. If the
  issue refuses it too, the card waits, because the Job then holds the only copy. No
  other card or retro waits for the refused one.
  `TestACardWithAWriteThatIsAlwaysRefused` has the list for a card's way from Ready to
  merged, and fails when that gains a write that isn't on it.
  - A retro's own writes aren't covered. One whose pull request or comment is refused
    holds back the other retros while it has a Job.
  - A card that waits says so only in the log. A refused step of a split goes to
    Blocked with a comment instead (see "A split is created only once a person approves
    it"). There, a person's approval started the work, no finished run is waiting for
    it, and moving the card to Building again goes on from the record. An ordinary card
    that waits has a finished run, and moving it out of its lane would turn the result
    into a late one: a comment, with no pull request. Staying put lets it finish by
    itself once the refusal is lifted.
  - The wait lasts about a day. Kubernetes deletes a finished Job after 24 hours, and
    its result with it. The next poll then finds a card in an agent lane with no run,
    and starts one. So a refusal that lasts costs the result and another run each day.
    Commits that a build pushed stay on its branch.
- Saved transcripts, which only the cluster holds, can start a retro. They never
  move a card or start one of its runs (see "A retro writes to the lab's context
  repository").
- Run details stay out of GitHub, apart from the few numbers a card's total needs
  (see "A card's total comes from its runs' start comments"). Each run's transcript
  goes to the Job's logs,
  which reach Loki, and with `retro.enabled` on it is also kept in the cluster
  (see "Transcripts are kept in the cluster for the retro"). Metrics go to
  Prometheus. Every comment and PR body links to
  its run in Grafana. The link is a template from the Helm values, URL-encoded
  already, whose `{job}`, `{from}` and `{to}` tokens orthanc fills with the
  Job name and the run's time range, and nothing else.
- When a run launches in an agent lane, orthanc comments with its lane, ID, time
  limit and a link to its logs, so that someone can watch it work.
  - The link has its own template, `liveURL`, with `{job}` and `{from}`. The
    template holds the end time, such as Grafana's `now`. `logsURL` promises
    `{to}` in epoch milliseconds, so filling it with `now` could break links that
    aren't Grafana's. With only `logsURL` set, the comment names the Job: that
    link's range would end at the launch.
  - The comment has its own marker, `launch`. With the `run` marker that ending
    comments carry, it would count as the run's one comment, and the result, the
    failure and the `retry` marker would never be posted.
  - The marker also records the run, and is edited when the run ends.
  - It is tried once. A failure is logged and the launch still counts, because
    otherwise the same poll could start a run over the limit. Trying again would
    mean reading every active card's comments on every poll.
  - A retro gets none. Its card is finished, and it comments only when it ends.

**Why.** Reviews already happen in GitHub, so the tickets live next to the code
they produce. With no store of its own, there is nothing to back up or migrate, and
nothing to fall out of sync with what the human sees.

**Rules out.** A database, a persistent volume for the controller, and a web
UI.

## The Status field is the only lane state

- A card's column on the board is the issue's lane. Dragging the card is a
  transition.
- orthanc reads no labels. To pause an issue, drag it to Blocked: nothing
  launches from there. Dragging mid-run cancels the run (the human's move
  wins). To let a run finish first, wait for its result to land the card in a
  review lane or Blocked, then park it. Dragging it back out starts a fresh run.

**Why.** A Projects board can only make columns from a single-select field or
an iteration, never from labels. One source of truth avoids two-way
label-to-field sync and its conflicts. Blocked already stops all work, so a
second "paused" mechanism would only add a way for the two to disagree.

**Rules out.** Lane labels such as `state:building`, and labels as settings
(pause or model).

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
  1. Clone the repository and write the context: the issue, its comments and
     the plan. A Building run whose branch has an open pull request also gets
     that PR's discussion and diff.
  2. Set up. Run the image's setup script, which warms the repo's
     dependencies. It holds no token.
  3. Run Claude. The agent edits, commits, and writes a result file: a
     summary, a plan or a question. It never holds a GitHub token.
  4. Push. This container alone gets an installation token for that one
     repository. It pushes exactly `HEAD:refs/heads/orthanc/<issue>-<slug>`,
     a branch name the controller chose, with git hooks disabled.
- Push trusts nothing in the workspace. It creates a fresh bare repository,
  fetches the remote's current tip and the agent's HEAD into it, and pushes
  from there. The agent's git config, hooks and URL rewrites never run. It
  refuses a push that rewrites the history of a branch that already exists,
  or whose commits contain one of the run's credentials, as written or
  base64-encoded. On a first build there is no branch and so no history to
  rewrite: the agent's commits may sit on an older `main`, because `main` can
  move while the run goes.
- The credential scan of the commits covers everything the push would publish:
  every commit, tree and file content the remote branch doesn't have yet, or the
  base branch on a first build. It also reads the full path of every changed
  file, because a tree object holds only one segment of a path.
  - It reads git objects, not patches. A patch leaves out binary files, and one
    NUL byte makes a file binary. It also leaves out what a merge commit
    changes. Asking git for both (`--text -m`) prints a binary file in full at
    every change and a merge once for each parent, which can be more than the
    push step's memory holds. The objects scan reads each new object once, and
    streams it.
  - So a credential in a commit's author name, or in a file that a later commit
    deletes, is refused as well. A commit that only removes a credential the
    remote already has is pushed, because refusing it would block the clean-up.
    A commit that edits a file and leaves such a credential in it is refused.
- In every lane, the push step scans the result for the same credentials in the
  same forms before anything else uses it: the file as written, then the kind
  and body it decodes to, because JSON can write any character as an escape. On
  a match it drops the result, pushes nothing, and fails the run with a fixed
  message. It does this before it checks that the result is valid, because that
  error quotes the kind.
- A run can be limited to one directory (`runner.Run.WriteDir`). Only the retro
  is. The push step then refuses the push unless every commit changes only regular files under
  that directory and `.md` files at the root.
  - Some paths are refused even inside that directory, in any case:
    `AGENTS.md`, `CLAUDE.md`, `CLAUDE.local.md` and `.claude/` at any depth, and
    `skills/` at the root, the only place orthanc loads skills from. Symlinks,
    submodules, merge commits and commits with no parent are refused too.
  - Each commit is compared with its own parent, with rename detection off. So
    a move counts as both paths, and a change that a later commit undoes is
    still refused, because it would stay in the branch's history. Changes merged
    to the base meanwhile don't count, and nor do commits already on the card's
    branch.
  - The check runs in the push step's own fresh repository, after the credential
    scan, because its error names a path and a path could hold a credential.
  - A setting that isn't a clean relative path fails the run instead of turning
    the check off.
- **Only a person changes `.claude/` or `.mcp.json`.** A push with no such limit,
  which today means a Building run's, is refused if any new commit adds, changes,
  moves or deletes a path with a segment named `.claude` or `.mcp.json`, at any
  depth and in any case. That includes either name as a file, a symlink or a
  submodule. The error names up to ten of the paths.
  - The reason is the next run on the same branch. Claude Code obeys the settings,
    hooks and skills in `.claude/`, and starts the servers named in `.mcp.json`, so
    that run would act on them before a person has reviewed them. `claude mcp list`
    calls such a server "Pending approval", but a headless run with
    `--dangerously-skip-permissions` starts its command all the same. This was
    checked with Claude Code 2.1.353.
  - `AGENTS.md`, `CLAUDE.md` and `CLAUDE.local.md` are left out. They hold text and
    not commands, builds are asked to keep the documentation up to date, and a
    person reviews them in the pull request.
  - There is no setting to allow it. When an issue needs such a change, the plan
    writes it out for a person to make.
  - Each commit is judged alone, as for the retro, so undoing a change later doesn't
    help. Undoing one that was already on the branch is refused too: one rule
    without exceptions is easier to state, and a person can push the revert.
  - Commits already on the card's branch or on the base branch aren't judged. A
    merge of the base is fine if it leaves these files as git merges them: the push
    step repeats the merge with `git merge-tree` and refuses any difference in them.
    Git's combined diff wouldn't do, because it shows nothing when a merge drops
    one side's change, as `-s ours` does. A merge of more than two parents is
    refused if any of these files differs from any parent. Copying or cherry-picking
    the base's change is refused, because only a merge shows where it came from.
  - A conflict in these files needs a person. It takes a change of the branch's own
    there, which a person made.
  - This isn't a sandbox. A build can still change what the next run executes in
    other ways: the Makefile, a script that a hook or a server already runs, or the
    target of a symlink that `.claude/` already holds.
  - The two names are fixed in the code. If a later Claude Code reads another file
    that can run commands, add it there.
- Both credential scans catch accidents, not an agent set on leaking. A
  credential that is split up or encoded another way gets past them. So can
  ordinary shell output: `echo "$TOKEN" | base64` encodes the newline too, which
  can change the last characters, and `base64` wraps long lines. Nothing is
  unpacked or converted, so a credential in a zip, a gzip, a compressed PDF or
  UTF-16 text gets past them too.
- A run may name a push repository other than its card's. It then clones and
  pushes to that one, and its token covers that one instead of the card's, never
  both. The Job's labels and name keep the card's repository and issue, because
  they say which card the run belongs to, and an annotation,
  `orthanc.dev/push-repo`, records the other one. Only the retro does this.
- Kubernetes deletes a finished Job after 24 hours. A run may opt out, so that
  its outcome isn't lost while the controller is down. Whoever launches such a
  run must retire or cancel it, because nothing else will. Only the retro does this.
- **A handled run's Job stays until five minutes after the run ended.** One patch
  sets `orthanc.dev/handled` and changes `ttlSecondsAfterFinished` to 300, and
  Kubernetes does the delete, even if the controller is down. From then on orthanc
  treats the run as gone: it takes no slot, is never handled again, and holds up no
  retry, relaunch or retro. A run cancelled while it is going, and a retro whose
  launch was cut off, are still deleted at once.
  - The reason is the logs. Deleting the Job on the poll that handled it lost the
    `finish` step's output for about half of all runs, and with it the error behind
    a failure. Alloy's `loki.source.kubernetes` asks for a container's log as soon
    as the pod exists. While `claude` is still running, `finish` hasn't started, so
    the request fails, and the wait between tries grows to between 41 and 60
    seconds. The pod was often gone before the next one. This comes from Alloy's
    source and a simulation, which matched the share of runs that were lost.
  - Five minutes gives such a collector at least four tries. It is a constant,
    because nothing about an installation should need another value. A collector
    that is down for all of it still misses the output.
  - The push Secret stays as long as its Job. Its token expires within the hour.
  - An orthanc from before this rule doesn't know the annotation. Rolling back to
    one within five minutes of a run's end can handle that run twice.
- The push Secret and the context ConfigMap are owned by the Job, so deleting
  the Job deletes them. The Job is created suspended and released only once
  both exist.
- The Job reports back with one `ORTHANC-OUTCOME {json}` line in the push
  step's logs: the agent's result, whether it pushed, and any error. A run
  with no such line has failed.
- Then the controller posts the result, opens or updates the PR, and moves the card.
  The PR says `Closes #N`, or `Part of #N` when a check remains (see "An issue stays
  open while a check remains").
- Claude Code runs with permission prompts off. The pod is the fence.
- The image carries the tools to run orthanc's own `make check`: gcc and
  libc6-dev for `go test -race`, golangci-lint, helm, and Node for the docs. It
  also has python3, which agents reach for in most runs. `make check` runs what
  CI's jobs run, minus the image builds, and a test fails if any job in
  `ci.yml` gains a make target it lacks.
- `make check` skips the docs build, and says so, when nothing in `docs/` or
  `website/` has changed since the branch left `origin/main`, counting changes
  that aren't committed. The build takes about 3 minutes of a run capped at 45,
  and CI builds the docs on every pull request anyway. When git can't tell what
  changed, it builds. It also skips the build, and says so, if npm can't be
  reached.
- A run is capped at 45 minutes by default, set per lane, and never above 50:
  the cap sits under the one-hour life of an installation token.
- The time limit is the Job's deadline, and it covers every step. Claude is
  stopped 3 minutes before it (`FinishMargin`), so that the push step always has
  time to push what is committed. Under a 6-minute limit, the push step gets
  half. The controller passes the claude step a clock time, counted from the
  launch, and not a duration, because scheduling, image pulls, cloning and setup
  use up the same deadline.
- At that time the claude step sends Claude SIGTERM, kills it 10 seconds later
  if it is still running, records the timeout and exits 0, so that the push step
  runs. The push step then ignores any result file and pushes the commits under
  the same checks as ever.
- A Building run stopped at its time limit or at the Claude usage limit keeps its
  uncommitted changes too (`runner.Run.SaveUnfinished`). The claude step commits
  them on top of the run's own commits as `chore: save unfinished work`, a type
  that release-please leaves out of the changelog. The body names the limit and
  says that the code may not build. Finding and committing the changes gets
  30 seconds at most.
  - The claude step does this, and the push step must not: git runs commands named
    in the clone's git config, which the agent can write, and only the push step
    holds the push token.
  - Git uses an index of its own for it, so a lock left by a killed git command
    doesn't matter. Hooks, signing and background maintenance are off. A merge that
    was under way is concluded with both parents, conflict markers included.
    Ignored files stay out, even one that was staged with `git add -f`.
  - A path that git can't add, such as an unreadable file or a nested git
    repository without commits, is left out and the rest is committed
    (`git add --ignore-errors`, which then exits 1). A nested repository with
    commits goes in as a pointer to its commit, so its files are not saved.
  - Git's exit code can't say whether everything was saved: it is 0 for a nested
    repository with commits, and for a directory that git can't open. So the claude
    step reads `git status` after the add. If anything was left out, the outcome
    has both `saved` and `uncommitted`, and the comment says that some of the
    changes were saved. A submodule moved to another commit counts as left out
    too, because orthanc can't tell whether that commit exists anywhere else.
  - The comment and the commit don't name what was left out: the agent chose those
    names, and one could hold a secret. They go to the step's log.
  - If nothing could be added, or the commit can't be made, the changes are lost
    and the reason goes to the step's log. The run's own commits are still pushed.
    Any exit code of `git add` but 0 and 1 counts as that, such as 128 for a
    required filter that fails: git then leaves no index to commit from.
  - If the push is refused with that commit on top, the push step tries once more
    from its first parent, with every check again. A stray file that holds a
    credential, or an edit under `.github/workflows` or `.claude/`, must not cost the
    commits the agent made itself.
  - Other runs make no such commit, and push nothing at the usage limit. Planning
    pushes nothing at all. A retro that pushed there could be relaunched, add
    nothing new, and be reported as having found nothing.
  - A repo's own image with an older claude step makes no such commit. Its commits
    are still pushed.
- Which nodes a run may use is the installer's choice, through `agent.affinity`,
  which orthanc passes to the pod unchanged. The scheduler places a run by its
  500m CPU request, not by its use or the node's speed. In December 2026 that
  put run after run on a lab's slowest node, where a cold `go test ./...` took
  11 minutes instead of under 2, and builds hit the 45-minute cap.

**Why.** Each run gets a fresh workspace, and a crashed agent can't take the
controller down. An agent misled by text in an issue can change only what
lands on its own branch: it can't push elsewhere, move cards, post comments,
or reach other repositories. Branch protection alone would not stop a push to
another branch, but keeping the token away from the agent does.

The result becomes a public comment or a pull request description, so it can
leak a credential as easily as a commit can. The push step is the last one before
that, and it holds both credentials, so it knows what to look for. The path rule
is for a run that reads text from outside and pushes to a repository whose
`AGENTS.md` and `skills/` steer every later run: misled once, it could otherwise
mislead them all.

**Rules out.** Running agents inside the controller pod, and handing any
GitHub token to the container Claude runs in. Also rules out committing leftover
changes in the push step, and keeping them as a patch outside GitHub.

For the `finish` step's logs, it rules out three other fixes. The controller could
log the output again, but a run's logs link selects the run's own pod, so it still
wouldn't show it, and the agent's text would be in the controller's log. A sleep in
`finish`, or a wait before the result is handled, delays every result. Changing
the collector helps one installation only, and Alloy's one-minute cap is fixed in
its code.

## Runs are limited and queued

- At most `maxConcurrentRuns` agent Jobs are active at once (Helm value,
  default 2), across every board. The count comes from the labelled Jobs in
  the cluster, not from memory, so it holds across a restart. A suspended Job
  counts, so a half-launched run never lets an extra one through.
- A card that needs a launch waits for a free slot. Waiting cards start in the
  order they entered their lane, by the time of the move that put them there,
  then by issue number. The queue is rebuilt from the board on every poll.
- A card dragged into **Ready** stays in Ready until a slot is free. Then the
  move to Planning and the launch happen together. So an agent lane on the
  board always means an agent is on the card or about to start. Nothing is
  written to GitHub while a card waits; the log says `queued`.
- Hitting the Claude usage limit applies to the whole account, since every
  run shares one token. While any held Job's `orthanc.dev/retry-at` is in the
  future, nothing launches.
- A launch that GitHub refuses, such as a card it won't move from Ready to Planning,
  takes no slot and holds up no other card. Each poll tries it again.
- The order holds within one board. With several boards, the board polled
  first gets the free slots first.

**Why.** Every piece of state is a Job, a Job annotation or the board, so
"GitHub is the only state" still holds, with the cluster as the run record.

**Rules out.** A counter or queue kept in the controller, and a "Queued"
comment on each waiting card, which would add GitHub writes on every poll.

## A failed run is retried once, then blocked; a timeout is not retried

- A run fails when it crashes, times out, or ends with no result (no outcome
  line, no result, or an error in the outcome). So does a run whose result is of
  the wrong kind: `refinement` comes from Refining alone, and Refining returns
  nothing else but a question; `tickets` comes from Planning alone. A list of
  tickets that breaks a limit is no usable result either, and the reason names the
  ticket. A question, or a build that
  committed nothing, is a result, not a failure, and is never retried. Nor is
  a run held for the usage limit: it waits and relaunches without using up
  the retry.
- When `prepare`, `setup` or `claude` fails, the failure reason names that step
  and its exit code, read from the pod's init container statuses. `finish`
  never ran, so its logs are not read. The container's termination message is
  added only when the step could not start, since the agent can write it
  otherwise.
- A failure reason can carry text the agent wrote, so `<!--` is escaped in it.
  Otherwise the agent could place a marker ahead of orthanc's own and get
  retried forever.
- A build that committed nothing goes to **Blocked** with its summary, unless
  the issue's branch already has an open pull request. Then the summary goes on
  that pull request and the card returns to **PR Review**: the work is there to
  review, and Blocked would hide it.
- If the branch has commits that the base doesn't, and has never had a pull
  request, such a build opens one. An earlier run was stopped after it had pushed
  all the work, and this one's summary says that nothing is left to do. If the
  branch's pull request was closed or merged, the card still goes to **Blocked**.
- The first failure in a lane, unless it is a timeout, is retried at once:
  orthanc comments the reason and a link to the logs, retires the failed run,
  and launches a new run in the same lane on the same branch. A build's retry
  runs one tier up (see "The plan picks the build's tier"). The second
  failure posts the error and the logs link, and moves the card to **Blocked**.
- The count lives in a `retry` marker in that comment. It names the lane and
  the failed run. A failure is the second when orthanc's own comment carries a
  marker for the same lane, posted after the card's last move, naming a
  different run. Markers by anyone else are ignored. A marker naming the run
  now failing means the controller crashed between the comment and the new
  Job, so the retry is still owed.
- A human dragging the card back into the lane is a new move, which resets
  the count: they get a fresh retry.
- A run that times out moves its card straight to **Blocked**, whether or not an
  earlier failure was retried. The comment gives the time limit and suggests
  splitting the card. It carries no `retry` marker.
- A run timed out when its outcome says `timedOut`, because Claude was stopped
  ahead of the deadline, or when its Job failed with the reason
  `DeadlineExceeded`, because another step hung or a repo's own image has an
  older claude step that doesn't stop early. Both are read from their own
  field, never searched for in the failure text, which the agent can write.
- A Building run that times out leaves its work on the card's branch, but
  opens no pull request. The comment says whether the branch holds unfinished
  work, with a link, or why it doesn't, and whether uncommitted changes were
  saved, saved in part, or dropped, and why if their commit was refused. If the
  branch has an open pull request and commits were pushed, a comment there says
  that they are unfinished. When GitHub refuses that second comment, on a locked
  pull request for example, orthanc logs it and goes on.
- A run that fails after the card has moved is reported as a comment and
  isn't retried, since the human's move wins.
- Timeouts are set per lane. The default is 45 minutes and the cap is 50,
  under the life of the push token; a larger setting is clamped.

**Why.** Most failures are transient: a pod evicted, an API blip. One retry
absorbs those without a human. A build may also fail because its tier was too low. A second failure in a row is more likely to
need a person, and retrying again would burn subscription quota on a run that
keeps failing. Keeping the count in a comment keeps GitHub the only state.

A timeout isn't transient. The retry gets the same time limit. A Building retry
would start from the pushed commits, and would be told that the first run ran out
of time, but not which steps used it up. A Planning retry would start from nothing.
Either is likely to time out too. The fix is a smaller card, and choosing how to split it needs a
person. The cost is that a run that was only unlucky, on a slow node for
example, waits for someone to drag it back.

**Rules out.** Unlimited retries, retrying questions, empty builds and
timeouts, and a retry counter held in the controller's memory.

## Claude Code headless, on a subscription token

- The agent is `claude -p` with stream-json output. There is no
  runner abstraction for other agents.
- It signs in with a long-lived OAuth token from `claude setup-token`, kept in
  1Password. Hitting a usage limit puts the run on hold and retries it later.
  It doesn't count as a failure.
- A hold is detected in the `claude` step, which reads the stream-json `result`
  event: an error result whose `api_error` is `usage_limit_reached`, or whose
  `api_error_type` is `rate_limit_error` with status 429. The result text
  ("usage limit", "limit reached", "hit your limit") is a fallback for older
  Claude Code versions. The reset time is the result's `|<seconds>` suffix, else
  the latest rejected `rate_limit_event`'s `resetsAt`.
  The step writes `claude-status.json` itself after Claude exits, so the agent
  can't forge it, and exits 0. `finish` then reports a `usageLimit` outcome. It
  pushes a Building run's unfinished work, as at the time limit (see "Each run is
  a Job, and the agent only changes code"), and nothing for any other run. The run
  is held even if that push is refused. The comments say what became of the work,
  as after a timeout, and no pull request is opened. The controller annotates the finished Job with
  `orthanc.dev/retry-at` (the reset time plus a minute, else now plus
  `usageLimitBackoff`) and keeps it as the record. When that time passes it
  retires the run and launches again, through the queue. If the card moved
  meanwhile, it just retires the run. If the card moved before the hold was
  recorded and work was pushed, it first comments where that work is.
- Refining, Planning and the retro run on Opus 5.6 at medium effort, which bounds
  the cost of the subscription. A build's model and effort come from its tier (see
  "The plan picks the build's tier"). The repo's `.github/orthanc.yaml` overrides
  the model and the effort, per lane. Effort is passed as `claude --effort`. orthanc
  reads no labels, so the order is the repo file, then the tier or these defaults.
- Every run, the retro included, is shown up to 80,000 characters of a command's
  output. orthanc passes `bashOutputMaxChars` with `claude --settings`, which wins
  over the repo's own `.claude/settings.json`, so runs behave the same everywhere.
  Longer output becomes a 2 KB preview and a file path. The default is 30,000, and
  runs lost turns fetching outputs of 32 to 74 KB again. 80,000 characters are
  roughly 34,000 tokens. The maximum, 128,000, would make output that nobody
  needed cost far more.
- `BASH_MAX_OUTPUT_LENGTH` isn't used: in Claude Code 2.1.353, output over 30,000
  characters stays a preview whatever its value.
- A failed command's output is cut to that limit first, and then to about 10,000
  characters by dropping the middle. The higher limit keeps the real last lines,
  usually the error, but no setting we found shows more. So each built-in prompt
  says that output is cut, and to send a long check's output to a file.
- No test runs the real Claude Code, so an update could rename the setting
  unnoticed. If output under 80,000 characters comes back as a preview, check it
  again.

**Why.** Claude Code already honours each repo's `AGENTS.md`, skills and MCP
configuration. A subscription is a flat cost. An interface for other agents
would serve only a need nobody has yet.

**Rules out.** A custom agent loop on the raw API. Switching to an API key
needs only a different secret.

## The plan picks the build's tier

- A build runs at a tier: `hard`, `normal`, `small` or `mechanical`. The plan names
  one, with a reason in a line, and the person who approves the plan approves the
  tier too. The names and their order are fixed in code, because a retry needs an
  order and the planning prompt describes each one.
- The plan never names a model. The controller's `tiers` setting maps each tier to a
  model and an effort, over built-in defaults, one field at a time. An unknown tier
  there stops the controller at start. A repo's `.github/orthanc.yaml` can't define
  tiers, but a model or effort it sets for Building goes before the tier's, each by
  itself.
- orthanc writes the tier as the first line of the plan comment, below the header,
  and reads the line back when the build launches. So a person changes the tier by
  editing a word, with no new planning run. The plan's marker records that orthanc
  wrote such a line, and only the first text below the header can be it: a plan can
  say "Build tier:" itself. The line is left out of `plan.md`. A new Planning run is
  told the current tier, so that a person's edit isn't lost. If an edit left the line
  unreadable, the run is told that instead, and says so in its reason: the new plan
  replaces the line, so nothing else would. It is told nothing of a `normal` that
  orthanc wrote because the plan named no tier, since nobody chose that.
- **Each ticket of a split has a tier of its own,** in the same kind of line. In the split
  it is below the ticket's blockers, or above them if a person swapped the two. Approving
  the split makes it the first line of the ticket's description, as the person left it.
  The ticket's build reads it from there and leaves it out of `plan.md`. The
  description is already the ticket's plan, and a person can see and edit the tier in it.
  Once the ticket has a plan comment, that comment's tier counts instead, even if it
  names none.
- The split's plan marker, and each ticket's entry in the record on the parent, say that
  orthanc wrote the line. Without that, a description that starts with "Build tier:" is
  only text, and the build is `normal`, as for tickets from before this.
- A ticket's line that an edit of the split broke or removed doesn't stop the approval.
  orthanc writes `normal` in the description, with what the line said. By the time of the
  build that is a line like any other, so the finished record comment lists these tickets too.
  Their entries in the record hold what to say, so a restart doesn't lose it.
- Whatever can't be read is `normal`: no plan, a plan or a ticket from before tiers, no
  tier named, a name that isn't one, or a line that an edit broke or removed. The plan
  comment or the build's start comment says so when something was wrong. A bad name never fails a run or a split.
- The name and the reason are the agent's text. They are cut to one line and a
  length, and escaped so that they can't hold a marker.
- The retry of a failed build runs one tier up, and `hard` stays `hard`. Nothing is
  carried over from the failed Job, which is retired before the next one starts. At
  each launch the tier is the plan's, plus a step if orthanc's own `retry` marker for
  Building is newer than the card's last move. So a crash in between loses nothing, a
  relaunch after a usage-limit hold keeps its tier, and a new move starts again from
  the plan's.
- The Job carries both tiers, as `orthanc.dev/tier` (what it runs at) and
  `orthanc.dev/plan-tier` (what the plan chose).

**Why.** Some builds are small and fully specified, and some are hard. The planner has
read the issue and the code by then, so it can tell. The mapping is out of an agent's
reach, because an agent's pull request can change the repo's file. The retry moves up
because a build that failed may have had too little model. That also makes the retry of
a lost pod dearer, which is the price of a simple rule.

**Rules out.** A separate run that classifies cards: it would judge before anyone had
read the code, and add a Job to every card. Also a model named by a plan, a label for the
tier, and a ticket's tier kept only in the parent's record, where nobody would see it.

## Every run starts a fresh session

- Feedback on a plan or PR starts a new Claude session. The context is rebuilt
  from GitHub: the issue, its comments, the plan comment and the last question.
- A Building run whose branch has an open pull request also gets
  `/context/pr.md` and `/context/pr.diff`. The first holds the PR's comments,
  reviews and inline review comments, resolved threads included.
- `pr.md` also quotes the PR's description, when orthanc's App or an allowlisted
  person opened the PR. It is usually the summary of the run that opened it: its
  test evidence, its departures from the plan and its open points. The file and
  the prompt call it claims to check, not feedback, because an agent wrote it and
  later commits may have outdated it. Every line is quoted and any `<!--` is
  escaped, so a heading in it can't pass for a person's comment, nor a copied
  marker for orthanc's. A retro's `pr.md` holds it too.
- `/context/remaining-checks.md` holds the list of checks to do after the merge, as
  the branch's newest pull request shows it when the run starts, ticks and edits
  included. That pull request can be open, merged or closed. The file's first line names
  it and its state. Only Building gets the file, and only if orthanc opened the pull
  request. If the list's end marker is gone, all that follows the start is given. A
  build's `pr.md` leaves the list out and points to the file.
- Apart from that description and the issues orthanc created, only allowlisted
  authors' text goes into the context, and orthanc's own
  comments never do, even if the App is on the allowlist. The plan, the
  last question and, for Refining and Planning only, the last proposal are the exceptions, and
  each has its own file. These are found by
  the marker on a comment orthanc wrote; a copy in anyone else's comment is
  ignored.
- A build of a ticket that orthanc created from a split gets the ticket's
  description as `/context/plan.md`, as it reads when the run starts, until the
  ticket has a plan comment of its own (see "A split is created only once a person
  approves it"). orthanc leaves out the tier line it wrote at the top. The ticket's
  retro gets the same. An issue is a ticket only if a split's record on its parent lists it. Planning and Refining don't: their prompts
  call the plan an earlier run's.
- A split comes back to Planning in `plan.md`, as the reason and the tickets,
  without its hidden markers.
- `/context/tickets.md` holds the tickets that earlier splits of the issue created, as
  they are when the run starts. Only Planning gets it, and only once there are some.
  It is an index of number, state and title, then the descriptions, newest first. Text
  by an author who isn't allowlisted, and isn't orthanc's App, is left out.
  The file is at most 256 KiB, or less if the rest leaves less room. A
  description that doesn't fit is left out whole, and the index says so.
- The plan comes back whole, whatever it contains. orthanc removes only its own
  header, its tier line, its own marker (the comment's last plan marker) and its footer, and
  the footer only where it ends the comment. A `---` line or a quoted footer
  inside the plan stays. A footer that orthanc doesn't recognise, or one with a
  note added below it, stays too, and so does the note.
- `/context/question.md` holds the question orthanc last posted for the lane,
  and when. The comments after it in `issue.md` are the answer. The question's
  marker records the lane and which run's plan was current, and the question is
  left out once the plan is another run's. Comment times can't show that: a
  revised plan edits the first plan's comment, which keeps its creation time.
- A Refining question is also closed by a proposal posted after it.
- `/context/refinement.md` holds the last proposal, and when it was posted. Only
  Refining and Planning get it (see "Refining proposes a description in a comment"). If an
  edit removed its end marker, all that follows is kept.
- The prompt says how long the run has, when Claude is stopped, and how many CPUs it
  has. The limit is the one its Job gets.
- If the lane's last run on the issue failed, timed out or hit the usage limit, the
  prompt has a short note: how that run ended, where its work is, and what to do
  differently. It comes only from that run's record (see "A card's total comes from
  its runs' start comments"), in fixed sentences. The failure's reason is left out,
  because it can hold text the agent wrote. Without a recorded end there is no note.
- The agent's question, like a proposal, sits between two markers, and any `<!--` in it is
  escaped, so text that quotes a marker can't be read as one.
- The diff is at most 256 KiB, and less when the rest of the context leaves
  less room under the 900 KiB limit for the whole. A cut diff says so on its
  first line and gives the `git diff` command for all of it, which works in the
  clone without a token. So does the file for a diff GitHub finds too large to
  serve. Only the diff, the lists a Refining run gets and `tickets.md` are ever cut: a discussion that is over the limit by
  itself stops the launch with an error in the log. A retro's cut diff only says
  that the rest isn't available, because its clone is of another repository.
- If GitHub can't return the PR's discussion or diff, or a ticket of an earlier split,
  the run doesn't start, and the next poll tries again. A ticket that was deleted or
  transferred is listed as gone instead.

**Why.** It keeps GitHub as the only memory. Context stays bounded instead of
growing with every round. A run that starts without the review finds nothing
to do and blocks the card, so a missing review must not pass unnoticed. A
rebuild that didn't see the PR's description repeated checks already done and
dropped a departure from the plan that the first run had reported. An
answer such as "the second one" means nothing without its question. A person
approves the plan they see in the comment, so the run must build from all of
it: an extra footer does no harm, and a missing half does. A run that doesn't know
its time limit, or how the last one ended, can spend its time on the same slow
steps. A few fixed sentences tell it that without bringing the old session back.

**Rules out.** `--resume` and storing transcripts on a volume.

## Transcripts are kept in the cluster for the retro

- A run's log goes when its Job does, but a retro needs the logs of all of a
  card's runs. With `retro.enabled` on, the controller copies each run's
  `claude` log, gzipped, into a ConfigMap named `<job name>-transcript`. It has
  no owner, so it outlives the Job. It is off by default. Only the retro reads
  the copies.
- A run can be given saved transcripts. They are mounted read-only at
  `/transcripts`, one `<run>.jsonl.gz` each, in the `claude` container only. The
  kubelet mounts the ConfigMaps, so the controller never reads the logs. They
  don't go in the run's context ConfigMap, because one transcript can fill it.
  Each is optional: one with no log, or deleted before the pod starts, is a
  missing file and doesn't stop the pod. Only a retro is given any.
- They show that a retro is owed, and nothing else is decided from them. Losing
  one changes nothing on the board, so "GitHub is the only state" still holds. A
  card that loses all of them gets no retro.
- A run is saved at the first poll that sees it finished, or just before its Job
  is deleted if it is cancelled while running. Waiting until the run is retired in
  every case would lose some: a run waiting to be relaunched keeps its Job until it
  can start, which can take longer than the 24 hours Kubernetes keeps a finished
  Job.
- A failed save is logged and never holds up a card. Polling is single-threaded,
  so reading a log gets 10 seconds and writing the copy another 5, and a run is
  tried once per poll. A write that failed is tried again only until the run is
  retired or cancelled.
- The first copy stays. A log that can't be read, or not to its end, is recorded
  with the reason in `orthanc.dev/transcript-error`, along with the whole lines
  that were read.
- A copy holds at most 900 KiB compressed, from at most 64 MiB of log with lines
  of at most 8 MiB: a ConfigMap holds 1 MiB, and the controller has 256 MiB of
  memory. A longer log keeps its start, ends at a whole line, and says so in
  `orthanc.dev/transcript-cut`.
- Each poll lists the board's transcripts. One is deleted once 80 usable reads of
  the board in a row have had no card for its issue, about an hour at the default
  `pollInterval`. One read isn't enough: GitHub once returned an empty board, with
  no error, between two full ones, and every saved transcript was deleted. The
  controller counts in memory, for each board by itself. A read that shows the card
  ends its count. The count only delays a delete, so a restart, which starts it
  again, does no harm. The number is a constant, because nobody needs to tune it.
- A transcript's age is never used, because a pull request can stay open for weeks.
  GitHub leaves archived cards out of a board's items, so archiving a card
  deletes its transcripts too. A read isn't usable, so it deletes nothing and
  counts for no missing card, while GitHub hides the content of any item, since
  lost access would look like removed cards. Nor is it when the items read don't
  match the board's item count: a card dragged between pages while the board is
  read can be on neither. The list asks for metadata only, so the logs aren't
  downloaded.
- A card's transcripts are also deleted once its retro has ended. That needs a merged
  pull request and orthanc's own marker, so an empty answer can't cause it.
- They are deleted too when the card is in Done and 80 lookups in a row found none of
  its pull requests merged or open. One lookup isn't enough, for the same reason as
  one board read: a single wrong answer would cost a merged card its retro.
  - A lookup that finds a merged or an open one starts the count again, and so does a
    board read that shows the card in another lane. Otherwise a card that went back to
    Building could lose its new transcripts to one wrong answer. A failed lookup
    changes nothing.
  - The count is in memory, for each board and card. A restart starts it again, which
    only delays the delete. A controller that restarts more often than every 80
    lookups never gets to it.
  - Cards are looked up only while a retro could start, so 80 lookups can take longer
    than an hour.
- **What is lost.** A run that hits its time limit usually leaves only a record
  that its log is missing, because Kubernetes deletes the pod of a Job past its
  deadline. A transcript is also lost if the controller is down, or every write
  fails, until the Job expires, or if the card leaves the board before its run is
  handled. The kubelet rotates long container logs (at 10 MiB by default) and
  serves only the newest file, so a very long run can lose its start. Loki, if
  the cluster has it, may still have these.
- **Who can read them.** Anyone who can read ConfigMaps in the namespace, which
  Kubernetes' built-in `view` role allows, as it does pod logs. A transcript can
  quote the lab's private context or a credential the agent printed, and it now
  stays for as long as the card does. Agent pods have no service account token,
  so an agent reads only the transcripts its run was given.
- With the value on, the controller may also `list` and `delete` ConfigMaps. RBAC
  can't filter by label, so that covers every ConfigMap in the namespace. The
  code deletes only ones it listed by the transcript labels, by UID.

**Why.** The controller can already reach the Kubernetes API. Reading from Loki
would need its address, credentials and a new egress rule, and would tie the
retro to one logging setup. A finalizer on the Job would close the 24-hour gap,
but it changes every Job and could leave one stuck.

Skipping the cleanup only when a read is empty would miss a read that is just
short, and would never clean up a board that was really emptied. Asking GitHub
about each missing card would ask the service that had just answered wrongly.
Waiting an hour by the clock could delete after two wrong reads with failed ones
between them.

orthanc's own record of a run doesn't overrule an empty answer about pull requests. It
says whether the run pushed, not whether anything merged, so a card whose branch never
got a pull request would keep its transcripts for good.

**Rules out.** Reading transcripts from Loki, deleting them by age, and deleting
one because a single read lacked its card or a single lookup found no merged pull
request.

## A retro writes to the lab's context repository

- With `retro.enabled` on, a card in Done with a merged pull request gets one more
  run, in the lane name `Retro`, which is not a column. It reads the card's
  transcripts, issue, plan and merged pull request, and opens a pull request on
  the `labContext` repository. It never moves the card. `retro.enabled` without
  `labContext` stops the controller at startup.
- **What it may do.** It clones and pushes to the context repository, with a token
  for that one alone, on the branch `orthanc/retro-<repo>-<issue>`. It may change
  only the card repository's directory and the Markdown files at the root, never
  `AGENTS.md` or `skills/`. It uses none of the card repository's settings, prompts
  or images.
- **A person merging is the control on what later runs are told.** The allowlist
  can't filter a transcript, which holds web pages and command output, so a retro
  can be misled. Nothing it writes reaches another run until a person merges it.
- **GitHub doesn't enforce that.** `main` in a private repository can't be
  protected on the organization's free plan. That only the named branch is pushed
  is a rule in orthanc's code: the push step alone holds the token, and pushes
  that one branch.
- **Every finding gets one destination**, the first that fits: a proposed test, check
  or setting for a mistake a machine can catch; a proposed change to a prompt or the
  repository's `AGENTS.md` for a habit that at least two cards showed; a subject page
  in `<repo>/` for a fact a later run needs; the dated page only for the rest. The
  retro prompt holds the table.
- **It looks for repeats.** It searches the earlier dated pages of every repository for
  the same cause, because they share the built-in prompts.
  When a fix was merged and had reached the run, the retro says that it didn't work
  and proposes something else. When it can't tell, it says that instead.
- **Dated pages are a record for later retros, not for other runs.** Every finding is
  on one, in a fixed form, even when it only leads to a proposal. No other run is
  given them (see "Runs get the lab's shared context").
- **It proposes changes as data**, in its result's `proposals`, and merging the pull
  request creates issues from them (see "Merging a retro creates the issues it
  proposes"). It is given the card repository's open issues in `/context/issues.md`,
  filtered as for Refining, so that it can say which proposals are already tracked.
  The list gets at most half of the free context, so that the diff keeps room.
- **The rules for pages are in the prompt, not in code.** Subject pages stay under
  12 KB each. The person merging checks that, and the 256 KiB budget is the hard stop.
- **What survives a restart.** Saved transcripts show that a retro is owed, its Job that
  one is under way, and a `retro` marker in orthanc's own comment on the issue that
  it is done. So a restart at any step neither loses a retro nor runs a second one.
  The pull request is looked up by every branch the transcripts name, because
  renaming an issue changes its branch. While one is open and none is merged, the
  card waits, with no time limit.
- **Cards go first.** At most one retro starts in a poll, after every waiting card,
  and only when no other retro is left. One that is held, or that has finished
  and isn't handled yet, counts. The card that has been in Done longest goes first.
  A card held back only by its repository's invalid config doesn't stop retros. Nor
  does one whose launch GitHub refused, since that may never start. A launch that
  failed in a way that can pass still goes first.
- Retro Jobs are taken out before runs are matched to cards, so the rule that
  cancels runs on closed issues never sees them. A suspended retro Job is left over
  from a crash, because polls run one at a time and the Deployment uses `Recreate`,
  so it is deleted and the retro is started again.
- **Ending.** The pull request is opened or found, then the issue gets its comment
  with the marker, then the run is retired. A retro that fails, times out or asks a
  question isn't retried. One that hits the usage limit is held like any run, and
  then queues again. A timed-out retro may leave a branch with unfinished work: no
  pull request is opened, and the controller's log names the branch.
- **Nothing it found reaches the issue or the logs.** The context repository is
  private, and the issue may be public. The comment is fixed text, with a link to
  the pull request and one to the logs. The controller doesn't log the result or
  the reason a retro failed, and logs GitHub's errors about the retro's pull
  request by status code, because their message can repeat what was sent. The run's
  own logs have the details.

**Why.** What a card's runs learned the hard way is lost with their sessions,
and the next card pays for it again. A pull request gives it to later runs with a
person in between. Retrying a failed retro would spend a run on something no card
waits for.

A check comes first because it can't be overlooked, and advice can. A prompt change
needs two cards, meaning two issues, because every run pays for a longer prompt and
one card may be a one-off. The first card's finding waits on its dated page, where
the next retro can find it. The form's `Problem` line describes the kind of mistake
without the card's names, so that a repeat in other words can be matched. A proposal
is on the dated page too because a retro without a commit opens no pull request, and
a later retro can't read the pull request's description.

**Rules out.** A retro that merges its own pull request, edits `AGENTS.md`, or
starts from anything but a finished card.

## Merging a retro creates the issues it proposes

- When a person on the allowlist merges a retro's pull request, orthanc creates one
  issue in the card's repository for each proposal in its description, edits included,
  with the card in Backlog. Nothing moves it on from there.
- **orthanc writes the list, not the agent.** At most 5 proposals and 24 KiB of text
  are used. What is over that, or can't be decoded, is left out and the description says
  so. Failing the run instead would lose the findings, because a retro isn't retried.
  Only the findings are cut when a description is too long.
- **Only a proposal for the card's repository gets a hidden marker, and only one with a
  marker is created.** One for another repository, or with a name that isn't
  `owner/name`, is listed for a person to file. So is one that an open issue covers. A
  mistake in the name never publishes anything.
- **The person merging is the control on what is published.** The context repository can
  be private and the target public, and orthanc can't tell if a proposal repeats a
  note. The description warns about it above the list.
- **What counts as a merged retro.** GitHub says that a bot wrote the pull request, with
  orthanc's login. Its branch is `orthanc/retro-<repo>-<issue>` in the context
  repository itself, for a repository on the board. The card comes from the branch,
  because anyone with write access can edit the description. `merged_by` is on the
  allowlist. If it isn't, the record says so and nothing is ever created.
- **orthanc finds merges by listing the context repository's closed pull requests**, the
  latest update first, once per board and poll. That repository is on no board, and
  the card may be archived by then. The engine remembers in memory how far it has
  looked, and which descriptions it has dealt with. That is only a cache: after a
  restart it looks at them all again. It compares descriptions, not update times,
  because its own comments change those.
- **The record is a comment on the pull request**, not on the card, which can be public.
  As for a split, it is written before each issue is created and again after it.
- **After a crash, the missing issue is told by its number.** The record holds the newest
  number in use before it was created. It is the first issue above that which orthanc's
  App wrote and that has no parent. Its title and description aren't looked at, because a
  person may have edited them. This works only if nothing else like it is created
  meanwhile, so one repository has at most one such issue: it is looked for, and the
  record brought up to date, before anything else is created there. If a record can't be
  read or saved, the repository waits for the next poll.
- **There is no parent, milestone or "blocked by" link.** The card is closed, and a
  sub-issue would look like a split's ticket.
- **Such an issue is not an approved plan.** An agent that read logs full of untrusted
  text wrote it, and a person approved filing it, not building it. Its text still reaches
  later runs as an issue's (see "Only allowlisted authors reach an agent").
- An edit that can't be read creates nothing more, with one comment that says what is
  wrong. When GitHub answers 403, 404, 410 or 422 to a creation, one comment gives the
  status, and that proposal and those after it wait until the description changes or
  orthanc restarts. A rate limit or any other error is retried on the next poll. The log
  has GitHub's errors by status code only.
- With `retro.enabled` off, nothing is created. Merged proposals wait until it is on.

**Why.** Merging is already a person's decision about the findings, and a proposal that
someone has to copy into an issue is mostly forgotten. orthanc writes the issues because
the agent holds no token, and because a person then sees each one first.

**What it doesn't cover.** Deleting the record comment has the issues created again. So
does deleting an unrecorded issue, or giving it a parent, between a crash and the next
poll. If someone then removes the whole list, its end marker included, that issue
gets no card. Edits to the description aren't attributed, even between the merge and the
next poll. Two open retros can propose the same thing. Two boards whose repositories share a
name under different owners would both match a retro's branch; such retros share a
branch and a directory already.

**Rules out.** An agent that files issues, creating them before the merge, and a list of
proposals on a public card.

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
- The description of an issue that orthanc's own App created counts too. orthanc
  creates issues only from a split that an allowlisted person approved, or from a retro
  that one merged. The check is on the issue's author, which no edit changes. A marker or a
  parent link doesn't count: anyone can copy the first, and removing the second
  would hide the ticket's text.
- The description of a pull request that orthanc's App opened counts too, by the
  same check on the author. An agent wrote it, so it reaches a later run only as quoted
  claims to check (see "Every run starts a fresh session"). Its list of remaining checks
  is the exception: a build gets that in a file of its own, as work to account for.
- For an issue, that lets the text in. It doesn't make it an approved plan: only a
  split's record does (see "A split is created only once a person approves it").
- orthanc takes an issue, a comment, a pull request or a card move as its own only
  when GitHub says a bot did it and the login is its App's. A person can have a
  login like the App's name. They are treated like anyone else: markers in their
  comments are ignored, and their words and moves count only if they are on the
  allowlist. GitHub gives the account's type on every read, so orthanc stores
  nothing about it.
- Edits aren't attributed. Someone with write access can edit an allowlisted
  person's text, a plan, a ticket or a pull request's description, with its list of
  remaining checks, and orthanc doesn't check who did. Each of them can reach a run that way.

**Why.** Text is the only way to steer an agent, so text from strangers is
prompt injection. The rule holds even if a repo becomes public.

**Rules out.** Acting on outside contributors' issues without a human first
copying or restating them.

## Config and prompts come from the default branch

- Each target repo can carry `.github/orthanc.yaml`, which sets the agent
  lanes' models, efforts, timeouts and prompt files, and an `agentImage`. It can't
  define build tiers, which are the controller's setting. It does not
  list lanes: they are built in, and later come from the board (#15). orthanc
  reads it, and the prompts, only from the default branch, at the head commit,
  with conditional requests. Built-in defaults apply when the file or a prompt
  is missing.
- A run's settings are fixed when it launches, and the commit they came from
  is the Job's `orthanc.dev/config-sha` annotation (and the lab context's, `orthanc.dev/context-sha`). A repo prompt is appended
  to the built-in one, never replacing it, so the result-file contract stays
  with orthanc.
- `agentImage` replaces only the `setup` and `claude` containers. `prepare` and `finish`
  always use orthanc's image, so a repo's image never sees the push token. It
  must be pinned by digest and is as trusted as the default branch.
- An invalid file stops new launches for that repo (cards wait in their lane;
  runs going are unaffected). The error is logged once per commit and
  `orthanc_repo_config_valid{repo}` is 0.

**Why.** If config were read from the agent's branch, an agent could rewrite
its own instructions in its own pull request. Claude Code reads `.claude/` and
`.mcp.json` from the branch itself, so the push step refuses changes to those (see
"Each run is a Job, and the agent only changes code").

**Rules out.** Per-branch or per-PR config.

## Runs get the lab's shared context

- When the `labContext` value names a repository, the controller reads it at
  launch, from its default branch, through the same installation client the
  board uses, and gives the run a read-only copy: the root Markdown files at
  `/context/lab/`, the target repo's own directory, except its `retros/`, at
  `/context/lab/<repo>/`, and `skills/` at `~/.claude/skills`. Everything else
  is left out: other repos' directories, symlinks and submodules. With the value
  empty, the Job is built as it was.
- The files travel in the run's ConfigMap, under generated keys, and are
  mounted only in the `claude` container. `lab/` is a subdirectory of the one
  `/context` volume, and `skills/` is a second, read-only volume over the same
  ConfigMap, with an `emptyDir` at `~/.claude` so Claude Code can still write
  its own state there. `setup` mounts that `emptyDir` too, so what a setup
  script writes to `~/.claude` is there when Claude starts, but it gets neither
  the files nor the skills. `prepare` and `finish` get none of it. No token
  goes into the pod.
- The tree is read once per commit, and the 256 KiB budget is applied from the
  tree's sizes before any file is fetched. If the repository can't be read, or
  the selected files are over budget, launches in that repo wait, as they do for
  an invalid repo config, and the next poll tries again. The error is logged once.
  Logs never carry file contents.
- **Nothing in `<repo>/retros/` is given to these runs**, even when it would fit, and it
  doesn't count towards the budget. The built-in prompts tell the agent to carry on
  without a dated page that another page links to. The pages stay in the context
  repository permanently, where a retro has them in its clone. A lesson that every
  run must get belongs in `<repo>/` outside `retros/`.
- The commit the files were read at is the Job's `orthanc.dev/context-sha`
  annotation.
- When `lab/AGENTS.md` exists, the built-in prompts tell the agent to read it
  first, and to restate what it needs in plans, commits and pull requests
  without quoting or linking to it.

**Why.** The files come from the context repo's default branch for the same
reason config does: a run can't rewrite its own instructions. They come
through the ConfigMap because the agent holds no GitHub token and shouldn't
start to. Only `claude` gets them because nothing else needs them, and
`finish` holds the push token. The context repo is private and orthanc's
repos may be public, so the prompts ask the agent to keep what it learns out
of anything that lands in them. The budget keeps room under the ConfigMap's
1 MiB limit for the issue and the diff, and a missing context fails loudly
instead of starting a run without it unnoticed. Dated retro pages are kept out
because few runs opened them, and they age: many of their findings were fixed, but
every run was still given the whole page. Each retro can also add one, so in time
they would fill the budget. The retro moves what lasts to the pages that runs do
open.

**Rules out.** Fetching the context inside the pod, reading it from an agent's
branch, and deleting retro pages to make room.

## The shared skills are Matt Pocock's, not Superpowers

- The built-in prompts name three of Matt Pocock's skills: `tdd`,
  `codebase-design` and `diagnosing-bugs`. Planning uses the first two to
  choose where to test. Building uses `tdd` for the change and
  `diagnosing-bugs` when something is broken.
- The skills expect a person in the session, and a run has none. The approved
  plan answers for the user. Where it is silent, the agent decides and says so
  in the summary. It ends the run with a question only when it needs something
  only a person can give, such as a way to reproduce a bug.
- The prompts say "if you have" the skill, whatever `labContext` is set to. A
  run without the skills still reads sensibly, and a repo can ship its own in
  `.claude/skills`, which the controller doesn't see.

**Why.** Superpowers is a whole workflow. It makes every skill mandatory and
brings its own steps to brainstorm, plan, execute and finish a branch, which
orthanc's lanes already are. It also saves plans in the repo, while orthanc
keeps them in issue comments. One idea was taken from it: every claim names
the command behind it, which the building prompt asks for.

**Rules out.** Installing Superpowers, and shared skills that can't work
without a person in the session.

## One repository per board, with values keyed by board

- The Helm values list boards, each with a list of repos. For now a board may
  list only one repo.

**Why.** Lanes are the board's, not the repo's: today the built-in pipeline,
later defined per board (#15). A board shared by repos would also share one
set of lanes, so what is left to settle is how per-repo values (models,
timeouts, prompts, images) and the one concurrency limit behave across
repos, and a repo's invalid file must not stall the others' cards. Keying the
values by board lets shared boards arrive as a code change, not a config
break.

**Rules out.** Shared boards until per-repo values on a shared board are
defined.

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
- Unfinished commits can appear on a public branch, in orthanc and in every public
  repository it works on. A Building run stopped at a limit pushes everything in its
  clone that isn't ignored, which can include stray files such as a debug dump. The
  credential scan looks only for the run's own credentials. So a repository should
  ignore what must never be published.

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
- The release PR is opened by GitHub Actions. CI doesn't start by itself on a PR
  that a workflow's token opened or updated: the run waits until a person presses
  **Approve workflows to run** on the PR. Each update by release-please needs that
  again. Once `check` has passed, the PR can join the merge queue: see
  [Pull requests merge through a merge queue](#pull-requests-merge-through-a-merge-queue).

**Why.** Versions and changelogs come from the commits, so nobody has to tag
releases by hand. Opening the release PR as the Actions bot keeps the App's
private key out of Actions secrets.

**Rules out.** Hand-made tags, and deploying from `:latest`.

## Card moves are attributed from the issue timeline

- The board doesn't record who set an item's Status. Each issue's timeline
  does: a `ProjectV2ItemStatusChangedEvent` with the actor, the old and new
  Status, and the project. The poller reads the latest such event for this
  board in the same query as the board.
- A move is orthanc's own only if GitHub also says that the actor is a bot: see
  [Only allowlisted authors reach an agent](#only-allowlisted-authors-reach-an-agent).
- A card with no recorded move is treated as untrusted. That covers a card
  added straight into a lane, where no Status change happened. It waits until
  an allowlisted person moves it.

**Why.** The allowlist has to cover card moves as well as text, otherwise
anyone with write access could start an agent by dragging a card. Polling
means there is no webhook `sender` to read, but the timeline gives the same
information.

**Rules out.** Acting on a card's lane without knowing who put it there.

## The agent image downloads its tools

- The `tools` stage of `build/agent/Dockerfile` downloads the golangci-lint and
  ko release archives (linux/amd64) and checks each against the checksum file
  from the same release. A mismatch fails the build. The final stage runs both
  binaries, so one that can't run there fails it too.
- The `helm` stage downloads helm's release archive (linux/amd64 or arm64) and
  checks it against a checksum pinned in the Dockerfile. The final stage runs
  helm too.
- The two stages' only inputs are the pinned base image, the tool versions and
  helm's checksums, so a source change doesn't rebuild them. A bump to
  golangci-lint or ko changes only the version; a bump to helm changes its
  checksums too.
- Bumps come from Renovate, which reads the `# renovate:` comment above each
  tool's `ARG`. A helm bump waits for a person: see
  [Renovate updates the dependencies](#renovate-updates-the-dependencies).
- For golangci-lint and ko, the checksums catch a corrupt or mismatched
  download, not a compromised release: both files come from the same place.
  helm's pinned checksum also catches an archive replaced after the pin.
- CI builds the image with `make agent-image` and keeps no Docker layers
  between runs. `RUN --mount=type=cache` speeds only local builds of
  `orthanc-agent`.
- The `warm` stage compiles orthanc and its dependencies twice, with and without
  the race detector, on every source change: see
  [A setup step downloads dependencies](#a-setup-step-downloads-dependencies).
  In an agent pod with 2 CPUs those compiles take six and a half minutes or more.
- A layer cache (`type=gha`) was considered and left out (#54). With the tools
  downloaded, the step took 64–71s, down from 112–182s. `orthanc-agent` would
  still compile on every source change. The step is now a job of its own: see
  [CI runs parallel jobs behind `check`](#ci-runs-parallel-jobs-behind-check).
  Those times are from before the `warm` stage, which probably makes this CI's
  slowest job. If it holds up pull requests, reconsider the cache in an issue of
  its own.

**Why.** Before the downloads, CI compiled golangci-lint and ko on every run,
with no layer cache: 96s of a 126s image build. Downloading and checking the
archives takes seconds.

**Rules out.** Compiling the tools in the image, and putting `COPY . .` before
them.

## CI runs parallel jobs behind `check`

- `ci.yml` runs four jobs side by side: `go` (tests, chart and lint), `docs`,
  `image` and `agent-image`. A fifth, `check`, needs all of them and is the one
  required status on `main`.
- `check` runs with `if: always()` and fails unless every result is `success`.
  A failed, cancelled or skipped job fails it. Tests in `internal/docscheck`
  fail if a job is left out of its `needs`, if `always()` goes, or if a job
  sets `continue-on-error`. They also run its script against each result.
- Tests, chart and lint stay in one job because they share a Go build cache.
- setup-go owns the host Go cache (`GOMODCACHE`, `GOCACHE`) in `go` and
  `image`. `image` adds `.ko.yaml` to `cache-dependency-path`, which gives it a
  cache key of its own.
- Both jobs reset Go's `trim.txt` after the cache is restored. Go deletes
  entries unused for 5 days, checking at most once a day, so it would empty an
  older cache partway through the job (#66). A test in `internal/docscheck`
  fails unless the step straight after each setup-go resets it, and runs that
  step against an old cache and a cold one.

**Why.** The steps don't depend on each other, but one job ran them in turn:
315s in a typical run on 2026-12-26, of which the controller image took 108s.
In parallel, a run takes as long as its slowest job. GitHub counts a skipped
required check as a pass, and without `always()` a failed job would skip
`check`. A cache is saved once per key, by the first job to finish. If the two
Go jobs shared a key, `image` could save a cache without the race-detector
builds, and tests would stay slow until the key changed.

**Rules out.** Making each job a required status, which would tie the branch
rules to the job names, and `continue-on-error` in `ci.yml`. The cost is more
runner time in total, because each job repeats its own setup.

## Pull requests merge through a merge queue

- Once a person has turned the queue on (#198), `main` takes pull requests only
  through GitHub's merge queue. An approved pull request is added to the queue
  instead of merged. GitHub combines it with `main` and the pull requests ahead of
  it on a temporary branch, runs CI there, and merges it if `check` passes. If
  `check` fails, the pull request leaves the queue unmerged.
- The queue's merge method is a merge commit, and `check` is its required status.
  Both are settings on `main` in GitHub, which no file here records.
- The queue needs `ci.yml` to run on `merge_group`. Without that trigger, `check`
  never reports for a queued pull request and nothing merges. So the trigger has to
  be on `main` before the queue is turned on, and the queue has to be turned off
  before the trigger is removed.
- Queued runs don't cancel each other. The concurrency group in `ci.yml` is the
  pull request's number, which a queued run doesn't have, so it falls back to the
  run's own ID. A test in `internal/docscheck` fails if that changes.
- The release pull request goes through the queue too, after a person starts its
  CI: see [Releases come from release-please](#releases-come-from-release-please).

**Why.** CI on a pull request doesn't cover what other open pull requests change.
Twice, two pull requests that merged cleanly in git failed tests once combined: #176
with #180, and #157 with #178. Trial merges by hand found both. Without the queue, CI
would first test such a pair on `main`, after the merge.

**Rules out.** Requiring branches to be up to date with `main`. Every merge would
then mean updating every other open branch, and each update dismisses that pull
request's approval. The cost of the queue is that each merge waits for a full CI
run, about five minutes, mostly for `agent-image`.

## Renovate updates the dependencies

- `renovate.json` covers the Go modules, `website/`, the GitHub Actions (pinned
  by commit) and the agent image. The homelab Renovate instance runs it, and
  opens pull requests weekly.
- Two custom managers find the tool versions Renovate doesn't recognise by
  itself: each `ARG *_VERSION` in the agent Dockerfile, through the
  `# renovate:` comment above it, and ko in the workflows. A test fails if a
  tool has no comment.
- ko and golangci-lint are pinned in the Dockerfile and in the workflows. Each
  has one dependency name everywhere, so it moves in one pull request. A test
  fails if its versions differ.
- helm's checksums are pinned in the Dockerfile and Renovate can't work them
  out. A new helm version is only listed on Renovate's dashboard issue until a
  person ticks it. The pull request then changes just the version, and the
  agent image build fails until a person pushes the new checksums to it.
- What ships in an image is `fix(deps)`, so release-please releases it: direct
  Go modules, everything in the agent Dockerfile, and ko and golangci-lint
  wherever they are pinned. `website/` and the Actions are `chore(deps)`.
- Nothing merges by itself. A person merges each update.

**Why.** Dependabot can't read a version from an `ARG` or an action's input, so
it would miss the tools, and the homelab already runs Renovate. Homelab pins an
exact chart version, so a new Claude Code reaches it only through a release.

**Rules out.** Dependabot, automerge, and disabling helm in Renovate, which
would hide its new versions.

## Documentation is a Docusaurus site built from `docs/`

- The site lives in `website/` and reads its pages from `docs/`, so the prose
  stays beside this file and the Node tooling stays out of the Go tree. It is
  docs only, with no blog, search plugin or analytics, and it builds offline.
  `make docs` starts it and `make docs-build` builds it. The build fails on a
  broken link or page.
- Plain `.md` files are CommonMark (`markdown.format: 'detect'`), so text with
  `<` or `{` doesn't break the build.
- A change to a user-visible surface updates `docs/` in the same pull request.
  Go tests enforce the names: they read the config keys, flags, environment
  variables, lanes and chart values from the code, and fail unless each
  appears as inline code on its page (`internal/docscheck`). Each test also
  checks that an injected unknown name is reported.
- The tests catch an undocumented name, not a changed behaviour or a stale
  sentence. The AGENTS.md rule and the pull request checklist cover those, and
  reviewers judge them.
- The site isn't deployed yet.

**Why.** The tests run in `make test`, which CI already runs, and they read the
real names instead of a list kept by hand, so they fail where the drift
happens.

**Rules out.** Docs kept in a separate repository or folder, and a hand-kept
list of documented names.

## npm advisories don't fail `check`

- `check` builds the documentation site but doesn't run `npm audit`. The
  `Audit` workflow (`.github/workflows/audit.yml`) runs it apart from pull
  requests, weekly and by hand.
- It fails only on critical advisories, because the high ones left on purpose
  would keep a lower threshold red. The log still lists every advisory.
- When it fails, open an issue and fix the advisory, with an override if the
  dependency ranges exclude the fix. If it can't be fixed, record here why it
  stays.
- `overrides` in `website/package.json` pins fixed versions of indirect
  packages where the ranges of Docusaurus or its dependencies exclude them.
  Delete an override once those ranges allow a fixed version.
- `parse5` 8 is ESM only and `cheerio` loads it with `require()`, so
  `engines.node` is `>=22.12`, where Node 22 allows that without a flag.

**Why.** An advisory is published on its own schedule, not by a change here.
In a required check, a new one would block unrelated pull requests, orthanc's
own included. The built site is static files, so the exposure is CI and a
developer's machine, not a running service.

**Rules out.** `npm audit` in `check`, and `npm audit fix --force`, which
downgrades Docusaurus.

## Metrics are in-memory counters, recorded when a run is retired

- The controller serves Prometheus metrics on `--metrics-addr` (default
  `:9090`): runs by lane and outcome, run duration, queue time, and the tokens
  and cost Claude reported. All but the queue time have the tier that a build ran
  at. It is empty for other lanes, which Prometheus treats as no label.
- A run is counted once, right after it is retired: its Job is marked as handled
  (see "Each run is a Job, and the agent only changes code"). That happens only
  after its result is handled, and `Launcher.All` skips Jobs that are marked or
  being deleted, so a post or move that is retried on a later poll can't count the
  run twice. A patch that fails records nothing; the next poll tries again. A
  cancelled run is counted the same way, right after its Job is deleted.
- `outcome` is `plan`, `tickets`, `refinement`, `summary`, `question`, `no_changes`, `failed`,
  `timed_out`, `usage_limit` (a held run, counted when it is relaunched or
  dropped) or `cancelled` (the card moved mid-run; the run ends at the cancel).
  A run's duration is its Job's start to its completion or failure.
- Queue time is how long a card waited for a slot, from its last move to its
  launch. Only a card's first run in a lane counts it: a retry or a relaunch
  after a hold would report the earlier run as waiting. A retro has the lane
  label `retro` in the other metrics, and isn't in this one: no card waits for it.
- Tokens and cost come from the `result` event of Claude's stream-json output.
  The claude step records them in its status file, and finish copies them into
  the outcome line on every path, so metrics never need the transcript.
  The cost is Claude Code's estimate at API prices, not money spent on a
  subscription; tokens are the better signal.
- Two gauges, `orthanc_run_start_timestamp_seconds` and
  `orthanc_run_deadline_timestamp_seconds`, list the runs that haven't finished,
  retros included, for the live dashboard's table. Each poll replaces the whole
  set. They have a label for each Job, which the counters must never have: here
  there are only as many series as runs going, and each goes when its run ends.
  kube-state-metrics could give the times, but exports the lane label only if the
  cluster opts in.
- When a run is counted, the controller also logs `run finished` with the Job's
  name, lane and the same `outcome`, even with metrics off. The dashboard reads
  the outcome from there and not from the `finish` step's logs, which hold the
  agent's text, can reach Loki a minute later, and don't exist for a cancelled run.
  The line holds nothing the agent wrote. `{to}` in `logsURL` is a minute after the
  comment, because the line is logged once the run is retired, which follows the
  comment.
- The exposition format is written by `internal/metrics` with the standard
  library: three kinds of metric don't need `client_golang` and its dependencies.
- The counters live in memory and start at zero on a restart. Prometheus's
  `rate` and `increase` allow for that. They are telemetry, not state, so
  "GitHub is the only state" still holds: nothing reads them back.

- Cards have counters of their own, by result, building model and tier, with no issue
  number. They are counted when the card's report is posted, not when a run is
  retired. A crash between the two loses the card from the counters, but never counts
  it twice.
- Each poll makes the card series exist at zero for every tier, on the model each repo
  builds it with, and for `mixed`. `increase` misses a series whose first sample is already 1, and
  with a few cards a day and a reset at each restart, most would be missed.

**Why.** Run details mostly stay out of GitHub, and a dashboard needs numbers over
time. A run is retired or cancelled exactly once, so recording then gives it one
count without storing anything.

**Rules out.** Persisting metrics, and a metrics library for three metric types.

## A card's total comes from its runs' start comments

- Every run in an agent lane has a comment from its start. Its hidden `launch`
  marker holds the run's ID, lane, model and branch, and for a build the tier it runs
  at and the one its plan chose. When the run ends, orthanc
  edits the marker to add the outcome, the time it took, its time limit, whether it
  pushed, whether its last commit holds changes that were saved for it, and the
  usage Claude reported. A failed run also gets one fixed word for why, chosen from
  which parts of its outcome are there and never from their text. The visible text stays the same, and an edit notifies
  nobody.
- The next run in the lane is told how the last one ended from this record alone (see
  "Every run starts a fresh session").
- Runs are put in order by their start comments. A result comment's time is used only
  when there is none: a revised plan is in the first plan's comment, which is older
  than its run.
- A finished run is recorded before its result is posted, its card moved, or its Job
  held or retired. If the write fails in a way that can pass, such as a server error
  or a rate limit, nothing else has happened, and the next poll repeats it. A recorded
  end is never overwritten: a held run's outcome goes when its pod does.
- If GitHub refuses the write (a 403 or 422 that isn't a rate limit, 404 or 410), orthanc
  logs it and handles the run without a record. Trying again wouldn't help, and a
  finished run's result matters more than its numbers. The run counts as unknown.
- A cancelled run is stopped first and recorded after, once. A GitHub error must not
  keep it running. Its usage is unknown, because Claude reports it only at the end.
- A run whose start comment is missing gets a new comment with the record. A run
  whose end was never recorded counts, with its time and usage unknown. Unknown is
  never shown as zero. A build after it isn't called a rebuild on its account, because
  whether it pushed is unknown too.
- If that new comment is refused as well, the run is found by its result: the `run`,
  `retry` or `plan` marker on the issue, or the `run` marker on the card's pull
  requests. It is missed only if it posted no result, or only the comment that it is
  on hold, which doesn't name a lane.
- A record counts only if orthanc wrote the comment and the marker is the comment's
  last. A plan comment holds the agent's text, which could quote a marker, but it
  ends in a `plan` marker.
- When the issue has closed and every run is handled, orthanc posts the total in one new
  comment. Its `card-total` marker holds the result and the number of runs, so a
  restart doesn't post it again. More runs or another result edit it.
- The card is `merged` if a pull request from one of its runs' branches was merged,
  else `closed`. While one is open and none is merged, orthanc waits.
- It works from closed cards, not from the move to Done, because a person or a board
  workflow can make that move first. Which cards are settled is remembered in memory
  only: after a restart each closed card is read once more, with its pull requests, at
  most five cards per poll.
- A card whose report GitHub refuses counts as settled, and the log says so. Tried on
  every poll, five such cards could keep another from ever getting its report. The cost
  is that once the cause is fixed, the report appears only after a restart, or after
  the issue is reopened and closed. A server error or a rate limit is tried again on a
  later poll.
- A card's model is the one that all its Building runs used, failed ones included.
  Several are `mixed`, so no model gets credit for a card it only finished.
- A card's tier is the one its plan chose, not the one that finished it. A `small`
  build that fails and is retried at `normal` counts as `small`, so that a tier that is
  too low gets the blame for its failures. The comment says that a retry raised it. If
  the choice changed between builds, by an edit or a new plan, the tier is `mixed`.
- Retros aren't counted. They start after the merge.

**Why.** The total has to survive a restart, and GitHub is the only state. No other
record would do. The next plan overwrites the plan comment, build summaries go on
the pull request, and a run dropped because its issue closed gets no comment.
Transcripts are off by default and get deleted. Prometheus can't hold issue numbers.

**Rules out.** Adding up a card from metrics, logs or transcripts, and an issue
number as a label on a counter.

## The live dashboard ships as a file

- `charts/orthanc/dashboards/live.json` is a Grafana dashboard that follows a run
  from its logs. It is in the chart's package, but no template renders it:
  clusters load dashboards in different ways. Its data sources are variables.
- The feed selects the events it shows, text and tool calls, and doesn't list what
  to hide. A new kind of noise stays out by itself.
- `make dashboard` runs its Loki queries over sample events with the real `logcli`,
  on the oldest Loki the docs promise and on the newest. Renovate raises only the
  newest. Plain `go test` skips these tests, so it stays offline, and `make check`
  skips them, and says so, if it needs to download `logcli` and can't reach GitHub.
- The samples in `internal/dashboard/testdata` copy the shapes of real events, with
  made-up contents. If Claude Code changes its events, update them.

**Why.** The transcript is already in Loki, so watching a run needs no service of
orthanc's own, and GitHub stays the only state.

**Rules out.** Rendering a ConfigMap or `GrafanaDashboard` in the chart.

## A setup step downloads dependencies

- Between clone and Claude, a `setup` step runs
  `/usr/local/lib/orthanc/setup.sh`. It is baked into the agent image, holds
  no token, and shares Claude's `/home/agent`, so what it installs is there
  when Claude starts. It runs in the same image as Claude, so a repo's
  `agentImage` can replace or extend the script.
- If the repo has a `go.mod`, the default script copies a Go build cache from
  the image into Go's own (`GOCACHE`), then runs `go mod download`. Other repos
  get neither.
- The image's cache is in `/usr/local/share/orthanc/go-build`. The `warm` stage
  of `build/agent/Dockerfile` fills it by compiling orthanc's packages, tests
  and dependencies, with and without `-race`. The two share almost nothing, and
  agents use both.
- The cache has to be copied: the Job mounts an empty volume over `/home/agent`,
  which would hide one baked there. The copy takes new timestamps, because Go
  deletes entries unused for 5 days and an image can be older.
- Go reuses a compiled package only if the toolchain, gcc and the module's path
  match. So `warm` builds on the agent's own base, with the agent's home and
  clone path. `make agent-image` then runs `build/agent/check-cache.sh` in the
  finished image, which fails if `go test` would still compile a dependency.
- `ORTHANC_GO_CACHE_SEED` names another cache to copy. A repo image can set it,
  or replace the files in the default place.
- The step runs on every run. A missing cache or a failed copy prints a message,
  and Go compiles what it lacks. Any other failure fails the step and the run,
  and the existing retry rule applies.

**Why.** Every run gets a warm module cache without each repo doing it. The
build cache saves the longest wait: compiling orthanc's dependencies took a run's
first `go test ./...` 11 minutes of its 45. Compiling them in `setup` would only
move that cost, because `setup` counts against the same limit. In the image it is
paid once per image, and each run pays for a copy that takes seconds.

The price is about 1.6 GB more image on disk, 320 MB more to pull (gzip), and another
1.6 GB of node disk for each Go run's copy. The cache is as old as the release:
after a dependency or Go bump, runs compile what changed until the next one is
deployed. Another Go repo gains the standard library if its Go version matches,
and any dependency it shares with orthanc. For more it needs its own image.

Shared skills do not come from this step: they come from the context repo
(#59), so there is one source for them.

**Rules out.** Downloading skills or other instructions at runtime in this
step, and reading the script from the clone: that holds the agent's branch,
and config comes from the default branch. Also a build cache volume shared between
runs: it needs storage and care with concurrent runs, and one run's agent could
plant compiled code that a later run executes.

## Refining proposes a description in a comment

- Refining is a third agent lane, between Backlog and Ready, and it is optional.
  An agent turns a thin issue into a description Planning can work from. It works
  on one card, pushes nothing, and doesn't triage the backlog.
- The proposal is a comment. Neither the agent nor orthanc edits the issue.
- Planning gets the newest proposal in a file of its own, so that it can't be taken
  for something a person wrote. The prompt says that nobody has approved it, and that
  the description and people's comments win, whatever their time: a comment written
  while the Refining run worked is older than the proposal, but that run never saw it.
- Building never sees the proposal, because it must not become a build's
  instructions unapproved. The Planning prompt says to put what the build needs in the
  plan. A card built with no plan has only the description and comments.
- Planning checks a verdict other than "ready to plan", and returns a question if it
  still holds and no person has answered it. It isn't given the other issues, so it
  can't confirm that one of them covers this one, and says so.
- The card goes back to Backlog and not to a review lane of its own. Reading the
  proposal is part of deciding whether the card is ready.
- The result has its own kind, `refinement`. With `summary`, a result in the
  wrong lane would be misread without anyone noticing.
- Each run posts a new comment. The next Refining run gets the newest proposal
  back, and tells feedback on it from older discussion by its time. A comment
  edited in place, like the plan's, keeps its first creation time.
- Both prompts put the issue's description above the proposal. A description that
  has taken up part of a proposal has dropped the rest on purpose; one that is
  still the thin original hasn't. The Planning prompt adds a third case, a full
  description that never took up the proposal: what the proposal adds is then a
  suggestion to settle or raise.
- Refining gets an old plan if there is one, because comments may refer to it. The
  prompt says it may be out of date and may never have been approved.
- The agent can't call GitHub, so orthanc gives it the other open issues in
  `/context/issues.md` and the open milestones in `/context/milestones.md`. They
  come from the repository and not the board, because an issue may have no card.
  Only those created by allowlisted people are included; the rest are counted.
- `issues.md` is an index of every title, then the descriptions, newest first.
  A description is cut at 8 KiB. The file is at most 256 KiB, and less when the
  rest of the context leaves less room. A description that doesn't fit is marked in
  the index, and the prompt says not to call an issue covered from a title alone.
- If either can't be read, the run doesn't start and the next poll tries again.

**Why.** Planning on a thin issue has to guess the scope or ask. When a proposal
reached Planning only if a person copied it, plans missed questions it had already
raised, or worked them out again. The safeguard is Plan Review: a person approves the
plan before anything is built from it. Text by people off the allowlist still never
reaches an agent. Also, some issues are already done, which nobody notices until a run
has been spent on them.

**Rules out.** Editing the issue for the person, one proposal comment updated in
place, and splitting an issue in Refining.

## A split is created only once a person approves it

- A Planning run can answer a big issue with `tickets`: a reason, and up to 10
  smaller tickets in the order to build them. The prompt asks for at least 2, but one
  is valid, for an issue that was split before and has one piece left. As a plan, that
  piece's pull request would close the original issue while other tickets are open. Each has a title of at most 256
  characters and a body, and all the text together is at most 50,000 characters, so
  that it fits in one comment. Each body is a plan to build that ticket from.
- The planning prompt says to split only work that won't fit one run or one
  reviewable pull request, and not when a piece can't be reviewed and merged on its
  own. Its rules for a ticket come from the `to-tickets` skill in
  [mattpocock/skills](https://github.com/mattpocock/skills): each one works end to
  end. They are in the prompt because that skill talks to a person and writes to a
  tracker, and a run can do neither.
- **orthanc creates the issues, not the agent.** The agent never holds a GitHub
  token, so nothing it reads can make it write to the tracker, and a person sees
  every ticket before it exists.
- **The proposal is the plan comment.** It goes where a plan goes, and a new plan or
  split replaces it. Its marker is a plan's, with the number of tickets. A hidden
  marker with a number sits above each ticket, and any other marker in the text is
  escaped, and unescaped when the issue is created.
- **Moving the card to Building approves it,** as with a plan. orthanc creates what
  the comment says at that moment, edits included, then moves the original to
  Backlog, still open. It starts no run, so it needs no slot and doesn't wait for a
  usage limit. Only a move by an allowlisted person counts, not one by orthanc.
- If an edit makes the proposal unreadable, nothing is created. A comment says what
  is wrong, and the card goes back to Plan Review. A ticket that lost its marker is
  an error, because it would otherwise become the end of the ticket above.
- **A comment on the original issue records what was created,** one for each approved
  split. Editing, closing, detaching or deleting a ticket doesn't change it, so
  approving the same split again creates only what is missing from it, and nothing
  once it is finished. The author and parent link of an issue aren't enough: they
  don't say which ticket it is, and they are gone when the ticket is.
- **Tickets are created one at a time, and the record is written first.** It names
  the ticket about to be created, then that ticket's issue number and the next. So
  after a crash at most one issue is missing from the record. It is the sub-issue,
  open or closed, that orthanc's App wrote since the record was begun and that no
  record lists. The search doesn't look at the title or the description, which
  someone may have changed.
- **When GitHub refuses a step for good, orthanc stops and moves the card to Blocked.**
  The steps are creating a ticket, putting its card in Backlog, and saving the record.
  A comment names the step and gives GitHub's message, once for each approval, and the
  record says that creation stopped. Trying again on every poll would leave the card in
  Building with the reason only in the log. It isn't Plan Review, because most refusals
  are about permissions, not the proposal. Moving the card to Building again is a new
  approval, which goes on from the record.
- The tickets after a refused one aren't tried, which keeps the order. After a refused
  ticket or card, the record stops naming a ticket about to be created. Otherwise a later
  approval could take another of orthanc's issues, put there since, for that ticket. After a refused
  record it still names one, because a ticket may exist that the record lacks.
- **A GraphQL error is a refusal only if** every error's type is `FORBIDDEN`, `NOT_FOUND`
  or `UNPROCESSABLE`, no message is a rate limit, and the answer holds no data. GitHub
  reports its limit on creating content as unprocessable, "was submitted too quickly",
  in REST as well. With data, the issue may exist. Everything else is retried on the
  next poll, unknown types included: giving up on an error that passes is worse than
  trying one that doesn't. A card refused as not found means the ticket was
  deleted, so it is skipped.
- The ticket's title and GitHub's message are escaped in that comment, because orthanc
  trusts markers in its own comments and either could hold one.
- **A ticket names what blocks it by number,** counting from 1 in the list, because
  titles can repeat or be edited. Only a lower number is allowed, which rules out
  cycles. The number in a ticket's heading is its identity, so deleting a ticket
  doesn't renumber the others. A `Blocked by:` line directly below the heading shows
  the blockers. Without the line there are none, as in proposals from before it.
- The first text below the heading, apart from the ticket's tier line, is that line if it
  starts with "Blocked by", even with no colon, or after a bullet or a blank line. It is
  read, or it makes the proposal unreadable. Taking a mistyped line for the ticket's own text would lose the blocker
  silently. Anything below that first line is the ticket's own.
- Below the blockers is the ticket's `Build tier:` line (see "The plan picks the build's
  tier"). A mistyped one doesn't make the proposal unreadable, because a bad tier never
  fails anything.
- A blocker that was deleted from the proposal makes it unreadable. Dropping the
  blocker silently could lose an order the person wanted.
- **The "blocked by" links are added after every ticket exists.** The record holds
  each ticket's blockers as they were when it was created. orthanc reads a ticket's
  links, adds the missing ones and marks the ticket linked, so a restart adds none
  twice. It never touches a marked ticket's links again, so one that a person
  removes stays removed.
- When GitHub answers 403, 404, 410 or 422, orthanc reads the links again, skips the
  link if it is still missing, and names it in the record comment. Otherwise a link
  GitHub will never accept would hold the card in Building. Any other error, and a
  403, 422 or 429 that is a rate limit, is retried on the next poll.
- **The links aren't enforced.** They tell a person what to start next. That person
  may know better, and moving the card is their decision.
- The parent link and the milestone go in the call that creates the issue. A
  card that the board added by itself is used as it is. orthanc sets its lane to
  Backlog only if it has none, because it can't tell a board workflow's choice from
  a person's.
- **Planning a split issue again gives the run its tickets,** in `/context/tickets.md`,
  and the prompt says to propose only what they don't cover. The numbers come from
  the records, so a second split adds to the first. GitHub's list of sub-issues would
  miss a detached ticket and include ones that people added. A ticket that a crash kept
  out of its record is looked up as above, but the launch doesn't write the record. A
  record that an edit broke stops the launch, as it stops an approval.
- **"Nothing is left" is a question.** It takes the card to Blocked with the reason. As a
  plan it would replace the earlier proposal and wait in Plan Review, where approving it
  starts a build with nothing to do.
- `/context/plan.md` for a ticket's build is its description (see "Every run starts
  a fresh session"), so a ticket can go straight to Building.
- **Only the record on the parent makes an issue a ticket.** orthanc's App also creates
  issues that nobody approved a plan for, from a retro. A marker or a comment on those
  would be weaker, because deleting it would turn the issue into a plan. So a ticket that
  was detached from its parent, or whose record is gone, has no `plan.md`. The build
  still gets the description, in `issue.md`. If the parent can't be read, the build
  waits for the next poll.

**Why.** A plan for a big issue gives one long diff to review. Planning each piece
again would cost more than not splitting, so the approved text has to be enough to
build from. A person approves it because new issues are hard to take back, and
because orthanc's own issues reach an agent.

**What it doesn't cover.** If GitHub also refuses the comment about a refusal, such as on
a locked issue, only the log says why the card is in Blocked. If it refuses to move the
original card, the card stays in Building and each poll tries again.
Deleting the record comment, or its marker, loses the
record. Approving that split again then creates its tickets again, and the ones it had
no longer have an approved plan. So does detaching
or deleting the one unrecorded ticket after a crash, before the next poll. Planning
isn't given the tickets of a lost record either. orthanc doesn't check a new split for
work that an earlier ticket covers: comparing titles would miss a rewording and could
block work the person wants. Comments on the tickets aren't given to the run.

**Rules out.** Holding back a blocked ticket, an agent that writes to the tracker, tickets created without
approval, and a record kept in the tickets' own descriptions. The tier line there is only
the ticket's tier: it doesn't show that orthanc created the issue from a split.

## An issue stays open while a check remains

- A Building run can list `remainingChecks` in its result: what can only be checked
  after the merge. Its pull request then starts with the list and says `Part of #N`, so
  merging it leaves the issue open. With none it says `Closes #N`.
- **The card stays in `PR Review` after the merge, until a person closes the issue.**
  That moves it to `Done`, as for any card. Not `Blocked`, which says that a run went
  wrong or asked something, and orthanc would have to look up the pull request of every
  card in review on each poll. Not `Done`, where the check would drop out of sight, and
  where a board's "Auto-close issue" workflow closes the issue.
- **The retro and the cost total wait for `Done`,** so the retro can learn how the check
  went. Transcripts aren't deleted by age, so waiting loses nothing.
- The list in the description, between two markers, is the only record. A later build
  is given it and its own list replaces it. If that run leaves the field out, an open
  pull request stays as it is, and a new one takes over the checks of the last one that
  aren't ticked. Only an empty list says that nothing remains.
- A list that orthanc can't use becomes one fixed check. It must not fail a finished
  build, and must not close the issue.
- GitHub acts on "this does not close #N". When checks remain, orthanc puts the word
  "issue" before the number wherever a closing word comes before this issue, in the
  summary and in the checks. Commit messages can close an issue too. orthanc doesn't
  check those: the prompt tells the agent not to write it.
- The description is changed before the comment about the run is posted, and not again
  once that comment is there, so that a repeated step can't undo a person's tick. If
  GitHub refuses the change, or a person opened the pull request, the comment lists the
  checks and warns that merging may close the issue. If GitHub refuses that comment too,
  the one on the issue says the same.
- `remainingChecks` isn't for work that a person must do before the merge.
  [#53](https://github.com/petebeegle-lab/orthanc/issues/53) plans a field of its own for
  that, `needsHuman`, which wouldn't change the `Closes` line.

**Why.** Some "Done when" items need a release or a real cluster. When merging closed
the issue anyway, the person merging had to notice the open check in the summary and
track it somewhere else.

**Rules out.** A lane for merged cards, and a reminder about them: a merged card can sit
in `PR Review` unnoticed.

## Builds report their test evidence in the summary

- The built-in building prompt asks for a `## Test evidence` section at the
  end of the summary: the commands run and what they showed, the behaviour the
  new tests prove, whether e2e ran, and what is untested. The planning prompt
  asks for the evidence the build will report, so approving a plan approves
  that too.
- The summary is already the pull request's body, and the comment on a rebuild,
  so the evidence needs no new GitHub write.
- The evidence is self-reported, and the controller doesn't check for it. CI
  stays the real check.
- Running a repo's e2e target is an instruction, not a gate.
- There are no images or videos. Media was left out to keep this change to the
  prompts: the agent holds no token, and orthanc has no upload step.

**Why.** A reviewer finds what was tested, and what wasn't, in the same place
on every pull request.

**Rules out.** A separate Verify lane: it would add a second agent run to every
card, using more quota and repeating the workspace setup.
