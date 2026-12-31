package runner

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/kubernetes"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// MaxContext is the most bytes a run's prompt and context files may hold. It
// keeps their ConfigMap under Kubernetes' 1 MiB object limit.
const MaxContext = 900 << 10

// ErrNoRun means no Job exists for the run.
var ErrNoRun = errors.New("no such run")

// TokenMinter mints a push token for one repository (owner/name).
type TokenMinter interface {
	RepoToken(ctx context.Context, repo string) (string, time.Time, error)
}

// LogReader streams one container's logs.
type LogReader interface {
	Logs(ctx context.Context, namespace, pod, container string) (io.ReadCloser, error)
}

// KubeLogs reads logs through the Kubernetes API.
type KubeLogs struct{ Kube kubernetes.Interface }

// Logs streams a container's logs.
func (k KubeLogs) Logs(ctx context.Context, namespace, pod, container string) (io.ReadCloser, error) {
	return k.Kube.CoreV1().Pods(namespace).GetLogs(pod, &corev1.PodLogOptions{Container: container}).Stream(ctx)
}

// Launcher starts, inspects, cancels and retires runs.
type Launcher struct {
	Kube   kubernetes.Interface
	Tokens TokenMinter
	Logs   LogReader
	Opts   Options
}

// Phase is where a run is.
type Phase string

// The phases of a run.
const (
	Pending   Phase = "pending" // created, not yet started
	Running   Phase = "running"
	Succeeded Phase = "succeeded"
	Failed    Phase = "failed"
)

// State is a run as read back from its Job.
type State struct {
	ID       string
	Repo     string
	Issue    int
	Lane     lane.Lane
	Branch   string
	PushRepo string // the repository it pushes to, when that isn't Repo; else empty
	Phase    Phase
	Created  time.Time
	Model    string            // the Claude model, from the Job's annotation
	Effort   string            // the Claude effort level, from the Job's annotation
	Tier     tier.Tier         // the build tier, from the Job's annotation; empty if it isn't a build, or is from before tiers
	PlanTier tier.Tier         // the tier its plan chose, which is lower on a retry
	Started  time.Time         // when the Job started; zero if it never did
	Finished time.Time         // when it completed or failed; zero while it runs
	Outcome  *agentrun.Outcome // set once the run has finished, if it printed one
	Reason   string            // why a run failed, or why its outcome is missing
	TimedOut bool              // the run hit its time limit; Reason can hold the agent's text, so don't search it
	RetryAt  *time.Time        // set on a Job held for the usage limit
	Deadline time.Duration     // the Job's own time limit; zero if it has none
}

// Done reports whether the run has finished.
func (s State) Done() bool { return s.Phase == Succeeded || s.Phase == Failed }

// Launch mints the push token and starts the run. The Job is created
// suspended, the Secret and ConfigMap are created owned by it (so they are
// deleted with it), and then the Job is released.
func (l *Launcher) Launch(ctx context.Context, r Run) (Run, error) {
	if r.ID == "" {
		r.ID = newID()
	}
	// Taken before the Job exists, so Claude stops slightly early, never late.
	r.Launched = time.Now()
	job, secret, cm := Build(r, l.Opts)
	size := 0
	for _, v := range cm.Data {
		size += len(v)
	}
	for _, v := range cm.BinaryData {
		size += len(v)
	}
	if size > MaxContext {
		return r, fmt.Errorf("the run's context is %d bytes, over the %d-byte limit; trim the comments on the issue or its pull request", size, MaxContext)
	}

	token, _, err := l.Tokens.RepoToken(ctx, r.pushRepo())
	if err != nil {
		return r, err
	}
	secret.Data[tokenKey] = []byte(token)

	job.Spec.Suspend = ptr(true)
	jobs := l.Kube.BatchV1().Jobs(l.Opts.Namespace)
	created, err := jobs.Create(ctx, job, metav1.CreateOptions{})
	if err != nil {
		return r, fmt.Errorf("create Job: %w", err)
	}
	owner := []metav1.OwnerReference{{
		APIVersion: "batch/v1", Kind: "Job", Name: created.Name, UID: created.UID, BlockOwnerDeletion: ptr(true),
	}}
	secret.OwnerReferences, cm.OwnerReferences = owner, owner
	if _, err := l.Kube.CoreV1().Secrets(l.Opts.Namespace).Create(ctx, secret, metav1.CreateOptions{}); err != nil {
		l.cleanup(created.Name)
		return r, fmt.Errorf("create the push Secret: %w", err)
	}
	if _, err := l.Kube.CoreV1().ConfigMaps(l.Opts.Namespace).Create(ctx, cm, metav1.CreateOptions{}); err != nil {
		l.cleanup(created.Name)
		return r, fmt.Errorf("create the context ConfigMap: %w", err)
	}
	// A merge patch touches only suspend. A full Update of the object read at
	// create time conflicts, because the job controller changes it at once.
	release := []byte(`{"spec":{"suspend":false}}`)
	if _, err := jobs.Patch(ctx, created.Name, types.MergePatchType, release, metav1.PatchOptions{}); err != nil {
		l.cleanup(created.Name)
		return r, fmt.Errorf("start Job: %w", err)
	}
	return r, nil
}

