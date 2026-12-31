package runner_test

import (
	"context"
	stderrors "errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"strings"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/kubernetes/fake"
	k8stesting "k8s.io/client-go/testing"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

func opts() runner.Options {
	return runner.Options{
		Namespace:         "orthanc",
		Image:             "ghcr.io/petebeegle-lab/orthanc-agent:1.0.0",
		ClaudeTokenSecret: "orthanc-claude-token",
		GitName:           "orthanc-petebeegle-labs[bot]",
		GitEmail:          "99+orthanc-petebeegle-labs[bot]@users.noreply.github.com",
		Resources: corev1.ResourceRequirements{
			Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("2"), corev1.ResourceMemory: resource.MustParse("4Gi")},
		},
	}
}

func run() runner.Run {
	return runner.Run{
		ID: "abc123", Repo: "petebeegle-lab/orthanc", Issue: 7, Lane: lane.Building, Model: "claude-sonnet-5-5", Effort: "medium",
		Base: "main", Branch: "orthanc/7-add-thing", Push: true,
		Prompt: "Build issue #7.", Context: map[string]string{"issue.md": "# Add thing"},
	}
}

func container(t *testing.T, job *batchv1.Job, name string) corev1.Container {
	t.Helper()
	all := append(append([]corev1.Container{}, job.Spec.Template.Spec.InitContainers...), job.Spec.Template.Spec.Containers...)
	for _, c := range all {
		if c.Name == name {
			return c
		}
	}
	t.Fatalf("no container %q", name)
	return corev1.Container{}
}

func mounts(c corev1.Container) map[string]string {
	m := map[string]string{}
	for _, v := range c.VolumeMounts {
		m[v.Name] = v.MountPath
	}
	return m
}

func envNames(c corev1.Container) map[string]bool {
	m := map[string]bool{}
	for _, e := range c.Env {
		m[e.Name] = true
	}
	return m
}

func TestBuildRunsTheStepsInOrder(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	spec := job.Spec.Template.Spec
	var init []string
	for _, c := range spec.InitContainers {
		init = append(init, c.Name)
	}
	if strings.Join(init, ",") != "prepare,setup,claude" || len(spec.Containers) != 1 || spec.Containers[0].Name != "finish" {
		t.Errorf("steps = init %v then %v, want prepare, setup, claude, then finish", init, spec.Containers)
	}
	for _, c := range append(spec.InitContainers, spec.Containers...) {
		if c.Image != opts().Image || len(c.Args) != 1 || c.Args[0] != c.Name {
			t.Errorf("%s: image %q args %v", c.Name, c.Image, c.Args)
		}
	}
}

func TestBuildKeepsThePushTokenAwayFromClaude(t *testing.T) {
	job, secret, _ := runner.Build(run(), opts())
	tokenVolume := ""
	for _, v := range job.Spec.Template.Spec.Volumes {
		if v.Secret != nil && v.Secret.SecretName == secret.Name {
			tokenVolume = v.Name
		}
	}
	if tokenVolume == "" {
		t.Fatal("no volume for the push token Secret")
	}
	for _, name := range []string{"setup", "claude"} {
		if _, ok := mounts(container(t, job, name))[tokenVolume]; ok {
			t.Errorf("the %s container mounts the push token", name)
		}
	}
	for _, name := range []string{"prepare", "finish"} {
		if got := mounts(container(t, job, name))[tokenVolume]; got != agentrun.TokenDir {
			t.Errorf("%s mounts the token at %q, want %q", name, got, agentrun.TokenDir)
		}
	}
	for _, c := range append(job.Spec.Template.Spec.InitContainers, job.Spec.Template.Spec.Containers...) {
		for _, e := range c.Env {
			if e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil && e.ValueFrom.SecretKeyRef.Name == secret.Name {
				t.Errorf("%s gets the push token through env %s", c.Name, e.Name)
			}
		}
	}
}

func TestBuildGivesTheClaudeTokenOnlyToClaudeAndFinish(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	for _, name := range []string{"prepare", "setup"} {
		if envNames(container(t, job, name))[agentrun.EnvClaudeToken] {
			t.Errorf("%s gets the Claude token", name)
		}
	}
	for _, name := range []string{"claude", "finish"} {
		if !envNames(container(t, job, name))[agentrun.EnvClaudeToken] {
			t.Errorf("%s lacks the Claude token (claude runs with it, finish scans for it)", name)
		}
	}
}

func TestBuildFencesThePod(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	spec := job.Spec.Template.Spec
	if spec.AutomountServiceAccountToken == nil || *spec.AutomountServiceAccountToken {
		t.Error("the service account token is mounted")
	}
	if spec.EnableServiceLinks == nil || *spec.EnableServiceLinks {
		t.Error("service links are enabled")
	}
	if spec.RestartPolicy != corev1.RestartPolicyNever {
		t.Errorf("restart policy = %v", spec.RestartPolicy)
	}
	psc := spec.SecurityContext
	if psc == nil || psc.RunAsNonRoot == nil || !*psc.RunAsNonRoot || psc.SeccompProfile == nil || psc.SeccompProfile.Type != corev1.SeccompProfileTypeRuntimeDefault {
		t.Errorf("pod security context = %+v", psc)
	}
	for _, c := range append(spec.InitContainers, spec.Containers...) {
		sc := c.SecurityContext
		if sc == nil || sc.AllowPrivilegeEscalation == nil || *sc.AllowPrivilegeEscalation ||
			sc.ReadOnlyRootFilesystem == nil || !*sc.ReadOnlyRootFilesystem ||
			sc.Capabilities == nil || len(sc.Capabilities.Drop) != 1 || sc.Capabilities.Drop[0] != "ALL" {
			t.Errorf("%s security context = %+v", c.Name, sc)
		}
		if c.Resources.Limits.Memory().IsZero() {
			t.Errorf("%s has no memory limit", c.Name)
		}
	}
	limits := container(t, job, "claude").Resources.Limits
	if got := limits.Cpu().String(); got != "2" {
		t.Errorf("claude CPU limit = %s, want the configured 2", got)
	}
	if job.Spec.ActiveDeadlineSeconds == nil || *job.Spec.ActiveDeadlineSeconds != int64((45*time.Minute).Seconds()) {
		t.Errorf("deadline = %v, want 45 minutes", job.Spec.ActiveDeadlineSeconds)
	}
	if job.Spec.BackoffLimit == nil || *job.Spec.BackoffLimit != 0 {
		t.Errorf("backoffLimit = %v, want 0: retries are the controller's decision", job.Spec.BackoffLimit)
	}
}

