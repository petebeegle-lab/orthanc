package runner_test

import (
	"context"
	"strings"
	"testing"

	corev1 "k8s.io/api/core/v1"

	"github.com/petebeegle-lab/orthanc/internal/runner"
)

func labRun() runner.Run {
	r := run()
	r.LabSHA = "ctx123"
	r.Lab = []runner.LabFile{
		{Path: "lab/AGENTS.md", Data: []byte("# lab")},
		{Path: "lab/orthanc/x.md", Data: []byte("x")},
		{Path: "skills/a/SKILL.md", Data: []byte("skill"), Skill: true},
		{Path: "skills/a/run.sh", Data: []byte("#!/bin/sh"), Skill: true, Exec: true},
		{Path: "lab/blob.bin", Data: []byte{0xff, 0xfe}},
	}
	return r
}

func volume(vols []corev1.Volume, name string) *corev1.Volume {
	for i := range vols {
		if vols[i].Name == name {
			return &vols[i]
		}
	}
	return nil
}

func TestBuildWithoutLabFilesIsTodaysJob(t *testing.T) {
	job, _, cm := runner.Build(run(), opts())
	spec := job.Spec.Template.Spec
	for _, n := range []string{"skills", "claude-config"} {
		if volume(spec.Volumes, n) != nil {
			t.Errorf("volume %s exists with no lab files", n)
		}
	}
	if v := volume(spec.Volumes, "context"); len(v.ConfigMap.Items) != 0 || v.ConfigMap.DefaultMode != nil {
		t.Errorf("context volume = %+v, want no items or mode", v.ConfigMap)
	}
	if _, ok := job.Annotations["orthanc.dev/context-sha"]; ok {
		t.Error("context-sha annotation set with no lab")
	}
	if len(cm.BinaryData) != 0 {
		t.Errorf("BinaryData = %v", cm.BinaryData)
	}
}

func TestBuildDeliversLabFilesThroughTheContextConfigMap(t *testing.T) {
	job, _, cm := runner.Build(labRun(), opts())
	spec := job.Spec.Template.Spec

	if job.Annotations["orthanc.dev/context-sha"] != "ctx123" {
		t.Errorf("annotations = %v", job.Annotations)
	}
	ctxVol := volume(spec.Volumes, "context").ConfigMap
	paths := map[string]string{}
	for _, it := range ctxVol.Items {
		paths[it.Path] = it.Key
	}
	for _, p := range []string{"prompt.md", "issue.md", "lab/AGENTS.md", "lab/orthanc/x.md", "lab/blob.bin"} {
		if paths[p] == "" {
			t.Errorf("context volume has no item for %s: %v", p, paths)
		}
	}
	if strings.Contains(strings.Join(keys(paths), " "), "skills/") {
		t.Errorf("skills must not be under /context: %v", paths)
	}
	if ctxVol.DefaultMode == nil || *ctxVol.DefaultMode != 0o444 {
		t.Errorf("defaultMode = %v, want 0444", ctxVol.DefaultMode)
	}
	if cm.Data[paths["lab/AGENTS.md"]] != "# lab" || len(cm.BinaryData[paths["lab/blob.bin"]]) != 2 {
		t.Errorf("data = %v binary = %v", cm.Data, cm.BinaryData)
	}
	for k := range paths {
		if strings.Contains(paths[k], "/") {
			t.Errorf("ConfigMap key %q has a slash", paths[k])
		}
	}

	sk := volume(spec.Volumes, "skills").ConfigMap
	if sk.Name != cm.Name || len(sk.Items) != 2 {
		t.Fatalf("skills volume = %+v", sk)
	}
	for _, it := range sk.Items {
		want := int32(0o444)
		if it.Path == "a/run.sh" {
			want = 0o555
		} else if it.Path != "a/SKILL.md" {
			t.Errorf("unexpected skill item %s", it.Path)
		}
		if it.Mode == nil || *it.Mode != want {
			t.Errorf("%s mode = %v, want %o", it.Path, it.Mode, want)
		}
	}
	if v := volume(spec.Volumes, "claude-config"); v == nil || v.EmptyDir == nil {
		t.Error("no claude-config emptyDir")
	}

	claude := container(t, job, "claude")
	got := map[string]corev1.VolumeMount{}
	var order []string
	for _, m := range claude.VolumeMounts {
		got[m.Name] = m
		order = append(order, m.MountPath)
	}
	if m := got["skills"]; m.MountPath != "/home/agent/.claude/skills" || !m.ReadOnly {
		t.Errorf("skills mount = %+v", m)
	}
	if m := got["claude-config"]; m.MountPath != "/home/agent/.claude" || m.ReadOnly {
		t.Errorf("claude-config mount = %+v", m)
	}
	if !before(order, "/home/agent", "/home/agent/.claude") || !before(order, "/home/agent/.claude", "/home/agent/.claude/skills") {
		t.Errorf("mount order %v: parents must come first", order)
	}
	for _, n := range []string{"prepare", "finish"} {
		for name := range mounts(container(t, job, n)) {
			if name == "context" || name == "skills" || name == "claude-config" {
				t.Errorf("%s mounts %s", n, name)
			}
		}
	}
}

// What a setup script writes to ~/.claude must be there when Claude starts, so
// setup shares the volume that covers that directory in claude.
func TestBuildSetupSharesClaudesConfigDirectory(t *testing.T) {
	job, _, _ := runner.Build(labRun(), opts())
	var order []string
	for _, m := range container(t, job, "setup").VolumeMounts {
		order = append(order, m.MountPath)
		switch m.Name {
		case "claude-config":
			if m.MountPath != "/home/agent/.claude" || m.ReadOnly {
				t.Errorf("claude-config mount = %+v", m)
			}
		case "context", "skills":
			t.Errorf("setup mounts %s", m.Name)
		}
	}
	if !before(order, "/home/agent", "/home/agent/.claude") {
		t.Errorf("mount order %v: want /home/agent then /home/agent/.claude", order)
	}
}

func keys(m map[string]string) []string {
	var out []string
	for k := range m {
		out = append(out, k)
	}
	return out
}

func before(s []string, a, b string) bool {
	ia, ib := -1, -1
	for i, v := range s {
		if v == a {
			ia = i
		}
		if v == b {
			ib = i
		}
	}
	return ia >= 0 && ib > ia
}

func TestBuildLabKeysAreDeterministic(t *testing.T) {
	_, _, a := runner.Build(labRun(), opts())
	r := labRun()
	r.Lab[0], r.Lab[4] = r.Lab[4], r.Lab[0]
	_, _, b := runner.Build(r, opts())
	for k, v := range a.Data {
		if b.Data[k] != v {
			t.Errorf("key %s differs with input order", k)
		}
	}
}

func TestLaunchCountsBinaryDataInTheSizeLimit(t *testing.T) {
	l, _, _ := newLauncher(t)
	r := run()
	r.Lab = []runner.LabFile{{Path: "lab/big.bin", Data: append([]byte{0xff}, make([]byte, 1<<20)...)}}
	if _, err := l.Launch(context.Background(), r); err == nil || !strings.Contains(err.Error(), "context") {
		t.Errorf("Launch = %v, want an oversized-context error", err)
	}
}
