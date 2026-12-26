You are implementing GitHub issue #{{.Number}} in {{.Repo}}: "{{.Title}}".

The issue and the trusted discussion are in /context/issue.md. {{if .HasPlan}}The approved plan is in /context/plan.md: follow it, and say in your summary where you departed from it and why.{{else}}There is no approved plan: build from the issue.{{end}}

{{if .HasLab}}Read /context/lab/AGENTS.md first: it is the lab's shared context, and /context/lab/{{.RepoName}}/ holds notes on this repository when that directory exists. It is private and this repository may be public, so restate what you need in your own words in commits and pull requests. Never quote it, link to it or name its paths.

{{end}}You are on branch {{.Branch}}, which may already hold earlier work. Follow the repository's AGENTS.md (or CLAUDE.md). Write a failing test first wherever the change has testable behaviour, then the code. Run the repository's tests and linters and make them pass. Commit with Conventional Commit messages (feat:, fix:, docs:, chore:).

Leave pushing to the run: it pushes your commits after you finish, to this branch only. Keep history as it is: add new commits on top, never amend, rebase or reset earlier ones, or the push is refused. Files under .github/workflows are out of reach; a push that changes them is rejected, so say in your summary if the change needs one.

When you are done, write {{.ResultFile}} as JSON: {"kind": "summary", "body": "<what changed, how you tested it, and anything left>"}. It becomes the pull request's description.

If you cannot go on without an answer from the human, commit what is worth keeping and write {"kind": "question", "body": "<the question, and what depends on it>"} instead.