func TestBuildPlacesThePodWithTheConfiguredAffinity(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	if a := job.Spec.Template.Spec.Affinity; a != nil {
		t.Errorf("with none configured, affinity = %+v, want nil", a)
	}
	o := opts()
	o.Affinity = &corev1.Affinity{NodeAffinity: &corev1.NodeAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{NodeSelectorTerms: []corev1.NodeSelectorTerm{{
			MatchExpressions: []corev1.NodeSelectorRequirement{{Key: "kubernetes.io/hostname", Operator: corev1.NodeSelectorOpNotIn, Values: []string{"slow"}}},
		}}},
	}}
	job, _, _ = runner.Build(run(), o)
	if got := job.Spec.Template.Spec.Affinity; !reflect.DeepEqual(got, o.Affinity) {
		t.Errorf("affinity = %+v, want the configured %+v", got, o.Affinity)
	}
}

func TestBuildLabelsTheJobForTheController(t *testing.T) {
	job, secret, cm := runner.Build(run(), opts())
	want := map[string]string{
		"app.kubernetes.io/managed-by": "orthanc",
		"orthanc.dev/run":              "abc123",
		"orthanc.dev/owner":            "petebeegle-lab",
		"orthanc.dev/repo":             "orthanc",
		"orthanc.dev/issue":            "7",
		"orthanc.dev/lane":             "building",
	}
	for k, v := range want {
		if job.Labels[k] != v {
			t.Errorf("job label %s = %q, want %q", k, job.Labels[k], v)
		}
		if job.Spec.Template.Labels[k] != v {
			t.Errorf("pod label %s = %q, want %q", k, job.Spec.Template.Labels[k], v)
		}
	}
	if secret.Labels["orthanc.dev/run"] != "abc123" || cm.Labels["orthanc.dev/run"] != "abc123" {
		t.Error("the Secret and ConfigMap are not labelled with the run")
	}
	if len(job.Name) > 63 {
		t.Errorf("job name %q is too long", job.Name)
	}
}

func TestBuildPassesTheRunSettings(t *testing.T) {
	job, _, cm := runner.Build(run(), opts())
	env := map[string]string{}
	for _, e := range container(t, job, "finish").Env {
		env[e.Name] = e.Value
	}
	if env[agentrun.EnvRemote] != "https://github.com/petebeegle-lab/orthanc.git" ||
		env[agentrun.EnvBranch] != "orthanc/7-add-thing" || env[agentrun.EnvBase] != "main" || env[agentrun.EnvPush] != "true" {
		t.Errorf("finish env = %v", env)
	}
	claudeEnv := map[string]string{}
	for _, e := range container(t, job, "claude").Env {
		claudeEnv[e.Name] = e.Value
	}
	if claudeEnv[agentrun.EnvModel] != "claude-sonnet-5-5" {
		t.Errorf("model = %q", claudeEnv[agentrun.EnvModel])
	}
	if claudeEnv[agentrun.EnvEffort] != "medium" {
		t.Errorf("effort = %q", claudeEnv[agentrun.EnvEffort])
	}
	for _, name := range []string{"prepare", "finish"} {
		for _, e := range container(t, job, name).Env {
			if e.Name == agentrun.EnvEffort {
				t.Errorf("%s has %s", name, e.Name)
			}
		}
	}
	if cm.Data["prompt.md"] != "Build issue #7." || cm.Data["issue.md"] != "# Add thing" {
		t.Errorf("context = %v", cm.Data)
	}
	if got := mounts(container(t, job, "claude"))["context"]; got != agentrun.ContextDir {
		t.Errorf("claude mounts the context at %q", got)
	}
}

type fakeTokens struct {
	repos []string // every repository a token was minted for
	err   error
}

func (f *fakeTokens) RepoToken(_ context.Context, repo string) (string, time.Time, error) {
	f.repos = append(f.repos, repo)
	return "ghs_push", time.Now().Add(time.Hour), f.err
}

type fakeLogs struct {
	text map[string]string
	errs map[string]error // by container
}

func (f fakeLogs) Logs(_ context.Context, _, pod, container string) (io.ReadCloser, error) {
	if err := f.errs[container]; err != nil {
		return nil, err
	}
	return io.NopCloser(strings.NewReader(f.text[pod+"/"+container])), nil
}

func newLauncher(t *testing.T) (*runner.Launcher, *fake.Clientset, *fakeTokens) {
	t.Helper()
	kube := fake.NewClientset()
	tokens := &fakeTokens{}
	return &runner.Launcher{Kube: kube, Tokens: tokens, Logs: fakeLogs{}, Opts: opts()}, kube, tokens
}

func TestLaunchCreatesTheJobAndItsOwnedSecretAndContext(t *testing.T) {
	l, kube, tokens := newLauncher(t)
	ctx := context.Background()

	r, err := l.Launch(ctx, run())
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	if len(tokens.repos) != 1 || tokens.repos[0] != "petebeegle-lab/orthanc" {
		t.Errorf("minted tokens for %v", tokens.repos)
	}
	jobs, _ := kube.BatchV1().Jobs("orthanc").List(ctx, metav1.ListOptions{})
	if len(jobs.Items) != 1 {
		t.Fatalf("jobs = %d", len(jobs.Items))
	}
	job := jobs.Items[0]
	if job.Spec.Suspend == nil || *job.Spec.Suspend {
		t.Error("the Job is still suspended after launch")
	}
	secret, err := kube.CoreV1().Secrets("orthanc").Get(ctx, job.Name+"-push", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("push Secret: %v", err)
	}
	if string(secret.Data["token"]) != "ghs_push" {
		t.Errorf("secret token = %q", secret.Data["token"])
	}
	cm, err := kube.CoreV1().ConfigMaps("orthanc").Get(ctx, job.Name+"-context", metav1.GetOptions{})
	if err != nil {
		t.Fatalf("context ConfigMap: %v", err)
	}
	for _, obj := range []metav1.Object{secret, cm} {
		refs := obj.GetOwnerReferences()
		if len(refs) != 1 || refs[0].Kind != "Job" || refs[0].Name != job.Name {
			t.Errorf("%s owner refs = %+v, want the Job so it is deleted with it", obj.GetName(), refs)
		}
	}
	if r.ID == "" || r.ID != job.Labels["orthanc.dev/run"] {
		t.Errorf("run ID = %q", r.ID)
	}
}

