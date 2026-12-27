package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/kube"
)

func TestWaitReadyExplainsTimeouts(t *testing.T) {
	one := int32(1)
	kc := fake.NewClientset(
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: "kustomize-controller", Namespace: "flux-system"}, Spec: appsv1.DeploymentSpec{Replicas: &one}},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "kustomize-controller-abc", Namespace: "flux-system"},
			Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "manager",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ImagePullBackOff", Message: "toomanyrequests"}},
			}}},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "source-controller-def", Namespace: "flux-system"},
			Status: corev1.PodStatus{ContainerStatuses: []corev1.ContainerStatus{{
				Name:  "manager",
				State: corev1.ContainerState{Waiting: &corev1.ContainerStateWaiting{Reason: "ContainerCreating"}},
			}}},
		},
		&corev1.Pod{
			ObjectMeta: metav1.ObjectMeta{Name: "helm-controller-xyz", Namespace: "flux-system"},
			Status:     corev1.PodStatus{Conditions: []corev1.PodCondition{{Type: corev1.PodScheduled, Status: corev1.ConditionFalse, Message: "0/1 nodes are available: 1 Insufficient memory."}}},
		},
	)
	err := waitReady(context.Background(), &kube.Client{Kubernetes: kc}, "flux-system", []string{"kustomize-controller"}, nil, time.Millisecond)
	if err == nil {
		t.Fatal("expected a timeout")
	}
	for _, want := range []string{"deployment/kustomize-controller", "ImagePullBackOff: toomanyrequests", "Insufficient memory", "pulling its image"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}

func TestMergeKnownHosts(t *testing.T) {
	got := MergeKnownHosts("github.com ssh-ed25519 AAA\n", "# comment\ngit.acme.io ssh-ed25519 BBB\ngithub.com ssh-ed25519 AAA\n")
	if got != "github.com ssh-ed25519 AAA\ngit.acme.io ssh-ed25519 BBB\n" {
		t.Errorf("got %q", got)
	}
}

func TestFetchRetriesTemporaryErrors(t *testing.T) {
	defer func(d time.Duration) { fetchDelay = d }(fetchDelay)
	fetchDelay = time.Millisecond
	for _, c := range []struct {
		name     string
		statuses []int
		requests int
		ok       bool
	}{
		{"works after two errors", []int{503, 429, 200}, 3, true},
		{"not found", []int{404}, 1, false},
		{"stays unavailable", []int{503, 503, 503, 503}, fetchAttempts, false},
	} {
		requests := 0
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(c.statuses[min(requests, len(c.statuses)-1)])
			requests++
			_, _ = w.Write([]byte("apiVersion: v1\nkind: Namespace\nmetadata: {name: argocd}\n"))
		}))
		objs, err := fetch(context.Background(), Options{}, srv.URL)
		srv.Close()
		if (err == nil) != c.ok || requests != c.requests || c.ok && len(objs) != 1 {
			t.Errorf("%s: %d objects, %d requests, %v", c.name, len(objs), requests, err)
		}
	}
}

func TestFetchStopsWhenCancelled(t *testing.T) {
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close() // connection refused, which is retried
	ctx, cancel := context.WithCancel(context.Background())
	retries := 0
	_, err := fetch(ctx, Options{Log: func(string, ...any) { retries++; cancel() }}, srv.URL)
	if !errors.Is(err, context.Canceled) || !strings.Contains(err.Error(), "refused") || retries != 1 {
		t.Errorf("err = %v after %d retries", err, retries)
	}
}

// The golden repositories are what generate writes.
func TestInstallVersionIsTheRepositorys(t *testing.T) {
	golden := filepath.Join("..", "..", "testdata", "golden")
	for _, c := range []struct{ tool, dir, env, want string }{
		{config.ToolArgoCD, "argocd-app-of-apps", "uat", config.DefaultArgoCDVersion},
		{config.ToolArgoCD, "argocd-applicationset", "uat", config.DefaultArgoCDVersion},
		{config.ToolArgoCD, "argocd-single", "uat", config.DefaultArgoCDVersion},
		{config.ToolFlux, "flux-repo-per-env/uat", "uat", config.DefaultFluxVersion},
		{config.ToolFlux, "flux-repo-per-env/prod", "prod", config.DefaultFluxVersion},
	} {
		if v, pinned := installVersion(c.tool, c.env, filepath.Join(golden, c.dir)); v != c.want || !pinned {
			t.Errorf("%s: %s, pinned %v, want %s", c.dir, v, pinned, c.want)
		}
	}
}

