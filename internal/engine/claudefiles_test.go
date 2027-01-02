package engine_test

import (
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/lane"
)

// The push step refuses such a change, so the lanes that could lead to one say so.
func TestThePromptsSayThatOnlyAPersonChangesClaudesFiles(t *testing.T) {
	for l, want := range map[lane.Lane][]string{
		lane.Building: {
			"Never commit a change to anything in a `.claude/` directory or to a `.mcp.json` file, at any depth",
			"even if a later one undoes it, nothing is pushed",
			"describe it at the top of your summary for a person to make",
			"this is the one case where you may rewrite history",
			"keep them exactly as git merges them",
		},
		lane.Planning: {
			"A Building run can't change anything in a `.claude/` directory, or a `.mcp.json` file, at any depth",
			"say that a person makes it, and whether before or after the merge",
		},
	} {
		t.Run(string(l), func(t *testing.T) { wantAll(t, newWorld(t).start(l).Prompt, want...) })
	}
}