func TestLaunchAssignsAnIDWhenNoneIsGiven(t *testing.T) {
	l, _, _ := newLauncher(t)
	in := run()
	in.ID = ""
	r, err := l.Launch(context.Background(), in)
	if err != nil {
		t.Fatal(err)
	}
	if len(r.ID) < 6 {
		t.Errorf("ID = %q", r.ID)
	}
}

func TestLaunchCreatesNothingWhenTheTokenFails(t *testing.T) {
	l, kube, tokens := newLauncher(t)
	tokens.err = stderrors.New("App suspended")

	if _, err := l.Launch(context.Background(), run()); err == nil || !strings.Contains(err.Error(), "App suspended") {
		t.Fatalf("Launch = %v", err)
	}
	jobs, _ := kube.BatchV1().Jobs("orthanc").List(context.Background(), metav1.ListOptions{})
	if len(jobs.Items) != 0 {
		t.Error("a Job was created without a token")
	}
}

func TestLaunchRefusesOversizedContext(t *testing.T) {
	l, _, _ := newLauncher(t)
	r := run()
	r.Context = map[string]string{"pr.diff": strings.Repeat("x", 1<<20)}
	if _, err := l.Launch(context.Background(), r); err == nil || !strings.Contains(err.Error(), "context") {
		t.Errorf("Launch = %v, want an oversized-context error", err)
	}
}

