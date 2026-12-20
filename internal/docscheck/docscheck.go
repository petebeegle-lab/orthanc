// Package docscheck backs the tests that keep docs/ in step with the code. A
// test takes the names a user can see (config keys, flags, lanes, labels,
// chart values) from the code and checks that the page for them mentions each
// one as inline code.
package docscheck

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

var codeSpan = regexp.MustCompile("`([^`\n]+)`")

// FindMissing returns the names that the Markdown page at path does not
// mention inside an inline code span. A name inside a longer span, such as
// `orthanc setup --repo`, counts. Plain prose does not, so a match is a
// deliberate mention. An unreadable page reports every name.
func FindMissing(path string, names []string) []string {
	b, err := os.ReadFile(path)
	if err != nil {
		return names
	}
	var spans []string
	for _, m := range codeSpan.FindAllStringSubmatch(string(b), -1) {
		spans = append(spans, m[1])
	}
	var missing []string
	for _, n := range names {
		found := false
		for _, s := range spans {
			if strings.Contains(s, n) {
				found = true
				break
			}
		}
		if !found {
			missing = append(missing, n)
		}
	}
	return missing
}

// Missing fails the test for each name that the page does not mention as
// inline code.
func Missing(t *testing.T, page string, names []string) {
	t.Helper()
	for _, n := range FindMissing(page, names) {
		t.Errorf("%s does not document `%s`; add it, as inline code", page, n)
	}
}
