// Package lane names the board lanes. A lane is the value of the board's
// Status field, so the names here must match the Status options exactly.
package lane

// Lane is one column of the board.
type Lane string

// The default pipeline. See docs/decisions.md and issue #1.
const (
	Backlog    Lane = "Backlog"
	Refining   Lane = "Refining"
	Ready      Lane = "Ready"
	Planning   Lane = "Planning"
	PlanReview Lane = "Plan Review"
	Building   Lane = "Building"
	PRReview   Lane = "PR Review"
	Blocked    Lane = "Blocked"
	Done       Lane = "Done"
)

// Retro is the lane of a retro run. It is a run type and not a column: no card
// is ever in it, and no board needs an option for it. See docs/decisions.md,
// "A retro writes to the lab's context repository".
const Retro Lane = "Retro"

// Default returns the default pipeline in board order.
func Default() []Lane {
	return []Lane{Backlog, Refining, Ready, Planning, PlanReview, Building, PRReview, Blocked, Done}
}

// IsAgent reports whether an agent works cards in this lane.
func (l Lane) IsAgent() bool {
	return l == Refining || l == Planning || l == Building
}
