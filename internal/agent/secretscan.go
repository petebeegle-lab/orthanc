package agent

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"strings"
)

// scanForSecrets refuses the push if anything it would publish holds one of the
// run's credentials, as written or base64-encoded. It never repeats the value.
//
// It reads the new objects themselves, not patches: a patch leaves out binary
// files and what a merge commit changes. Git's output is streamed, because it
// can be larger than the push step's memory.
func scanForSecrets(ctx context.Context, g gitRunner, repo, oldSHA, newSHA string, secrets []string) error {
	m := newSecretMatcher(secrets)
	newCommits := oldSHA + ".." + newSHA
	// Every commit, tree and file content the remote doesn't have yet.
	objects, err := g.run(ctx, repo, "rev-list", "--objects", "--no-object-names", newCommits)
	if err != nil {
		return err
	}
	if err := g.stream(ctx, repo, strings.NewReader(objects), m, "cat-file", "--batch", "--buffer"); err != nil {
		return err
	}
	// Every changed path in full. A tree holds one path segment at a time, so a
	// base64 credential with a "/" in it may be in no single object.
	if err := g.stream(ctx, repo, nil, m, "log", "-m", "--name-only", "--no-renames", "-z", "--format=", newCommits); err != nil {
		return err
	}
	if m.found {
		return errors.New("refusing to push: the commits contain a secret (one of this run's credentials)")
	}
	return nil
}

// containsSecret reports whether text holds any of secrets, as written or
// base64-encoded.
func containsSecret(text string, secrets []string) bool {
	for _, form := range secretForms(secrets) {
		if strings.Contains(text, form) {
			return true
		}
	}
	return false
}

// secretForms returns the spellings of secrets that both scans look for: as
// written, and in base64 with and without padding. Values too short to be a
// credential are skipped.
func secretForms(secrets []string) []string {
	var forms []string
	for _, s := range secrets {
		if len(s) < 8 {
			continue
		}
		forms = append(forms, s, base64.StdEncoding.EncodeToString([]byte(s)), base64.RawStdEncoding.EncodeToString([]byte(s)))
	}
	return forms
}

// secretMatcher is a Writer that looks for credentials in what is written to
// it, including one split between writes. It keeps only the end of what it has
// read, so its memory doesn't grow with the input.
type secretMatcher struct {
	forms [][]byte
	keep  int    // how much to carry over: one byte less than the longest form
	buf   []byte // the end of the earlier writes
	found bool
}

func newSecretMatcher(secrets []string) *secretMatcher {
	m := &secretMatcher{}
	for _, form := range secretForms(secrets) {
		m.forms = append(m.forms, []byte(form))
		m.keep = max(m.keep, len(form)-1)
	}
	return m
}

func (m *secretMatcher) Write(p []byte) (int, error) {
	if m.found {
		return len(p), nil
	}
	m.buf = append(m.buf, p...)
	for _, form := range m.forms {
		if bytes.Contains(m.buf, form) {
			m.found = true
			break
		}
	}
	if extra := len(m.buf) - m.keep; extra > 0 {
		m.buf = append(m.buf[:0], m.buf[extra:]...)
	}
	return len(p), nil
}
