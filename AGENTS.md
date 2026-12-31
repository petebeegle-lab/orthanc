# AGENTS.md

orthanc is a Go controller. It runs Claude Code agents from a GitHub Projects
board. Each issue's card sits in a lane, given by the board's Status field.
Agents work the agent lanes; a human works the review lanes and moves the cards.

## Start here

- The design is in issue #1. Work is tracked as issues on the orthanc board.
- `docs/decisions.md` records the choices the code can't explain on its own.
  Read the entry before you change behaviour it covers. If the decision
  changes, edit that entry in the same pull request.

## Invariants

Each rule here has an entry in `docs/decisions.md` that explains why.

- **GitHub is the only state.** After a restart, the controller rebuilds
  everything from the board, the issues, and orthanc's marker comments. It has
  no database and keeps no files. Saved transcripts can start a retro, but they
  never move a card or start one of its runs.
- **Agents only change code.** The agent edits, commits and writes a result
  file. It never holds a GitHub token. A separate push step pushes the one
  branch the controller named. The controller does all other GitHub writes:
  comments, pull requests, card moves, the tickets of an approved split, and the
  issues a merged retro proposed.
- **The human's move wins.** If a card moved while a run was going, the run's
  result becomes a comment and the card stays where the human put it.
- **Only allowlisted authors reach an agent.** Text from anyone else never
  enters an agent's context. Issues that orthanc's App created, from an approved
  split or a merged retro's proposals, count as allowlisted, and so do the
  descriptions of pull requests that it opened. Only a split's tickets have an
  approved plan.
- **Config and prompts come from the default branch** of the target repo,
  never from an agent's branch.
- **No secret values in the repo.** The chart refers to Secrets by name.

## Working on orthanc

- One change, one branch, one pull request. `main` changes only by merge.
- Pull requests merge through GitHub's merge queue, once a person has turned it
  on (#198). It runs CI on each one combined with `main` and the pull requests
  ahead of it, because two that pass alone can fail together. Don't update a
  branch just to catch up with `main`: that dismisses its approval.
- `make help` lists the commands. Run `make check` before finishing: it runs
  the tests, the chart checks, golangci-lint, the dashboard's query tests
  (`make dashboard`) and the docs build. It needs a C
  compiler (for `go test -race`) and `helm`; the chart tests fail without
  `helm`. It skips the docs build, and says so, when the branch changes nothing
  in `docs/` or `website/`, or when the npm registry can't be reached. It skips
  the dashboard's tests, and says so, when `logcli` isn't in `bin/` and GitHub
  can't be reached.
- CI runs the same checks as parallel jobs, plus both image builds
  (`make image` and `make agent-image`), which `make check` leaves out. Its
  `check` job, the required check on `main`, passes only if every other job
  succeeded. `make agent-image` also checks that the image's Go build cache
  covers orthanc's dependencies. If you change `build/agent/`, a person with
  Docker runs `make agent-image-check`.
- Test first. Write a test that fails, then the code that makes it pass.
  Behaviour that can be tested lands with its test.
- Commit messages and PR titles use Conventional Commits (`feat:`, `fix:`,
  `docs:`, `chore:`). release-please builds the version and changelog from
  them, so the prefix decides the release.
- GitHub and Kubernetes are reached through small interfaces. Tests use fakes:
  `httptest` servers for GitHub, the client-go fake clientset for Jobs. The
  test suite runs offline.
- A plan that adds, removes or cuts something a run is given (a file in
  `/context`, a skill, a limit on what the agent sees) quotes the sentence each
  lane's prompt will say about it, or says why none is needed.
- A change to a user-visible surface updates `docs/` in the same pull request.
  Tests enforce the names (config keys, flags, lanes, chart values),
  and `make docs-build` checks the site. They can't catch changed behaviour:
  reread the page.
- Prefer the standard library. Logs use `log/slog`. Images are built with
  `ko`.
