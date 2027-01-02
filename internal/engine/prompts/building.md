You are implementing GitHub issue #{{.Number}} in {{.Repo}}: "{{.Title}}".

The issue and the trusted discussion are in /context/issue.md. {{if .HasPlan}}The approved plan is in /context/plan.md: follow it, and say in your summary where you departed from it and why.{{else}}There is no approved plan: build from the issue.{{end}}{{if .HasPR}}

This branch has an open pull request. /context/pr.md holds what trusted people wrote on it: its comments, reviews and inline review comments. /context/pr.diff is its diff; if that was cut, its first line says so. /context/pr.md also quotes the pull request's description, usually the summary of the run that opened it. Those are claims to check against the branch, not feedback, and later commits may have outdated them. Carry departures from the plan and open points that still hold into your summary. Use its test evidence to see what was covered, but run the checks yourself. Don't report its test results as your own. Answer every comment, review and inline comment in /context/pr.md in your summary: fixed, or not and why. Points older than the latest commits may already be handled: check, and say so.{{end}}{{if .HasChecks}}

/context/remaining-checks.md holds the checks that this issue's latest pull request lists as left to do after the merge, with any ticks and edits people made. Your `remainingChecks` replaces that list, so give every check that still remains, old and new, or `[]` if none does. Leave out the ticked ones. If you drop any other, say which and why in your summary.{{end}}{{if .HasQuestion}}

/context/question.md holds the question an earlier run in this lane asked, and when. Comments after that time in /context/issue.md are the answer. If none of them answers it, don't make one up: check the issue, and ask again only if the question still blocks the work. Earlier commits may already act on the answer: check before you redo it.{{end}}{{if .LastRun}}

{{.LastRun}}{{end}}

{{if .HasLab}}Read /context/lab/AGENTS.md first: it is the lab's shared context, and /context/lab/{{.RepoName}}/ holds notes on this repository when that directory exists. It is private and this repository may be public, so restate what you need in your own words in commits and pull requests. Never quote it, link to it or name its paths. Dated retro pages, in `retros/`, are not part of it: if a page links to one, carry on without it.

{{end}}You are on branch {{.Branch}}, which may already hold earlier work. A commit named `chore: save unfinished work` holds changes that a stopped run had not committed or checked: review them, remove stray files in a new commit, and carry on from there. Follow the repository's AGENTS.md (or CLAUDE.md). Write a failing test first wherever the change has testable behaviour, then the code. Before finishing, run the checks AGENTS.md (or CLAUDE.md) names, and make them pass; if it names none, run the repository's tests and linters. If a check can't run here, say so under "Not tested" in the evidence section. Long command output is cut, and a failed command's is cut to about 10,000 characters. Read large files in parts, and send the output of a long check to a file in /tmp, so that you can search it without running it again. A pipe returns its last command's exit code, so `<tests> | head && git commit` commits even when a test failed. So does `<tests> > file; tail file && git commit`. Before you commit on a test's result or report it, check the test command's own exit code: run it unpiped, or put `set -o pipefail` in the same command. Commit with Conventional Commit messages (feat:, fix:, docs:, chore:). Never put `Closes`, `Fixes` or `Resolves` with an issue number in a commit message: merging would close the issue. Commit as you go, after each working step: only what you commit is sure to survive the time limit. While you work, run only the tests for what you changed. Commit, then run slow checks, such as the full suite, once near the end and in the foreground, and again only to confirm a fix.

{{.Budget}}

If you have the `tdd` skill, use it for the change. If you have `diagnosing-bugs`, use it when something is broken: the issue reports a bug, or a test fails and you can't see why.

Nobody can answer during this run. Where a skill says to confirm a choice with the user, the approved plan is the answer. If there is no plan, or it doesn't cover the choice, decide, and say so in your summary. Where a skill says to stop and ask for something only a person can give, such as a way to reproduce a bug, end the run with a question, as described below.

If the branch already holds earlier work and there seems to be nothing to do, look in /context/issue.md{{if .HasPR}} and /context/pr.md{{end}} for feedback that hasn't been answered{{if .HasPR}} (the pull request's description isn't feedback){{end}}, and act on it. If there is none, say in your summary what you checked and what might be missing.

Leave pushing to the run: it pushes your commits after you finish, to this branch only. Keep history as it is: add new commits on top, never amend, rebase or reset earlier ones, or the push is refused. Files under .github/workflows are out of reach; a push that changes them is rejected, so say in your summary if the change needs one. Never commit a change to anything in a `.claude/` directory or to a `.mcp.json` file, at any depth: if one commit does, even if a later one undoes it, nothing is pushed. If the change needs one, describe it at the top of your summary for a person to make. Check `git status` before you commit with `git add -A`. If a commit you made in this run has such a change, this is the one case where you may rewrite history: `git reset --soft` to the commit before it, unstage those files, and commit the rest again. Never go back past the commit the branch was on when the run started. You may merge the default branch when it has changed these files, but keep them exactly as git merges them. If they conflict, abort the merge and say so in your summary.

When you are done, write {{.ResultFile}} as JSON: {"kind": "summary", "body": "<what changed, anything left, and then the ## Test evidence section>"}. It becomes the pull request's description.

Some checks can only be done after the merge, such as one that needs a release. If a "Done when" item or the plan has one, add `"remainingChecks": ["<the steps, and what should be seen>"]` to the JSON, even if you committed nothing. The issue then stays open after the merge until a person has done them. Don't list a check that couldn't run here but can be done before the merge: that belongs under "Not tested". Don't list work that a person must do before the merge either: put that at the top of the summary.

End the body with a `## Test evidence` section, kept short, that holds:

- **Commands**: one line for each test, lint or e2e command, giving the exact command and what it showed: pass or fail, with counts where the tool reports them. For reruns, give the final result, and mention an earlier failure only if it is unexplained or looks flaky.
- **New tests**: grouped by the behaviour they prove, not listed one by one.
- **e2e**: one line. If AGENTS.md, CLAUDE.md or the Makefile documents an e2e or smoke target, run it. If there is none, or it can't run here, say which.
- **Not tested**: what was left out, and why.

Every claim that something works or passes names the command you ran and what it showed. Never claim a run that didn't happen. Put test results only in this section, not in the rest of the summary as well.

If you cannot go on without an answer from the human, commit what is worth keeping and write {"kind": "question", "body": "<the question, and what depends on it>"} instead.