func setJobCondition(t *testing.T, kube *fake.Clientset, cond batchv1.JobConditionType, reason string) {
	t.Helper()
	ctx := context.Background()
	jobs, _ := kube.BatchV1().Jobs("orthanc").List(ctx, metav1.ListOptions{})
	job := jobs.Items[0]
	job.Status.Conditions = append(job.Status.Conditions, batchv1.JobCondition{Type: cond, Status: corev1.ConditionTrue, Reason: reason})
	if _, err := kube.BatchV1().Jobs("orthanc").UpdateStatus(ctx, &job, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	pod := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: job.Name + "-xyz", Namespace: "orthanc", Labels: map[string]string{"batch.kubernetes.io/job-name": job.Name}}}
	if _, err := kube.CoreV1().Pods("orthanc").Create(ctx, pod, metav1.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func TestGetReadsTheOutcomeOfAFinishedRun(t *testing.T) {
	l, kube, _ := newLauncher(t)
	r, _ := l.Launch(context.Background(), run())
	setJobCondition(t, kube, batchv1.JobComplete, "")
	want := agentrun.Outcome{Result: &agentrun.Result{Kind: agentrun.Summary, Body: "done"}, Pushed: true, Head: "abc"}
	jobs, _ := kube.BatchV1().Jobs("orthanc").List(context.Background(), metav1.ListOptions{})
	l.Logs = fakeLogs{text: map[string]string{jobs.Items[0].Name + "-xyz/finish": "pushing\n" + want.Line() + "\n"}}

	st, err := l.Get(context.Background(), r.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if st.Phase != runner.Succeeded || st.Outcome == nil || !st.Outcome.Pushed || st.Outcome.Result.Body != "done" {
		t.Errorf("state = %+v", st)
	}
	if st.Issue != 7 || st.Repo != "petebeegle-lab/orthanc" || st.Lane != lane.Building || st.Branch != "orthanc/7-add-thing" {
		t.Errorf("state lost the run: %+v", st)
	}
}

func TestGetReportsAFailedRunWithItsReason(t *testing.T) {
	l, kube, _ := newLauncher(t)
	r, _ := l.Launch(context.Background(), run())
	setJobCondition(t, kube, batchv1.JobFailed, "DeadlineExceeded")

	st, err := l.Get(context.Background(), r.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if st.Phase != runner.Failed || !strings.Contains(st.Reason, "DeadlineExceeded") {
		t.Errorf("state = %+v", st)
	}
}

func TestGetTellsATimeoutFromOtherFailures(t *testing.T) {
	cases := map[string]struct {
		cond    batchv1.JobConditionType
		reason  string
		outcome agentrun.Outcome
		want    bool
	}{
		"the Job hit its deadline": {batchv1.JobFailed, "DeadlineExceeded", agentrun.Outcome{}, true},
		"the Job failed, and the run's error only mentions a deadline": {
			batchv1.JobFailed, "BackoffLimitExceeded", agentrun.Outcome{Error: "push: DeadlineExceeded"}, false},
		"the Job completed, and the run's error only mentions a deadline": {
			batchv1.JobComplete, "", agentrun.Outcome{Error: "push: DeadlineExceeded"}, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			l, kube, _ := newLauncher(t)
			r, _ := l.Launch(context.Background(), run())
			setJobCondition(t, kube, tc.cond, tc.reason)
			jobs, _ := kube.BatchV1().Jobs("orthanc").List(context.Background(), metav1.ListOptions{})
			l.Logs = fakeLogs{text: map[string]string{jobs.Items[0].Name + "-xyz/finish": tc.outcome.Line() + "\n"}}

			st, err := l.Get(context.Background(), r.ID)
			if err != nil {
				t.Fatalf("Get: %v", err)
			}
			if st.Phase != runner.Failed || !strings.Contains(st.Reason, "DeadlineExceeded") {
				t.Fatalf("setup: state = %+v", st)
			}
			if st.TimedOut != tc.want {
				t.Errorf("TimedOut = %v, want %v (reason %q)", st.TimedOut, tc.want, st.Reason)
			}
		})
	}
}

func TestGetOfARunningJob(t *testing.T) {
	l, _, _ := newLauncher(t)
	r, _ := l.Launch(context.Background(), run())
	st, err := l.Get(context.Background(), r.ID)
	if err != nil || st.Phase != runner.Running {
		t.Errorf("state = %+v, %v; want running", st, err)
	}
}

func TestGetOfAnUnknownRun(t *testing.T) {
	l, _, _ := newLauncher(t)
	if _, err := l.Get(context.Background(), "nope"); !stderrors.Is(err, runner.ErrNoRun) {
		t.Errorf("Get = %v, want ErrNoRun", err)
	}
}

func TestCancelDeletesTheJob(t *testing.T) {
	l, kube, _ := newLauncher(t)
	r, _ := l.Launch(context.Background(), run())
	if err := l.Cancel(context.Background(), r.ID); err != nil {
		t.Fatalf("Cancel: %v", err)
	}
	jobs, _ := kube.BatchV1().Jobs("orthanc").List(context.Background(), metav1.ListOptions{})
	if len(jobs.Items) != 0 {
		t.Error("the Job is still there")
	}
}

func TestActiveListsUnfinishedRuns(t *testing.T) {
	l, kube, _ := newLauncher(t)
	ctx := context.Background()
	first, _ := l.Launch(ctx, run())
	setJobCondition(t, kube, batchv1.JobComplete, "")
	second := run()
	second.ID, second.Issue = "def456", 8
	if _, err := l.Launch(ctx, second); err != nil {
		t.Fatal(err)
	}

	active, err := l.Active(ctx)
	if err != nil {
		t.Fatalf("Active: %v", err)
	}
	if len(active) != 1 || active[0].ID != "def456" || active[0].Issue != 8 {
		t.Errorf("active = %+v, want only the unfinished run (not %s)", active, first.ID)
	}
}

func TestAllListsFinishedAndUnfinishedRuns(t *testing.T) {
	l, kube, _ := newLauncher(t)
	ctx := context.Background()
	if _, err := l.Launch(ctx, run()); err != nil {
		t.Fatal(err)
	}
	setJobCondition(t, kube, batchv1.JobComplete, "")
	second := run()
	second.ID, second.Issue = "def456", 8
	if _, err := l.Launch(ctx, second); err != nil {
		t.Fatal(err)
	}

	all, err := l.All(ctx)
	if err != nil {
		t.Fatalf("All: %v", err)
	}
	if len(all) != 2 {
		t.Fatalf("All = %+v, want both runs", all)
	}
	for _, st := range all {
		if st.Issue == 7 && st.Phase != runner.Succeeded {
			t.Errorf("issue 7 = %v, want succeeded", st.Phase)
		}
		if st.Issue == 8 && st.Done() {
			t.Errorf("issue 8 = %v, want unfinished", st.Phase)
		}
	}
}

func TestBuildReadsTheClaudeTokenFromTheConfiguredKey(t *testing.T) {
	o := opts()
	o.ClaudeTokenKey = "credential"
	job, _, _ := runner.Build(run(), o)
	for _, name := range []string{"claude", "finish"} {
		for _, e := range container(t, job, name).Env {
			if e.Name == agentrun.EnvClaudeToken {
				ref := e.ValueFrom.SecretKeyRef
				if ref.Name != "orthanc-claude-token" || ref.Key != "credential" {
					t.Errorf("%s reads the token from %s/%s", name, ref.Name, ref.Key)
				}
			}
		}
	}
}

func TestBuildTurnsOffClaudeCodesNonEssentialTraffic(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	env := map[string]string{}
	for _, e := range container(t, job, "claude").Env {
		env[e.Name] = e.Value
	}
	if env["CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC"] != "1" {
		t.Error("non-essential traffic is on; the egress policy only allows the API")
	}
}

func TestBuildMountsThePushTokenReadableByTheSteps(t *testing.T) {
	job, secret, _ := runner.Build(run(), opts())
	spec := job.Spec.Template.Spec
	if spec.SecurityContext.FSGroup == nil || *spec.SecurityContext.FSGroup != *spec.SecurityContext.RunAsUser {
		t.Fatalf("fsGroup = %v, want the steps' group so they own the token file", spec.SecurityContext.FSGroup)
	}
	for _, v := range spec.Volumes {
		if v.Secret == nil || v.Secret.SecretName != secret.Name {
			continue
		}
		mode := *v.Secret.DefaultMode
		if mode&0o040 == 0 {
			t.Errorf("token file mode %o: the steps run as a non-root user and read it through fsGroup, so it must be group-readable", mode)
		}
		if mode&0o007 != 0 {
			t.Errorf("token file mode %o is readable by others", mode)
		}
	}
}

// TestLaunchSurvivesTheJobControllerTouchingTheJob reproduces a bug found in
// development: the job controller updates a new Job right after it is
// created, so releasing it with a full Update of the stale object conflicts.
func TestLaunchSurvivesTheJobControllerTouchingTheJob(t *testing.T) {
	l, kube, _ := newLauncher(t)
	kube.PrependReactor("update", "jobs", func(k8stesting.Action) (bool, runtime.Object, error) {
		return true, nil, errors.NewConflict(schema.GroupResource{Group: "batch", Resource: "jobs"}, "orthanc-7-abc123",
			fmt.Errorf("the object has been modified"))
	})

	if _, err := l.Launch(context.Background(), run()); err != nil {
		t.Fatalf("Launch: %v", err)
	}
	jobs, _ := kube.BatchV1().Jobs("orthanc").List(context.Background(), metav1.ListOptions{})
	if len(jobs.Items) != 1 || jobs.Items[0].Spec.Suspend == nil || *jobs.Items[0].Spec.Suspend {
		t.Errorf("the Job was not released: %+v", jobs.Items)
	}
}

func TestHoldRecordsWhenToRetryAndAllReportsIt(t *testing.T) {
	l, kube, _ := newLauncher(t)
	ctx := context.Background()
	r, err := l.Launch(ctx, run())
	if err != nil {
		t.Fatal(err)
	}
	setJobCondition(t, kube, batchv1.JobComplete, "")
	all, _ := l.All(ctx)
	if len(all) != 1 || all[0].RetryAt != nil {
		t.Fatalf("before the hold: %+v", all)
	}

	until := time.Date(2026, 12, 20, 15, 1, 0, 0, time.UTC)
	if err := l.Hold(ctx, r.ID, until); err != nil {
		t.Fatalf("Hold: %v", err)
	}
	all, _ = l.All(ctx)
	if len(all) != 1 || all[0].RetryAt == nil || !all[0].RetryAt.Equal(until) {
		t.Errorf("All = %+v, want RetryAt %v", all, until)
	}
	if all[0].Lane != run().Lane {
		t.Errorf("the hold lost the Job's other annotations: %+v", all[0])
	}
	if err := l.Hold(ctx, "nope", until); !stderrors.Is(err, runner.ErrNoRun) {
		t.Errorf("Hold of an unknown run = %v, want ErrNoRun", err)
	}
}

func TestBuildDeadlineComesFromTheRunAndIsCapped(t *testing.T) {
	cases := map[string]struct {
		deadline time.Duration
		want     time.Duration
	}{
		"unset uses the default": {0, 45 * time.Minute},
		"a lane's own":           {20 * time.Minute, 20 * time.Minute},
		"the cap itself":         {50 * time.Minute, 50 * time.Minute},
		"above the cap":          {2 * time.Hour, runner.MaxDeadline},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			r := run()
			r.Deadline = tc.deadline
			job, _, _ := runner.Build(r, opts())
			got := job.Spec.ActiveDeadlineSeconds
			if got == nil || *got != int64(tc.want.Seconds()) {
				t.Errorf("deadline = %v, want %v", got, tc.want)
			}
		})
	}
	if runner.MaxDeadline != 50*time.Minute || runner.DefaultDeadline != 45*time.Minute {
		t.Errorf("default %v, max %v", runner.DefaultDeadline, runner.MaxDeadline)
	}
}