// cleanup deletes a half-launched Job; its owned objects go with it.
func (l *Launcher) cleanup(name string) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	_ = l.Kube.BatchV1().Jobs(l.Opts.Namespace).Delete(ctx, name, metav1.DeleteOptions{PropagationPolicy: ptr(metav1.DeletePropagationBackground)})
}

// Get reads a run's state. For a finished run it reads the outcome line from
// the finish step's logs.
func (l *Launcher) Get(ctx context.Context, id string) (State, error) {
	job, err := l.job(ctx, id)
	if err != nil {
		return State{}, err
	}
	st := stateOf(job)
	if st.Done() {
		l.readOutcome(ctx, job, &st)
	}
	return st, nil
}

// Cancel deletes a run's Job at once, for a run that is still going or never
// started; Retire is for one that finished. Its pod, Secret and ConfigMap are
// deleted with it.
func (l *Launcher) Cancel(ctx context.Context, id string) error {
	job, err := l.job(ctx, id)
	if err != nil {
		return err
	}
	return l.Kube.BatchV1().Jobs(l.Opts.Namespace).Delete(ctx, job.Name, metav1.DeleteOptions{PropagationPolicy: ptr(metav1.DeletePropagationBackground)})
}

// Retire marks a finished run's Job as handled and has Kubernetes delete it
// KeepHandled after the run ended. Until then a log collector can still read the
// logs, but the run is gone for every other call, after a restart too.
func (l *Launcher) Retire(ctx context.Context, id string) error {
	return l.patch(ctx, id, map[string]any{
		"metadata": map[string]any{"annotations": map[string]string{AnnotationHandled: "true"}},
		"spec":     map[string]any{"ttlSecondsAfterFinished": int32(KeepHandled.Seconds())},
	})
}

// Hold records on a run's Job that it hit the usage limit and is to be
// retried at until. The annotation is how a held run survives a restart.
func (l *Launcher) Hold(ctx context.Context, id string, until time.Time) error {
	return l.patch(ctx, id, map[string]any{"metadata": map[string]any{
		"annotations": map[string]string{AnnotationRetryAt: until.UTC().Format(time.RFC3339)},
	}})
}

// patch merges change into a run's Job and leaves the rest of it alone.
func (l *Launcher) patch(ctx context.Context, id string, change map[string]any) error {
	job, err := l.job(ctx, id)
	if err != nil {
		return err
	}
	patch, err := json.Marshal(change)
	if err != nil {
		return err
	}
	_, err = l.Kube.BatchV1().Jobs(l.Opts.Namespace).Patch(ctx, job.Name, types.MergePatchType, patch, metav1.PatchOptions{})
	return err
}

// All lists every run that still has a Job, finished or not, without reading
// outcomes. A retired run is left out. The list comes from the cluster, not memory, so it survives a
// controller restart.
func (l *Launcher) All(ctx context.Context) ([]State, error) {
	list, err := l.Kube.BatchV1().Jobs(l.Opts.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{LabelManagedBy: managedBy}.String(),
	})
	if err != nil {
		return nil, err
	}
	out := make([]State, 0, len(list.Items))
	for i := range list.Items {
		if list.Items[i].DeletionTimestamp != nil || handled(&list.Items[i]) {
			continue // already deleted or retired: its run is handled
		}
		out = append(out, stateOf(&list.Items[i]))
	}
	return out, nil
}

// Active lists the runs that have not finished.
func (l *Launcher) Active(ctx context.Context) ([]State, error) {
	all, err := l.All(ctx)
	if err != nil {
		return nil, err
	}
	var out []State
	for _, st := range all {
		if !st.Done() {
			out = append(out, st)
		}
	}
	return out, nil
}

// handled reports whether Retire marked job.
func handled(job *batchv1.Job) bool { return job.Annotations[AnnotationHandled] != "" }

