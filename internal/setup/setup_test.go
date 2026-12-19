package setup_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/setup"
)

// fakeGitHub is an in-memory board and label set.
type fakeGitHub struct {
	boards       map[int]*gh.Board
	labels       []gh.Label
	nextNumber   int
	writes       []string
	setOptionErr error
}

func newFakeGitHub() *fakeGitHub { return &fakeGitHub{boards: map[int]*gh.Board{}, nextNumber: 1} }

func (f *fakeGitHub) RepoIDs(_ context.Context, owner, name string) (string, string, error) {
	return "R_" + name, "O_" + owner, nil
}

func (f *fakeGitHub) CreateProject(_ context.Context, _, _, title string) (int, error) {
	n := f.nextNumber
	f.nextNumber++
	// GitHub gives a new board a Status field with these three options.
	f.boards[n] = &gh.Board{ID: "PVT", Title: title, Status: gh.StatusField{ID: "F", Options: []gh.Option{
		{ID: "t", Name: "Todo", Color: "GRAY"}, {ID: "p", Name: "In Progress", Color: "YELLOW"}, {ID: "d", Name: "Done", Color: "GREEN"},
	}}}
	f.writes = append(f.writes, "create project")
	return n, nil
}

func (f *fakeGitHub) ReadBoard(_ context.Context, _ string, n int) (gh.Board, error) {
	b, ok := f.boards[n]
	if !ok {
		return gh.Board{}, &gh.NoBoardError{Number: n}
	}
	return *b, nil
}

func (f *fakeGitHub) SetStatusOptions(_ context.Context, _ string, opts []gh.Option) error {
	if f.setOptionErr != nil {
		return f.setOptionErr
	}
	for _, b := range f.boards {
		var out []gh.Option
		for i, o := range opts {
			if o.ID == "" {
				o.ID = "new" + string(rune('a'+i))
			}
			out = append(out, o)
		}
		b.Status.Options = out
	}
	f.writes = append(f.writes, "set options")
	return nil
}

func (f *fakeGitHub) Labels(context.Context, string) ([]gh.Label, error) { return f.labels, nil }

func (f *fakeGitHub) CreateLabel(_ context.Context, _ string, l gh.Label) error {
	f.labels = append(f.labels, l)
	f.writes = append(f.writes, "label "+l.Name)
	return nil
}

func optionNames(opts []gh.Option) []string {
	var n []string
	for _, o := range opts {
		n = append(n, o.Name)
	}
	return n
}

func TestRunCreatesABoardWithExactlyTheLanes(t *testing.T) {
	f := newFakeGitHub()

	res, err := setup.Run(context.Background(), f, "petebeegle-lab", "orthanc", 0)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !res.Created || res.Project != 1 {
		t.Errorf("result = %+v, want a created board numbered 1", res)
	}
	got := optionNames(f.boards[1].Status.Options)
	want := []string{"Backlog", "Ready", "Planning", "Plan Review", "Building", "PR Review", "Blocked", "Done"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("options = %v, want %v (GitHub's Todo and In Progress dropped)", got, want)
	}
	if f.boards[1].Status.Options[7].ID != "d" {
		t.Errorf("Done kept ID %q, want the existing option's ID", f.boards[1].Status.Options[7].ID)
	}
	if len(f.labels) != 3 {
		t.Errorf("labels = %v, want orthanc:paused, model:opus, model:sonnet", f.labels)
	}
}

func TestRunIsIdempotent(t *testing.T) {
	f := newFakeGitHub()
	ctx := context.Background()
	if _, err := setup.Run(ctx, f, "petebeegle-lab", "orthanc", 0); err != nil {
		t.Fatal(err)
	}
	f.writes = nil

	res, err := setup.Run(ctx, f, "petebeegle-lab", "orthanc", 1)
	if err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if len(f.writes) != 0 {
		t.Errorf("second run wrote %v, want nothing", f.writes)
	}
	if res.Created || len(res.AddedLanes) != 0 || len(res.AddedLabels) != 0 {
		t.Errorf("result = %+v, want no changes", res)
	}
}

func TestRunOnAnExistingBoardKeepsExtraOptions(t *testing.T) {
	f := newFakeGitHub()
	f.boards[5] = &gh.Board{ID: "PVT", Status: gh.StatusField{ID: "F", Options: []gh.Option{
		{ID: "x", Name: "Someday", Color: "GRAY"}, {ID: "r", Name: "Ready", Color: "RED", Description: "mine"},
	}}}
	f.labels = []gh.Label{{Name: "ORTHANC:PAUSED"}} // label names are case-insensitive

	res, err := setup.Run(context.Background(), f, "petebeegle-lab", "orthanc", 5)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	opts := f.boards[5].Status.Options
	if got := optionNames(opts); got[len(got)-1] != "Someday" || len(got) != 9 {
		t.Errorf("options = %v, want the eight lanes then Someday", got)
	}
	if opts[1].ID != "r" || opts[1].Color != "RED" || opts[1].Description != "mine" {
		t.Errorf("Ready = %+v, want the existing option untouched", opts[1])
	}
	if len(res.Extras) != 1 || res.Extras[0] != "Someday" {
		t.Errorf("extras = %v", res.Extras)
	}
	if len(res.AddedLabels) != 2 {
		t.Errorf("added labels = %v, want only the two model labels", res.AddedLabels)
	}
}

func TestRunPrintsManualStepsWhenOptionsCantBeSet(t *testing.T) {
	f := newFakeGitHub()
	f.boards[2] = &gh.Board{ID: "PVT", Status: gh.StatusField{ID: "F"}}
	f.setOptionErr = errors.New("forbidden")

	_, err := setup.Run(context.Background(), f, "petebeegle-lab", "orthanc", 2)
	if err == nil {
		t.Fatal("Run succeeded, want an error")
	}
	for _, l := range lane.Default() {
		if !strings.Contains(err.Error(), string(l)) {
			t.Errorf("error does not list lane %q:\n%v", l, err)
		}
	}
	if !strings.Contains(err.Error(), "forbidden") {
		t.Errorf("error lost the cause: %v", err)
	}
}

func TestCheckNamesWhatIsMissing(t *testing.T) {
	status := gh.StatusField{ID: "F", Options: []gh.Option{{Name: "Ready"}, {Name: "Done"}}}
	labels := []gh.Label{{Name: "orthanc:paused"}}

	problems := setup.Compute(status, labels).Problems()

	joined := strings.Join(problems, "\n")
	for _, want := range []string{"Planning", "Plan Review", "model:opus", "model:sonnet"} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems do not mention %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "orthanc:paused") {
		t.Errorf("problems mention a label that exists:\n%s", joined)
	}
}

func TestCheckPassesOnACompleteBoard(t *testing.T) {
	var opts []gh.Option
	for _, l := range lane.Default() {
		opts = append(opts, gh.Option{Name: string(l)})
	}
	opts = append(opts, gh.Option{Name: "Someday"})

	p := setup.Compute(gh.StatusField{ID: "F", Options: opts}, setup.DesiredLabels())

	if probs := p.Problems(); len(probs) != 0 {
		t.Errorf("problems = %v, want none (extra options are fine)", probs)
	}
}

func TestCheckFlagsAMissingStatusField(t *testing.T) {
	probs := setup.Compute(gh.StatusField{}, setup.DesiredLabels()).Problems()
	if len(probs) == 0 || !strings.Contains(probs[0], "Status field") {
		t.Errorf("problems = %v, want a missing Status field", probs)
	}
}
