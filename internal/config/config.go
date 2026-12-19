// Package config loads the controller's configuration, a JSON file rendered
// by the Helm chart from its values.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// MinPollInterval keeps polling well inside GitHub's rate limits.
const MinPollInterval = 15 * time.Second

const defaultPollInterval = 45 * time.Second

// Config is the controller's configuration.
type Config struct {
	AppID          int64
	PrivateKeyPath string
	PollInterval   time.Duration
	Allowlist      []string
	Boards         []Board
}

// Board is one Projects board and the repositories whose issues it holds.
// For now a board holds exactly one repository (docs/decisions.md, "One
// repository per board").
type Board struct {
	Owner   string   `json:"owner"`
	Project int      `json:"project"`
	Repos   []string `json:"repos"`
}

type file struct {
	AppID          int64    `json:"appID"`
	PrivateKeyPath string   `json:"privateKeyPath"`
	PollInterval   string   `json:"pollInterval"`
	Allowlist      []string `json:"allowlist"`
	Boards         []Board  `json:"boards"`
}

// Load reads and validates the config file at path.
func Load(path string) (Config, error) {
	f, err := os.Open(path)
	if err != nil {
		return Config{}, err
	}
	defer func() { _ = f.Close() }()
	c, err := Parse(f)
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", path, err)
	}
	return c, nil
}

// Parse reads and validates a config document. Unknown fields are errors, so
// a misspelt value fails loudly instead of being ignored.
func Parse(r io.Reader) (Config, error) {
	dec := json.NewDecoder(r)
	dec.DisallowUnknownFields()
	var f file
	if err := dec.Decode(&f); err != nil {
		return Config{}, fmt.Errorf("parse config: %w", err)
	}

	c := Config{
		AppID:          f.AppID,
		PrivateKeyPath: f.PrivateKeyPath,
		PollInterval:   defaultPollInterval,
		Allowlist:      f.Allowlist,
		Boards:         f.Boards,
	}
	var errs []error
	if f.PollInterval != "" {
		d, err := time.ParseDuration(f.PollInterval)
		switch {
		case err != nil:
			errs = append(errs, fmt.Errorf("pollInterval: %w", err))
		case d < MinPollInterval:
			errs = append(errs, fmt.Errorf("pollInterval %v is below the minimum %v", d, MinPollInterval))
		default:
			c.PollInterval = d
		}
	}
	if c.AppID <= 0 {
		errs = append(errs, errors.New("appID is required"))
	}
	if c.PrivateKeyPath == "" {
		errs = append(errs, errors.New("privateKeyPath is required"))
	}
	if len(c.Allowlist) == 0 {
		errs = append(errs, errors.New("allowlist must name at least one GitHub user"))
	}
	if len(c.Boards) == 0 {
		errs = append(errs, errors.New("boards must list at least one board"))
	}
	for i, b := range c.Boards {
		if b.Owner == "" {
			errs = append(errs, fmt.Errorf("boards[%d]: owner is required", i))
		}
		if b.Project <= 0 {
			errs = append(errs, fmt.Errorf("boards[%d]: project number is required", i))
		}
		if len(b.Repos) != 1 {
			errs = append(errs, fmt.Errorf("boards[%d]: a board holds exactly one repo for now, got %d", i, len(b.Repos)))
		}
		for _, r := range b.Repos {
			if r == "" || strings.Contains(r, "/") {
				errs = append(errs, fmt.Errorf("boards[%d]: %q must be a bare repo name in %s", i, r, b.Owner))
			}
		}
	}
	if err := errors.Join(errs...); err != nil {
		return Config{}, err
	}
	return c, nil
}