// job finds a run's Job. One that is retired counts as gone.
func (l *Launcher) job(ctx context.Context, id string) (*batchv1.Job, error) {
	list, err := l.Kube.BatchV1().Jobs(l.Opts.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{LabelManagedBy: managedBy, LabelRun: id}.String(),
	})
	if err != nil {
		return nil, err
	}
	if len(list.Items) == 0 || handled(&list.Items[0]) {
		return nil, fmt.Errorf("%w: %s", ErrNoRun, id)
	}
	return &list.Items[0], nil
}

func (l *Launcher) readOutcome(ctx context.Context, job *batchv1.Job, st *State) {
	pods, err := l.Kube.CoreV1().Pods(l.Opts.Namespace).List(ctx, metav1.ListOptions{
		LabelSelector: labels.Set{"batch.kubernetes.io/job-name": job.Name}.String(),
	})
	if err != nil || len(pods.Items) == 0 {
		st.Reason = joinReason(st.Reason, "no pod to read the outcome from")
		return
	}
	// A failed init step means finish never started: name the step instead.
	for _, c := range pods.Items[0].Status.InitContainerStatuses {
		if t := c.State.Terminated; t != nil && t.ExitCode != 0 {
			msg := fmt.Sprintf("step %q exited %d", c.Name, t.ExitCode)
			if t.Reason != "" {
				msg += " (" + t.Reason + ")"
			}
			// Anything in the step can write the message, unless it never started
			// and the message is the runtime's own.
			if t.Message != "" && (t.Reason == "StartError" || t.Reason == "ContainerCannotRun") {
				msg += ": " + t.Message
			}
			st.Reason = joinReason(st.Reason, msg)
			return
		}
	}
	rc, err := l.Logs.Logs(ctx, l.Opts.Namespace, pods.Items[0].Name, "finish")
	if err != nil {
		st.Reason = joinReason(st.Reason, "read finish logs: "+err.Error())
		return
	}
	defer func() { _ = rc.Close() }()
	o, err := agentrun.ParseOutcome(rc)
	if err != nil {
		st.Reason = joinReason(st.Reason, err.Error())
		return
	}
	st.Outcome = &o
	if o.Error != "" {
		st.Phase = Failed
		st.Reason = joinReason(st.Reason, o.Error)
	}
	if o.TimedOut {
		// Claude was stopped at its time limit. The Job itself completed.
		st.Phase, st.TimedOut = Failed, true
	}
}

func stateOf(job *batchv1.Job) State {
	issue, _ := strconv.Atoi(job.Labels[LabelIssue])
	st := State{
		ID:       job.Labels[LabelRun],
		Repo:     job.Labels[LabelOwner] + "/" + job.Labels[LabelRepo],
		Issue:    issue,
		Lane:     lane.Lane(job.Annotations[annotationLane]),
		Branch:   job.Annotations[annotationBranch],
		PushRepo: job.Annotations[annotationPush],
		Model:    job.Annotations[annotationModel],
		Effort:   job.Annotations[annotationEffort],
		Tier:     tier.Tier(job.Annotations[annotationTier]),
		PlanTier: tier.Tier(job.Annotations[annotationPlanTier]),
		Phase:    Running,
		Created:  job.CreationTimestamp.Time,
	}
	if d := job.Spec.ActiveDeadlineSeconds; d != nil {
		st.Deadline = time.Duration(*d) * time.Second
	}
	if t := job.Status.StartTime; t != nil {
		st.Started = t.Time
	}
	if job.Spec.Suspend != nil && *job.Spec.Suspend {
		st.Phase = Pending
	}
	if t, err := time.Parse(time.RFC3339, job.Annotations[AnnotationRetryAt]); err == nil {
		st.RetryAt = &t
	}
	for _, c := range job.Status.Conditions {
		if c.Status != corev1.ConditionTrue {
			continue
		}
		switch c.Type {
		case batchv1.JobComplete:
			st.Phase = Succeeded
			st.Finished = c.LastTransitionTime.Time
			if t := job.Status.CompletionTime; t != nil {
				st.Finished = t.Time
			}
		case batchv1.JobFailed:
			st.Phase = Failed
			st.TimedOut = c.Reason == batchv1.JobReasonDeadlineExceeded
			st.Reason = joinReason(c.Reason, c.Message)
			st.Finished = c.LastTransitionTime.Time
		}
	}
	return st
}

func joinReason(a, b string) string {
	switch {
	case a == "":
		return b
	case b == "":
		return a
	default:
		return a + ": " + b
	}
}

func newID() string {
	b := make([]byte, 4)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
