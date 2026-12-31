// Package runner runs agents as Kubernetes Jobs: it builds the Job and the
// Secret and ConfigMap that belong to it, launches them, reads a finished
// run's outcome from its logs, and cancels runs. See docs/decisions.md, "Each
// run is a Job, and the agent only changes code".
package runner

import (
	"cmp"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	batchv1 "k8s.io/api/batch/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

	"github.com/petebeegle-lab/orthanc/internal/agentrun"
	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// DefaultDeadline is how long a run may take unless its lane says otherwise.
const DefaultDeadline = 45 * time.Minute

// MaxDeadline caps any run below the one-hour life of its push token.
const MaxDeadline = 50 * time.Minute

// FinishMargin is how long before the Job's deadline the claude step stops
// Claude, so that finish has time to push what is committed. A run with a very
// short limit gives finish half of it instead.
const FinishMargin = 3 * time.Minute

// KeepHandled is how long after a run ended Kubernetes keeps its handled Job, so
// that a log collector can read what finish printed. See docs/decisions.md, "Each
// run is a Job, and the agent only changes code".
const KeepHandled = 5 * time.Minute

// StopAfter is how long after its launch a run with the given time limit has
// Claude stopped.
func StopAfter(limit time.Duration) time.Duration {
	return limit - min(FinishMargin, limit/2)
}

// Labels on every object of a run.
const (
	LabelManagedBy     = "app.kubernetes.io/managed-by"
	LabelRun           = "orthanc.dev/run"
	LabelOwner         = "orthanc.dev/owner"
	LabelRepo          = "orthanc.dev/repo"
	LabelIssue         = "orthanc.dev/issue"
	LabelLane          = "orthanc.dev/lane"
	managedBy          = "orthanc"
	annotationLane     = "orthanc.dev/lane-name"
	annotationBranch   = "orthanc.dev/branch"
	annotationPush     = "orthanc.dev/push-repo"
	annotationModel    = "orthanc.dev/model"
	annotationEffort   = "orthanc.dev/effort"
	annotationTier     = "orthanc.dev/tier"
	annotationPlanTier = "orthanc.dev/plan-tier"
	annotationConfig   = "orthanc.dev/config-sha"
	annotationLabSHA   = "orthanc.dev/context-sha"
	// AnnotationRetryAt is set on a finished Job whose run hit the Claude usage
	// limit: an RFC 3339 time before which nothing launches.
	AnnotationRetryAt = "orthanc.dev/retry-at"
	// AnnotationHandled is set on a finished Job whose result is handled. Its run
	// is over for orthanc, and the Job stays only for its logs.
	AnnotationHandled = "orthanc.dev/handled"
)

// Options are the settings shared by every run, from the Helm values.
type Options struct {
	Namespace         string
	Image             string
	ClaudeTokenSecret string // Secret holding the Claude OAuth token
	ClaudeTokenKey    string // its key; default "token"
	Resources         corev1.ResourceRequirements
	Affinity          *corev1.Affinity // which nodes the pod may use; nil leaves it to the scheduler
	Deadline          time.Duration    // default DefaultDeadline
	GitName, GitEmail string           // the App's bot identity
	RemoteBase        string           // default https://github.com
}

// Run is one agent run on one issue.
type Run struct {
	ID     string // short and DNS-safe; Launch assigns one when empty
	Repo   string // owner/name
	Issue  int
	Lane   lane.Lane
	Model  string
	Effort string // Claude Code effort level; empty leaves the default
	// Tier is the build tier it runs at, and PlanTier the one its plan chose, which
	// is lower on a retry. Both are empty for a run that isn't a build.
	Tier, PlanTier tier.Tier
	// PushRepo is the repository (owner/name) the run clones and pushes to, when
	// that isn't the card's; empty means Repo. Base and Branch are branches of
	// it. The labels and Job name stay the card's, and an annotation records
	// PushRepo, so the run can be handled without the setting it came from.
	PushRepo string
	Base     string // the branch new work starts from
	Branch   string // the only branch this run may push
	Push     bool   // whether the lane's commits are pushed
	// WriteDir is the one directory this run may change, such as "notes".
	// Markdown files at the root are allowed too, and files that steer later runs
	// never are. Empty means finish doesn't check paths.
	WriteDir string
	// SaveUnfinished keeps the work of a run stopped at its time limit or at the
	// usage limit: claude commits what is left, and finish pushes at both.
	SaveUnfinished bool
	// Deadline is the run's time limit; zero means the Options' deadline.
	// Anything above MaxDeadline is clamped to it.
	Deadline time.Duration
	// NoExpiry keeps the finished Job until something deletes it, instead of for
	// 24 hours. The caller must end it (Cancel and Retire do), because nothing
	// else will.
	NoExpiry bool
	// Launched is when the run was launched; Launch sets it. The claude step's
	// stop time counts from it, and without it Claude isn't stopped early.
	Launched time.Time
	Prompt   string
	// ClaudeImage replaces Options.Image for the setup and claude steps only;
	// empty means no replacement. prepare and finish always use Options.Image, so a repo's
	// image never sees the push token.
	ClaudeImage string
	// ConfigSHA is the commit the repo's settings were read at, recorded on the
	// Job.
	ConfigSHA string
	// Context holds extra files for /context, beside prompt.md: the issue
	// with its comments and the plan, and for a Building run whose branch has an
	// open pull request, that PR's discussion and diff.
	Context map[string]string
	// LabSHA is the commit of the lab context repo the Lab files were read at,
	// recorded on the Job.
	LabSHA string
	// Lab holds the lab's shared files, read-only, for the claude step only.
	Lab []LabFile
	// Transcripts are saved transcripts to mount, read-only, for the claude step
	// only. Each is at its Path.
	Transcripts []Transcript
}

// pushRepo is the one repository the run clones and its push token covers.
func (r Run) pushRepo() string { return cmp.Or(r.PushRepo, r.Repo) }

// LabFile is one file of the lab's shared context. A Path under "lab/" goes
// to /context/lab; one under "skills/" (Skill set) goes to the agent's
// ~/.claude/skills, without the prefix.
type LabFile struct {
	Path  string
	Data  []byte
	Exec  bool
	Skill bool
}

// claudeDir is Claude Code's config directory in the agent's home.
const claudeDir = "/home/agent/.claude"

const (
	volWorkspace   = "workspace"
	volContext     = "context"
	volToken       = "push-token"
	volSkills      = "skills"
	volClaude      = "claude-config"
	volHome        = "home"
	volTranscripts = "transcripts"
	tokenKey       = "token"
)

// Build returns the Job for r and the Secret and ConfigMap it mounts. The
// Secret's token is empty; Launch fills it.
func Build(r Run, o Options) (*batchv1.Job, *corev1.Secret, *corev1.ConfigMap) {
	deadline := r.Deadline
	if deadline == 0 {
		deadline = o.Deadline
	}
	if deadline == 0 {
		deadline = DefaultDeadline
	}
	deadline = min(deadline, MaxDeadline)
	if o.RemoteBase == "" {
		o.RemoteBase = "https://github.com"
	}
	if o.ClaudeTokenKey == "" {
		o.ClaudeTokenKey = tokenKey
	}
	owner, repo, _ := strings.Cut(r.Repo, "/")
	name := JobName(r.Issue, r.ID)
	labels := map[string]string{
		LabelManagedBy: managedBy,
		LabelRun:       r.ID,
		LabelOwner:     owner,
		LabelRepo:      repo,
		LabelIssue:     strconv.Itoa(r.Issue),
		LabelLane:      laneLabel(r.Lane),
	}
	meta := func(n string) metav1.ObjectMeta {
		ann := map[string]string{annotationLane: string(r.Lane), annotationBranch: r.Branch, annotationModel: r.Model}
		if r.PushRepo != "" {
			ann[annotationPush] = r.PushRepo
		}
		if r.Effort != "" {
			ann[annotationEffort] = r.Effort
		}
		if r.Tier != "" {
			ann[annotationTier], ann[annotationPlanTier] = string(r.Tier), string(r.PlanTier)
		}
		if r.ConfigSHA != "" {
			ann[annotationConfig] = r.ConfigSHA
		}
		if r.LabSHA != "" {
			ann[annotationLabSHA] = r.LabSHA
		}
		return metav1.ObjectMeta{Name: n, Namespace: o.Namespace, Labels: labels, Annotations: ann}
	}

	secret := &corev1.Secret{ObjectMeta: meta(name + "-push"), Type: corev1.SecretTypeOpaque, Data: map[string][]byte{tokenKey: nil}}
	cm := &corev1.ConfigMap{ObjectMeta: meta(name + "-context"), Data: map[string]string{}}
	for k, v := range r.Context {
		cm.Data[k] = v
	}
	cm.Data["prompt.md"] = r.Prompt
	ctxItems, skillItems := addLab(cm, r.Lab)

	common := []corev1.EnvVar{
		{Name: agentrun.EnvRemote, Value: fmt.Sprintf("%s/%s.git", strings.TrimRight(o.RemoteBase, "/"), r.pushRepo())},
		{Name: agentrun.EnvBase, Value: r.Base},
		{Name: agentrun.EnvBranch, Value: r.Branch},
		{Name: agentrun.EnvPush, Value: strconv.FormatBool(r.Push)},
		{Name: agentrun.EnvGitName, Value: o.GitName},
		{Name: agentrun.EnvGitEmail, Value: o.GitEmail},
	}
	claudeToken := corev1.EnvVar{Name: agentrun.EnvClaudeToken, ValueFrom: &corev1.EnvVarSource{
		SecretKeyRef: &corev1.SecretKeySelector{LocalObjectReference: corev1.LocalObjectReference{Name: o.ClaudeTokenSecret}, Key: o.ClaudeTokenKey},
	}}
	workspace := corev1.VolumeMount{Name: volWorkspace, MountPath: agentrun.Workspace}
	token := corev1.VolumeMount{Name: volToken, MountPath: agentrun.TokenDir, ReadOnly: true}
	small := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("100m"), corev1.ResourceMemory: resource.MustParse("128Mi")},
		Limits:   corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1"), corev1.ResourceMemory: resource.MustParse("512Mi")},
	}
	step := func(name, image string, env []corev1.EnvVar, res corev1.ResourceRequirements, mounts ...corev1.VolumeMount) corev1.Container {
		tmp := "tmp-" + name // each step has its own /tmp
		return corev1.Container{
			Name:            name,
			Image:           image,
			Args:            []string{name},
			Env:             env,
			Resources:       res,
			VolumeMounts:    append(mounts, corev1.VolumeMount{Name: tmp, MountPath: "/tmp"}),
			SecurityContext: containerSecurity(),
		}
	}

	claudeImage := cmp.Or(r.ClaudeImage, o.Image)
	prepare := step("prepare", o.Image, common, small, workspace, token)
	// setup downloads dependencies into the home that claude then uses. It runs
	// in claude's image, so a repo's image can bring its own setup script, and
	// like claude it never holds the push token.
	setupMounts := []corev1.VolumeMount{workspace, {Name: volHome, MountPath: "/home/agent"}}
	if len(skillItems) > 0 {
		// claude mounts its own volume over ~/.claude, so setup needs it too, or
		// what a setup script writes there would be hidden from claude.
		setupMounts = append(setupMounts, corev1.VolumeMount{Name: volClaude, MountPath: claudeDir})
	}
	setup := step("setup", claudeImage, append(append([]corev1.EnvVar{}, common...), corev1.EnvVar{Name: "HOME", Value: "/home/agent"}),
		o.Resources, setupMounts...)
	claudeEnv := append(append([]corev1.EnvVar{}, common...),
		corev1.EnvVar{Name: agentrun.EnvModel, Value: r.Model},
		corev1.EnvVar{Name: agentrun.EnvEffort, Value: r.Effort},
		corev1.EnvVar{Name: "HOME", Value: "/home/agent"},
		corev1.EnvVar{Name: "DISABLE_AUTOUPDATER", Value: "1"},
		// Only the API is on the egress allowlist: no telemetry or error reports.
		corev1.EnvVar{Name: "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC", Value: "1"},
		claudeToken)
	save := corev1.EnvVar{Name: agentrun.EnvSaveUnfinished, Value: "true"}
	if r.SaveUnfinished {
		claudeEnv = append(claudeEnv, save)
	}
	if !r.Launched.IsZero() {
		// A time, not a duration: the steps before claude, and the wait for a
		// node, use up the Job's deadline too.
		stop := r.Launched.Add(StopAfter(deadline))
		claudeEnv = append(claudeEnv, corev1.EnvVar{Name: agentrun.EnvStopAt, Value: stop.UTC().Format(time.RFC3339)})
	}
	claudeMounts := []corev1.VolumeMount{workspace,
		{Name: volContext, MountPath: agentrun.ContextDir, ReadOnly: true},
		{Name: volHome, MountPath: "/home/agent"}}
	if len(skillItems) > 0 {
		// ~/.claude stays writable for Claude Code; only skills/ is read-only.
		// Parents are mounted before their children.
		claudeMounts = append(claudeMounts,
			corev1.VolumeMount{Name: volClaude, MountPath: claudeDir},
			corev1.VolumeMount{Name: volSkills, MountPath: claudeDir + "/skills", ReadOnly: true})
	}
	if len(r.Transcripts) > 0 {
		claudeMounts = append(claudeMounts, corev1.VolumeMount{Name: volTranscripts, MountPath: agentrun.TranscriptsDir, ReadOnly: true})
	}
	claude := step("claude", claudeImage, claudeEnv, o.Resources, claudeMounts...)
	finishEnv := append(append([]corev1.EnvVar{}, common...), claudeToken)
	if r.WriteDir != "" {
		finishEnv = append(finishEnv, corev1.EnvVar{Name: agentrun.EnvWriteDir, Value: r.WriteDir})
	}
	if r.SaveUnfinished {
		finishEnv = append(finishEnv, save)
	}
	finish := step("finish", o.Image, finishEnv, small, workspace, token)

	volumes := []corev1.Volume{
		{Name: volWorkspace, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		{Name: volHome, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}},
		{Name: volContext, VolumeSource: corev1.VolumeSource{ConfigMap: contextSource(cm.Name, ctxItems)}},
		{Name: volToken, VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: secret.Name, DefaultMode: ptr(int32(0o440))}}},
	}
	if len(skillItems) > 0 {
		volumes = append(volumes,
			corev1.Volume{Name: volSkills, VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: cm.Name}, DefaultMode: ptr(int32(0o444)), Items: skillItems}}},
			corev1.Volume{Name: volClaude, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
	}
	if len(r.Transcripts) > 0 {
		volumes = append(volumes, corev1.Volume{Name: volTranscripts, VolumeSource: corev1.VolumeSource{Projected: transcriptSource(r.Transcripts)}})
	}
	for _, s := range []string{"prepare", "setup", "claude", "finish"} {
		volumes = append(volumes, corev1.Volume{Name: "tmp-" + s, VolumeSource: corev1.VolumeSource{EmptyDir: &corev1.EmptyDirVolumeSource{}}})
	}

	job := &batchv1.Job{
		ObjectMeta: meta(name),
		Spec: batchv1.JobSpec{
			BackoffLimit:            ptr(int32(0)),
			ActiveDeadlineSeconds:   ptr(int64(deadline.Seconds())),
			TTLSecondsAfterFinished: ptr(int32((24 * time.Hour).Seconds())),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{Labels: labels},
				Spec: corev1.PodSpec{
					RestartPolicy:                corev1.RestartPolicyNever,
					AutomountServiceAccountToken: ptr(false),
					EnableServiceLinks:           ptr(false),
					Affinity:                     o.Affinity.DeepCopy(),
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot:   ptr(true),
						RunAsUser:      ptr(int64(1000)),
						RunAsGroup:     ptr(int64(1000)),
						FSGroup:        ptr(int64(1000)),
						SeccompProfile: &corev1.SeccompProfile{Type: corev1.SeccompProfileTypeRuntimeDefault},
					},
					InitContainers: []corev1.Container{prepare, setup, claude},
					Containers:     []corev1.Container{finish},
					Volumes:        volumes,
				},
			},
		},
	}
	if r.NoExpiry {
		job.Spec.TTLSecondsAfterFinished = nil
	}
	return job, secret, cm
}

