package engine

import (
	"fmt"
	"time"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// Why a run failed, as its record keeps it. Each is chosen from which fields of
// the outcome are set, never from their text, which the agent can write.
const (
	whyPushFailed = "push_failed" // it had a result, and an error came after
	whyWrongKind  = "wrong_kind"  // its lane can't return such a result
	whyNoResult   = "no_result"   // it reported back without a usable result
	whyCrashed    = "crashed"     // it never reported back
)

// whyFailed says why a failed run failed. It is empty when the outcome doesn't
// show it.
func whyFailed(run *runner.State) string {
	o := run.Outcome
	switch {
	case o == nil:
		return whyCrashed
	case o.Result == nil:
		return whyNoResult
	case o.Error != "":
		return whyPushFailed
	case wrongKind(run):
		return whyWrongKind
	}
	return ""
}

// lastRunNote tells a run in l how the lane's last run on the issue ended, if
// that was at a limit or a failure. It is empty otherwise, and when that run's
// end isn't on record. It is made only of fixed sentences and orthanc's own
// record, because a failure's reason can hold text the agent wrote. See
// docs/decisions.md, "Every run starts a fresh session".
func (e *Engine) lastRunNote(comments []gh.Comment, l lane.Lane, branch, base string) string {
	runs, _ := e.runRecords(comments, nil)
	var last launchMarker
	for _, r := range runs {
		if r.Lane == l {
			last = r
		}
	}
	end := last.Ended
	if end == nil {
		return ""
	}
	var how, advice string
	switch end.Outcome {
	case outcomeTimedOut:
		how = "ran out of time"
		if end.Limit > 0 {
			how += " at its " + formatDuration(time.Duration(end.Limit)*time.Second) + " limit"
		}
		advice = " Your time is limited too, so read less and write the result sooner."
		if l == lane.Building {
			advice = " Your time is limited too, so don't repeat what used it up: run narrow tests, and the slow checks once."
		}
	case outcomeUsageLimit:
		how = "was stopped by the Claude usage limit, which wasn't its fault"
	case outcomeFailed:
		switch end.Why {
		case whyPushFailed:
			how = "finished, but its commits couldn't be pushed"
			advice = " Never rewrite earlier commits, and leave .github/workflows, .claude/ and .mcp.json alone: those are the usual causes."
		case whyWrongKind:
			how = "failed: it returned a kind of result that this lane can't return"
		case whyNoResult:
			how = "failed: it ended without a usable result"
		case whyCrashed:
			how = "failed: it crashed or was stopped before it could report back"
		default:
			how = "failed"
		}
	default:
		return ""
	}
	work := "Nothing of its work was kept."
	if l == lane.Building {
		work = keptWork(last, branch, base)
	}
	return fmt.Sprintf("**The last %s run on this issue** %s. %s%s", l, how, work, advice)
}

// keptWork tells a build on branch where the work of the last one is.
func keptWork(last launchMarker, branch, base string) string {
	if !last.Ended.Pushed {
		// The record can't tell a run that pushed nothing from one that never
		// reported back.
		return fmt.Sprintf("No push from it is on record, so its work may be lost. The branch may still hold work from earlier runs, so check `git log origin/%s..HEAD` first.", base)
	}
	saved := ""
	if last.Ended.Saved {
		saved = fmt.Sprintf(", and the last commit it pushed, `%s`, holds changes it hadn't committed", agentrun.UnfinishedSubject)
	}
	if last.Branch != "" && last.Branch != branch {
		return fmt.Sprintf("Its unfinished work is on another branch, `%s`, because the issue was renamed%s. Start with `git log origin/%s..origin/%s` and bring that work over instead of redoing it. If the plan has changed since, follow the plan.",
			last.Branch, saved, base, last.Branch)
	}
	return fmt.Sprintf("Its unfinished work is on this branch%s. Start with `git log origin/%s..HEAD` and continue from that work instead of redoing it. If the plan has changed since, follow the plan.", saved, base)
}
