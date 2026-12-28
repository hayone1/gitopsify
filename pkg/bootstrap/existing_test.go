package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"

	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/helm"
	"github.com/hayone1/gitopsify/pkg/kube"
)

func controller(namespace, name, manager string, labels map[string]string) *appsv1.Deployment {
	return &appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: namespace, Labels: labels,
		ManagedFields: []metav1.ManagedFieldsEntry{{Manager: manager, Operation: metav1.ManagedFieldsOperationApply}}}}
}

func TestCheckExisting(t *testing.T) {
	const (
		argoDir = "../../testdata/golden/argocd-app-of-apps"
		fluxDir = "../../testdata/golden/flux-repo-per-env/uat"
	)
	data, err := os.ReadFile(filepath.Join(fluxDir, "clusters", "uat", "flux-system", "gotk-sync.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	// roots returns the generated root objects with one field changed.
	roots := func(kind, field string, value any) []runtime.Object {
		var out []runtime.Object
		for _, u := range helm.ManifestObjects(string(data)) {
			if u.GetKind() == kind {
				if err := unstructured.SetNestedField(u.Object, value, "spec", field); err != nil {
					t.Fatal(err)
				}
			}
			out = append(out, u)
		}
		return out
	}
	branch := func(name string) []runtime.Object {
		out := roots("", "", "")
		if err := unstructured.SetNestedField(out[0].(*unstructured.Unstructured).Object, name, "spec", "ref", "branch"); err != nil {
			t.Fatal(err)
		}
		return out
	}
	part := func(of, component string) map[string]string {
		return map[string]string{"app.kubernetes.io/part-of": of, "app.kubernetes.io/component": component}
	}
	for _, c := range []struct {
		name, tool string
		deploy     *appsv1.Deployment
		roots      []runtime.Object
		want       string // "" when bootstrap can go on
	}{
		{"no Argo CD", config.ToolArgoCD, controller("shop", "web", "kubectl", nil), nil, ""},
		{"Argo CD from an earlier bootstrap", config.ToolArgoCD, controller("argocd", "argocd-repo-server", kube.FieldManager, nil), nil, ""},
		{"Argo CD from kubectl", config.ToolArgoCD, controller("argocd", "argocd-repo-server", "kubectl", nil), nil, "Argo CD in namespace argocd"},
		{"Argo CD from an operator", config.ToolArgoCD, controller("openshift-gitops", "gitops-repo-server", "manager", part("argocd", "repo-server")), nil, "Argo CD in namespace openshift-gitops"},
		{"gitopsify's Argo CD in another namespace", config.ToolArgoCD, controller("cd", "argocd-repo-server", kube.FieldManager, nil), nil, "Argo CD in namespace cd"},
		{"Flux is no Argo CD", config.ToolArgoCD, controller("flux-system", "kustomize-controller", "flux", nil), nil, ""},
		{"no Flux", config.ToolFlux, controller("shop", "web", "kubectl", nil), nil, ""},
		{"flux install", config.ToolFlux, controller("flux-system", "kustomize-controller", "flux", nil), nil, "Flux in namespace flux-system"},
		{"interrupted bootstrap", config.ToolFlux, controller("flux-system", "kustomize-controller", kube.FieldManager, nil), nil, ""},
		{"interrupted bootstrap, one root object", config.ToolFlux, controller("flux-system", "kustomize-controller", kube.FieldManager, nil), roots("", "", "")[:1], ""},
		{"one root object, another Flux", config.ToolFlux, controller("flux-system", "kustomize-controller", "flux", nil), roots("", "", "")[:1], "Flux in namespace flux-system"},
		{"same repository", config.ToolFlux, controller("flux-system", "kustomize-controller", "kustomize-controller", nil), roots("", "", ""), ""},
		{"another repository", config.ToolFlux, controller("flux-system", "kustomize-controller", kube.FieldManager, nil), roots("GitRepository", "url", "https://example.com/other.git"), "already syncs https://example.com/other.git"},
		{"another branch, gitopsify's Flux", config.ToolFlux, controller("flux-system", "kustomize-controller", kube.FieldManager, nil), branch("other"), ""},
		{"another branch, another Flux", config.ToolFlux, controller("flux-system", "kustomize-controller", "flux", nil), branch("other"), "Flux in namespace flux-system"},
		{"same repository over https", config.ToolFlux, controller("flux-system", "kustomize-controller", kube.FieldManager, nil), roots("GitRepository", "url", "https://github.com/acme/gitops-uat"), ""},
		{"only some Flux controllers", config.ToolFlux, controller("flux-system", "helm-controller", "helm", part("flux", "helm-controller")), nil, "Flux in namespace flux-system"},
		{"same repository, Flux in another namespace", config.ToolFlux, controller("fluxcd", "kustomize-controller", "flux", nil), roots("", "", ""), "Flux in namespace fluxcd"},
		{"another source", config.ToolFlux, controller("flux-system", "kustomize-controller", kube.FieldManager, nil), roots("Kustomization", "sourceRef", map[string]any{"kind": "GitRepository", "name": "fleet"}), "already syncs the GitRepository fleet"},
		{"another path", config.ToolFlux, controller("flux-system", "kustomize-controller", kube.FieldManager, nil), roots("Kustomization", "path", "./clusters/prod"), "already syncs ./clusters/prod"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := argoDir
			if c.tool == config.ToolFlux {
				dir = fluxDir
			}
			cfg := &config.Config{}
			cfg.Output.Tool = c.tool
			cfg.Output.ArgoCD.Namespace, cfg.Output.Flux.Namespace = "argocd", "flux-system"
			client := &kube.Client{Kubernetes: fake.NewClientset(c.deploy),
				Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
					{Group: "source.toolkit.fluxcd.io", Version: "v1", Resource: "gitrepositories"}:   "GitRepositoryList",
					{Group: "kustomize.toolkit.fluxcd.io", Version: "v1", Resource: "kustomizations"}: "KustomizationList",
				}, c.roots...)}
			o := Options{Config: cfg, Env: &config.Environment{Name: "uat"}, Client: client, Dir: dir}
			err := CheckExisting(context.Background(), o)
			var existing *ExistingInstallError
			switch {
			case c.want == "" && err != nil:
				t.Errorf("err = %v", err)
			case c.want != "" && (!errors.As(err, &existing) || !strings.Contains(err.Error(), c.want)):
				t.Errorf("err = %v, want %q", err, c.want)
			}
			// The flag allows the same namespace only.
			o.ReplaceExisting = true
			if err := CheckExisting(context.Background(), o); (err != nil) != (existing != nil && existing.Namespace != "") {
				t.Errorf("with ReplaceExisting: err = %v", err)
			}
		})
	}
}

func TestSameRepo(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"https://github.com/acme/gitops", "ssh://git@github.com/acme/gitops.git", true},
		{"https://git.acme.io:8443/acme/gitops", "ssh://git@git.acme.io:2222/acme/gitops.git", true},
		{"https://git.acme.io:8443/acme/gitops", "https://git.acme.io:9443/acme/gitops", false},
		{"https://github.com/acme/gitops", "https://github.com/acme/fleet", false},
		{"https://github.com/acme/gitops", "https://gitlab.com/acme/gitops", false},
	} {
		if got := sameRepo(c.a, c.b); got != c.want {
			t.Errorf("sameRepo(%s, %s) = %v", c.a, c.b, got)
		}
	}
}
