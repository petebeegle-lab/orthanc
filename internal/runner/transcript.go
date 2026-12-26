package runner

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"path"
	"strconv"
	"strings"
	"time"

	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"
	"k8s.io/client-go/metadata"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
)

// Labels and annotations on a saved transcript, besides its run's.
const (
	labelKind          = "orthanc.dev/kind"
	labelProject       = "orthanc.dev/project"
	kindTranscript     = "transcript"
	annotationStarted  = "orthanc.dev/started"
	annotationFinished = "orthanc.dev/finished"
	// annotationCut says why the end of the transcript is missing.
	annotationCut = "orthanc.dev/transcript-cut"
	// annotationError says why the log could not be read, or not to its end.
	annotationError = "orthanc.dev/transcript-error"

	transcriptKey = "transcript.jsonl.gz"
)

// The limits on saving one transcript. The controller has little memory, so
// raw input is bounded as well as what is stored.
const (
	maxTranscript       = 900 << 10 // compressed; a ConfigMap holds 1 MiB
	transcriptChunk     = 128 << 10 // lines compressed together
	defaultMaxRaw       = 64 << 20
	defaultMaxLine      = 8 << 20
	defaultReadTimeout  = 10 * time.Second
	defaultWriteTimeout = 5 * time.Second
	maxReason           = 1 << 10
)

// Transcripts keeps the transcripts of runs whose Jobs are gone, one ConfigMap
// each, for their card's retro. See docs/decisions.md, "Transcripts are kept in
// the cluster for the retro".
type Transcripts struct {
	Kube      kubernetes.Interface
	Meta      metadata.Interface // lists without downloading the contents
	Logs      LogReader
	Namespace string

	// Zero means the default for each of these.
	MaxRaw       int           // most bytes of log read; default 64 MiB
	MaxLine      int           // longest line kept; default 8 MiB
	ReadTimeout  time.Duration // for reading the log; default 10s
	WriteTimeout time.Duration // for each write, list or delete; default 5s
}

// Transcript is one saved transcript, without its contents.
type Transcript struct {
	Name  string
	UID   types.UID
	Repo  string // owner/name
	Issue int
	Run   string
	// Lane and Branch are the run's, as Save recorded them.
	Lane   lane.Lane
	Branch string
	// Started is when the run started; zero if it never did.
	Started time.Time
}

// Path is where the transcript is in the pod of a run it was given to. There is
// no file when no log was saved.
func (t Transcript) Path() string { return path.Join(agentrun.TranscriptsDir, t.file()) }

func (t Transcript) file() string { return t.Run + ".jsonl.gz" }

// Save stores the transcript of run, whose card is on the board numbered
// project. A log that can't be read, or not to its end, is recorded with the
// reason. The first copy stays: saving again changes nothing. An error means
// nothing was stored.
func (t *Transcripts) Save(ctx context.Context, run State, project int) error {
	log := t.read(ctx, run)
	if err := ctx.Err(); err != nil {
		return err // shutting down, which says nothing about the log
	}
	owner, repo, _ := strings.Cut(run.Repo, "/")
	ann := map[string]string{annotationLane: string(run.Lane), annotationBranch: run.Branch, annotationModel: run.Model}
	for k, at := range map[string]time.Time{annotationStarted: run.Started, annotationFinished: run.Finished} {
		if !at.IsZero() {
			ann[k] = at.UTC().Format(time.RFC3339)
		}
	}
	if log.cut != "" {
		ann[annotationCut] = log.cut
	}
	if log.err != nil {
		reason := log.err.Error()
		if len(reason) > maxReason {
			reason = reason[:maxReason]
		}
		ann[annotationError] = strings.ToValidUTF8(reason, "")
	}
	cm := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name: JobName(run.Issue, run.ID) + "-transcript", Namespace: t.Namespace, Annotations: ann,
			Labels: map[string]string{
				LabelManagedBy: managedBy,
				labelKind:      kindTranscript,
				labelProject:   strconv.Itoa(project),
				LabelRun:       run.ID,
				LabelOwner:     owner,
				LabelRepo:      repo,
				LabelIssue:     strconv.Itoa(run.Issue),
				LabelLane:      laneLabel(run.Lane),
			},
		},
		Immutable: ptr(true),
	}
	if len(log.gz) > 0 {
		cm.BinaryData = map[string][]byte{transcriptKey: log.gz}
	}
	ctx, cancel := t.writeContext(ctx)
	defer cancel()
	_, err := t.Kube.CoreV1().ConfigMaps(t.Namespace).Create(ctx, cm, metav1.CreateOptions{})
	if err != nil && !apierrors.IsAlreadyExists(err) {
		return fmt.Errorf("create the transcript ConfigMap: %w", err)
	}
	return nil
}

