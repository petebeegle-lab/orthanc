package agentrun_test

import (
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

func TestResultValidate(t *testing.T) {
	cases := map[string]struct {
		r  agentrun.Result
		ok bool
	}{
		"summary":      {agentrun.Result{Kind: agentrun.Summary, Body: "did it"}, true},
		"plan":         {agentrun.Result{Kind: agentrun.Plan, Body: "1. do"}, true},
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
