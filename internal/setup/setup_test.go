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

// fakeGitHub is an in-memory set of boards.
type fakeGitHub struct {
	boards       map[int]*gh.Board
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
	want := []string{"Backlog", "Refining", "Ready", "Planning", "Plan Review", "Building", "PR Review", "Blocked", "Done"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("options = %v, want %v (GitHub's Todo and In Progress dropped)", got, want)
	}
	if f.boards[1].Status.Options[8].ID != "d" {
		t.Errorf("Done kept ID %q, want the existing option's ID", f.boards[1].Status.Options[8].ID)
	}
	for _, w := range f.writes {
		if strings.HasPrefix(w, "label") {
			t.Errorf("wrote %q, want no label writes", w)
		}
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
	if res.Created || len(res.AddedLanes) != 0 {
		t.Errorf("result = %+v, want no changes", res)
	}
}

func TestRunOnAnExistingBoardKeepsExtraOptions(t *testing.T) {
	f := newFakeGitHub()
	f.boards[5] = &gh.Board{ID: "PVT", Status: gh.StatusField{ID: "F", Options: []gh.Option{
		{ID: "x", Name: "Someday", Color: "GRAY"}, {ID: "r", Name: "Ready", Color: "RED", Description: "mine"},
	}}}

	res, err := setup.Run(context.Background(), f, "petebeegle-lab", "orthanc", 5)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	opts := f.boards[5].Status.Options
	if got := optionNames(opts); got[len(got)-1] != "Someday" || len(got) != 10 {
		t.Errorf("options = %v, want the nine lanes then Someday", got)
	}
	if opts[2].ID != "r" || opts[2].Color != "RED" || opts[2].Description != "mine" {
		t.Errorf("Ready = %+v, want the existing option untouched", opts[2])
	}
	if len(res.Extras) != 1 || res.Extras[0] != "Someday" {
		t.Errorf("extras = %v", res.Extras)
	}
}

// A board made before Refining existed gains it, and every option on it keeps
// its ID, so no card loses its lane.
func TestRunAddsRefiningToAnExistingBoard(t *testing.T) {
	f := newFakeGitHub()
	var old []gh.Option
	for _, name := range []string{"Backlog", "Ready", "Planning", "Plan Review", "Building", "PR Review", "Blocked", "Done"} {
		old = append(old, gh.Option{ID: "id-" + name, Name: name, Color: "PINK"})
	}
	f.boards[5] = &gh.Board{ID: "PVT", Status: gh.StatusField{ID: "F", Options: old}}

	res, err := setup.Run(context.Background(), f, "petebeegle-lab", "orthanc", 5)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if len(res.AddedLanes) != 1 || res.AddedLanes[0] != "Refining" {
		t.Errorf("added %v, want only Refining", res.AddedLanes)
	}
	opts := f.boards[5].Status.Options
	if len(opts) != 9 || opts[1].Name != "Refining" || opts[1].Color == "" || opts[1].Description == "" {
		t.Fatalf("options = %+v, want Refining second, with a color and description", opts)
	}
	for _, o := range append(opts[:1:1], opts[2:]...) {
		if o.ID != "id-"+o.Name || o.Color != "PINK" {
			t.Errorf("%s = %+v, want it untouched", o.Name, o)
		}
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

	problems := setup.Compute(status).Problems()

	joined := strings.Join(problems, "\n")
	for _, want := range []string{"Planning", "Plan Review"} {
		if !strings.Contains(joined, want) {
			t.Errorf("problems do not mention %q:\n%s", want, joined)
		}
	}
	if strings.Contains(joined, "label") {
		t.Errorf("problems mention labels:\n%s", joined)
	}
}

func TestCheckPassesOnACompleteBoard(t *testing.T) {
	var opts []gh.Option
	for _, l := range lane.Default() {
		opts = append(opts, gh.Option{Name: string(l)})
	}
	opts = append(opts, gh.Option{Name: "Someday"})

	p := setup.Compute(gh.StatusField{ID: "F", Options: opts})

	if probs := p.Problems(); len(probs) != 0 {
		t.Errorf("problems = %v, want none (extra options are fine)", probs)
	}
}

func TestCheckFlagsAMissingStatusField(t *testing.T) {
	probs := setup.Compute(gh.StatusField{}).Problems()
	if len(probs) == 0 || !strings.Contains(probs[0], "Status field") {
		t.Errorf("problems = %v, want a missing Status field", probs)
	}
}
