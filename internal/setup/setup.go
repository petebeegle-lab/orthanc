// Package setup prepares a board for orthanc: the Status options that are its
// lanes, and the labels it reads. `orthanc setup` applies the changes, and
// the controller's startup check reports them without making them. The
// controller never changes a board on its own.
package setup

import (
	"context"
	"fmt"
	"strings"

	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

var laneLook = map[lane.Lane]struct{ color, description string }{
	lane.Backlog:    {"GRAY", "Not started"},
	lane.Ready:      {"BLUE", "Drag here to start: an agent writes a plan"},
	lane.Planning:   {"PURPLE", "An agent is writing the plan"},
	lane.PlanReview: {"YELLOW", "Review the plan; drag to Building to approve"},
	lane.Building:   {"PURPLE", "An agent is building it"},
	lane.PRReview:   {"YELLOW", "Review the pull request"},
	lane.Blocked:    {"RED", "Waiting for your answer"},
	lane.Done:       {"GREEN", "Finished"},
}

// DesiredLabels are the labels orthanc reads. They only adjust how an issue is
// handled, never its lane.
func DesiredLabels() []gh.Label {
	return []gh.Label{
		{Name: "orthanc:paused", Color: "808080", Description: "orthanc skips this issue"},
		{Name: "model:opus", Color: "5319e7", Description: "orthanc runs this issue's agents on Opus"},
		{Name: "model:sonnet", Color: "1d76db", Description: "orthanc runs this issue's agents on Sonnet"},
	}
}

// Plan is the difference between a board and what orthanc needs.
type Plan struct {
	NoStatusField bool
	MissingLanes  []lane.Lane
	Extras        []string // Status options that are not lanes; harmless
	MissingLabels []gh.Label
}

// Compute compares a board's Status field and its repository's labels with
// what orthanc needs.
func Compute(status gh.StatusField, labels []gh.Label) Plan {
	p := Plan{NoStatusField: status.ID == ""}
	have := map[string]bool{}
	for _, o := range status.Options {
		have[o.Name] = true
	}
	want := map[string]bool{}
	for _, l := range lane.Default() {
		want[string(l)] = true
		if !have[string(l)] {
			p.MissingLanes = append(p.MissingLanes, l)
		}
	}
	for _, o := range status.Options {
		if !want[o.Name] {
			p.Extras = append(p.Extras, o.Name)
		}
	}
	haveLabel := map[string]bool{}
	for _, l := range labels {
		haveLabel[strings.ToLower(l.Name)] = true
	}
	for _, l := range DesiredLabels() {
		if !haveLabel[strings.ToLower(l.Name)] {
			p.MissingLabels = append(p.MissingLabels, l)
		}
	}
	return p
}

// Problems describes, one line each, what keeps the board from working.
// Extra Status options are not problems.
func (p Plan) Problems() []string {
	var out []string
	if p.NoStatusField {
		out = append(out, "the board has no Status field")
	}
	for _, l := range p.MissingLanes {
		out = append(out, fmt.Sprintf("Status option %q is missing", l))
	}
	for _, l := range p.MissingLabels {
		out = append(out, fmt.Sprintf("label %q is missing", l.Name))
	}
	return out
}

// Options returns the Status options to write: every lane in board order,
// reusing an existing option (its ID, color and description) where the name
// matches, then the existing extras if keepExtras.
func Options(current []gh.Option, keepExtras bool) []gh.Option {
	byName := map[string]gh.Option{}
	for _, o := range current {
		byName[o.Name] = o
	}
	var out []gh.Option
	isLane := map[string]bool{}
	for _, l := range lane.Default() {
		isLane[string(l)] = true
		if o, ok := byName[string(l)]; ok {
			out = append(out, o)
			continue
		}
		look := laneLook[l]
		out = append(out, gh.Option{Name: string(l), Color: look.color, Description: look.description})
	}
	if keepExtras {
		for _, o := range current {
			if !isLane[o.Name] {
				out = append(out, o)
			}
		}
	}
	return out
}

// GitHub is what Run needs from the GitHub client.
type GitHub interface {
	RepoIDs(ctx context.Context, owner, name string) (repoID, ownerID string, err error)
	CreateProject(ctx context.Context, ownerID, repoID, title string) (int, error)
	ReadBoard(ctx context.Context, owner string, number int) (gh.Board, error)
	SetStatusOptions(ctx context.Context, fieldID string, opts []gh.Option) error
	Labels(ctx context.Context, repo string) ([]gh.Label, error)
	CreateLabel(ctx context.Context, repo string, l gh.Label) error
}

// Result says what Run did.
type Result struct {
	Project     int
	Created     bool
	AddedLanes  []lane.Lane
	AddedLabels []string
	Extras      []string
}

// Run prepares board number project in owner for repo, creating the board
// when project is 0. Running it again changes nothing.
//
// On a board it creates, Run replaces GitHub's default Status options with
// exactly the lanes. On an existing board it only adds what is missing and
// leaves other options alone.
func Run(ctx context.Context, g GitHub, owner, repo string, project int) (Result, error) {
	var res Result
	if project == 0 {
		repoID, ownerID, err := g.RepoIDs(ctx, owner, repo)
		if err != nil {
			return res, err
		}
		n, err := g.CreateProject(ctx, ownerID, repoID, repo)
		if err != nil {
			return res, fmt.Errorf("create the board: %w", err)
		}
		project, res.Created = n, true
	}
	res.Project = project

	b, err := g.ReadBoard(ctx, owner, project)
	if err != nil {
		return res, err
	}
	if b.Status.ID == "" {
		return res, fmt.Errorf("board %s#%d has no Status field; add a single-select field named Status, then run setup again", owner, project)
	}
	full := owner + "/" + repo
	labels, err := g.Labels(ctx, full)
	if err != nil {
		return res, err
	}
	p := Compute(b.Status, labels)

	if len(p.MissingLanes) > 0 || (res.Created && len(p.Extras) > 0) {
		if err := g.SetStatusOptions(ctx, b.Status.ID, Options(b.Status.Options, !res.Created)); err != nil {
			return res, fmt.Errorf("set the Status options: %w\n\n%s", err, manualSteps(owner, project))
		}
		res.AddedLanes = p.MissingLanes
	}
	if !res.Created {
		res.Extras = p.Extras
	}
	for _, l := range p.MissingLabels {
		if err := g.CreateLabel(ctx, full, l); err != nil {
			return res, fmt.Errorf("create label %q: %w", l.Name, err)
		}
		res.AddedLabels = append(res.AddedLabels, l.Name)
	}
	return res, nil
}

func manualSteps(owner string, project int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Set them by hand: open https://github.com/orgs/%s/projects/%d/settings, choose the Status field, and give it these options in this order:\n", owner, project)
	for _, l := range lane.Default() {
		fmt.Fprintf(&b, "  - %s\n", l)
	}
	return b.String()
}
