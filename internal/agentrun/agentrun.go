// Package agentrun is the contract between the controller and an agent Job:
// where things live in the pod, which environment variables carry the run's
// settings, the result file the agent writes, and the outcome line the Job
// prints for the controller to read from its logs.
package agentrun

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"
)

// Paths inside the agent pod.
const (
	Workspace  = "/workspace"             // emptyDir shared by every step
	RepoDir    = "/workspace/repo"        // the clone the agent works in
	ResultFile = "/workspace/result.json" // the agent's Result, outside the repo
	// ClaudeStatusFile is written by the claude step once Claude exits and read
	// by finish. It says whether the run hit the Claude usage limit or its time
	// limit.
	ClaudeStatusFile = "/workspace/claude-status.json"
	ContextDir       = "/context" // ConfigMap: prompt.md and context files
	PromptFile       = "/context/prompt.md"
	TranscriptsDir   = "/transcripts"      // saved transcripts, only in a claude step that was given some
	TokenDir         = "/run/orthanc/push" // Secret: the push token, mounted only in prepare and finish
	TokenFile        = "/run/orthanc/push/token"
	ScratchDir       = "/tmp/orthanc" // finish's private git directory
	// SetupScript is baked into the agent image and run by the setup step. It is
	// never read from the clone, which holds the agent's branch.
	SetupScript = "/usr/local/lib/orthanc/setup.sh"
)

// Environment variables set on the agent pod's containers.
const (
	EnvRemote      = "ORTHANC_REMOTE"    // https URL of the repository
	EnvBase        = "ORTHANC_BASE"      // the branch new work starts from
	EnvBranch      = "ORTHANC_BRANCH"    // the only branch the run may push
	EnvPush        = "ORTHANC_PUSH"      // "true" when the lane pushes commits
	EnvGitName     = "ORTHANC_GIT_NAME"  // commit author name
	EnvGitEmail    = "ORTHANC_GIT_EMAIL" // commit author email
	EnvModel       = "ORTHANC_MODEL"     // the Claude model
	EnvEffort      = "ORTHANC_EFFORT"    // the Claude effort level
	EnvClaudeToken = "CLAUDE_CODE_OAUTH_TOKEN"
	// EnvStopAt is when the claude step stops Claude, in RFC 3339, so that
	// finish has time to push before the Job's deadline. Only claude gets it.
	EnvStopAt = "ORTHANC_STOP_AT"
	// EnvWriteDir is the one directory the run may change. Only finish gets it,
	// and only when the run has one.
	EnvWriteDir = "ORTHANC_WRITE_DIR"
)

// Kind is what the agent is handing back.
type Kind string

// The kinds of result.
const (
	Summary  Kind = "summary"  // work done; for Building, what changed
	Plan     Kind = "plan"     // a plan for the human to review
	Question Kind = "question" // the agent needs an answer to continue
	// Refinement is a proposed issue description. Only a Refining run returns
	// one, and it returns nothing else but a question.
	Refinement Kind = "refinement"
)

// Result is the file the agent writes at ResultFile.
type Result struct {
	Kind Kind   `json:"kind"`
	Body string `json:"body"`
}

// Validate reports whether r is a usable result.
func (r Result) Validate() error {
	switch r.Kind {
	case Summary, Plan, Refinement, Question:
	default:
		return fmt.Errorf("result kind %q is not summary, plan, refinement or question", r.Kind)
	}
	if strings.TrimSpace(r.Body) == "" {
		return errors.New("result body is empty")
	}
	return nil
}

// Outcome is what the Job reports when it ends.
type Outcome struct {
	Result *Result `json:"result,omitempty"`
	Pushed bool    `json:"pushed"`
	Head   string  `json:"head,omitempty"` // the pushed commit
	Error  string  `json:"error,omitempty"`
	// UsageLimit means Claude hit its usage limit: hold the run and retry it,
	// do not fail it. Result and Pushed are empty then.
	UsageLimit bool `json:"usageLimit,omitempty"`
	// ResetsAt is when Claude said the limit lifts, if it said.
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	// TimedOut means Claude was stopped at the run's time limit. There is no
	// Result then, but what was committed is pushed, unless Error says why not.
	TimedOut bool `json:"timedOut,omitempty"`
	// Uncommitted means a timed-out run left changes it had not committed. They
	// are lost.
	Uncommitted bool `json:"uncommitted,omitempty"`
	// Usage is what Claude reported spending, for metrics. Nil when the
	// transcript had no usage.
	Usage *Usage `json:"usage,omitempty"`
}

// Usage is the token counts and cost from Claude Code's stream-json result
// event. Cost is Claude Code's estimate at API prices, not money spent.
type Usage struct {
	InputTokens         int64   `json:"input,omitempty"`
	OutputTokens        int64   `json:"output,omitempty"`
	CacheReadTokens     int64   `json:"cacheRead,omitempty"`
	CacheCreationTokens int64   `json:"cacheCreation,omitempty"`
	CostUSD             float64 `json:"costUSD,omitempty"`
}

// IsZero reports whether u records nothing.
func (u Usage) IsZero() bool { return u == Usage{} }

const linePrefix = "ORTHANC-OUTCOME "

// Line renders o as the single log line the controller looks for.
func (o Outcome) Line() string {
	b, _ := json.Marshal(o) // Outcome always marshals; newlines are escaped
	return linePrefix + string(b)
}

// ParseOutcome returns the last outcome line in r.
func ParseOutcome(r io.Reader) (Outcome, error) {
	br := bufio.NewReader(r)
	var last string
	for {
		line, err := br.ReadString('\n')
		if s := strings.TrimRight(line, "\r\n"); strings.HasPrefix(s, linePrefix) {
			last = s
		}
		if err == io.EOF {
			break
		}
		if err != nil {
			return Outcome{}, err
		}
	}
	if last == "" {
		return Outcome{}, errors.New("no outcome line in the logs")
	}
	var o Outcome
	if err := json.Unmarshal([]byte(strings.TrimPrefix(last, linePrefix)), &o); err != nil {
		return Outcome{}, fmt.Errorf("decode outcome: %w", err)
	}
	return o, nil
}

// ClaudeStatus is the file at ClaudeStatusFile.
type ClaudeStatus struct {
	UsageLimit bool       `json:"usageLimit"`
	ResetsAt   *time.Time `json:"resetsAt,omitempty"`
	Usage      *Usage     `json:"usage,omitempty"`
	// TimedOut means the claude step stopped Claude at EnvStopAt, and
	// Uncommitted that the clone then held changes that were not committed.
	TimedOut    bool `json:"timedOut,omitempty"`
	Uncommitted bool `json:"uncommitted,omitempty"`
}
