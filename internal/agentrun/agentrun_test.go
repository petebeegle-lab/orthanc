package agentrun_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

func TestResultValidate(t *testing.T) {
	cases := map[string]struct {
		r  agentrun.Result
		ok bool
	}{
		"summary":      {agentrun.Result{Kind: agentrun.Summary, Body: "did it"}, true},
		"plan":         {agentrun.Result{Kind: agentrun.Plan, Body: "1. do"}, true},
		"refinement":   {agentrun.Result{Kind: "refinement", Body: "Ready to plan"}, true},
		"question":     {agentrun.Result{Kind: agentrun.Question, Body: "which?"}, true},
		"unknown kind": {agentrun.Result{Kind: "essay", Body: "x"}, false},
		"empty body":   {agentrun.Result{Kind: agentrun.Summary, Body: "  "}, false},
	}
	for name, tc := range cases {
		if err := tc.r.Validate(); (err == nil) != tc.ok {
			t.Errorf("%s: Validate() = %v, want ok=%v", name, err, tc.ok)
		}
	}
}

// tickets is a tickets result with n good tickets, changed by edit.
func tickets(n int, edit func(ts []agentrun.Ticket)) agentrun.Result {
	r := agentrun.Result{Kind: "tickets", Body: "Too big for one pull request."}
	for i := range n {
		r.Tickets = append(r.Tickets, agentrun.Ticket{Title: fmt.Sprintf("Part %d", i+1), Body: "Do it."})
	}
	if edit != nil {
		edit(r.Tickets)
	}
	return r
}

func TestATicketsResultIsCheckedTicketByTicket(t *testing.T) {
	for name, tc := range map[string]struct {
		r    agentrun.Result
		want []string // in the error; none when the result is usable
	}{
		"two tickets":    {tickets(2, nil), nil},
		"ten tickets":    {tickets(10, nil), nil},
		"longest title":  {tickets(2, func(ts []agentrun.Ticket) { ts[0].Title = strings.Repeat("é", 256) }), nil},
		"most text":      {tickets(2, func(ts []agentrun.Ticket) { ts[0].Body = strings.Repeat("é", 49_000) }), nil},
		"no tickets":     {tickets(0, nil), []string{"0 tickets", "2 to 10"}},
		"one ticket":     {tickets(1, nil), []string{"1 ticket", "2 to 10"}},
		"eleven tickets": {tickets(11, nil), []string{"11 tickets", "2 to 10"}},
		"no title":       {tickets(3, func(ts []agentrun.Ticket) { ts[1].Title = " " }), []string{"ticket 2", "title is empty"}},
		"no body":        {tickets(3, func(ts []agentrun.Ticket) { ts[2].Body = "\n" }), []string{"ticket 3", "body is empty"}},
		"long title":     {tickets(3, func(ts []agentrun.Ticket) { ts[0].Title = strings.Repeat("x", 257) }), []string{"ticket 1", "257 characters", "256"}},
		"two-line title": {tickets(3, func(ts []agentrun.Ticket) { ts[0].Title = "a\nb" }), []string{"ticket 1", "line break"}},
		"too much text":  {tickets(2, func(ts []agentrun.Ticket) { ts[0].Body = strings.Repeat("x", 50_000) }), []string{"50,000 characters"}},
		"no reason":      {agentrun.Result{Kind: "tickets", Tickets: tickets(2, nil).Tickets}, []string{"body is empty"}},
	} {
		t.Run(name, func(t *testing.T) {
			err := tc.r.Validate()
			if len(tc.want) == 0 {
				if err != nil {
					t.Errorf("Validate() = %v, want nil", err)
				}
				return
			}
			if err == nil {
				t.Fatal("Validate() = nil, want an error")
			}
			for _, s := range tc.want {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("Validate() = %q, which lacks %q", err, s)
				}
			}
		})
	}
}

func TestOutcomeRoundTripsThroughLogs(t *testing.T) {
	in := agentrun.Outcome{Result: &agentrun.Result{Kind: agentrun.Plan, Body: "line one\nline two"}, Pushed: true, Head: "abc123"}
	logs := "cloning...\n" + in.Line() + "\n"

	out, err := agentrun.ParseOutcome(strings.NewReader(logs))
	if err != nil {
		t.Fatalf("ParseOutcome: %v", err)
	}
	if out.Result == nil || out.Result.Body != "line one\nline two" || !out.Pushed || out.Head != "abc123" {
		t.Errorf("outcome = %+v", out)
	}
}

func TestParseOutcomeTakesTheLastLine(t *testing.T) {
	first := agentrun.Outcome{Error: "first"}
	last := agentrun.Outcome{Error: "last"}
	out, err := agentrun.ParseOutcome(strings.NewReader(first.Line() + "\n" + last.Line() + "\n"))
	if err != nil || out.Error != "last" {
		t.Errorf("outcome = %+v, %v; want the last line", out, err)
	}
}

func TestParseOutcomeWithNoLineIsAnError(t *testing.T) {
	if _, err := agentrun.ParseOutcome(strings.NewReader("nothing here\n")); err == nil {
		t.Error("ParseOutcome succeeded on logs with no outcome line")
	}
}

func TestAHeldOutcomeRoundTripsThroughLogs(t *testing.T) {
	at := time.Date(2026, 12, 20, 15, 0, 0, 0, time.UTC)
	in := agentrun.Outcome{UsageLimit: true, ResetsAt: &at}
	out, err := agentrun.ParseOutcome(strings.NewReader(in.Line() + "\n"))
	if err != nil {
		t.Fatalf("ParseOutcome: %v", err)
	}
	if !out.UsageLimit || out.ResetsAt == nil || !out.ResetsAt.Equal(at) {
		t.Errorf("outcome = %+v", out)
	}
	plain, _ := agentrun.ParseOutcome(strings.NewReader(agentrun.Outcome{Error: "x"}.Line() + "\n"))
	if plain.UsageLimit || plain.ResetsAt != nil {
		t.Errorf("a plain outcome reads as held: %+v", plain)
	}
}

func TestUsageRoundTripsThroughLogsAndOldLinesStillParse(t *testing.T) {
	in := agentrun.Outcome{Error: "x", Usage: &agentrun.Usage{InputTokens: 10, OutputTokens: 20, CacheReadTokens: 30, CacheCreationTokens: 40, CostUSD: 1.25}}
	out, err := agentrun.ParseOutcome(strings.NewReader(in.Line() + "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if out.Usage == nil || *out.Usage != *in.Usage {
		t.Errorf("usage = %+v, want %+v", out.Usage, in.Usage)
	}
	old, err := agentrun.ParseOutcome(strings.NewReader(`ORTHANC-OUTCOME {"pushed":false,"error":"old"}` + "\n"))
	if err != nil || old.Usage != nil || old.Error != "old" {
		t.Errorf("old line = %+v, %v", old, err)
	}
}
