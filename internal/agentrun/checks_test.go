package agentrun_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

func TestRemainingChecksAreDecodedLeniently(t *testing.T) {
	long := `"` + strings.Repeat("x", 9<<10) + `"`
	bad := []string{agentrun.UnusableChecks}
	for name, tc := range map[string]struct {
		field string
		want  []string // nil and empty differ
	}{
		"absent":            {``, nil},
		"null":              {`, "remainingChecks": null`, nil},
		"empty":             {`, "remainingChecks": []`, []string{}},
		"a list":            {`, "remainingChecks": ["one", "two <b>\nlines"]`, []string{"one", "two <b>\nlines"}},
		"blanks among them": {`, "remainingChecks": ["", "one", " \n", null]`, []string{"one"}},
		"one string":        {`, "remainingChecks": "one"`, []string{"one"}},
		"only blanks":       {`, "remainingChecks": [" ", ""]`, bad},
		"a blank string":    {`, "remainingChecks": ""`, bad},
		"a number":          {`, "remainingChecks": 3`, bad},
		"false":             {`, "remainingChecks": false`, bad},
		"an object":         {`, "remainingChecks": {"a": "b"}`, bad},
		"a mixed list":      {`, "remainingChecks": ["one", {"a": "b"}]`, bad},
		"long":              {`, "remainingChecks": [` + long + `]`, []string{strings.Trim(long, `"`)}},
		"too long":          {`, "remainingChecks": [` + long + `,` + long + `]`, bad},
		"too many":          {`, "remainingChecks": ["x"` + strings.Repeat(`,"x"`, 5000) + `]`, bad},
	} {
		t.Run(name, func(t *testing.T) {
			var r agentrun.Result
			if err := json.Unmarshal([]byte(`{"kind": "summary", "body": "Done."`+tc.field+`}`), &r); err != nil {
				t.Fatal(err)
			}
			o, err := agentrun.ParseOutcome(strings.NewReader(agentrun.Outcome{Result: &r}.Line()))
			if err != nil {
				t.Fatal(err)
			}
			for where, got := range map[string]agentrun.Result{"the file": r, "the outcome line": *o.Result} {
				if !slices.Equal(got.RemainingChecks, tc.want) || (got.RemainingChecks == nil) != (tc.want == nil) {
					t.Errorf("from %s: %.200q, want %.200q", where, got.RemainingChecks, tc.want)
				}
				if got.Body != "Done." || got.Validate() != nil {
					t.Errorf("from %s: the result was lost: %+v", where, got)
				}
			}
		})
	}
}
