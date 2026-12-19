// Package trust decides whose words and actions orthanc acts on. Text from
// anyone not on the allowlist never reaches an agent, and card moves by anyone
// else are ignored. See docs/decisions.md, "Only allowlisted authors reach an
// agent".
package trust

import "strings"

// Allowlist is a set of GitHub logins. The zero value allows nobody.
type Allowlist struct {
	logins map[string]struct{}
}

// New returns an allowlist of the given logins, compared case-insensitively
// as GitHub does.
func New(logins []string) Allowlist {
	a := Allowlist{logins: make(map[string]struct{}, len(logins))}
	for _, l := range logins {
		if l != "" {
			a.logins[strings.ToLower(l)] = struct{}{}
		}
	}
	return a
}

// Allows reports whether login is on the allowlist.
func (a Allowlist) Allows(login string) bool {
	_, ok := a.logins[strings.ToLower(login)]
	return ok && login != ""
}
