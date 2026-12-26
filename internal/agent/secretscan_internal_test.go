package agent

import "testing"

// These test the matcher directly, because a test through Finish can't choose
// where git's output is split.

func TestSecretMatcherFindsACredentialSplitBetweenWrites(t *testing.T) {
	for name, form := range map[string]string{
		"as written":             "sk-ant-oat01-SECRETVALUE?>",
		"base64":                 "c2stYW50LW9hdDAxLVNFQ1JFVFZBTFVFPz4=",
		"base64 without padding": "c2stYW50LW9hdDAxLVNFQ1JFVFZBTFVFPz4",
	} {
		t.Run(name, func(t *testing.T) {
			text := "before " + form + " after"
			for i := range len(text) + 1 {
				m := newSecretMatcher([]string{"sk-ant-oat01-SECRETVALUE?>", "another-credential"})
				write(t, m, text[:i], text[i:])
				if !m.found {
					t.Errorf("missed the credential in %q + %q", text[:i], text[i:])
				}
			}
			m := newSecretMatcher([]string{"sk-ant-oat01-SECRETVALUE?>", "another-credential"})
			for i := range len(text) {
				write(t, m, text[i:i+1])
			}
			if !m.found {
				t.Error("missed the credential written one byte at a time")
			}
		})
	}
}

func TestSecretMatcherIgnoresTextThatOnlyNearlyMatches(t *testing.T) {
	for name, writes := range map[string][]string{
		"the last byte is missing":             {"sk-ant-oat01-SECRET", "VALU", " "},
		"a byte between the parts":             {"sk-ant-oat01-", "\n", "SECRETVALUE"},
		"the parts out of order":               {"SECRETVALUE", "sk-ant-oat01-"},
		"a value too short to be a credential": {"short", " short"},
		"nothing":                              {"", ""},
	} {
		t.Run(name, func(t *testing.T) {
			m := newSecretMatcher([]string{"sk-ant-oat01-SECRETVALUE", "short", ""})
			write(t, m, writes...)
			if m.found {
				t.Errorf("found a credential in %q", writes)
			}
		})
	}
}

// write writes each of texts from one reused buffer, as io.Copy does.
func write(t *testing.T, m *secretMatcher, texts ...string) {
	t.Helper()
	var buf [64]byte
	for _, s := range texts {
		n := copy(buf[:], s)
		if n != len(s) {
			t.Fatalf("%q does not fit the test's buffer", s)
		}
		if got, err := m.Write(buf[:n]); got != n || err != nil {
			t.Fatalf("Write = %d, %v, want %d, nil", got, err, n)
		}
	}
}
