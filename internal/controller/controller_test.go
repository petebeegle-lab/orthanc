package controller_test

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/trust"
)

type fakeReader struct {
	board gh.Board
	err   error
	reads int
}

func (f *fakeReader) ReadBoard(context.Context, string, int) (gh.Board, error) {
	f.reads++
	return f.board, f.err
}

type recorder struct{ polls [][]controller.View }

func (r *recorder) Observe(_ context.Context, _ config.Board, _ gh.Board, views []controller.View) {
	r.polls = append(r.polls, views)
}

func completeStatus() gh.StatusField {
	var opts []gh.Option
	for _, l := range lane.Default() {
		opts = append(opts, gh.Option{ID: "o-" + string(l), Name: string(l)})
	}
	return gh.StatusField{ID: "F", Options: opts}
}

func card(n int, repo string, moveBy string, lastCommentBy string) gh.Card {
	c := gh.Card{ItemID: "I", Lane: "Ready", Issue: gh.Issue{Repo: repo, Number: n}}
	if moveBy != "" {
		c.LastMove = &gh.Move{Actor: gh.Account{Login: moveBy}, From: "Backlog", To: "Ready", At: time.Now()}
	}
	if lastCommentBy != "" {
		c.Issue.LastComment = &gh.CommentRef{ID: 1, Author: gh.Account{Login: lastCommentBy}}
	}
	return c
}

func newController(r *fakeReader, obs controller.Observer, log *bytes.Buffer) *controller.Controller {
	return &controller.Controller{
		Boards:   []config.Board{{Owner: "petebeegle-lab", Project: 1, Repos: []string{"orthanc"}}},
		GitHub:   r,
		Trust:    trust.New([]string{"petebeegle"}),
		Observer: obs,
		Log:      slog.New(slog.NewTextHandler(log, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Interval: time.Millisecond,
	}
}

func TestPollOnceMarksTrustedMovesAndComments(t *testing.T) {
	r := &fakeReader{board: gh.Board{ID: "PVT", Status: completeStatus(), Cards: []gh.Card{
		card(1, "petebeegle-lab/orthanc", "petebeegle", "petebeegle"),
		card(2, "petebeegle-lab/orthanc", "stranger", "stranger"),
		card(3, "petebeegle-lab/orthanc", "", ""),
	}}}
	rec := &recorder{}
	var log bytes.Buffer

	if err := newController(r, rec, &log).PollOnce(context.Background()); err != nil {
		t.Fatalf("PollOnce: %v", err)
	}
	if len(rec.polls) != 1 || len(rec.polls[0]) != 3 {
		t.Fatalf("observed %v", rec.polls)
	}
	v := rec.polls[0]
	if !v[0].MoveTrusted || !v[0].LastCommentTrusted {
		t.Errorf("card 1 = %+v, want trusted move and comment", v[0])
	}
	if v[1].MoveTrusted || v[1].LastCommentTrusted {
		t.Errorf("card 2 = %+v, want an untrusted move and comment", v[1])
	}
	if v[2].MoveTrusted {
		t.Errorf("card 3 = %+v: a card with no recorded move must not count as trusted", v[2])
	}
}

func TestPollOnceSkipsCardsFromOtherRepos(t *testing.T) {
	r := &fakeReader{board: gh.Board{ID: "PVT", Status: completeStatus(), Cards: []gh.Card{
		card(1, "petebeegle-lab/orthanc", "petebeegle", ""),
		card(2, "petebeegle-lab/elsewhere", "petebeegle", ""),
	}}}
	rec := &recorder{}
	var log bytes.Buffer

	if err := newController(r, rec, &log).PollOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(rec.polls[0]) != 1 || rec.polls[0][0].Card.Issue.Number != 1 {
		t.Errorf("observed %+v, want only the orthanc card", rec.polls[0])
	}
}

func TestPollOnceReportsReadErrorsWithoutObserving(t *testing.T) {
	r := &fakeReader{err: errors.New("rate limited")}
	rec := &recorder{}
	var log bytes.Buffer

	err := newController(r, rec, &log).PollOnce(context.Background())
	if err == nil || !strings.Contains(err.Error(), "rate limited") || !strings.Contains(err.Error(), "petebeegle-lab#1") {
		t.Errorf("err = %v, want the cause and the board", err)
	}
	if len(rec.polls) != 0 {
		t.Errorf("observed a board that failed to read")
	}
}

func TestCheckRefusesAnIncompleteBoard(t *testing.T) {
	r := &fakeReader{board: gh.Board{ID: "PVT", Status: gh.StatusField{ID: "F", Options: []gh.Option{{Name: "Ready"}}}}}
	var log bytes.Buffer

	err := newController(r, &recorder{}, &log).Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), "Planning") || !strings.Contains(err.Error(), "orthanc setup") {
		t.Errorf("err = %v, want the missing lanes and a pointer to orthanc setup", err)
	}
}

func TestCheckNamesAMissingRefiningLane(t *testing.T) {
	status := completeStatus()
	status.Options = slices.DeleteFunc(status.Options, func(o gh.Option) bool { return o.Name == "Refining" })
	var log bytes.Buffer

	err := newController(&fakeReader{board: gh.Board{ID: "PVT", Status: status}}, &recorder{}, &log).Check(context.Background())
	if err == nil || !strings.Contains(err.Error(), `"Refining" is missing`) {
		t.Errorf("err = %v, want it to name Refining", err)
	}
}

func TestCheckPassesACompleteBoard(t *testing.T) {
	r := &fakeReader{board: gh.Board{ID: "PVT", Status: completeStatus()}}
	var log bytes.Buffer

	if err := newController(r, &recorder{}, &log).Check(context.Background()); err != nil {
		t.Errorf("Check: %v", err)
	}
}

func TestRunChecksThenPollsUntilCancelled(t *testing.T) {
	r := &fakeReader{board: gh.Board{ID: "PVT", Status: completeStatus()}}
	rec := &recorder{}
	var log bytes.Buffer
	c := newController(r, rec, &log)
	ctx, cancel := context.WithCancel(context.Background())
	c.Observer = controller.ObserverFunc(func(ctx context.Context, b config.Board, board gh.Board, v []controller.View) {
		rec.Observe(ctx, b, board, v)
		if len(rec.polls) == 3 {
			cancel()
		}
	})

	err := c.Run(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Run = %v, want context.Canceled", err)
	}
	if len(rec.polls) != 3 {
		t.Errorf("polled %d times, want 3", len(rec.polls))
	}
}

func TestRunStopsBeforePollingWhenTheCheckFails(t *testing.T) {
	r := &fakeReader{board: gh.Board{ID: "PVT"}}
	var log bytes.Buffer
	c := newController(r, &recorder{}, &log)

	if err := c.Run(context.Background()); err == nil {
		t.Fatal("Run succeeded on a board with no Status field")
	}
	if r.reads != 1 {
		t.Errorf("read the board %d times, want only the check's read", r.reads)
	}
}
