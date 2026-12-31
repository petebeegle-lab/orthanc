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
	"slices"
	"strings"
	"time"
	"unicode/utf8"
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
	// EnvSaveUnfinished is "true" when a run stopped at its time limit or the
	// usage limit keeps its work: claude commits what is left, and finish pushes
	// at the usage limit too. Only claude and finish get it.
	EnvSaveUnfinished = "ORTHANC_SAVE_UNFINISHED"
)

// UnfinishedSubject is the subject of the commit that holds what a stopped run
// had not committed. The building prompt names it, and its type keeps it out of
// a changelog.
const UnfinishedSubject = "chore: save unfinished work"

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
	// Tickets is a proposal to split a big issue. Only a Planning run returns
	// one. Its Body says why, and its Tickets are in the order to build them.
	Tickets Kind = "tickets"
)

// Result is the file the agent writes at ResultFile.
type Result struct {
	Kind    Kind     `json:"kind"`
	Body    string   `json:"body"`
	Tickets []Ticket `json:"tickets,omitempty"` // only for the kind Tickets
	// Proposals are the changes a retro proposes. Nothing else reads them.
	Proposals []Proposal `json:"proposals,omitempty"`
	// Tier is how much model the build needs, and TierReason why, for the kind
	// Plan. Both are the agent's text: Tier may name no tier.
	Tier       string `json:"tier,omitempty"`
	TierReason string `json:"tierReason,omitempty"`
	// RemainingChecks are what can only be checked after the merge, for a Building
	// summary. Nil means the run said nothing about them, and empty that none
	// remain, so the tag keeps the two apart.
	RemainingChecks []string `json:"remainingChecks,omitzero"`
}

// Proposal is a change a retro proposes to a repository, as an issue to open.
type Proposal struct {
	Repo  string `json:"repo"` // owner/name, as the agent wrote it
	Title string `json:"title"`
	Body  string `json:"body"`
	// CoveredBy is the open issue in Repo that already covers it, or 0.
	CoveredBy int `json:"coveredBy,omitempty"`
	// Unreadable stands for one that couldn't be decoded. Failing the result
	// instead would lose the findings, because a retro isn't retried.
	Unreadable bool `json:"unreadable,omitempty"`
}

// Ticket is one smaller issue of a split. Its Body is the plan to build it from.
type Ticket struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// BlockedBy is the tickets to merge before this one, by their place in the
	// split, from 1. Only earlier tickets count, so there can't be a cycle.
	BlockedBy []int `json:"blockedBy,omitempty"`
	// Tier and TierReason are for this ticket's own build, as in Result.
	Tier       string `json:"tier,omitempty"`
	TierReason string `json:"tierReason,omitempty"`
}

// tierNotText is the Tier of a result or a ticket whose tier isn't a string.
const tierNotText = "(not text)"

