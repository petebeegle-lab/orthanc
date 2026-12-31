package agentrun_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// One proposal that can't be decoded must not lose the findings or the others.
func TestAProposalThatCannotBeDecodedLeavesTheRest(t *testing.T) {
	const good = `{"repo":"o/r","title":"T","body":"B","coveredBy":12}`
	for name, tc := range map[string]struct {
		proposals string
		want      []agentrun.Proposal
	}{
		"good":               {`[` + good + `]`, []agentrun.Proposal{{Repo: "o/r", Title: "T", Body: "B", CoveredBy: 12}}},
		"none":               {`[]`, nil},
		"null":               {`null`, nil},
		"a string for one":   {`["SENSITIVE",` + good + `]`, []agentrun.Proposal{{Unreadable: true}, {Repo: "o/r", Title: "T", Body: "B", CoveredBy: 12}}},
		"null for one":       {`[null]`, []agentrun.Proposal{{Unreadable: true}}},
		"a bad coveredBy":    {`[{"repo":"o/r","title":"T","body":"B","coveredBy":"SENSITIVE"}]`, []agentrun.Proposal{{Unreadable: true}}},
		"a number as a body": {`[{"repo":"o/r","title":"T","body":1}]`, []agentrun.Proposal{{Unreadable: true}}},
		"not a list":         {`{"title":"SENSITIVE"}`, []agentrun.Proposal{{Unreadable: true}}},
	} {
		t.Run(name, func(t *testing.T) {
			var r agentrun.Result
			if err := json.Unmarshal([]byte(`{"kind":"summary","body":"Findings.","proposals":`+tc.proposals+`}`), &r); err != nil {
				t.Fatal(err)
			}
			if err := r.Validate(); err != nil || r.Body != "Findings." {
				t.Fatalf("result = %+v, %v; want the findings", r, err)
			}
			// The controller reads it back from the Job's logs.
			o, err := agentrun.ParseOutcome(strings.NewReader(agentrun.Outcome{Result: &r}.Line()))
			if err != nil {
				t.Fatal(err)
			}
			for _, got := range [][]agentrun.Proposal{r.Proposals, o.Result.Proposals} {
				if len(got) != len(tc.want) {
					t.Fatalf("proposals = %+v, want %+v", got, tc.want)
				}
				for i := range got {
					if got[i] != tc.want[i] {
						t.Errorf("proposal %d = %+v, want %+v", i+1, got[i], tc.want[i])
					}
				}
			}
		})
	}
}

func TestOnlyProposalsWithinTheLimitsAreUsed(t *testing.T) {
	ok := agentrun.Proposal{Repo: "o/r", Title: "T", Body: "B"}
	with := func(change func(*agentrun.Proposal)) agentrun.Proposal {
		p := ok
		change(&p)
		return p
	}
	for name, tc := range map[string]struct {
		in      []agentrun.Proposal
		kept    int
		dropped []string // in the reasons, in order
	}{
		"five": {[]agentrun.Proposal{ok, ok, ok, ok, ok}, 5, nil},
		"six":  {[]agentrun.Proposal{ok, ok, ok, ok, ok, ok}, 5, []string{"proposal 6 is over the limit of 5"}},
		"a bad one doesn't use up the limit": {[]agentrun.Proposal{{Unreadable: true}, ok, ok, ok, ok, ok}, 5,
			[]string{"proposal 1 couldn't be read"}},
		"no title":         {[]agentrun.Proposal{with(func(p *agentrun.Proposal) { p.Title = " " }), ok}, 1, []string{"proposal 1 can't be used: its title is empty"}},
		"two-line title":   {[]agentrun.Proposal{with(func(p *agentrun.Proposal) { p.Title = "a\nb" })}, 0, []string{"line break"}},
		"no body":          {[]agentrun.Proposal{with(func(p *agentrun.Proposal) { p.Body = "" })}, 0, []string{"its body is empty"}},
		"no body, covered": {[]agentrun.Proposal{with(func(p *agentrun.Proposal) { p.Body, p.CoveredBy = "", 3 })}, 1, nil},
		"covered by -1":    {[]agentrun.Proposal{with(func(p *agentrun.Proposal) { p.CoveredBy = -1 })}, 0, []string{"proposal 1 couldn't be read"}},
		"too much text": {[]agentrun.Proposal{with(func(p *agentrun.Proposal) { p.Body = strings.Repeat("x", 20<<10) }),
			with(func(p *agentrun.Proposal) { p.Body = strings.Repeat("x", 5<<10) }), ok}, 2,
			[]string{"proposal 2 would take the text of them all over the limit of 24 KiB"}},
	} {
		t.Run(name, func(t *testing.T) {
			kept, dropped := agentrun.PickProposals(tc.in)
			if len(kept) != tc.kept || len(dropped) != len(tc.dropped) {
				t.Fatalf("kept %d, dropped %q; want %d and %q", len(kept), dropped, tc.kept, tc.dropped)
			}
			for i, want := range tc.dropped {
				if !strings.Contains(dropped[i], want) {
					t.Errorf("reason %q lacks %q", dropped[i], want)
				}
			}
		})
	}
}
