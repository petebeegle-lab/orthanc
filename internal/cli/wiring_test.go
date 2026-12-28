package cli

import (
	"log/slog"
	"reflect"
	"testing"
	"time"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"k8s.io/client-go/kubernetes/fake"
	metadatafake "k8s.io/client-go/metadata/fake"

	"github.com/petebeegle-lab/orthanc/internal/config"
	"github.com/petebeegle-lab/orthanc/internal/controller"
	"github.com/petebeegle-lab/orthanc/internal/gh"
	"github.com/petebeegle-lab/orthanc/internal/labcontext"
	"github.com/petebeegle-lab/orthanc/internal/metrics"
	"github.com/petebeegle-lab/orthanc/internal/runner"
	"github.com/petebeegle-lab/orthanc/internal/tier"
)

// notWired names the settings that don't reach the controller on purpose, and
// why. Any other setting has to reach it.
var notWired = map[string]string{
	"AppID":          "runCmd signs in with it before the controller is built; without it, startup fails",
	"PrivateKeyPath": "runCmd signs in with the key it names before the controller is built; without it, startup fails",
}

// wiredConfig sets every setting, so that each part of the controller is built.
func wiredConfig() config.Config {
	return config.Config{
		AppID:             1,
		PrivateKeyPath:    "/key.pem",
		PollInterval:      time.Minute,
		MaxConcurrentRuns: 3,
		UsageLimitBackoff: time.Hour,
		Allowlist:         []string{"alice"},
		Boards:            []config.Board{{Owner: "acme", Project: 1, Repos: []string{"widgets"}}},
		Agent: config.Agent{
			Namespace:         "agents",
			Image:             "agent:1",
			ClaudeTokenSecret: "claude",
			ClaudeTokenKey:    "token",
			Resources: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{corev1.ResourceCPU: resource.MustParse("1500m")},
			},
			Affinity: &corev1.Affinity{},
		},
		LogsURL:    "https://logs.example/{job}",
		LiveURL:    "https://live.example/{job}",
		LabContext: "acme/lab",
		Retro:      config.Retro{Enabled: true},
		Tiers:      tier.Defaults(),
	}
}

// controllerBuilder returns newController with everything but the config fixed,
// so two controllers differ only where their configs do.
func controllerBuilder() func(config.Config) *controller.Controller {
	accounts := ownerClients{"acme": {
		client: gh.NewTokenClient("t", "http://github.invalid"),
		bot:    gh.Identity{Login: "orthanc[bot]", Email: "orthanc@example.invalid"},
	}}
	kube := fake.NewClientset()
	meta := metadatafake.NewSimpleMetadataClient(metadatafake.NewTestScheme())
	recorder := metrics.NewRecorder()
	log := slog.New(slog.DiscardHandler)
	return func(cfg config.Config) *controller.Controller {
		return newController(cfg, accounts, kube, meta, recorder, log)
	}
}

// setting is one field of config.Config, or of a struct of the config package
// inside it.
type setting struct {
	name  string // such as Agent.Image
	index []int  // for reflect.Value.FieldByIndex
}

func settings(t reflect.Type, prefix string, index []int) []setting {
	var out []setting
	for i := range t.NumField() {
		f := t.Field(i)
		at := append(append([]int{}, index...), i)
		if f.Type.Kind() == reflect.Struct && f.Type.PkgPath() == t.PkgPath() {
			out = append(out, settings(f.Type, prefix+f.Name+".", at)...)
			continue
		}
		out = append(out, setting{prefix + f.Name, at})
	}
	return out
}

// change gives v another value, and reports whether it could. It never writes
// through a map, slice or pointer, which another config may share.
func change(v reflect.Value) bool {
	if !v.CanSet() {
		return false
	}
	switch v.Kind() {
	case reflect.Bool:
		v.SetBool(!v.Bool())
	case reflect.String:
		v.SetString(v.String() + "changed")
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		v.SetInt(v.Int() + 1)
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		v.SetUint(v.Uint() + 1)
	case reflect.Float32, reflect.Float64:
		v.SetFloat(v.Float() + 1)
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		} else {
			v.SetZero()
		}
	case reflect.Slice:
		elem := reflect.New(v.Type().Elem()).Elem()
		if !change(elem) {
			return false
		}
		longer := reflect.MakeSlice(v.Type(), 0, v.Len()+1)
		v.Set(reflect.Append(reflect.AppendSlice(longer, v), elem))
	case reflect.Map:
		key := reflect.New(v.Type().Key()).Elem()
		if !change(key) {
			return false
		}
		larger := reflect.MakeMap(v.Type())
		for it := v.MapRange(); it.Next(); {
			larger.SetMapIndex(it.Key(), it.Value())
		}
		larger.SetMapIndex(key, reflect.Zero(v.Type().Elem()))
		v.Set(larger)
	case reflect.Struct:
		for i := range v.NumField() {
			if change(v.Field(i)) {
				return true
			}
		}
		return false
	default:
		return false
	}
	return true
}

