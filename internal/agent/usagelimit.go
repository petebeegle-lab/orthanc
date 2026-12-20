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
	}
	if json.Unmarshal(line, &ev) != nil || ev.Type != "result" {
		return
	}
	// Only the last result counts: Claude emits one per run.
	w.Status = agentrun.ClaudeStatus{}
	if !ev.IsError {
		return
	}
	lower := strings.ToLower(ev.Result)
	for _, p := range limitPhrases {
		if strings.Contains(lower, p) {
			w.Status.UsageLimit = true
			w.Status.ResetsAt = resetTime(ev.Result)
			return
		}
	}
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
