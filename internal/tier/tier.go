// Package tier holds the build tiers: how much model a build needs, in names that
// a plan can use. A tier maps to a model and an effort in the controller's own
// settings. See docs/decisions.md, "The plan picks the build's tier".
package tier

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// Tier is one of the names in All.
type Tier string

// The tiers.
const (
	Hard       Tier = "hard"
	Normal     Tier = "normal" // for a build with no plan, or whose plan names no tier
	Small      Tier = "small"
	Mechanical Tier = "mechanical"
)

// All is every tier, from the most model to the least.
var All = []Tier{Hard, Normal, Small, Mechanical}

// Parse returns the tier called name, in any case.
func Parse(name string) (Tier, bool) {
	t := Tier(strings.ToLower(strings.TrimSpace(name)))
	return t, slices.Contains(All, t)
}

// Up is the tier one step above t. The highest one is its own.
func (t Tier) Up() Tier {
	return All[max(slices.Index(All, t)-1, 0)]
}

// Setting is what a tier runs on.
type Setting struct {
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

// Settings holds a Setting for every tier.
type Settings map[Tier]Setting

var defaults = Settings{
	Hard:       {Model: "claude-opus-5-6", Effort: "high"},
	Normal:     {Model: "claude-opus-5-6", Effort: "medium"},
	Small:      {Model: "claude-sonnet-5-6", Effort: "medium"},
	Mechanical: {Model: "claude-haiku-5-5", Effort: "medium"},
}

// Defaults are the built-in settings.
func Defaults() Settings { return maps.Clone(defaults) }

// Merge returns the defaults with the given fields changed. An unknown tier or a
// bad value is an error that names its key.
func Merge(changes map[string]Setting) (Settings, error) {
	out := Defaults()
	var errs []error
	for _, name := range slices.Sorted(maps.Keys(changes)) {
		t, c := Tier(name), changes[name]
		s, ok := out[t]
		if !ok {
			errs = append(errs, fmt.Errorf("tiers.%s: the tiers are hard, normal, small and mechanical", name))
			continue
		}
		if c.Model != "" {
			if err := CheckModel(c.Model); err != nil {
				errs = append(errs, fmt.Errorf("tiers.%s.model %w", name, err))
			}
			s.Model = c.Model
		}
		if c.Effort != "" {
			if err := CheckEffort(c.Effort); err != nil {
				errs = append(errs, fmt.Errorf("tiers.%s.effort %w", name, err))
			}
			s.Effort = c.Effort
		}
		out[t] = s
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

var modelRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._\[\]-]*$`)

// efforts are the levels `claude --effort` takes.
var efforts = []string{"low", "medium", "high", "xhigh", "max"}

// CheckModel reports whether m can be given to `claude --model`. It can't tell
// whether the model exists.
func CheckModel(m string) error {
	if !modelRE.MatchString(m) {
		return fmt.Errorf("%q: use letters, digits and . _ [ ] - only", m)
	}
	return nil
}

// CheckEffort reports whether e is one of Claude Code's effort levels.
func CheckEffort(e string) error {
	if !slices.Contains(efforts, e) {
		return fmt.Errorf("%q: want one of %s", e, strings.Join(efforts, ", "))
	}
	return nil
}
