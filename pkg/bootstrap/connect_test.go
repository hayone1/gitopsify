package bootstrap

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/client-go/discovery/cached/memory"
	fakediscovery "k8s.io/client-go/discovery/fake"
	dynamicfake "k8s.io/client-go/dynamic/fake"
	"k8s.io/client-go/kubernetes/fake"
	"k8s.io/client-go/restmapper"
	clienttesting "k8s.io/client-go/testing"

	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/helm"
	"github.com/hayone1/gitopsify/pkg/kube"
)

func TestCheckConnect(t *testing.T) {
	const dir = "../../testdata/golden/flux-existing"
	flux := func(namespace string, args ...string) []*appsv1.Deployment {
		var out []*appsv1.Deployment
		for _, name := range []string{"source-controller", "kustomize-controller", "helm-controller"} {
			d := controller(namespace, name, "flux", map[string]string{"app.kubernetes.io/part-of": "flux", "app.kubernetes.io/component": name})
			d.Spec.Template.Spec.Containers = []corev1.Container{{Name: "manager", Args: args}}
			out = append(out, d)
		}
		return out
	}
	kustomization := func(name, owner, path string) runtime.Object {
		u := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "kustomize.toolkit.fluxcd.io/v1", "kind": "Kustomization",
			"metadata": map[string]any{"name": name, "namespace": "flux-system"}, "spec": map[string]any{"path": path, "sourceRef": map[string]any{"kind": "GitRepository", "name": "gitopsify"}}}}
		if owner != "" {
			u.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": owner})
		}
		return u
	}
	shard := flux("flux-system", "--no-cross-namespace-refs=true")[2]
	shard.Name, shard.Labels["sharding.fluxcd.io/role"] = "helm-controller-shard1", "shard"
	deployed := func(apiVersion, kind, namespace, name string, labels map[string]string) *unstructured.Unstructured {
		u := &unstructured.Unstructured{Object: map[string]any{"apiVersion": apiVersion, "kind": kind, "metadata": map[string]any{"name": name, "namespace": namespace}}}
		u.SetLabels(labels)
		return u
	}
	fleetRelease := deployed("helm.toolkit.fluxcd.io/v2", "HelmRelease", "podinfo", "fleet", nil)
	fleetRelease.Object["spec"] = map[string]any{"releaseName": "podinfo"}
	data, err := os.ReadFile(filepath.Join(dir, "clusters", "uat", "sync.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	var connected []runtime.Object
	for _, u := range helm.ManifestObjects(string(data)) {
		connected = append(connected, u)
	}
	all := []string{"source.toolkit.fluxcd.io/v1", "kustomize.toolkit.fluxcd.io/v1", "helm.toolkit.fluxcd.io/v2"}
	for _, c := range []struct {
		name    string
		flux    []*appsv1.Deployment
		served  []string
		live    []runtime.Object
		want    string // the error
		warning string
	}{
		{name: "standard installation", flux: flux("flux-system"), served: all},
		{name: "its own root object stays", flux: flux("flux-system"), served: all, live: []runtime.Object{kustomization("flux-system", "flux-system", "./clusters/prod")}},
		{name: "again", flux: flux("flux-system"), served: all, live: append(connected, kustomization("gitopsify-shop", "gitopsify", "./migrated/apps/shop/envs/uat"))},
		{name: "no Flux", served: all, want: "no running Flux source-controller in the cluster"},
		{name: "no helm-controller", flux: flux("flux-system")[:2], served: all, want: "no helm-controller"},
		{name: "old Flux", flux: flux("flux-system"), served: []string{all[0], all[1], "helm.toolkit.fluxcd.io/v2beta1"}, want: "doesn't serve HelmRelease helm.toolkit.fluxcd.io/v2"},
		{name: "root name taken", flux: flux("flux-system"), served: all, live: []runtime.Object{kustomization("gitopsify", "", "./other")}, want: "already syncs ./other"},
		{name: "app name taken", flux: flux("flux-system"), served: all, live: []runtime.Object{kustomization("gitopsify-shop", "flux-system", "./shop")}, want: "Kustomizations named gitopsify-shop"},
		{name: "helm-controller of something else", flux: append(flux("flux-system", "--no-cross-namespace-refs=true"), controller("kube-system", "helm-controller", "k3s", nil)), served: all, want: "references to other namespaces"},
		{name: "two installations", flux: append(flux("flux-system"), flux("team-flux", "--watch-all-namespaces=false")...), served: all},
		{name: "a shard", flux: append(flux("flux-system"), shard), served: all},
		{name: "own namespace only, with Helm apps", flux: flux("flux-system", "--watch-all-namespaces=false"), served: all, want: "would ignore HelmRelease"},
		{name: "another Kustomization deploys an object", flux: flux("flux-system"), served: all, live: []runtime.Object{
			deployed("v1", "ConfigMap", "shop", "web-config", map[string]string{"kustomize.toolkit.fluxcd.io/name": "shop", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"}), kustomization("shop", "flux-system", "./shop")}, want: "ConfigMap shop/web-config (Kustomization flux-system/shop)"},
		{name: "deployed by an earlier bootstrap", flux: flux("flux-system"), served: all, live: []runtime.Object{
			deployed("v1", "ConfigMap", "shop", "web-config", map[string]string{"kustomize.toolkit.fluxcd.io/name": "gitopsify-shop", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"})}},
		{name: "deployed by a repository with a longer name", flux: flux("flux-system"), served: all, live: []runtime.Object{
			deployed("v1", "ConfigMap", "shop", "web-config", map[string]string{"kustomize.toolkit.fluxcd.io/name": "gitopsify-b-shop", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"}), kustomization("gitopsify-b-shop", "gitopsify-b", "./shop")}, want: "Kustomization flux-system/gitopsify-b-shop"},
		{name: "labels of a Kustomization that is gone", flux: flux("flux-system"), served: all, live: []runtime.Object{
			deployed("v1", "ConfigMap", "shop", "web-config", map[string]string{"kustomize.toolkit.fluxcd.io/name": "gone", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"})}},
		{name: "moved from another app of this repository", flux: flux("flux-system"), served: all, live: []runtime.Object{
			deployed("v1", "ConfigMap", "shop", "web-config", map[string]string{"kustomize.toolkit.fluxcd.io/name": "gitopsify-old", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"}), kustomization("gitopsify-old", "gitopsify", "./old")}},
		{name: "another HelmRelease of the release", flux: flux("flux-system"), served: all, live: []runtime.Object{fleetRelease}, want: "Helm release podinfo/podinfo (HelmRelease podinfo/fleet)"},
		{name: "own namespace only", flux: flux("fluxcd", "--watch-all-namespaces=false"), served: all, want: "only watches its own namespace"},
		{name: "no cross-namespace references", flux: flux("flux-system", "--no-cross-namespace-refs=true"), served: all, want: "references to other namespaces"},
		{name: "cross-namespace references allowed", flux: flux("flux-system", "--no-cross-namespace-refs=false"), served: all},
		{name: "default ServiceAccount", flux: flux("flux-system", "--default-service-account=flux"), served: all, warning: "--default-service-account"},
	} {
		t.Run(c.name, func(t *testing.T) {
			objs := []runtime.Object{&corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "flux-system"}}}
			for _, d := range c.flux {
				objs = append(objs, d)
			}
			client := fluxClient(c.served, c.live, objs...)
			o := connectOptions(dir, client)
			warnings, err := checkConnect(context.Background(), o, filepath.Join(dir, "clusters", "uat", "sync.yaml"))
			if got := strings.Join(warnings, "\n"); c.warning == "" && got != "" || !strings.Contains(got, c.warning) {
				t.Errorf("warnings = %q, want %q", got, c.warning)
			}
			if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want)) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

// Credentials that belong to something else are not overwritten: another tool's,
// and those of a Flux that gitopsify installed.
func TestCheckSecretKeepsOthers(t *testing.T) {
	for _, labels := range []map[string]string{nil, {labelFluxName: "team-a"}} {
		client := fluxClient(nil, nil, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "gitopsify", Namespace: "flux-system", Labels: labels,
			ManagedFields: []metav1.ManagedFieldsEntry{{Manager: kube.FieldManager, Operation: metav1.ManagedFieldsOperationApply}}}})
		err := checkSecret(context.Background(), connectOptions("", client), "gitopsify")
		if err == nil || !strings.Contains(err.Error(), "doesn't belong to this repository") {
			t.Errorf("labels %v: err = %v", labels, err)
		}
	}
}

// An object that the environment leaves out isn't deployed to it.
func TestGeneratedObjectsLeavesOutDeleted(t *testing.T) {
	dir := t.TempDir()
	for p, data := range map[string]string{
		"clusters/uat/apps/shop.yaml":              "",
		"apps/shop/base/configmap-a.yaml":          "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: a, namespace: shop}\n",
		"apps/shop/base/configmap-b.yaml":          "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: b, namespace: shop}\n",
		"apps/shop/envs/uat/kustomization.yaml":    "resources: [../../base]\n",
		"apps/shop/envs/uat/delete-configmap.yaml": "$patch: delete\napiVersion: v1\nkind: ConfigMap\nmetadata: {name: b, namespace: shop}\n",
		"apps/shop/envs/prod/configmap-c.yaml":     "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: c, namespace: shop}\n",
		"apps/old/base/configmap-d.yaml":           "apiVersion: v1\nkind: ConfigMap\nmetadata: {name: d, namespace: shop}\n",
	} {
		p = filepath.Join(dir, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(data), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	objs, err := generatedObjects(dir, "uat")
	if err != nil || len(objs) != 1 || objs[0].GetName() != "a" {
		t.Errorf("objects = %v, err = %v", objs, err)
	}
}

func connectOptions(dir string, c *kube.Client) Options {
	install := false
	cfg := &config.Config{}
	cfg.Output.Tool, cfg.Output.Flux.Install = config.ToolFlux, &install
	cfg.Default()
	return Options{Config: cfg, Env: &config.Environment{Name: "uat"}, Client: c, Dir: dir}
}

// fluxClient is a cluster that serves the Flux API versions and holds the
// dynamic and typed objects.
func fluxClient(served []string, live []runtime.Object, objs ...runtime.Object) *kube.Client {
	disc := &fakediscovery.FakeDiscovery{Fake: &clienttesting.Fake{}}
	kinds := map[string][]metav1.APIResource{
		"source.toolkit.fluxcd.io":    {{Name: "gitrepositories", Kind: "GitRepository", Namespaced: true}, {Name: "helmrepositories", Kind: "HelmRepository", Namespaced: true}, {Name: "ocirepositories", Kind: "OCIRepository", Namespaced: true}},
		"kustomize.toolkit.fluxcd.io": {{Name: "kustomizations", Kind: "Kustomization", Namespaced: true}},
		"helm.toolkit.fluxcd.io":      {{Name: "helmreleases", Kind: "HelmRelease", Namespaced: true}},
	}
	disc.Resources = append(disc.Resources, &metav1.APIResourceList{GroupVersion: "v1", APIResources: []metav1.APIResource{{Name: "configmaps", Kind: "ConfigMap", Namespaced: true}}})
	for _, gv := range served {
		group, _, _ := strings.Cut(gv, "/")
		disc.Resources = append(disc.Resources, &metav1.APIResourceList{GroupVersion: gv, APIResources: kinds[group]})
	}
	return &kube.Client{Kubernetes: fake.NewClientset(objs...), Discovery: disc, Mapper: restmapper.NewDeferredDiscoveryRESTMapper(memory.NewMemCacheClient(disc)),
		Dynamic: dynamicfake.NewSimpleDynamicClientWithCustomListKinds(runtime.NewScheme(), map[schema.GroupVersionResource]string{
			{Group: "source.toolkit.fluxcd.io", Version: "v1", Resource: "gitrepositories"}:   "GitRepositoryList",
			{Group: "kustomize.toolkit.fluxcd.io", Version: "v1", Resource: "kustomizations"}: "KustomizationList",
			{Group: "helm.toolkit.fluxcd.io", Version: "v2", Resource: "helmreleases"}:        "HelmReleaseList",
			{Group: "source.toolkit.fluxcd.io", Version: "v1", Resource: "helmrepositories"}:  "HelmRepositoryList",
			{Version: "v1", Resource: "configmaps"}:                                           "ConfigMapList",
		}, live...)}
}