func stopAt(t *testing.T, job *batchv1.Job) time.Time {
	t.Helper()
	for _, e := range container(t, job, "claude").Env {
		if e.Name == "ORTHANC_STOP_AT" {
			at, err := time.Parse(time.RFC3339, e.Value)
			if err != nil {
				t.Fatal(err)
			}
			return at
		}
	}
	t.Fatal("claude has no ORTHANC_STOP_AT")
	return time.Time{}
}

func TestBuildStopsClaudeBeforeTheDeadlineSoFinishCanPush(t *testing.T) {
	launched := time.Date(2026, 12, 26, 10, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct{ deadline, want time.Duration }{
		"the default":   {0, 42 * time.Minute},
		"the cap":       {50 * time.Minute, 47 * time.Minute},
		"above the cap": {2 * time.Hour, 47 * time.Minute},
		"six minutes":   {6 * time.Minute, 3 * time.Minute},
		"a short limit": {4 * time.Minute, 2 * time.Minute},
	} {
		t.Run(name, func(t *testing.T) {
			r := run()
			r.Deadline, r.Launched = tc.deadline, launched
			job, _, _ := runner.Build(r, opts())
			if got := stopAt(t, job).Sub(launched); got != tc.want {
				t.Errorf("claude stops after %v, want %v", got, tc.want)
			}
			for _, name := range []string{"prepare", "setup", "finish"} {
				if envNames(container(t, job, name))["ORTHANC_STOP_AT"] {
					t.Errorf("%s gets the stop time", name)
				}
			}
		})
	}
}

func TestBuildTellsOnlyFinishWhereTheRunMayWrite(t *testing.T) {
	r := run()
	r.WriteDir = "notes"
	job, _, _ := runner.Build(r, opts())
	got := ""
	for _, e := range container(t, job, "finish").Env {
		if e.Name == "ORTHANC_WRITE_DIR" {
			got = e.Value
		}
	}
	if got != "notes" {
		t.Errorf("finish has ORTHANC_WRITE_DIR = %q, want notes", got)
	}
	for _, name := range []string{"prepare", "setup", "claude"} {
		if envNames(container(t, job, name))["ORTHANC_WRITE_DIR"] {
			t.Errorf("%s gets the write directory", name)
		}
	}

	job, _, _ = runner.Build(run(), opts())
	for _, name := range []string{"prepare", "setup", "claude", "finish"} {
		if envNames(container(t, job, name))["ORTHANC_WRITE_DIR"] {
			t.Errorf("%s gets a write directory when the run has none", name)
		}
	}
}

func TestLaunchCountsTheStopTimeFromNow(t *testing.T) {
	l, kube, _ := newLauncher(t)
	before := time.Now()
	r, err := l.Launch(context.Background(), run())
	if err != nil {
		t.Fatal(err)
	}
	after := time.Now()
	job, err := kube.BatchV1().Jobs("orthanc").Get(context.Background(), runner.JobName(r.Issue, r.ID), metav1.GetOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// The variable holds whole seconds, rounded down.
	at := stopAt(t, job)
	if at.Before(before.Add(42*time.Minute-time.Second)) || at.After(after.Add(42*time.Minute)) {
		t.Errorf("claude stops at %v, want 42 minutes after the launch at %v", at, before)
	}
}

func TestGetReadsATimedOutOutcomeAsATimeout(t *testing.T) {
	for name, tc := range map[string]struct {
		cond    batchv1.JobConditionType
		outcome agentrun.Outcome
	}{
		"pushed":       {batchv1.JobComplete, agentrun.Outcome{TimedOut: true, Pushed: true}},
		"push refused": {batchv1.JobFailed, agentrun.Outcome{TimedOut: true, Error: "refusing to push"}},
	} {
		t.Run(name, func(t *testing.T) {
			l, kube, _ := newLauncher(t)
			r, _ := l.Launch(context.Background(), run())
			setJobCondition(t, kube, tc.cond, "")
			l.Logs = fakeLogs{text: map[string]string{runner.JobName(r.Issue, r.ID) + "-xyz/finish": tc.outcome.Line() + "\n"}}

			st, err := l.Get(context.Background(), r.ID)
			if err != nil {
				t.Fatal(err)
			}
			if !st.TimedOut || st.Phase != runner.Failed || st.Outcome == nil || st.Outcome.Pushed != tc.outcome.Pushed {
				t.Errorf("state = %+v, want a failed, timed-out run with its outcome", st)
			}
		})
	}
}

func TestJobNameIsExported(t *testing.T) {
	if got := runner.JobName(9, "abcd1234"); got != "orthanc-9-abcd1234" {
		t.Errorf("JobName = %q", got)
	}
}

func TestBuildAnnotatesTheEffort(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	if got := job.Annotations["orthanc.dev/effort"]; got != "medium" {
		t.Errorf("effort annotation = %q", got)
	}
}

func TestARunsTiersAreAnnotatedAndReadBack(t *testing.T) {
	r := run()
	r.Tier, r.PlanTier = "normal", "small"
	job, _, _ := runner.Build(r, opts())
	if a := job.Annotations; a["orthanc.dev/tier"] != "normal" || a["orthanc.dev/plan-tier"] != "small" {
		t.Errorf("annotations = %v", a)
	}
	l, _, _ := newLauncher(t)
	launched, err := l.Launch(context.Background(), r)
	if err != nil {
		t.Fatal(err)
	}
	if st, err := l.Get(context.Background(), launched.ID); err != nil || st.Tier != "normal" || st.PlanTier != "small" {
		t.Errorf("state = %+v, %v", st, err)
	}
	job, _, _ = runner.Build(run(), opts())
	if _, ok := job.Annotations["orthanc.dev/tier"]; ok {
		t.Error("a run with no tier has a tier annotation")
	}
}

func TestBuildAnnotatesTheModel(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	if got := job.Annotations["orthanc.dev/model"]; got != "claude-sonnet-5-5" {
		t.Errorf("model annotation = %q", got)
	}
}

func TestStateReadsModelStartAndFinishTimes(t *testing.T) {
	started := time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)
	for name, tc := range map[string]struct {
		cond     batchv1.JobConditionType
		complete *time.Time
		failedAt time.Time
		want     time.Time
	}{
		"complete": {batchv1.JobComplete, ptrTime(started.Add(7 * time.Minute)), time.Time{}, started.Add(7 * time.Minute)},
		"failed":   {batchv1.JobFailed, nil, started.Add(45 * time.Minute), started.Add(45 * time.Minute)},
	} {
		t.Run(name, func(t *testing.T) {
			l, kube, _ := newLauncher(t)
			r, _ := l.Launch(context.Background(), run())
			jobs, _ := kube.BatchV1().Jobs("orthanc").List(context.Background(), metav1.ListOptions{})
			job := jobs.Items[0]
			job.Status.StartTime = &metav1.Time{Time: started}
			if tc.complete != nil {
				job.Status.CompletionTime = &metav1.Time{Time: *tc.complete}
			}
			job.Status.Conditions = []batchv1.JobCondition{{Type: tc.cond, Status: corev1.ConditionTrue, LastTransitionTime: metav1.Time{Time: tc.failedAt}}}
			if _, err := kube.BatchV1().Jobs("orthanc").UpdateStatus(context.Background(), &job, metav1.UpdateOptions{}); err != nil {
				t.Fatal(err)
			}
			all, err := l.All(context.Background())
			if err != nil || len(all) != 1 {
				t.Fatalf("All = %+v, %v", all, err)
			}
			st := all[0]
			if st.ID != r.ID || st.Model != "claude-sonnet-5-5" || st.Effort != "medium" || !st.Started.Equal(started) || !st.Finished.Equal(tc.want) {
				t.Errorf("state = %+v, want started %v finished %v", st, started, tc.want)
			}
		})
	}
}

func TestAllSkipsJobsThatAreBeingDeleted(t *testing.T) {
	l, kube, _ := newLauncher(t)
	if _, err := l.Launch(context.Background(), run()); err != nil {
		t.Fatal(err)
	}
	jobs, _ := kube.BatchV1().Jobs("orthanc").List(context.Background(), metav1.ListOptions{})
	job := jobs.Items[0]
	job.DeletionTimestamp = &metav1.Time{Time: time.Now()}
	if _, err := kube.BatchV1().Jobs("orthanc").Update(context.Background(), &job, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
	all, err := l.All(context.Background())
	if err != nil || len(all) != 0 {
		t.Errorf("All = %+v, %v; want none", all, err)
	}
}

func ptrTime(t time.Time) *time.Time { return &t }

func TestBuildGivesSetupTheClaudeHome(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	setup, claude := container(t, job, "setup"), container(t, job, "claude")
	if got := mounts(setup)["home"]; got != "/home/agent" || mounts(claude)["home"] != got {
		t.Errorf("setup mounts home at %q, claude at %q; want both /home/agent", got, mounts(claude)["home"])
	}
	home := ""
	for _, e := range setup.Env {
		if e.Name == "HOME" {
			home = e.Value
		}
	}
	if home != "/home/agent" {
		t.Errorf("setup HOME = %q", home)
	}
	if mounts(setup)["tmp-setup"] != "/tmp" {
		t.Error("setup lacks its own /tmp")
	}
}

func TestBuildUsesTheRepoImageOnlyForSetupAndClaude(t *testing.T) {
	r := run()
	r.ClaudeImage = "ghcr.io/o/r-agent@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	r.ConfigSHA = "deadbeef"
	job, secret, _ := runner.Build(r, opts())

	for name, want := range map[string]string{"prepare": opts().Image, "setup": r.ClaudeImage, "claude": r.ClaudeImage, "finish": opts().Image} {
		if got := container(t, job, name).Image; got != want {
			t.Errorf("%s image = %q, want %q", name, got, want)
		}
	}
	var tokenVolume string
	for _, v := range job.Spec.Template.Spec.Volumes {
		if v.Secret != nil && v.Secret.SecretName == secret.Name {
			tokenVolume = v.Name
		}
	}
	for _, name := range []string{"prepare", "setup", "claude", "finish"} {
		_, has := mounts(container(t, job, name))[tokenVolume]
		if has != (name == "prepare" || name == "finish") {
			t.Errorf("%s mounts the push token = %v", name, has)
		}
	}
	if got := job.Annotations["orthanc.dev/config-sha"]; got != "deadbeef" {
		t.Errorf("config-sha annotation = %q", got)
	}
}

func TestBuildWithoutRepoSettings(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	if got := container(t, job, "claude").Image; got != opts().Image {
		t.Errorf("claude image = %q, want the agent image", got)
	}
	if _, ok := job.Annotations["orthanc.dev/config-sha"]; ok {
		t.Error("a config-sha annotation without a config SHA")
	}
}

func TestStateReportsTheJobsOwnDeadline(t *testing.T) {
	l, _, _ := newLauncher(t)
	r := run()
	r.Deadline = 20 * time.Minute
	r, _ = l.Launch(context.Background(), r)
	st, err := l.Get(context.Background(), r.ID)
	if err != nil || st.Deadline != 20*time.Minute {
		t.Errorf("deadline = %v, %v; want 20m", st.Deadline, err)
	}
}

func failInitSteps(t *testing.T, kube *fake.Clientset, statuses ...corev1.ContainerStatus) {
	t.Helper()
	ctx := context.Background()
	pods, _ := kube.CoreV1().Pods("orthanc").List(ctx, metav1.ListOptions{})
	pod := pods.Items[0]
	pod.Status.InitContainerStatuses = statuses
	if _, err := kube.CoreV1().Pods("orthanc").Update(ctx, &pod, metav1.UpdateOptions{}); err != nil {
		t.Fatal(err)
	}
}

func exited(name string, code int32, reason string) corev1.ContainerStatus {
	return corev1.ContainerStatus{Name: name, State: corev1.ContainerState{Terminated: &corev1.ContainerStateTerminated{ExitCode: code, Reason: reason}}}
}

func TestGetNamesTheFailedInitStep(t *testing.T) {
	l, kube, _ := newLauncher(t)
	r, _ := l.Launch(context.Background(), run())
	setJobCondition(t, kube, batchv1.JobFailed, "BackoffLimitExceeded")
	failInitSteps(t, kube, exited("prepare", 0, "Completed"), exited("claude", 1, "Error"))
	l.Logs = fakeLogs{errs: map[string]error{"finish": stderrors.New("is waiting to start")}}

	st, err := l.Get(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if st.Phase != runner.Failed || !strings.Contains(st.Reason, "BackoffLimitExceeded") ||
		!strings.Contains(st.Reason, `step "claude" exited 1`) || strings.Contains(st.Reason, "finish logs") {
		t.Errorf("state = %+v", st)
	}
}

func TestGetNamesAFailedPrepareStep(t *testing.T) {
	l, kube, _ := newLauncher(t)
	r, _ := l.Launch(context.Background(), run())
	setJobCondition(t, kube, batchv1.JobFailed, "BackoffLimitExceeded")
	failInitSteps(t, kube, exited("prepare", 128, "OOMKilled"))
	l.Logs = fakeLogs{errs: map[string]error{"finish": stderrors.New("is waiting to start")}}

	st, err := l.Get(context.Background(), r.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(st.Reason, `step "prepare" exited 128`) || !strings.Contains(st.Reason, "OOMKilled") || strings.Contains(st.Reason, "finish logs") {
		t.Errorf("reason = %q", st.Reason)
	}
}

// Anything in the step can write its termination message, so it is only
// repeated when the container never started and the runtime wrote it.
func TestGetRepeatsATerminationMessageOnlyWhenTheStepNeverStarted(t *testing.T) {
	for reason, want := range map[string]bool{"StartError": true, "ContainerCannotRun": true, "Error": false, "OOMKilled": false} {
		t.Run(reason, func(t *testing.T) {
			l, kube, _ := newLauncher(t)
			r, _ := l.Launch(context.Background(), run())
			setJobCondition(t, kube, batchv1.JobFailed, "BackoffLimitExceeded")
			c := exited("claude", 128, reason)
			c.State.Terminated.Message = "DeadlineExceeded, says the step"
			failInitSteps(t, kube, c)

			st, err := l.Get(context.Background(), r.ID)
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Contains(st.Reason, "says the step"); got != want || !strings.Contains(st.Reason, reason) {
				t.Errorf("reason = %q; message repeated = %v, want %v", st.Reason, got, want)
			}
		})
	}
}

func TestBuildClonesAndPushesToThePushRepository(t *testing.T) {
	r := run()
	r.PushRepo = "petebeegle-lab/lab"
	job, secret, cm := runner.Build(r, opts())

	for _, name := range []string{"prepare", "setup", "claude", "finish"} {
		remote := ""
		for _, e := range container(t, job, name).Env {
			if e.Name == agentrun.EnvRemote {
				remote = e.Value
			}
		}
		if remote != "https://github.com/petebeegle-lab/lab.git" {
			t.Errorf("%s has remote %q, want the push repository", name, remote)
		}
	}
	// The run is still about the card.
	if job.Name != "orthanc-7-abc123" || job.Annotations["orthanc.dev/branch"] != "orthanc/7-add-thing" {
		t.Errorf("job %q, annotations %v", job.Name, job.Annotations)
	}
	for _, l := range []map[string]string{job.Labels, job.Spec.Template.Labels, secret.Labels, cm.Labels} {
		if l["orthanc.dev/owner"] != "petebeegle-lab" || l["orthanc.dev/repo"] != "orthanc" || l["orthanc.dev/issue"] != "7" {
			t.Errorf("labels = %v, want the card's repository and issue", l)
		}
	}
}

func TestLaunchMintsATokenForThePushRepositoryOnly(t *testing.T) {
	for name, tc := range map[string]struct{ push, want string }{
		"no push repository": {"", "petebeegle-lab/orthanc"},
		"a push repository":  {"petebeegle-lab/lab", "petebeegle-lab/lab"},
	} {
		t.Run(name, func(t *testing.T) {
			l, _, tokens := newLauncher(t)
			r := run()
			r.PushRepo = tc.push
			if _, err := l.Launch(context.Background(), r); err != nil {
				t.Fatal(err)
			}
			if len(tokens.repos) != 1 || tokens.repos[0] != tc.want {
				t.Errorf("minted tokens for %v, want only %s", tokens.repos, tc.want)
			}
		})
	}
}

func TestAJobExpiresAfterADayUnlessTheRunOptsOut(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	if ttl := job.Spec.TTLSecondsAfterFinished; ttl == nil || *ttl != 86400 {
		t.Errorf("TTL = %v, want 24 hours", ttl)
	}
	r := run()
	r.NoExpiry = true
	job, _, _ = runner.Build(r, opts())
	if ttl := job.Spec.TTLSecondsAfterFinished; ttl != nil {
		t.Errorf("TTL = %d with NoExpiry, want none", *ttl)
	}
}

func transcriptRun() runner.Run {
	r := run()
	r.Transcripts = []runner.Transcript{
		{Name: "orthanc-7-aaa111-transcript", Run: "aaa111"},
		{Name: "orthanc-7-bbb222-transcript", Run: "bbb222"},
	}
	return r
}

// transcriptSources returns the sources of the volume mounted at /transcripts
// in the claude step.
func transcriptSources(t *testing.T, job *batchv1.Job) []corev1.VolumeProjection {
	t.Helper()
	for _, m := range container(t, job, "claude").VolumeMounts {
		if m.MountPath != "/transcripts" {
			continue
		}
		if !m.ReadOnly {
			t.Error("claude can write to the transcripts")
		}
		v := volume(job.Spec.Template.Spec.Volumes, m.Name)
		if v == nil || v.Projected == nil {
			t.Fatalf("volume %s = %+v, want a projected one", m.Name, v)
		}
		return v.Projected.Sources
	}
	t.Fatal("claude has nothing at /transcripts")
	return nil
}

func TestBuildMountsEachTranscriptAtItsPathForClaudeOnly(t *testing.T) {
	r := transcriptRun()
	job, _, _ := runner.Build(r, opts())

	files := map[string]string{} // path in the pod, to the ConfigMap it is from
	for _, s := range transcriptSources(t, job) {
		if s.ConfigMap == nil || len(s.ConfigMap.Items) != 1 || s.ConfigMap.Items[0].Key != "transcript.jsonl.gz" {
			t.Fatalf("source = %+v, want the log of one transcript", s)
		}
		files["/transcripts/"+s.ConfigMap.Items[0].Path] = s.ConfigMap.Name
	}
	want := map[string]string{
		"/transcripts/aaa111.jsonl.gz": "orthanc-7-aaa111-transcript",
		"/transcripts/bbb222.jsonl.gz": "orthanc-7-bbb222-transcript",
	}
	if !maps.Equal(files, want) {
		t.Errorf("files = %v, want %v", files, want)
	}
	for _, tr := range r.Transcripts {
		if files[tr.Path()] != tr.Name {
			t.Errorf("Path() = %q, where %s isn't mounted", tr.Path(), tr.Name)
		}
	}
	for _, name := range []string{"prepare", "setup", "finish"} {
		for _, m := range container(t, job, name).VolumeMounts {
			if v := volume(job.Spec.Template.Spec.Volumes, m.Name); v != nil && v.Projected != nil {
				t.Errorf("%s mounts the transcripts", name)
			}
		}
	}
}

// A transcript whose log couldn't be read has no such key, and one can be
// deleted between listing and starting. Kubernetes starts a pod without the
// file only when the source is optional.
func TestBuildLetsThePodStartWithoutATranscriptsLog(t *testing.T) {
	job, _, _ := runner.Build(transcriptRun(), opts())
	for _, s := range transcriptSources(t, job) {
		if s.ConfigMap.Optional == nil || !*s.ConfigMap.Optional {
			t.Errorf("%s is not optional", s.ConfigMap.Name)
		}
	}
}

func TestBuildWithoutTranscriptsHasNoVolumeForThem(t *testing.T) {
	job, _, _ := runner.Build(run(), opts())
	for _, v := range job.Spec.Template.Spec.Volumes {
		if v.Projected != nil {
			t.Errorf("volume %s exists with no transcripts", v.Name)
		}
	}
	for _, m := range container(t, job, "claude").VolumeMounts {
		if m.MountPath == "/transcripts" {
			t.Error("claude has a transcripts mount")
		}
	}
}

func TestAllAndGetReportThePushRepository(t *testing.T) {
	for _, pushRepo := range []string{"", "petebeegle-lab/context"} {
		l, _, _ := newLauncher(t)
		r := run()
		r.PushRepo = pushRepo
		if _, err := l.Launch(context.Background(), r); err != nil {
			t.Fatal(err)
		}
		all, err := l.All(context.Background())
		if err != nil || len(all) != 1 || all[0].PushRepo != pushRepo {
			t.Errorf("All = %+v, %v; want PushRepo %q", all, err, pushRepo)
		}
		if st, err := l.Get(context.Background(), r.ID); err != nil || st.PushRepo != pushRepo {
			t.Errorf("Get = %+v, %v; want PushRepo %q", st, err, pushRepo)
		}
	}
}

func TestBuildTellsOnlyClaudeAndFinishToSaveUnfinishedWork(t *testing.T) {
	r := run()
	job, _, _ := runner.Build(r, opts())
	for _, name := range []string{"prepare", "setup", "claude", "finish"} {
		if envNames(container(t, job, name))["ORTHANC_SAVE_UNFINISHED"] {
			t.Errorf("%s is told to save the work of a run that doesn't", name)
		}
	}
	r.SaveUnfinished = true
	job, _, _ = runner.Build(r, opts())
	for name, want := range map[string]string{"prepare": "", "setup": "", "claude": "true", "finish": "true"} {
		got := ""
		for _, e := range container(t, job, name).Env {
			if e.Name == "ORTHANC_SAVE_UNFINISHED" {
				got = e.Value
			}
		}
		if got != want {
			t.Errorf("%s has ORTHANC_SAVE_UNFINISHED = %q, want %q", name, got, want)
		}
	}
	// It commits, so it matters more than ever that it can't push.
	for _, m := range container(t, job, "claude").VolumeMounts {
		if m.MountPath == agentrun.TokenDir {
			t.Error("claude can read the push token")
		}
	}
}
