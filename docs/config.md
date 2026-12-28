# Per-repo settings: `.github/orthanc.yaml`

A target repo can tune its agent runs with `.github/orthanc.yaml` on its
default branch. The file is optional, and so is every field in it.

```yaml
lanes:
  refining:
    effort: low
  planning:
    model: opus          # alias or full model ID
    effort: high         # low, medium, high, xhigh or max
    timeout: 30m         # clamped to the 50m cap
    prompt: .github/orthanc/planning.md
  building:
    model: sonnet
    timeout: 45m
    prompt: .github/orthanc/building.md
agentImage: ghcr.io/owner/repo-agent@sha256:...
```

Unknown fields are errors, so a typo is caught rather than ignored.

## Fields

| Field | Meaning | Default |
|---|---|---|
| `lanes.refining`, `lanes.planning`, `lanes.building` | Settings for that agent lane. Other lane names are errors: lanes belong to the board, not the repo. | none |
| `model` | Passed to `claude --model`. An alias (`opus`, `sonnet`) or a full model ID. Letters, digits and `. _ [ ] -` only, starting with a letter or digit. A typo is not caught here; the run fails. | `refining` and `planning`: `claude-opus-5-6`. `building`: its [tier's](lanes.md#the-build-tier). |
| `effort` | Passed to `claude --effort`: `low`, `medium`, `high`, `xhigh` or `max`. Anything else makes the file invalid. | `refining` and `planning`: `medium`. `building`: its tier's. |
| `timeout` | The run's time limit, a Go duration such as `30m`. Must be positive. Values above 50 minutes are clamped to 50 minutes, below the one-hour life of the push token. Claude is stopped 3 minutes before the limit, or halfway through a limit under 6 minutes, so that a `Building` run can still push its work, including what it had not committed. | 45 minutes |
| `prompt` | A file in the repo, relative to its root, with no `..`. At most 256 KiB, as is `orthanc.yaml` itself. | none |
| `agentImage` | An image for the `setup` and `claude` steps, pinned by digest (`name@sha256:<64 hex digits>`). It must be built `FROM` orthanc's agent image; orthanc can't check that. That base has Go, `gcc` and `libc6-dev`, Node and npm, `python3`, `git`, `make`, `curl`, `jq`, `helm`, `golangci-lint` and `ko`. | orthanc's agent image |

## How the settings are used

- **Where they are read.** Only from the head of the repo's default branch,
  never from an agent's branch. orthanc asks for the head commit with a
  conditional request, so a poll where nothing changed costs no rate limit,
  and reads the file and the prompt files again only when the head moves.
- **When they are fixed.** A run's settings are taken when it launches. A
  change merged later affects only runs launched after it. The commit they came
  from is on the Job as the annotation `orthanc.dev/config-sha`: the head
  commit when the repo has no file.
- **Model and effort.** The repo file's, else the built-in default. For `building`,
  the default is what the build's [tier](lanes.md#the-build-tier) runs on. So a `model`
  or `effort` for `building` in this file wins over the tier, for every tier and for
  retries. Each is decided by itself: with only `model` set, the effort is still the
  tier's. To let plans choose the model, set neither. This file can't define tiers:
  they are a [setting of the controller](configuration.md#tiers). orthanc reads
  no labels (see `docs/decisions.md`, "The Status field is the only lane
  state"), so there is no label override.
- **Prompt.** The repo's prompt is appended to orthanc's own, under the
  heading "Repository instructions". It never replaces it: the instructions
  for the result file stay with orthanc.
- **Image.** Replaces only the `setup` and `claude` containers, so the image
  can bring its own setup script. `prepare` and `finish`,
  which handle the push token, always use orthanc's own image. The repo's
  image does run with the Claude token, and it supplies the `claude` binary,
  so treat `agentImage` as trusted as the default branch itself.

## A Go build cache for your repo

In a repo with a `go.mod`, the setup step copies a Go build cache from the image,
so the agent's first `go test` doesn't compile dependencies. orthanc's image
holds the standard library and orthanc's own dependencies. To cover your repo's,
build an image that replaces the files in `/usr/local/share/orthanc/go-build`,
or that sets `ORTHANC_GO_CACHE_SEED` to another directory. Fill the cache as
orthanc's [Dockerfile](https://github.com/petebeegle-lab/orthanc/blob/main/build/agent/Dockerfile)
does in its `warm` stage: with `HOME=/home/agent`, in `/workspace/repo`, on the
image the agent runs in. Go can't reuse most of a cache built with another home.

The files must be readable by uid 1000. If the cache is missing or can't be
copied, setup says so and the run goes on without it.

## A missing or invalid file

- A missing file, or a prompt file that doesn't exist, means the built-in
  defaults apply. A missing prompt is logged as a warning once per commit.
- An **invalid** file means orthanc launches no new runs for that repo. A
  `prompt` that names a directory, or any file over 256 KiB, is invalid too. That
  covers first launches, retries and relaunches after a usage-limit hold. Cards
  wait in their lane, and the log says `queued ... reason="invalid repo config"`.
  The error is logged once per config commit. Runs already going are
  unaffected, and their results are posted as usual. Fix the file on the
  default branch and the next poll launches the waiting cards.
- If GitHub can't be asked for the settings, new runs wait too, with the reason
  `repo config unavailable`.

The gauge `orthanc_repo_config_valid{repo}` is `1` when the file is valid or
absent and `0` when it is invalid.
