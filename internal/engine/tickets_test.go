package engine_test

import (
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/lane"
)

func TestPlanningASplitIssueAgainGetsItsTickets(t *testing.T) {
	w := newWorld(t)
	w.proposeSplit(threeTickets)
	w.approve()

	r := w.start(lane.Planning)

	wantAll(t, r.Context["tickets.md"],
		"- #202, open, ticket 3 in plan.md: Write the file\n- #201, open, ticket 2 in plan.md: Show the file\n- #200, open, ticket 1 in plan.md: Read the file\n",
		"\n# Issue #200: Read the file\n\n"+threeTickets[0].Body+"\n",
		"\n# Issue #201: Show the file\n\n"+threeTickets[1].Body+"\n",
		"\n# Issue #202: Write the file\n\nWrite it.\n")
	// Wording may change freely, so these check key phrases only.
	wantAll(t, r.Prompt, "/context/tickets.md", "only what they don't cover", "even if it is only one", "nothing is left",
		"closed as not planned", "still only a proposal", "by its title alone")
}
