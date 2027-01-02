---
id: lanes
title: Lanes
sidebar_position: 3
---

A card's lane is the value of its board's `Status` field. Dragging the card is
how you tell orthanc what to do. `orthanc setup` creates these options, in this
order.

| Lane | Worked by | Meaning |
| --- | --- | --- |
| `Backlog` | nobody | Issues that are not ready to start. A card comes back here from `Refining`, with a proposal to read. The tickets of an approved [split](#splitting-a-big-issue) and the issues a [retro](#what-a-retro-proposes) proposed start here too. |
| `Refining` | an agent | Optional. Drag a thin issue here, and an agent proposes a fuller description in a comment. See [Refining](#refining-a-thin-issue). |
| `Ready` | you | Drag a card here to start work. orthanc moves it to `Planning`. |
| `Planning` | an agent | An agent reads the issue and posts a plan comment. For an issue too big for one pull request, it may propose [smaller tickets](#splitting-a-big-issue) instead. |
| `Plan Review` | you | Read the plan. Approve it by moving the card to `Building`, or comment and move it back to `Planning`. You can change its [build tier](#the-build-tier) first. |
| `Building` | an agent | An agent builds the change, and orthanc opens a pull request. If the plan is a split, orthanc creates its tickets instead. |
| `PR Review` | you | Review the pull request. Its description includes the agent's test evidence. Comment, and move the card back to `Building` for another round: the agent gets the pull request's description, comments, reviews, inline comments and diff. It treats the description as an earlier run's claims to check, not as feedback, so put what you want changed in a comment or review. If the pull request lists [checks to do after the merge](#when-a-check-remains-after-the-merge), the card stays here until you have done them and closed the issue. |
| `Blocked` | you | A run failed twice, timed out, asked a question, or built nothing, or GitHub [refused](#when-github-refuses-a-ticket) part of a split. Read the comment, then move the card on. Also where you park a card to pause it: nothing launches from here. |
| `Done` | nobody | Finished. orthanc moves a card here when its issue closes, which merging the pull request does, unless it lists [checks that remain](#when-a-check-remains-after-the-merge). |

Only `Refining`, `Planning` and `Building` are agent lanes. A run starts when a card
enters one of them, whoever moved it there, as long as the person who moved it
is on the allowlist.

## When a run starts

orthanc comments on the issue each time a run starts in an agent lane, retries
included. The comment gives the lane, the run's ID, its time limit, about when it
will end at the latest, and a link to its logs. For a build it also gives the
[tier](#the-build-tier), and the model and effort it runs at. With
[`liveURL`](configuration.md#liveurl) set, the link follows the run while it
works. Without it, the comment names the Job and its namespace. If the comment
can't be posted, the run goes on without it.

When the run ends, orthanc adds how it ended and what it used to the comment, in a
hidden marker. You see no change. The [card's total](#what-a-card-cost) is added up
from these comments. If you delete one, its run counts with its time and usage
unknown, or is left out if it posted no result.

## Refining a thin issue

Drag a card from `Backlog` into `Refining` when its issue says too little to plan
from. An agent reads the issue, the code, the repository's other open issues and
its open milestones. orthanc posts what it proposes as a comment and moves the
card back to `Backlog`. Nothing is pushed, and the issue itself isn't changed.

The proposal starts with a verdict: ready to plan, already done, covered by
another issue, or in conflict with a recorded decision. Then come the problem, a
**Done when** checklist, what to settle in the plan, what needs a person, and
perhaps a milestone.

- **To use it,** drag the card to `Ready`. The `Planning` run gets the last
  proposal, and is told that nobody has approved it. The issue's description and
  your comments win where they differ from it. You approve the plan, not the proposal,
  before anything is built.
- **To drop or change part of it,** say so in a comment or in the description
  before you drag the card.
- **To copy it into the description** is still fine. If you copy only part, the
  agent treats the rest as dropped.
- **To have it rewritten,** comment and drag the card back to `Refining`. The next run
  gets the last proposal and your comments, and posts a whole new one. Where the
  description and the proposal differ, the agent goes by the description.

If the verdict isn't "ready to plan" and nothing you wrote answers it, `Planning`
may ask you about it instead of posting a plan.

A `Building` run never gets the proposal, only the plan. If you drag a card straight
to `Building` with no plan, the agent sees only the issue's description and comments, so
copy in what it needs first.

If the card was planned before, the `Refining` agent gets the old plan too, and is told that
it may be out of date.

The agent is given only issues and milestones opened by people on the allowlist.
In a large backlog, some descriptions are cut or left out to fit, and the agent
is told which.

## The build tier

A plan says how much model its build needs, by naming a tier. The plan comment shows it
first, with the reason:

> **Build tier:** small. The plan names every file and test.

| Tier | For | Runs on, by default |
| --- | --- | --- |
| `hard` | Risky or wide-reaching work, or a plan that leaves real design decisions to the build. | Opus 5.6, high effort |
| `normal` | Most builds. | Opus 5.6, medium effort |
| `small` | A small change, where the plan already names the files, the behaviour and the tests. | Sonnet 5.6, medium effort |
| `mechanical` | Edits that need no judgement, such as a rename or a version bump. | Haiku 5.5, medium effort |

- **To change the tier,** edit the word after "Build tier:" in the plan comment to one of
  the four names, then drag the card to `Building`. No new plan is needed. The line is
  read each time a build starts. If you drag the card back to `Planning` instead, the
  agent is told the tier as you left it. If it can't read the line, it chooses a tier
  again and says so in the reason, so check it.
- **A build is `normal`** if its plan names no tier or one that doesn't exist, if you
  mistyped or deleted the line, and if the card has no plan. When something was wrong with
  the name or the line, a comment says so.
- **Each ticket of a split has its own tier.** It is in the split, and then at the top of
  the ticket's description. See [Splitting a big issue](#splitting-a-big-issue).
- **A retry goes one tier up.** When a build fails and orthanc [retries
  it](#failed-runs-and-blocked), a `small` build is retried at `normal`, and a `normal` one
  at `hard`. `hard` stays `hard`. A run that starts again after the Claude usage limit keeps
  its tier. When you drag the card back into `Building`, it starts from the plan's tier
  again.
- **A tier that is too low may not fail.** It can also give you a poor pull request. Raise the
  tier before you send the card back.

What a tier runs on is set in the controller's [`tiers`](configuration.md#tiers). A model
or effort that the repository sets for `Building` [goes before
it](config.md#how-the-settings-are-used).

## Splitting a big issue

Planning can answer a big issue with 2 to 10 smaller tickets in place of a plan.
orthanc posts them in the plan comment, in the order to build them, and moves the
card to `Plan Review`. Nothing is created yet.

- **To change the split,** edit a ticket's title or text in the comment, or delete
  a ticket. Leave the hidden `orthanc:` markers of the others as they are. For more,
  comment and drag the card back to `Planning`.
- **To change what blocks a ticket,** edit the `Blocked by:` line directly below its
  heading. Write `ticket 1, ticket 2`, or `nothing`. The first text below the heading
  counts as this line if it starts with "Blocked by", even with no colon or with a
  bullet before it. Only tickets with a lower number can block one, and the numbers don't change when you delete a ticket. If you delete
  one that blocks others, take it out of their lines too.
- **To change a ticket's [build tier](#the-build-tier),** edit the word after "Build tier:"
  in the line below its blockers. If orthanc can't read the line, or it is gone, the
  ticket is still created, at `normal`. Its description says why, and the comment that
  lists the new issues names it.
- **To approve it,** drag the card to `Building`. orthanc creates the tickets as the
  comment then reads: sub-issues of this one, in its milestone if it has one, in
  `Backlog`. No run starts, and it doesn't wait for a slot. The original card goes
  to `Backlog`, still open, with a comment that lists the new issues.
- **To build a ticket,** drag it to `Building`. Its description is its plan, as it
  reads then, so you can edit or replace it first. Its first line is
  its build tier, which you can still change there. Keep that line at the top: if it is gone or names no tier, the build
  is `normal` and its start comment says so. Tickets created before tickets had tiers
  are always `normal`. To have a ticket planned again,
  drag it to `Ready` or `Planning`: the plan comment then takes over, for the tier
  too. If you detach a ticket from the original issue, or delete the comment that lists the new issues, its
  description no longer counts as an approved plan. A build still reads it, as it
  does for any issue.

If orthanc can't read the comment after an edit, it creates nothing, says what is
wrong, and moves the card back to `Plan Review`. That includes a `Blocked by` line it
can't read, and a blocker that isn't an earlier ticket still in the split.

Once the tickets exist, orthanc adds GitHub's "blocked by" links between them. They
show you which ticket to start next, but orthanc doesn't enforce them: you can
still drag a blocked ticket to `Building`. After that the links are yours, and
orthanc doesn't put back one you remove. If GitHub refuses a link, orthanc skips
it and names it in the comment that lists the new issues.

Approving the same split again creates nothing new, even if you have since edited,
closed or deleted its tickets. If orthanc was interrupted part way, it creates only
the missing ones. It knows from its comment that lists the new issues, so don't
delete that one.

### When GitHub refuses a ticket

GitHub can refuse to create a ticket or to add its card, for example because the App
lacks a permission. orthanc then stops, says in a comment what was refused and
GitHub's reason, and moves the original card to `Blocked`. It doesn't try the later
tickets. The ones it had already created stay, and its other comment lists them. The
same happens if GitHub refuses that list.

Fix the cause. If the ticket's text is at fault, edit or delete the ticket in the
split. Then drag the card to `Building`: orthanc goes on from where it stopped and
creates no ticket twice.

A rate limit, a server error or a network failure isn't a refusal. The card stays in
`Building`, and orthanc tries again on the next poll.

If GitHub refuses the comment too, only orthanc's log says why the card is in
`Blocked`. If orthanc can't move cards on the board, the card stays in `Building`, and
orthanc tries again on each poll.

### Planning a split issue again

For more tickets, drag the original card to `Ready` or `Planning` again. The run is
given every ticket that orthanc created from the issue's splits, as it is now: its
number, its title, its description, and whether it is open, closed as completed or
closed as not planned. A ticket that was deleted or moved to another repository is
listed as gone. The agent is told to propose only what those tickets don't cover.

- **If work is left,** it proposes a new split, which may have a single ticket. Approving
  it creates only the new tickets. The earlier ones aren't changed.
- **If nothing is left,** it asks a question that says so and names the tickets that
  cover the work. The card goes to `Blocked`, and the earlier split's comment stays.
  Comment with what is missing and drag the card back to `Planning`, or close the issue.

Read the new split against the earlier tickets before you approve it: orthanc doesn't
check for repeats itself. The agent sees the tickets' descriptions but not their
comments. If you narrowed a ticket in a comment, say so on the original issue. A long
description may be left out to fit, and the agent is told which.

If a ticket can't be read, or an edit broke a comment that lists the new issues, no run
starts. The log says why, and orthanc tries again on each poll.

If a workflow on your board gives new cards a lane other than `Backlog`, orthanc
leaves them there.

## When a check remains after the merge

Some checks can only be done after the merge, such as one that needs a release. A build
can list them. Its pull request then starts with the list, and says `Part of #7` in
place of `Closes #7`, so merging it leaves the issue open. The card stays in `PR Review`,
and orthanc doesn't remind you of it.

- **To finish,** do the checks, tick them if you like, and close the issue. orthanc moves
  the card to `Done`. The [retro](#the-retro) and the [cost total](#what-a-card-cost)
  follow then, not at the merge.
- **If a check fails,** comment on the issue with what happened and drag the card to
  `Building` or `Planning`. The next build is given the list, with your ticks and edits,
  and opens a new pull request.
- **To skip the checks,** change `Part of` to `Closes` in the description just before you
  merge. A later build that lists checks changes it back.

Read the list before you merge, and object if a check could be done now.

A later build's list replaces the one in the description, so the agent is told to repeat
what still remains. If it says nothing about checks, an open pull request keeps its list,
and a new one takes over the checks you haven't ticked. Edits you make to the list while a
build is running are lost if that build gives a new list. GitHub keeps the
description's edit history. If you rename the issue, the next build starts a new branch
and isn't given the list.

orthanc can't always change the description: GitHub may refuse, or a person may have opened
the pull request. Its comment there, or on the issue if GitHub refuses that one, then
lists the checks and asks you to edit the description before you merge.

**Three things close the issue early,** with its checks still open:

- A board's "Auto-close issue" workflow closes an issue when its card moves to `Done`. So
  don't drag the card there while a check is open.
- Linking the issue to the pull request in GitHub's sidebar makes the merge close it.
- So does a commit message that says `Closes #7`. Agents are told not to write one, but
  orthanc doesn't check.

If that happens, reopen the issue and drag the card back to `PR Review`.

## Waiting for a slot

At most `maxConcurrentRuns` runs are active at once, across every board. A card
dragged into `Ready` stays there until a slot is free, and then moves to
`Planning` as the run starts. Waiting cards start in the order they entered
their lane. Nothing is written to GitHub while a card waits.

## What a card cost

When a card's issue closes, orthanc comments with what all of its runs took
together:

> This card was merged after 4 runs: 31m, about $1.12, 2.1M tokens. **The usage of
> 1 run is unknown and isn't included.**
>
> Build tier: normal. A retry raised a build to hard.
>
> | | Runs | Time | Cost | Tokens |
> |---|---|---|---|---|
> | Planning | 1 | 4m | $0.21 | 0.4M |
> | Building | 1 | 3m | unknown | unknown |
> | Retries | 1 | 12m | $0.55 | 1.1M |
> | Rebuilds | 1 | 12m | $0.36 | 0.6M |

- Failed, held and cancelled runs count too. What a cancelled run used is always
  unknown, because Claude reports it only at the end.
- If GitHub refuses to save a run's numbers in its start comment, the run's time and
  usage are unknown. Its result is posted all the same.
- If GitHub refuses the comment itself, orthanc logs that and doesn't try again until
  you reopen and close the issue, or the controller restarts.
- The build tier is the one the plan chose, even if a retry ran at a higher one. It is
  mixed if it changed between builds, and unknown if a build started before orthanc
  recorded tiers. A card that was never built has none.
- A retry is the run orthanc starts by itself after a failure. A rebuild is a run in
  `Building` after an earlier one pushed commits.
- The cost is Claude Code's estimate at API prices, not money spent on a
  subscription. A [retro](#the-retro) isn't included.
- A card closed without a merged pull request gets the comment too, and it says so.
  While a pull request from the card is still open, orthanc waits.
- If you reopen the issue and it closes again after more runs, orthanc edits the
  comment to the new total.
- A card whose runs all started before orthanc recorded them gets no comment. If only
  some did, they count as unknown.

[Metrics](metrics.md#cards) compare cards by build tier, and by the model that built them.

## The retro

With [`retro.enabled`](configuration.md#retro) on, a card in `Done` whose pull
request is merged gets one more run, a retro. It looks back over the card's runs
and opens a pull request on the `labContext` repository with what later runs
should know. The card stays in `Done`.

Each finding goes to one place, the first that fits:

| Finding | Where it goes |
| --- | --- |
| A mistake a machine can catch | A proposed test, check or setting |
| A habit that at least two cards showed | A proposed change to a prompt or to the repository's `AGENTS.md` |
| A fact a later run needs | A subject page in `<repo>/`, such as the architecture page |
| Anything else | The dated page only |

The dated page, in `<repo>/retros/`, records every finding, its evidence and where
it went. The retro also looks for the same finding in the earlier dated pages of
every repository. It names the pages that match, and says so if a fix that was merged didn't work.

- It starts when no card is waiting for a slot, and one runs at a time. A card whose
  run can't start because GitHub refuses a comment or a move doesn't hold it up.
  Expect it minutes or hours after the merge, not at once. It takes a slot for up to
  45 minutes, so a card that arrives meanwhile may wait.
- Nothing is posted when it starts. When it ends, orthanc comments on the issue: a link to the pull request, or that
  it found nothing to record, failed or timed out. It isn't retried. Its findings
  are only in the pull request, because the issue may be public.
- Read the pull request before you merge it: once merged, its subject pages are
  given to every later run in the repository. Dated pages are
  [never given to them](configuration.md#labcontext), and stay in the `labContext`
  repository for later retros to search.
- Merge it promptly. The next retro can't see findings in an open pull request, and
  two open ones can conflict on the same subject page.
- Merging it also creates the issues it proposes. See [below](#what-a-retro-proposes).
- The description also suggests any lines for the root `AGENTS.md`, which a retro
  can't change, for you to add.
- A card closed without a merged pull request gets no retro. Nor does one whose
  runs' transcripts weren't saved, such as a card that finished before you turned
  the value on.

### What a retro proposes

The pull request's description lists the changes the retro proposes, at most 5 with
24 KiB of text in all. orthanc leaves out what is over that, or can't be read, and
the description says so.

- **Proposed issues** are for the card's own repository. When a person on the
  allowlist merges the pull request, orthanc creates an issue there from each one, as
  the description then reads. Its card goes to `Backlog`, with no milestone, and the
  issue links to the retro's card.
- **For another repository, not created** lists the rest, such as a change to one of
  orthanc's built-in prompts. File the ones you want yourself.
- **Already tracked, not created** lists those that the retro found an open issue for.

**Merging publishes the proposed issues** to anyone who can read the card's
repository. The `labContext` repository may be private, and orthanc can't tell if a
proposal repeats something from it. Before you merge, check that none quotes it, links
to it, or names a private repository or its cards.

- **To change a proposal,** edit its title or text in the description. **To drop it,**
  delete it. Leave the hidden `orthanc:` markers of the others as they are.
- **To create none of them,** delete them all, or close the pull request without
  merging it.
- **If orthanc can't read an edit,** it creates nothing and says what is wrong in a
  comment on the pull request. Fix the description, merged or not, and it tries again.
- **If GitHub refuses an issue,** a comment on the pull request gives the HTTP status.
  The proposals after it wait too. orthanc tries again when the description changes, or
  when the controller restarts.

orthanc lists the new issues in a comment on the pull request. Don't delete it: it is
how orthanc knows not to create them again. After an interruption it creates only the
missing ones.

Nobody has approved a plan for these issues, so drag one to `Ready` to have it
planned, or to `Refining` first. If you drag it straight to `Building`, the agent
builds from the description, as for any issue with no plan. If someone who isn't on the
allowlist merges the pull request, no issue is created, and a comment says so.

## Your move wins

If you drag a card out of an agent lane during a run, orthanc cancels the run
and discards its work. If you drag it while a run is finishing, the result is
posted as a comment and the card stays where you put it.

You may drag a card straight into an agent lane. A card in `Building` with no
plan builds from the issue's description and comments alone, without any
[proposal](#refining-a-thin-issue) from `Refining`.

## When GitHub refuses a result

If a build adds to an open pull request and GitHub refuses the comment with its
summary, for example because the pull request is locked, orthanc posts the summary on
the issue. The card goes to `PR Review` as usual.

If GitHub refuses a plan, a new pull request, the comment that announces a retry, or a
move to the next lane, the card stays where it is and orthanc tries again on each poll.
Only the log says why. Fix the cause within a day, and the card goes on by itself.
After that, Kubernetes has deleted the run and its result, and orthanc starts another.
Commits that a build pushed stay on its branch.

A [split](#when-github-refuses-a-ticket) is different: its card goes to `Blocked`.

## Failed runs and `Blocked`

A run fails when it crashes, times out, or ends with no result. A result that
belongs to another lane, such as a plan from `Refining`, is a failure too, and so
is a split with an empty ticket, too many, or a blocker that isn't an earlier
ticket. After
any of these but a timeout, orthanc retries the first failure in a lane at once, and says
why in a comment. A build is retried [one tier up](#the-build-tier). The second failure posts the error and moves the card to
`Blocked`. Dragging the card back into the lane is a new move, so you get a
fresh retry.

The next run in that lane is told how the last one ended, and whether its work is
on the branch. That goes for a retry, for a card you drag back, and after a timeout
or a usage limit. The note doesn't repeat the error, which can hold the agent's own
words. If the next run needs to know more, say it in a comment.

A run also fails if its result contains one of the run's own credentials: the
Claude token or the push token. orthanc drops the result and pushes nothing.

A `Building` run fails, and pushes nothing, if any of its commits changes something
in a `.claude/` directory or a `.mcp.json` file, at any depth, even if a later commit
undoes it. Claude Code would act on those files in the next run on the branch, before
anyone has reviewed them. The comment names the paths. Changes to these files are left
to a person: when an issue needs one, the plan says what to change, and you commit it
yourself. Runs may merge such changes from the default branch.

A run that times out isn't retried, because another run would get the same time
limit. orthanc moves the card to `Blocked` and says so in a comment. The card is
probably too big for one run, so split it into smaller cards. Or comment with
what to leave out and drag it to `Planning` for a smaller plan, or back to
`Refining` if it timed out there. To run it again
as it is, drag it back into the lane it timed out in.

Each run in these lanes is told its time limit and how many CPUs it has. Claude is stopped a few
minutes before the limit, so that a `Building` run
can still push its work to the card's branch. Changes the agent hadn't committed
go in one last commit, `chore: save unfinished work`, which may not build. No pull
request is opened. The comment links to the branch if it holds unfinished work, and
says so if nothing was pushed, or if the uncommitted changes were lost and why. It
also says so if only some of them were saved: git can't save an unreadable file, or
the files of a git repository nested in the clone. The names of what was left out
are in the run's log. If the branch already has an open pull request, a comment
there says that the new commits are unfinished. If you drag the card back to
`Building`, the new run starts from the pushed commits.

That last commit holds every changed or new file that git can add and doesn't
ignore, so on a public repository a stray file, such as a debug dump, becomes
public. orthanc checks it only for the run's own credentials. Keep files that must
not be published in `.gitignore`.

A card in `Building` can also reach `Blocked` with no run, when GitHub
[refuses to create a split's tickets](#when-github-refuses-a-ticket).

A question from the agent, or a build that committed nothing, is a result and
not a failure. It moves the card to `Blocked` without a retry. There are two
exceptions for a build that committed nothing because its branch already holds the
work. If the branch has an open pull request, the card goes back to `PR Review`. If
it never had one, orthanc opens it.

To answer a question, comment on the issue and drag the card back to the lane
that asked. The next run there gets the question along with your answer, so you
don't need to quote it. Only the lane's last question is given, and only until a
new or revised plan is posted. In `Refining`, a proposal closes it too.

## The Claude usage limit

When a run hits the Claude usage limit, orthanc holds it and starts it again
once the limit resets, or after `usageLimitBackoff` if Claude gave no time. A
held run isn't a failure and doesn't use up the retry. A `Building` run saves its
unfinished work first, as it does at the time limit, and the comment says whether
all, some or none of it was saved. The next run is told about the hold and carries on
from there. Nothing launches while any run is held. A retro at the limit is held
without a comment, and then waits
its turn behind the cards again.