func containerSecurity() *corev1.SecurityContext {
	return &corev1.SecurityContext{
		AllowPrivilegeEscalation: ptr(false),
		ReadOnlyRootFilesystem:   ptr(true),
		Capabilities:             &corev1.Capabilities{Drop: []corev1.Capability{"ALL"}},
	}
}

// JobName is "orthanc-<issue>-<run>", well under the 63-character limit.
func JobName(issue int, id string) string { return fmt.Sprintf("orthanc-%d-%s", issue, id) }

func laneLabel(l lane.Lane) string { return strings.ReplaceAll(strings.ToLower(string(l)), " ", "-") }

func ptr[T any](v T) *T { return &v }

// addLab stores the lab files in cm under generated keys, since ConfigMap keys
// cannot hold a "/", and returns the volume items that place them: one set for
// /context (prompt.md, the other context files and lab/...) and one for the
// skills directory. With no lab files both are nil and the context volume is
// the plain ConfigMap it always was. Files that are not UTF-8 go in BinaryData.
func addLab(cm *corev1.ConfigMap, files []LabFile) (ctxItems, skillItems []corev1.KeyToPath) {
	if len(files) == 0 {
		return nil, nil
	}
	files = slices.SortedFunc(slices.Values(files), func(a, b LabFile) int { return cmp.Compare(a.Path, b.Path) })
	for _, k := range slices.Sorted(maps.Keys(cm.Data)) {
		ctxItems = append(ctxItems, corev1.KeyToPath{Key: k, Path: k})
	}
	for i, f := range files {
		key := fmt.Sprintf("lab-%03d", i)
		if utf8.Valid(f.Data) {
			cm.Data[key] = string(f.Data)
		} else {
			if cm.BinaryData == nil {
				cm.BinaryData = map[string][]byte{}
			}
			cm.BinaryData[key] = f.Data
		}
		item := corev1.KeyToPath{Key: key, Path: f.Path, Mode: ptr(int32(0o444))}
		if f.Exec {
			item.Mode = ptr(int32(0o555))
		}
		if f.Skill {
			item.Path = strings.TrimPrefix(f.Path, "skills/")
			skillItems = append(skillItems, item)
		} else {
			ctxItems = append(ctxItems, item)
		}
	}
	return ctxItems, skillItems
}

