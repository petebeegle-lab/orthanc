package repoconfig_test

import (
	"strings"
	"testing"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/repoconfig"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

const digest = "ghcr.io/o/r-agent@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

func TestParse(t *testing.T) {
	tests := []struct {
		name    string
		in      string
		want    repoconfig.Settings
		wantErr string
	}{
		{name: "empty", in: ""},
		{name: "blank", in: "  \n"},
		{name: "empty document", in: "{}"},
		{
			name: "full",
			in: `
lanes:
  refining:
    model: haiku
    effort: low
    timeout: 10m
    prompt: .github/orthanc/refining.md
  planning:
    model: opus
    effort: max
    timeout: 30m
    prompt: .github/orthanc/planning.md
  building:
    model: claude-sonnet-5-5
    timeout: 45m
    prompt: .github/orthanc/building.md
agentImage: ` + digest,
			want: repoconfig.Settings{
				Lanes: map[lane.Lane]repoconfig.LaneSettings{
					lane.Refining: {Model: "haiku", Effort: "low", Timeout: 10 * time.Minute, Prompt: ".github/orthanc/refining.md"},
					lane.Planning: {Model: "opus", Effort: "max", Timeout: 30 * time.Minute, Prompt: ".github/orthanc/planning.md"},
					lane.Building: {Model: "claude-sonnet-5-5", Timeout: 45 * time.Minute, Prompt: ".github/orthanc/building.md"},
				},
				AgentImage: digest,
			},
		},
		{name: "partial lane", in: "lanes:\n  building:\n    model: sonnet\n", want: repoconfig.Settings{
			Lanes: map[lane.Lane]repoconfig.LaneSettings{lane.Building: {Model: "sonnet"}}}},
		{name: "model with brackets", in: "lanes:\n  planning:\n    model: opus[1m]\n", want: repoconfig.Settings{
			Lanes: map[lane.Lane]repoconfig.LaneSettings{lane.Planning: {Model: "opus[1m]"}}}},
		{name: "timeout clamped", in: "lanes:\n  building:\n    timeout: 90m\n", want: repoconfig.Settings{
			Lanes: map[lane.Lane]repoconfig.LaneSettings{lane.Building: {Timeout: runner.MaxDeadline}}}},
		{name: "effort alone", in: "lanes:\n  building:\n    effort: xhigh\n", want: repoconfig.Settings{
			Lanes: map[lane.Lane]repoconfig.LaneSettings{lane.Building: {Effort: "xhigh"}}}},
		{name: "unknown effort", in: "lanes:\n  building:\n    effort: huge\n", wantErr: "lanes.building.effort"},
		{name: "effort in capitals", in: "lanes:\n  refining:\n    effort: High\n", wantErr: "lanes.refining.effort"},
		{name: "unknown top-level field", in: "extra: 1\n", wantErr: "extra"},
		{name: "unknown lane field", in: "lanes:\n  building:\n    mdoel: x\n", wantErr: "mdoel"},
		{name: "unknown lane", in: "lanes:\n  reviewing:\n    model: x\n", wantErr: "reviewing"},
		{name: "ready lane", in: "lanes:\n  ready:\n    model: x\n", wantErr: "ready"},
		{name: "bad duration", in: "lanes:\n  building:\n    timeout: soon\n", wantErr: "timeout"},
		{name: "negative duration", in: "lanes:\n  building:\n    timeout: -5m\n", wantErr: "timeout"},
		{name: "zero duration", in: "lanes:\n  building:\n    timeout: 0s\n", wantErr: "timeout"},
		{name: "absolute prompt", in: "lanes:\n  building:\n    prompt: /etc/passwd\n", wantErr: "prompt"},
		{name: "parent prompt", in: "lanes:\n  building:\n    prompt: ../x.md\n", wantErr: "prompt"},
		{name: "nested parent prompt", in: "lanes:\n  building:\n    prompt: a/../../x.md\n", wantErr: "prompt"},
		{name: "model with space", in: "lanes:\n  building:\n    model: \"a b\"\n", wantErr: "model"},
		{name: "model with metacharacters", in: "lanes:\n  building:\n    model: \"x;rm\"\n", wantErr: "model"},
		{name: "model that looks like a flag", in: "lanes:\n  building:\n    model: \"--dangerous\"\n", wantErr: "model"},
		{name: "image without digest", in: "agentImage: ghcr.io/o/r-agent\n", wantErr: "agentImage"},
		{name: "image with tag", in: "agentImage: ghcr.io/o/r-agent:latest\n", wantErr: "agentImage"},
		{name: "image with short digest", in: "agentImage: ghcr.io/o/r@sha256:abc\n", wantErr: "agentImage"},
		{name: "not yaml", in: "lanes: [", wantErr: "orthanc.yaml"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := repoconfig.Parse([]byte(tc.in))
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) {
					t.Fatalf("err = %v, want one containing %q", err, tc.wantErr)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.AgentImage != tc.want.AgentImage || len(got.Lanes) != len(tc.want.Lanes) {
				t.Fatalf("got %+v, want %+v", got, tc.want)
			}
			for l, w := range tc.want.Lanes {
				if got.Lanes[l] != w {
					t.Errorf("%s = %+v, want %+v", l, got.Lanes[l], w)
				}
			}
		})
	}
}

func TestModelAndDeadline(t *testing.T) {
	s := repoconfig.Settings{Lanes: map[lane.Lane]repoconfig.LaneSettings{
		lane.Planning: {Model: "opus", Timeout: 20 * time.Minute},
	}}
	tests := []struct {
		l        lane.Lane
		model    string
		deadline time.Duration
	}{
		{lane.Planning, "opus", 20 * time.Minute},
		{lane.Building, "default-model", 40 * time.Minute}, // not in the file: the defaults
	}
	for _, tc := range tests {
		t.Run(string(tc.l), func(t *testing.T) {
			if got := s.Model(tc.l, "default-model"); got != tc.model {
				t.Errorf("Model = %q, want %q", got, tc.model)
			}
			if got := s.Deadline(tc.l, 40*time.Minute); got != tc.deadline {
				t.Errorf("Deadline = %v, want %v", got, tc.deadline)
			}
		})
	}
	var zero repoconfig.Settings
	if got := zero.Deadline(lane.Building, time.Hour); got != runner.MaxDeadline {
		t.Errorf("default above the cap = %v", got)
	}
}