func TestInstallVersionWithoutAReleaseURL(t *testing.T) {
	dir := t.TempDir()
	if v, pinned := installVersion(config.ToolFlux, "uat", dir); v != "v9.0.0" || pinned {
		t.Errorf("no repository: %s, pinned %v", v, pinned)
	}
	file := filepath.Join(dir, "clusters", "uat", "flux-system", "kustomization.yaml")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, content := range []string{"resources: [gotk-components.yaml, gotk-sync.yaml]\n", "not: [yaml"} {
		if err := os.WriteFile(file, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		if v, pinned := installVersion(config.ToolFlux, "uat", dir); v != "v9.0.0" || pinned {
			t.Errorf("%q: %s, pinned %v", content, v, pinned)
		}
	}
}

func TestVersionMessages(t *testing.T) {
	golden := filepath.Join("..", "..", "testdata", "golden", "argocd-single")
	for _, c := range []struct{ dir, configured, want, message string }{
		{golden, config.DefaultArgoCDVersion, config.DefaultArgoCDVersion, ""},
		{golden, "v9.0.0", config.DefaultArgoCDVersion, "which the repository pins"},
		{t.TempDir(), "v9.0.0", "v9.0.0", "could not read a version"},
	} {
		cfg := &config.Config{}
		cfg.Output.Tool, cfg.Output.ArgoCD.Version = config.ToolArgoCD, c.configured
		var logged string
		o := Options{Config: cfg, Env: &config.Environment{Name: "uat"}, Dir: c.dir,
			Log: func(format string, args ...any) { logged += fmt.Sprintf(format, args...) }}
		if v := o.version(c.configured); v != c.want || !strings.Contains(logged, c.message) || (c.message == "") != (logged == "") {
			t.Errorf("%s, configured %s: %s, logged %q", c.dir, c.configured, v, logged)
		}
	}
}

func installVersion(tool, env, dir string) (string, bool) {
	cfg := &config.Config{}
	cfg.Output.Tool = tool
	cfg.Output.ArgoCD.Version, cfg.Output.Flux.Version = "v9.0.0", "v9.0.0"
	return InstallVersion(cfg, &config.Environment{Name: env}, dir)
}

// During an update the old pod stays available until the new one is ready.
func TestReadyWaitsForUpdates(t *testing.T) {
	stuck := &appsv1.Deployment{Status: appsv1.DeploymentStatus{Replicas: 2, UpdatedReplicas: 1, AvailableReplicas: 1}}
	done := &appsv1.Deployment{Status: appsv1.DeploymentStatus{Replicas: 1, UpdatedReplicas: 1, AvailableReplicas: 1}}
	if deploymentReady(stuck) || !deploymentReady(done) {
		t.Error("deploymentReady")
	}
	old := &appsv1.StatefulSet{Status: appsv1.StatefulSetStatus{Replicas: 1, ReadyReplicas: 1}}
	unseen := &appsv1.StatefulSet{ObjectMeta: metav1.ObjectMeta{Generation: 2}, Status: appsv1.StatefulSetStatus{ObservedGeneration: 1, ReadyReplicas: 1, UpdatedReplicas: 1}}
	updated := &appsv1.StatefulSet{Status: appsv1.StatefulSetStatus{ReadyReplicas: 1, UpdatedReplicas: 1}}
	if statefulSetReady(old) || statefulSetReady(unseen) || !statefulSetReady(updated) {
		t.Error("statefulSetReady")
	}
}

// Argo CD without Redis looks ready but can't sync anything.
func TestArgoCDIsNotReadyWithoutRedis(t *testing.T) {
	var objs []runtime.Object
	for _, name := range argoDeployments {
		d := &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: "argocd"}}
		if name != "argocd-redis" {
			d.Status = appsv1.DeploymentStatus{UpdatedReplicas: 1, AvailableReplicas: 1}
		}
		objs = append(objs, d)
	}
	err := waitReady(context.Background(), &kube.Client{Kubernetes: fake.NewClientset(objs...)}, "argocd", argoDeployments, nil, time.Millisecond)
	if err == nil || !strings.Contains(err.Error(), "waiting for deployment/argocd-redis in namespace") {
		t.Errorf("err = %v", err)
	}
}
