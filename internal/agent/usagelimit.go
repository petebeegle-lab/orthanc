package agent

import (
	"bytes"
	"encoding/json"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
)

// maxLine bounds what usageWatcher keeps of one transcript line.
const maxLine = 1 << 20

// limitPhrases are what Claude Code's error result says when the account's
// usage limit is hit. The wording has changed between versions, so this
// matches loosely, and only on an error result.
var limitPhrases = []string{"usage limit", "limit reached", "hit your limit"}

// usageWatcher passes the transcript through to out and watches its lines for
// a result event that reports a usage limit.
type usageWatcher struct {
	out    io.Writer
	line   []byte
	skip   bool // the current line is over maxLine
	Status agentrun.ClaudeStatus
	// rejectedResetsAt is the reset time of the latest rejected rate_limit_event.
	rejectedResetsAt *time.Time
}

func (w *usageWatcher) Write(p []byte) (int, error) {
	n, err := w.out.Write(p)
	for rest := p; len(rest) > 0; {
		i := bytes.IndexByte(rest, '\n')
		if i < 0 {
			w.add(rest)
			break
		}
		w.add(rest[:i])
		w.flush()
		rest = rest[i+1:]
	}
	return n, err
}

func (w *usageWatcher) add(b []byte) {
	if w.skip {
		return
	}
	if len(w.line)+len(b) > maxLine {
		w.skip, w.line = true, nil
		return
	}
	w.line = append(w.line, b...)
}

func (w *usageWatcher) flush() {
	if !w.skip {
		w.see(w.line)
	}
	w.line, w.skip = w.line[:0], false
}

// Close handles a final line with no newline.
func (w *usageWatcher) Close() { w.flush() }

func (w *usageWatcher) see(line []byte) {
	if !bytes.HasPrefix(bytes.TrimSpace(line), []byte("{")) {
		return
	}
	var ev struct {
		Type    string `json:"type"`
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
		// Claude Code's structured API error, which does not drift with wording.
		APIErrorStatus int    `json:"api_error_status"`
		APIErrorType   string `json:"api_error_type"`
		APIError       string `json:"api_error"`
		RateLimitInfo  struct {
			Status   string `json:"status"`
			ResetsAt int64  `json:"resetsAt"`
		} `json:"rate_limit_info"`
		// Decoded apart, so a malformed usage cannot hide the result itself.
		Usage json.RawMessage `json:"usage"`
		Cost  json.RawMessage `json:"total_cost_usd"`
	}
	if json.Unmarshal(line, &ev) != nil {
		return
	}
	if ev.Type == "rate_limit_event" {
		if ev.RateLimitInfo.Status == "rejected" && ev.RateLimitInfo.ResetsAt > 0 {
			t := time.Unix(ev.RateLimitInfo.ResetsAt, 0).UTC()
			w.rejectedResetsAt = &t
		}
		return
	}
	if ev.Type != "result" {
		return
	}
	// Only the last result counts: Claude emits one per run.
	w.Status = agentrun.ClaudeStatus{Usage: usageOf(ev.Usage, ev.Cost)}
	if !ev.IsError {
		return
	}
	if !isUsageLimit(ev.APIError, ev.APIErrorType, ev.APIErrorStatus, ev.Result) {
		return
	}
	w.Status.UsageLimit = true
	if w.Status.ResetsAt = resetTime(ev.Result); w.Status.ResetsAt == nil {
		w.Status.ResetsAt = w.rejectedResetsAt
	}
}

// isUsageLimit reads the structured API error first, and falls back to the
// result text for Claude Code versions without it.
func isUsageLimit(apiError, errType string, status int, result string) bool {
	if apiError == "usage_limit_reached" || (errType == "rate_limit_error" && status == 429) {
		return true
	}
	lower := strings.ToLower(result)
	for _, p := range limitPhrases {
		if strings.Contains(lower, p) {
			return true
		}
	}
	return false
}

// resetTime reads the "|<unix seconds>" suffix Claude Code puts on a limit
// message. It returns nil when there is none.
func resetTime(msg string) *time.Time {
	_, after, ok := strings.Cut(msg, "|")
	if !ok {
		return nil
	}
	secs, err := strconv.ParseInt(strings.TrimSpace(after), 10, 64)
	if err != nil || secs <= 0 {
		return nil
	}
	t := time.Unix(secs, 0).UTC()
	return &t
}

// usageOf reads a result event's token counts and cost. Anything missing or
// malformed counts as zero, and nothing recorded gives nil.
func usageOf(usage, cost json.RawMessage) *agentrun.Usage {
	var tok struct {
		Input         int64 `json:"input_tokens"`
		Output        int64 `json:"output_tokens"`
		CacheRead     int64 `json:"cache_read_input_tokens"`
		CacheCreation int64 `json:"cache_creation_input_tokens"`
	}
	_ = json.Unmarshal(usage, &tok)
	var usd float64
	_ = json.Unmarshal(cost, &usd)
	u := agentrun.Usage{InputTokens: max(tok.Input, 0), OutputTokens: max(tok.Output, 0),
		CacheReadTokens: max(tok.CacheRead, 0), CacheCreationTokens: max(tok.CacheCreation, 0), CostUSD: max(usd, 0)}
	if u.IsZero() {
		return nil
	}
	return &u
}
