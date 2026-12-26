package docscheck_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/docscheck"
)

func writePage(t *testing.T, body string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "page.md")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFindMissingReportsNamesNotMentionedAsInlineCode(t *testing.T) {
	page := writePage(t, "The `alpha` key is set. Also beta, in plain prose.\n")
	got := docscheck.FindMissing(page, []string{"alpha", "beta", "gamma"})
	if want := []string{"beta", "gamma"}; !reflect.DeepEqual(got, want) {
		t.Errorf("missing = %v, want %v", got, want)
	}
}

func TestFindMissingAcceptsNamesInsideLongerCodeSpans(t *testing.T) {
	page := writePage(t, "Run `orthanc setup --repo <owner/name>` first.\n")
	if got := docscheck.FindMissing(page, []string{"--repo"}); len(got) != 0 {
		t.Errorf("missing = %v", got)
	}
}

func TestFindMissingReportsAnUnreadablePage(t *testing.T) {
	got := docscheck.FindMissing(filepath.Join(t.TempDir(), "none.md"), []string{"x"})
	if len(got) != 1 {
		t.Errorf("missing = %v", got)
	}
}