// UnmarshalJSON decodes a result. A bad blockedBy gives an error that names its
// ticket and doesn't quote the value, because it reaches a public comment. A bad
// proposal gives an Unreadable one. A bad tier or a bad list of remaining checks is
// no error: it must not cost a plan or a build.
func (r *Result) UnmarshalJSON(b []byte) error {
	type plain Result
	var v struct {
		plain
		Tickets []struct {
			Ticket
			BlockedBy  json.RawMessage `json:"blockedBy"`
			Tier       json.RawMessage `json:"tier"`
			TierReason json.RawMessage `json:"tierReason"`
		} `json:"tickets"`
		Proposals  json.RawMessage `json:"proposals"`
		Tier       json.RawMessage `json:"tier"`
		TierReason json.RawMessage `json:"tierReason"`
		Checks     json.RawMessage `json:"remainingChecks"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*r = Result(v.plain)
	r.Tier, r.TierReason = decodeTier(v.Tier, v.TierReason)
	for i, t := range v.Tickets {
		if len(t.BlockedBy) > 0 && json.Unmarshal(t.BlockedBy, &t.Ticket.BlockedBy) != nil {
			return fmt.Errorf("ticket %d has a blockedBy that isn't a list of ticket numbers", i+1)
		}
		t.Ticket.BlockedBy = SortBlockers(t.Ticket.BlockedBy)
		t.Ticket.Tier, t.Ticket.TierReason = decodeTier(t.Tier, t.TierReason)
		r.Tickets = append(r.Tickets, t.Ticket)
	}
	r.Proposals = decodeProposals(v.Proposals)
	r.RemainingChecks = decodeChecks(v.Checks)
	return nil
}

// decodeTier reads a tier and its reason, either of which can be missing or no string.
func decodeTier(name, reason json.RawMessage) (t, why string) {
	if len(name) > 0 && json.Unmarshal(name, &t) != nil {
		t = tierNotText
	}
	if len(reason) > 0 && json.Unmarshal(reason, &why) != nil {
		why = ""
	}
	return t, why
}

// UnusableChecks stands for a list of remaining checks that can't be used. With no
// list at all, the merge would close the issue.
const UnusableChecks = "The run listed checks that orthanc couldn't use. See the summary."

// maxChecksText is in bytes, and counts what a list item adds to each check. It
// leaves room for the summary in the pull request's description.
const maxChecksText = 16 << 10

// decodeChecks reads the remaining checks. One string counts as a list of one, and
// blank entries are dropped. A list it can't use becomes UnusableChecks.
func decodeChecks(b json.RawMessage) []string {
	if len(b) == 0 || string(b) == "null" {
		return nil
	}
	var all []string
	if json.Unmarshal(b, &all) != nil {
		all = make([]string, 1)
		if json.Unmarshal(b, &all[0]) != nil {
			return []string{UnusableChecks}
		}
	}
	kept, size := []string{}, 0
	for _, c := range all {
		if c = strings.TrimSpace(c); c != "" {
			kept = append(kept, c)
			size += len("- [ ] \n") + len(c)
		}
	}
	if len(all) > 0 && len(kept) == 0 || size > maxChecksText {
		return []string{UnusableChecks}
	}
	return kept
}

func decodeProposals(b json.RawMessage) []Proposal {
	if len(b) == 0 {
		return nil
	}
	var each []json.RawMessage
	if json.Unmarshal(b, &each) != nil {
		return []Proposal{{Unreadable: true}}
	}
	var out []Proposal
	for _, raw := range each {
		var p *Proposal
		if json.Unmarshal(raw, &p) != nil || p == nil {
			p = &Proposal{Unreadable: true}
		}
		out = append(out, *p)
	}
	return out
}

// Limits on what one retro may propose, whichever repositories it is for.
const (
	MaxProposals = 5
	// maxProposalsText is in bytes. It leaves room for the findings in the
	// description of the retro's pull request.
	maxProposalsText = 24 << 10
)

// PickProposals returns the proposals that can be used, the first ones where there
// are too many, and says why each of the others can't. The reasons hold nothing
// the agent wrote.
func PickProposals(all []Proposal) (kept []Proposal, dropped []string) {
	size := 0
	for i, p := range all {
		text := len(p.Repo) + len(p.Title) + len(p.Body)
		t := Ticket{Title: p.Title, Body: p.Body}
		if p.CoveredBy > 0 {
			t.Body = "covered" // only its title is shown
		}
		why := ""
		if err := t.Validate(); err != nil {
			why = "can't be used: " + err.Error()
		}
		switch {
		case p.Unreadable || p.CoveredBy < 0:
			why = "couldn't be read"
		case why != "":
		case len(kept) == MaxProposals:
			why = fmt.Sprintf("is over the limit of %d", MaxProposals)
		case size+text > maxProposalsText:
			why = fmt.Sprintf("would take the text of them all over the limit of %d KiB", maxProposalsText>>10)
		}
		if why != "" {
			dropped = append(dropped, fmt.Sprintf("proposal %d %s", i+1, why))
			continue
		}
		size += text
		kept = append(kept, p)
	}
	return kept, dropped
}

// SortBlockers puts ticket numbers in order and drops repeats.
func SortBlockers(by []int) []int {
	slices.Sort(by)
	return slices.Compact(by)
}

// ValidateBlockers reports whether every blocker of ticket n comes before it.
func ValidateBlockers(n int, by []int) error {
	for _, b := range by {
		if b >= 1 && b < n {
			continue
		}
		before := fmt.Sprintf("only tickets 1 to %d come before it", n-1)
		switch n {
		case 1:
			before = "no ticket comes before it"
		case 2:
			before = "only ticket 1 comes before it"
		}
		return fmt.Errorf("ticket %d is blocked by ticket %d, but %s", n, b, before)
	}
	return nil
}

// Limits on a split, in characters where they count text.
const (
	// MinTickets is 1 for an issue that was split before and has one piece left.
	// The planning prompt asks for at least 2 the first time.
	MinTickets = 1
	MaxTickets = 10
	// MaxTicketTitle is GitHub's own limit for an issue's title.
	MaxTicketTitle = 256
	// maxTicketsText keeps the whole proposal within one comment, which GitHub
	// limits to 65,536 characters.
	maxTicketsText = 50_000
)

// Validate reports whether t can become an issue.
func (t Ticket) Validate() error {
	n := utf8.RuneCountInString(t.Title)
	switch {
	case strings.TrimSpace(t.Title) == "":
		return errors.New("its title is empty")
	case strings.ContainsAny(t.Title, "\r\n"):
		return errors.New("its title has a line break")
	case n > MaxTicketTitle:
		return fmt.Errorf("its title is %d characters, over the limit of %d", n, MaxTicketTitle)
	case strings.TrimSpace(t.Body) == "":
		return errors.New("its body is empty")
	}
	return nil
}

// Validate reports whether r is a usable result.
func (r Result) Validate() error {
	switch r.Kind {
	case Summary, Plan, Refinement, Question, Tickets:
	default:
		return fmt.Errorf("result kind %q is not summary, plan, refinement, question or tickets", r.Kind)
	}
	if strings.TrimSpace(r.Body) == "" {
		return errors.New("result body is empty")
	}
	if r.Kind == Tickets {
		return r.validateTickets()
	}
	return nil
}

func (r Result) validateTickets() error {
	if n := len(r.Tickets); n < MinTickets || n > MaxTickets {
		return fmt.Errorf("the split has %d tickets, and needs %d to %d", n, MinTickets, MaxTickets)
	}
	size := utf8.RuneCountInString(r.Body)
	for i, t := range r.Tickets {
		if err := t.Validate(); err != nil {
			return fmt.Errorf("ticket %d is unusable: %w", i+1, err)
		}
		if err := ValidateBlockers(i+1, t.BlockedBy); err != nil {
			return err
		}
		size += utf8.RuneCountInString(t.Title) + utf8.RuneCountInString(t.Body)
	}
	if size > maxTicketsText {
		return errors.New("the split is over the limit of 50,000 characters for its reason and tickets together")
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
	// do not fail it, even when Error says that its work couldn't be pushed.
	// There is no Result then.
	UsageLimit bool `json:"usageLimit,omitempty"`
	// ResetsAt is when Claude said the limit lifts, if it said.
	ResetsAt *time.Time `json:"resetsAt,omitempty"`
	// TimedOut means Claude was stopped at the run's time limit. There is no
	// Result then, but what was committed is pushed, unless Error says why not.
	TimedOut bool `json:"timedOut,omitempty"`
	// Uncommitted means a stopped run left changes it had not committed, and
	// they are lost: all of them, or with Saved only some. SaveError says why, if
	// they were in a commit that couldn't be pushed; the run's own commits may have
	// been pushed without it.
	Uncommitted bool   `json:"uncommitted,omitempty"`
	SaveError   string `json:"saveError,omitempty"`
	// Saved means the changes a stopped run had not committed were pushed, in a
	// commit of their own at Head. With Uncommitted, only some of them were.
	Saved bool `json:"saved,omitempty"`
	// Ahead means a run with a result added nothing, but its branch already has
	// commits on the remote that the base doesn't.
	Ahead bool `json:"ahead,omitempty"`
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
	// TimedOut means the claude step stopped Claude at EnvStopAt.
	TimedOut bool `json:"timedOut,omitempty"`
	// Uncommitted means a stopped run's clone held changes that are in no commit.
	// With Saved, the others are in that one.
	Uncommitted bool `json:"uncommitted,omitempty"`
	// Saved is the commit the claude step made of such changes, if it made one.
	Saved string `json:"saved,omitempty"`
}
