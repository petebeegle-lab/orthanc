package docscheck_test

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// makeRule matches a rule's line and captures its targets and what follows the
// colon. It leaves out assignments: `=` before the colon, and `:=` and `::=`.
var makeRule = regexp.MustCompile(`^([^\s#:=][^#:=]*)::?(?:([^:=].*)?)$`)

// phonyMistakes compares .PHONY with the rules in a Makefile's text. It returns
// the names in .PHONY that no rule makes, and the targets missing from .PHONY.
// A target with /, % or $ in its name makes a file. `make -p` can't answer
// this: it lists any name in .PHONY as a target.
func phonyMistakes(makefile string) (unknown, missing []string) {
	var phony, targets []string
	for _, line := range strings.Split(strings.ReplaceAll(makefile, "\\\n", " "), "\n") {
		m := makeRule.FindStringSubmatch(line)
		if m == nil {
			continue
		}
		names := strings.Fields(m[1])
		if slices.Contains(names, ".PHONY") {
			prerequisites, _, _ := strings.Cut(m[2], "#")
			phony = append(phony, strings.Fields(prerequisites)...)
			continue
		}
		targets = append(targets, names...)
	}
	for _, name := range phony {
		if !slices.Contains(targets, name) {
			unknown = append(unknown, name)
		}
	}
	for _, target := range targets {
		if !strings.ContainsAny(target, "/%$") && !slices.Contains(phony, target) {
			missing = append(missing, target)
		}
	}
	return unknown, missing
}

func TestPhonyMatchesTheMakefilesTargets(t *testing.T) {
	makefile := readFile(t, "../../Makefile")
	if !strings.Contains(makefile, "\n.PHONY:") {
		t.Fatal("found no .PHONY in the Makefile")
	}
	unknown, missing := phonyMistakes(makefile)
	for _, name := range unknown {
		t.Errorf(".PHONY names %s, which isn't a target in the Makefile", name)
	}
	for _, target := range missing {
		t.Errorf("the target %s is missing from .PHONY; if it makes a file, extend phonyMistakes", target)
	}
}

func TestPhonyMistakesAreReported(t *testing.T) {
	const rules = "check: test ## Run it\n\techo a: b\n\ncheck-scripts:\n\ttrue\n\ntest:\n\ttrue\n"
	for name, tc := range map[string]struct {
		makefile         string
		unknown, missing []string
	}{
		"all listed":          {makefile: ".PHONY: check check-scripts test\n" + rules},
		"a joined name":       {".PHONY: checkcheck-scripts test\n" + rules, []string{"checkcheck-scripts"}, []string{"check", "check-scripts"}},
		"a target left out":   {".PHONY: check test\n" + rules, nil, []string{"check-scripts"}},
		"file targets":        {makefile: ".PHONY: check check-scripts test\n" + rules + "bin/tool-%:\n\ttouch $@\n$(OUT): test\n\ttouch $@\n"},
		"variables":           {makefile: ".PHONY: check check-scripts test\nA := b\nB ::= c\nC ?= d:e\nD = f: g\n" + rules},
		"over two lines":      {makefile: ".PHONY: check \\\n  check-scripts test\n" + rules},
		"a comment on .PHONY": {makefile: ".PHONY: check check-scripts test # not files\n" + rules},
		"no .PHONY":           {rules, nil, []string{"check", "check-scripts", "test"}},
	} {
		t.Run(name, func(t *testing.T) {
			unknown, missing := phonyMistakes(tc.makefile)
			if !reflect.DeepEqual(unknown, tc.unknown) || !reflect.DeepEqual(missing, tc.missing) {
				t.Errorf("unknown = %v, missing = %v; want %v, %v", unknown, missing, tc.unknown, tc.missing)
			}
		})
	}
}
