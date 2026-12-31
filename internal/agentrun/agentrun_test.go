package agentrun_test

import (
	"encoding/json"
	"fmt"
	"slices"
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
		"one ticket":     {tickets(1, nil), nil},
		"ten tickets":    {tickets(10, nil), nil},
		"longest title":  {tickets(2, func(ts []agentrun.Ticket) { ts[0].Title = strings.Repeat("é", 256) }), nil},
		"most text":      {tickets(2, func(ts []agentrun.Ticket) { ts[0].Body = strings.Repeat("é", 49_000) }), nil},
		"no tickets":     {tickets(0, nil), []string{"0 tickets", "1 to 10"}},
		"eleven tickets": {tickets(11, nil), []string{"11 tickets", "1 to 10"}},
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

// The third of four tickets names blockers, as an agent would write them.
func TestATicketCanOnlyBeBlockedByEarlierOnes(t *testing.T) {
	const result = `{"kind": "tickets", "body": "Big.", "tickets": [{"title": "A", "body": "a"}, {"title": "B", "body": "b", "blockedBy": %s},
		{"title": "C", "body": "c", "blockedBy": %s}, {"title": "D", "body": "d"}]}`
	for name, tc := range map[string]struct {
		second, third string
		want          []int  // the third ticket's blockers
		err           string // none when the result is usable
	}{
		"earlier tickets": {"[1]", "[1, 2]", []int{1, 2}, ""},
		"none":            {"[]", "null", nil, ""},
		"repeated":        {"[]", "[2, 1, 2]", []int{1, 2}, ""},
		"itself":          {"[]", "[3]", nil, "ticket 3 is blocked by ticket 3, but only tickets 1 to 2 come before it"},
		"a later one":     {"[]", "[1, 4]", nil, "ticket 3 is blocked by ticket 4, but only tickets 1 to 2 come before it"},
		"one before it":   {"[3]", "[]", nil, "ticket 2 is blocked by ticket 3, but only ticket 1 comes before it"},
		"zero":            {"[]", "[0]", nil, "ticket 3 is blocked by ticket 0, but"},
		"negative":        {"[]", "[-1]", nil, "ticket 3 is blocked by ticket -1, but"},
		"unknown":         {"[]", "[99]", nil, "ticket 3 is blocked by ticket 99, but"},
		"a string":        {"[]", `["SENSITIVE"]`, nil, "ticket 3 has a blockedBy that isn't a list of ticket numbers"},
		"a fraction":      {"[]", "[1.5]", nil, "ticket 3 has a blockedBy that isn't"},
		"not a list":      {"1", "[]", nil, "ticket 2 has a blockedBy that isn't"},
	} {
		t.Run(name, func(t *testing.T) {
			var r agentrun.Result
			err := json.Unmarshal(fmt.Appendf(nil, result, tc.second, tc.third), &r)
			if err == nil {
				err = r.Validate()
			}
			if tc.err != "" {
				if err == nil || !strings.Contains(err.Error(), tc.err) {
					t.Fatalf("err = %v, want %q", err, tc.err)
				}
				// It reaches a public comment.
				if strings.Contains(err.Error(), "SENSITIVE") || strings.Contains(err.Error(), "1.5") {
					t.Errorf("err quotes the value: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Tickets) != 4 || r.Tickets[2].Title != "C" || r.Body != "Big." || !slices.Equal(r.Tickets[2].BlockedBy, tc.want) {
				t.Errorf("result = %+v, want ticket 3 blocked by %v", r, tc.want)
			}
		})
	}
	r := tickets(2, func(ts []agentrun.Ticket) { ts[0].BlockedBy = []int{1} })
	if err := r.Validate(); err == nil || !strings.Contains(err.Error(), "ticket 1 is blocked by ticket 1, but no ticket comes before it") {
		t.Errorf("err = %v", err)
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

func TestAPlansTierIsReadAndABadOneNeverFailsTheResult(t *testing.T) {
	for in, want := range map[string][2]string{
		`"tier":"small","tierReason":"The plan names every file."`: {"small", "The plan names every file."},
		`"tier":"tiny"`:                 {"tiny", ""},
		`"tier":3,"tierReason":["x"]`:   {"(not text)", ""},
		`"tier":null,"tierReason":null`: {"", ""},
		`"note":"x"`:                    {"", ""},
	} {
		var r agentrun.Result
		if err := json.Unmarshal([]byte(`{"kind":"plan","body":"1. do",`+in+`}`), &r); err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		// The outcome line carries it from the Job to the controller.
		out, err := agentrun.ParseOutcome(strings.NewReader(agentrun.Outcome{Result: &r}.Line() + "\n"))
		if err != nil || r.Validate() != nil || out.Result.Tier != want[0] || out.Result.TierReason != want[1] || out.Result.Body != "1. do" {
			t.Errorf("%s: result = %+v, %v, want %q", in, out.Result, err, want)
		}
	}
}

func TestATicketsTierIsReadAndABadOneNeverFailsTheSplit(t *testing.T) {
	for in, want := range map[string][2]string{
		`"tier":"small","tierReason":"The plan names every file."`: {"small", "The plan names every file."},
		`"tier":"tiny"`:                 {"tiny", ""},
		`"tier":3,"tierReason":["x"]`:   {"(not text)", ""},
		`"tier":["x"],"tierReason":3`:   {"(not text)", ""},
		`"tier":null,"tierReason":null`: {"", ""},
		`"note":"x"`:                    {"", ""},
	} {
		var r agentrun.Result
		text := `{"kind":"tickets","body":"why","tickets":[{"title":"One","body":"1"},{"title":"Two","body":"2","blockedBy":[1],` + in + `}]}`
		if err := json.Unmarshal([]byte(text), &r); err != nil {
			t.Errorf("%s: %v", in, err)
			continue
		}
		// The outcome line carries it from the Job to the controller.
		out, err := agentrun.ParseOutcome(strings.NewReader(agentrun.Outcome{Result: &r}.Line() + "\n"))
		if err != nil || r.Validate() != nil || len(out.Result.Tickets) != 2 {
			t.Errorf("%s: outcome = %+v, %v", in, out, err)
			continue
		}
		one, two := out.Result.Tickets[0], out.Result.Tickets[1]
		if one.Tier != "" || one.TierReason != "" || two.Tier != want[0] || two.TierReason != want[1] || two.Body != "2" || len(two.BlockedBy) != 1 {
			t.Errorf("%s: tickets = %+v and %+v, want the second with %q", in, one, two, want)
		}
	}
}
