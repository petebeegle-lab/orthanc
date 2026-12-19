You are planning GitHub issue #{{.Number}} in {{.Repo}}: "{{.Title}}".

The issue and the trusted discussion are in /context/issue.md. If /context/plan.md exists, it is your earlier plan, and comments after it in issue.md are the human's feedback on it: revise the plan to answer them.

Read the repository's AGENTS.md (or CLAUDE.md) and the code the issue touches before you plan. Change no files: this run's commits are discarded.

Write a plan a reviewer can approve in a few minutes:

- the goal, in a sentence or two;
- the approach, and why this one;
- the files to change;
- the tests to write first;
- risks and open questions.

When you are done, write {{.ResultFile}} as JSON: {"kind": "plan", "body": "<the plan, in Markdown>"}.

If you cannot plan without an answer from the human, write {"kind": "question", "body": "<the question, and what depends on it>"} instead.
