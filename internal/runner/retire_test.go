package runner_test

import (
	"context"
	stderrors "errors"
	"testing"
	"time"

	batchv1 "k8s.io/api/batch/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/petebeegle-lab/orthanc/internal/lane"
	"github.com/petebeegle-lab/orthanc/internal/runner"
)

// launchFinished launches r and has its Job complete.
func launchFinished(t *testing.T, r runner.Run) (*runner.Launcher, *fake.Clientset) {
	t.Helper()
	l, kube, _ := newLauncher(t)
	if _, err := l.Launch(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	setJobCondition(t, kube, batchv1.JobComplete, "")
	return l, kube
}

func TestRetireKeepsTheJobForFiveMinutesAfterItFinished(t *testing.T) {
	retro := run()
	retro.Lane, retro.NoExpiry = lane.Retro, true // its Job starts with no TTL
	for name, r := range map[string]runner.Run{"a card's run": run(), "a retro": retro} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			l, kube := launchFinished(t, r)
			before, err := kube.BatchV1().Jobs("orthanc").Get(ctx, runner.JobName(r.Issue, r.ID), metav1.GetOptions{})
			if err != nil {
				t.Fatal(err)
			}

			if err := l.Retire(ctx, r.ID); err != nil {
				t.Fatalf("Retire: %v", err)
			}

			after, err := kube.BatchV1().Jobs("orthanc").Get(ctx, before.Name, metav1.GetOptions{})
			if err != nil {
				t.Fatalf("the Job is gone, and its pod's logs with it: %v", err)
			}
			if ttl := after.Spec.TTLSecondsAfterFinished; ttl == nil || *ttl != 300 {
				t.Errorf("TTL = %v, want 300 seconds", ttl)
			}
			if after.Annotations["orthanc.dev/handled"] == "" {
				t.Errorf("annotations = %v, want orthanc.dev/handled", after.Annotations)
			}
			for k, v := range before.Annotations {
				if after.Annotations[k] != v {
					t.Errorf("annotation %s = %q, want it left at %q", k, after.Annotations[k], v)
				}
			}
		})
	}
}

func TestARetiredRunIsGoneForEveryCall(t *testing.T) {
	ctx := context.Background()
	l, kube := launchFinished(t, run())
	if err := l.Retire(ctx, run().ID); err != nil {
		t.Fatal(err)
	}
	restarted := &runner.Launcher{Kube: kube, Tokens: &fakeTokens{}, Logs: fakeLogs{}, Opts: opts()}
	for name, l := range map[string]*runner.Launcher{"same controller": l, "restarted controller": restarted} {
		t.Run(name, func(t *testing.T) {
			if all, err := l.All(ctx); err != nil || len(all) != 0 {
				t.Errorf("All = %+v, %v; want none", all, err)
			}
			if active, err := l.Active(ctx); err != nil || len(active) != 0 {
				t.Errorf("Active = %+v, %v; want none", active, err)
			}
			_, getErr := l.Get(ctx, run().ID)
			for call, err := range map[string]error{
				"Get": getErr, "Cancel": l.Cancel(ctx, run().ID),
				"Hold": l.Hold(ctx, run().ID, time.Now()), "Retire": l.Retire(ctx, run().ID),
			} {
				if !stderrors.Is(err, runner.ErrNoRun) {
					t.Errorf("%s = %v, want ErrNoRun", call, err)
				}
			}
			if jobs, _ := kube.BatchV1().Jobs("orthanc").List(ctx, metav1.ListOptions{}); len(jobs.Items) != 1 {
				t.Errorf("%d Jobs, want the retired one left for Kubernetes to delete", len(jobs.Items))
			}
		})
	}
}
