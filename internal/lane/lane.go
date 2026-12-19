// Package lane names the board lanes. A lane is the value of the board's
// Status field, so the names here must match the Status options exactly.
package lane

// Lane is one column of the board.
type Lane string

// The default pipeline. See docs/decisions.md and issue #1.
const (
	Backlog    Lane = "Backlog"
	Ready      Lane = "Ready"
	Planning   Lane = "Planning"
	PlanReview Lane = "Plan Review"
	Building   Lane = "Building"
	PRReview   Lane = "PR Review"
	Blocked    Lane = "Blocked"
	Done       Lane = "Done"
)

// Default returns the default pipeline in board order.
func Default() []Lane {
	return []Lane{Backlog, Ready, Planning, PlanReview, Building, PRReview, Blocked, Done}
}

// IsAgent reports whether an agent works cards in this lane.
func (l Lane) IsAgent() bool {
	return l == Planning || l == Building
}
