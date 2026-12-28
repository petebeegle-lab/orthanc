package tier_test

import (
	"strings"
	"testing"

	"github.com/petebeegle-lab/orthanc/internal/tier"
)

func TestParseTakesOnlyTheFourNames(t *testing.T) {
	if got, ok := tier.Parse(" SMALL "); !ok || got != "small" {
		t.Errorf("Parse with spaces = %q, %v", got, ok)
	}
	for in, want := range map[string]tier.Tier{"hard": "hard", "Normal": "normal", "SMALL": "small", "mechanical": "mechanical"} {
		if got, ok := tier.Parse(in); !ok || got != want {
			t.Errorf("Parse(%q) = %q, %v, want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"", "tiny", "hard small", "claude-opus-5-6"} {
		if got, ok := tier.Parse(in); ok {
			t.Errorf("Parse(%q) = %q, want no tier", in, got)
		}
	}
}

func TestUpIsOneStepAndStopsAtHard(t *testing.T) {
	for in, want := range map[tier.Tier]tier.Tier{"mechanical": "small", "small": "normal", "normal": "hard", "hard": "hard"} {
		if got := in.Up(); got != want {
			t.Errorf("%s.Up() = %s, want %s", in, got, want)
		}
	}
}

func TestASettingChangesOnlyTheFieldsItGives(t *testing.T) {
	got, err := tier.Merge(map[string]tier.Setting{"small": {Effort: "low"}, "mechanical": {Model: "sonnet"}})
	if err != nil {
		t.Fatal(err)
	}
	want := map[tier.Tier]tier.Setting{
		"hard":       {Model: "claude-opus-5-6", Effort: "high"},
		"normal":     {Model: "claude-opus-5-6", Effort: "medium"},
		"small":      {Model: "claude-sonnet-5-6", Effort: "low"},
		"mechanical": {Model: "sonnet", Effort: "medium"},
	}
	for name, w := range want {
		if got[name] != w {
			t.Errorf("%s = %+v, want %+v", name, got[name], w)
		}
	}
	if fresh, _ := tier.Merge(nil); fresh["small"].Effort != "medium" {
		t.Error("a setting changed the defaults for the next caller")
	}
}

func TestBadSettingsAreRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		in   map[string]tier.Setting
		want string
	}{
		"unknown tier":       {map[string]tier.Setting{"tiny": {Model: "opus"}}, "tiers.tiny"},
		"a tier in capitals": {map[string]tier.Setting{"Small": {Model: "opus"}}, "tiers.Small"},
		"bad model":          {map[string]tier.Setting{"small": {Model: "--help"}}, "tiers.small.model"},
		"bad effort":         {map[string]tier.Setting{"hard": {Effort: "huge"}}, "tiers.hard.effort"},
	} {
		if _, err := tier.Merge(tc.in); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: err = %v, want it to name %s", name, err, tc.want)
		}
	}
}
