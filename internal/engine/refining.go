package engine

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/gh"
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

// lastRefinement returns the newest comment that holds a proposal orthanc
// posted. A plan can quote a proposal's marker unescaped, so a comment that ends
// with a plan's marker is not one.
func (e *Engine) lastRefinement(comments []gh.Comment) (gh.Comment, bool) {
	for _, c := range slices.Backward(comments) {
		if e.isRefinement(c) {
			return c, true
		}
	}
	return gh.Comment{}, false
}

func (e *Engine) isRefinement(c gh.Comment) bool {
	if !e.isSelf(c.Author) || strings.HasPrefix(c.Body[max(strings.LastIndex(c.Body, "<!-- orthanc:"), 0):], planMarkerOpen) {
		return false
	}
	ok, _ := marker.Decode(c.Body, "refinement", new(refinementMarker))
	return ok
}

// refinement renders the last proposal, with the time it was posted. If an edit
// removed the end marker, all that follows is kept: an extra footer does a run no
// harm, and a missing proposal does.
func (e *Engine) refinement(comments []gh.Comment) (string, bool) {
	c, ok := e.lastRefinement(comments)
	if !ok {
		return "", false
	}
	_, text, _ := strings.Cut(c.Body, "<!-- orthanc:refinement ")
	_, text, _ = strings.Cut(text, "-->")
	text, _, _ = strings.Cut(text, "<!-- orthanc:refinement-end ")
	// GitHub's web editor can save a comment with CRLF line endings.
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	return fmt.Sprintf("Posted by an earlier Refining run at %s:\n\n%s\n", c.CreatedAt.UTC().Format(time.RFC3339), text), true
}