// A setting that is parsed but not handed on does nothing, and nothing else
// notices. This changes one setting at a time and expects another controller.
func TestEverySettingReachesTheController(t *testing.T) {
	build := controllerBuilder()
	original := build(wiredConfig())
	if !reflect.DeepEqual(original, build(wiredConfig())) {
		t.Fatal("two controllers built from one config differ, so this test can't see a setting that does nothing; " +
			"look for a func, or a value made anew, in what newController builds")
	}

	known := map[string]bool{}
	for _, s := range settings(reflect.TypeFor[config.Config](), "", nil) {
		known[s.name] = true
		cfg := wiredConfig()
		if !change(reflect.ValueOf(&cfg).Elem().FieldByIndex(s.index)) {
			t.Errorf("this test can't change %s yet; teach change() its type", s.name)
			continue
		}
		reaches := !reflect.DeepEqual(original, build(cfg))
		reason, leftOut := notWired[s.name]
		switch {
		case !reaches && !leftOut:
			t.Errorf("config.Config's %s does nothing: wire it up in newController, or give the reason in notWired", s.name)
		case reaches && leftOut:
			t.Errorf("%s reaches the controller, but notWired says it doesn't (%q); remove it there", s.name, reason)
		}
	}
	for name := range notWired {
		if !known[name] {
			t.Errorf("notWired names %s, which isn't a setting", name)
		}
	}
}

// The test above is satisfied by one use of a setting. These have several.
func TestASettingWithSeveralUsesReachesEachOne(t *testing.T) {
	c := controllerBuilder()(wiredConfig())
	e := c.Observer.(observer).engines["acme"]

	if !c.Trust.Allows("alice") {
		t.Error("allowlist doesn't reach the controller's Trust")
	}
	if !e.Trust.Allows("alice") {
		t.Error("allowlist doesn't reach the engine's Trust")
	}

	if e.RetroRepo != "acme/lab" {
		t.Errorf("labContext: the engine's RetroRepo = %q, want acme/lab", e.RetroRepo)
	}
	if lab, ok := e.Lab.(*labcontext.Loader); !ok || lab.Repo() != "acme/lab" {
		t.Errorf("labContext: the engine's Lab = %#v, want a loader for acme/lab", e.Lab)
	}

	if e.CPUs != 1.5 {
		t.Errorf("agent.cpu: the engine's CPUs = %v, want 1.5", e.CPUs)
	}
	if got := e.Runs.(*runner.Launcher).Opts.Resources.Limits.Cpu().String(); got != "1500m" {
		t.Errorf("agent.cpu: the launcher's limit = %s, want 1500m", got)
	}

	if e.Namespace != "agents" {
		t.Errorf("agent.namespace: the engine's Namespace = %q, want agents", e.Namespace)
	}
	if got := e.Runs.(*runner.Launcher).Opts.Namespace; got != "agents" {
		t.Errorf("agent.namespace: the launcher's Namespace = %q, want agents", got)
	}
	if tr, ok := e.Transcripts.(*runner.Transcripts); !ok || tr.Namespace != "agents" {
		t.Errorf("agent.namespace: the engine's Transcripts = %#v, want them in agents", e.Transcripts)
	}
}

// A nil *runner.Transcripts in the interface would not be nil, and the engine
// would call it.
func TestOptionalPartsStayOffWhenUnset(t *testing.T) {
	cfg := wiredConfig()
	cfg.LabContext, cfg.Retro.Enabled = "", false
	e := controllerBuilder()(cfg).Observer.(observer).engines["acme"]
	if e.Lab != nil {
		t.Errorf("Lab = %#v without labContext, want nil", e.Lab)
	}
	if e.Transcripts != nil {
		t.Errorf("Transcripts = %#v with the retro off, want nil", e.Transcripts)
	}
}
