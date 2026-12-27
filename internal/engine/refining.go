package engine

import (
	"github.com/petebeegle-lab/orthanc/internal/marker"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// A Refining run proposes a description for a thin issue. See docs/decisions.md,
// "Refining proposes a description in a comment".

const refinementFooter = "---\nTo use it, copy what you want into the issue's description and drag the card to **Ready**: Planning doesn't see this comment. " +
	"To change it, comment and drag the card back to **Refining**."

// refinementMarker opens a proposal in orthanc's comment. A refinement-end
// marker closes it.
type refinementMarker struct {
	Run string `json:"run"`
}

// markRefinement wraps a proposal in its markers. The text is escaped, so it
// can't hold a marker of its own.
func markRefinement(run *runner.State, text string) string {
	return marker.MustEncode("refinement", refinementMarker{Run: run.ID}) +
		"\n\n" + escapeMarkers(text) + "\n\n" + marker.MustEncode("refinement-end", struct{}{})
}
