# orthanc

orthanc runs Claude Code agents from a GitHub Projects board. Each issue's
card sits in a lane. Agents work the issues in their lanes, and a human reviews
the issues in theirs: the plan, the pull request, and any questions the agents
ask.

It runs as a Go controller on Kubernetes. Each agent run is its own Job. The
build produces two container images (`orthanc` and `orthanc-agent`) and a Helm
chart, all published to GHCR.

Status: being designed and built. See the issues.