// contextSource is the /context volume. Its items, when there are any, name
// every file, so lab/ is a subdirectory of the one volume and not a mount
// inside a read-only mount. The files are not the agent's to change.
func contextSource(name string, items []corev1.KeyToPath) *corev1.ConfigMapVolumeSource {
	src := &corev1.ConfigMapVolumeSource{LocalObjectReference: corev1.LocalObjectReference{Name: name}}
	if len(items) > 0 {
		src.Items = items
		src.DefaultMode = ptr(int32(0o444))
	}
	return src
}

// transcriptSource is the /transcripts volume: one file for each transcript.
// Each source is optional, because a transcript whose log couldn't be read has
// no such key, and without that the pod would never start.
func transcriptSource(trs []Transcript) *corev1.ProjectedVolumeSource {
	src := &corev1.ProjectedVolumeSource{DefaultMode: ptr(int32(0o444))}
	for _, tr := range trs {
		src.Sources = append(src.Sources, corev1.VolumeProjection{ConfigMap: &corev1.ConfigMapProjection{
			LocalObjectReference: corev1.LocalObjectReference{Name: tr.Name},
			Items:                []corev1.KeyToPath{{Key: transcriptKey, Path: tr.file()}},
			Optional:             ptr(true),
		}})
	}
	return src
}