// List returns the transcripts of one board's cards. It asks the API server
// for metadata only, and lets it answer from its cache.
func (t *Transcripts) List(ctx context.Context, owner string, project int) ([]Transcript, error) {
	ctx, cancel := t.writeContext(ctx)
	defer cancel()
	list, err := t.Meta.Resource(corev1.SchemeGroupVersion.WithResource("configmaps")).Namespace(t.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{
			LabelManagedBy: managedBy, labelKind: kindTranscript, labelProject: strconv.Itoa(project),
		}.String(),
		ResourceVersion: "0",
	})
	if err != nil {
		return nil, err
	}
	var out []Transcript
	for _, m := range list.Items {
		// The label has GitHub's spelling of the owner; the config may not.
		if !strings.EqualFold(m.Labels[LabelOwner], owner) {
			continue
		}
		issue, err := strconv.Atoi(m.Labels[LabelIssue])
		if err != nil {
			continue // not one that Save wrote
		}
		started, _ := time.Parse(time.RFC3339, m.Annotations[annotationStarted]) // zero when it is missing
		out = append(out, Transcript{
			Name: m.Name, UID: m.UID, Repo: m.Labels[LabelOwner] + "/" + m.Labels[LabelRepo], Issue: issue, Run: m.Labels[LabelRun],
			Lane: lane.Lane(m.Annotations[annotationLane]), Branch: m.Annotations[annotationBranch], Started: started,
		})
	}
	return out, nil
}

// Delete removes a listed transcript, and nothing else that has taken its name
// since. One already gone is not an error.
func (t *Transcripts) Delete(ctx context.Context, tr Transcript) error {
	ctx, cancel := t.writeContext(ctx)
	defer cancel()
	err := t.Kube.CoreV1().ConfigMaps(t.Namespace).Delete(ctx, tr.Name, metav1.DeleteOptions{Preconditions: &metav1.Preconditions{UID: &tr.UID}})
	if apierrors.IsNotFound(err) || apierrors.IsConflict(err) {
		return nil
	}
	return err
}

func (t *Transcripts) writeContext(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(ctx, cmp.Or(t.WriteTimeout, defaultWriteTimeout))
}

// readLog is what could be read of a log.
type readLog struct {
	gz  []byte // whole lines, compressed; empty when there are none
	cut string // why the end was left out, if it was
	err error  // why the log could not be read to its end, if it couldn't
}

// read compresses the claude container's log within the time limit.
func (t *Transcripts) read(ctx context.Context, run State) readLog {
	limit := cmp.Or(t.ReadTimeout, defaultReadTimeout)
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	rc, err := t.open(ctx, run)
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("the log could not be read within %v", limit)
		}
		return readLog{err: err}
	}
	defer func() { _ = rc.Close() }()
	// Closing unblocks a read that is waiting for the log.
	defer context.AfterFunc(ctx, func() { _ = rc.Close() })()
	log := compressLines(rc, cmp.Or(t.MaxRaw, defaultMaxRaw), cmp.Or(t.MaxLine, defaultMaxLine))
	if log.err != nil && ctx.Err() != nil {
		log.err = fmt.Errorf("the log could not be read to its end within %v", limit)
	}
	return log
}

func (t *Transcripts) open(ctx context.Context, run State) (io.ReadCloser, error) {
	pods, err := t.Kube.CoreV1().Pods(t.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{"batch.kubernetes.io/job-name": JobName(run.Issue, run.ID)}.String(),
	})
	if err != nil {
		return nil, fmt.Errorf("find the run's pod: %w", err)
	}
	if len(pods.Items) == 0 {
		return nil, errors.New("no pod to read the log from; Kubernetes deletes the pod of a run that times out")
	}
	rc, err := t.Logs.Logs(ctx, t.Namespace, pods.Items[0].Name, "claude")
	if err != nil {
		return nil, fmt.Errorf("read the claude log: %w", err)
	}
	return rc, nil
}

// compressLines gzips r's whole lines until it ends or a limit is reached. Each
// chunk of lines is a gzip member of its own, so a chunk that doesn't fit is
// left out without disturbing the ones before it. Any gzip reader joins them.
func compressLines(r io.Reader, maxRaw, maxLine int) readLog {
	var out, member, chunk bytes.Buffer
	zw := gzip.NewWriter(&member)
	// flush adds the chunk to out, and reports false if it doesn't fit.
	flush := func() bool {
		if chunk.Len() == 0 {
			return true
		}
		member.Reset()
		zw.Reset(&member)
		_, _ = zw.Write(chunk.Bytes()) // a Buffer never fails
		_ = zw.Close()
		chunk.Reset()
		if out.Len()+member.Len() > maxTranscript {
			return false
		}
		out.Write(member.Bytes())
		return true
	}
	tooBig := fmt.Sprintf("the rest did not fit in %d KiB compressed", maxTranscript>>10)
	end := func(cut string, err error) readLog {
		if !flush() {
			cut = tooBig
		}
		return readLog{gz: out.Bytes(), cut: cut, err: err}
	}

	br := bufio.NewReaderSize(r, 64<<10)
	var line []byte
	for raw := 0; ; {
		part, err := br.ReadSlice('\n')
		raw += len(part)
		if len(line)+len(part) > maxLine {
			return end(fmt.Sprintf("a line is longer than %d bytes; it and the rest were left out", maxLine), nil)
		}
		if raw > maxRaw {
			return end(fmt.Sprintf("only the first %d bytes of the log are read", maxRaw), nil)
		}
		line = append(line, part...)
		if errors.Is(err, bufio.ErrBufferFull) {
			continue
		}
		if err != nil && !errors.Is(err, io.EOF) {
			return end("", err) // the line it broke off in is dropped
		}
		if chunk.Len()+len(line) > transcriptChunk && !flush() {
			return readLog{gz: out.Bytes(), cut: tooBig}
		}
		chunk.Write(line)
		line = line[:0]
		if err != nil {
			return end("", nil)
		}
	}
}
