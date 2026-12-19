package trust_test

import (
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/trust"
)

func TestAllows(t *testing.T) {
	a := trust.New([]string{"PeteBeegle"})
	cases := map[string]bool{
		"petebeegle":                   true, // GitHub logins are case-insensitive
		"PETEBEEGLE":                   true,
		"stranger":                     false,
		"":                             false,
		"orthanc-petebeegle-labs[bot]": false,
	}
	for login, want := range cases {
		if got := a.Allows(login); got != want {
			t.Errorf("Allows(%q) = %v, want %v", login, got, want)
		}
	}
}

func TestEmptyAllowlistAllowsNobody(t *testing.T) {
	if trust.New(nil).Allows("anyone") {
		t.Error("an empty allowlist allowed someone")
	}
}
