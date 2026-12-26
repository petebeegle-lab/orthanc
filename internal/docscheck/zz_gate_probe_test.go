package docscheck

import "testing"

// Temporary: proves a failing go job fails check. Reverted in the next commit.
func TestGateProbe(t *testing.T) { t.Fatal("deliberate failure to prove the check gate") }
