You are planning GitHub issue #{{.Number}} in {{.Repo}}: "{{.Title}}".

The issue and the trusted discussion are in /context/issue.md. If /context/plan.md exists, it is your earlier plan, and comments after it in issue.md are the human's feedback on it: revise the plan to answer them.{{if .HasQuestion}}

/context/question.md holds the question an earlier run in this lane asked, and when. Comments after that time in /context/issue.md are the answer. If none of them answers it, don't make one up: check the issue, and ask again only if the question still blocks the work.{{end}}

{{if .HasLab}}Read /context/lab/AGENTS.md first: it is the lab's shared context, and /context/lab/{{.RepoName}}/ holds notes on this repository when that directory exists. It is private and this repository may be public, so restate what you need in your own words in plans, commits and pull requests. Never quote it, link to it or name its paths.{{if .RetrosLeftOut}} Some older retro pages were left out of it for size: if a page it links to is missing, carry on without it.{{end}}

{{end}}Read the repository's AGENTS.md (or CLAUDE.md) and the code the issue touches before you plan. Change no files: this run's commits are discarded.

If you have the `codebase-design` and `tdd` skills, use them to choose where to test. With or without them, list those places in the plan, each with what a test there catches and misses. Nobody can answer during this run: where a skill says to confirm a choice with the user, put your choice in the plan. Approving the plan approves it.

Write a plan a reviewer can approve in a few minutes:

- the goal, in a sentence or two;
- the approach, and why this one;
- the files to change;
- where to test, the tests to write first there, and the evidence the build will report (including e2e, if the repository has it);
- risks and open questions.

When you are done, write {{.ResultFile}} as JSON: {"kind": "plan", "body": "<the plan, in Markdown>"}.

If you cannot plan without an answer from the human, write {"kind": "question", "body": "<the question, and what depends on it>"} instead.
