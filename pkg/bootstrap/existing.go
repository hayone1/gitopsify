package bootstrap

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/helm"
	"github.com/hayone1/gitopsify/pkg/kube"
)

// ExistingInstallError is returned by Run when the cluster has an Argo CD or
// Flux that gitopsify didn't install, or a Flux that syncs something else.
type ExistingInstallError struct {
	// Tool is config.ToolArgoCD or config.ToolFlux.
	Tool string
	// Found describes the installation.
	Found string
	// Namespace is where the installation is when that isn't the configured
	// namespace. Options.ReplaceExisting doesn't apply then: a second
	// installation would take over the cluster-wide objects of the first.
	Namespace string
}

func (e *ExistingInstallError) Error() string {
	return e.Found + "; nothing was changed in the cluster"
}

// CheckExisting fails with an ExistingInstallError when bootstrapping would
// overwrite an installation that isn't gitopsify's. For Flux that is more
// than an unwanted update: its root objects have the names that "flux
// bootstrap" uses, so the cluster would change to the generated repository and
// prune what the other one deployed.
func CheckExisting(ctx context.Context, o Options) error {
	root, err := rootFile(o)
	if err != nil {
		return err
	}
	if o.Config.Output.Tool == config.ToolFlux && !o.Config.Output.Flux.Installs() {
		warnings, err := checkConnect(ctx, o, root)
		for _, w := range warnings {
			o.log("%s", w)
		}
		return err
	}
	tool, namespace := o.Config.Output.Tool, o.Config.Output.ArgoCD.Namespace
	connected := false // the cluster's Flux already syncs this repository
	if tool == config.ToolFlux {
		namespace = o.Config.Output.Flux.Namespace
		same, found, err := fluxRoot(ctx, o, root)
		if err != nil {
			return err
		}
		if found != "" && !o.ReplaceExisting {
			return &ExistingInstallError{Tool: tool, Found: found}
		}
		connected = same
	}
	list, err := o.Client.Kubernetes.AppsV1().Deployments(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return fmt.Errorf("looking for an existing installation: %w", err)
	}
	// One marked Deployment is enough: Flux creates those that it adds itself.
	ours := slices.ContainsFunc(list.Items, func(d appsv1.Deployment) bool {
		return d.Namespace == namespace && installs(tool, &d) && managedByGitopsify(d.ManagedFields)
	})
	for i := range list.Items {
		d := &list.Items[i]
		if !installs(tool, d) || (d.Namespace == namespace && (o.ReplaceExisting || connected || ours)) {
			continue
		}
		name := "Argo CD"
		if tool == config.ToolFlux {
			name = "Flux"
		}
		e := &ExistingInstallError{Tool: tool, Found: fmt.Sprintf(
			"the cluster already has %s in namespace %s, which gitopsify bootstrap did not install there", name, d.Namespace)}
		if d.Namespace != namespace {
			e.Namespace = d.Namespace
		}
		return e
	}
	return nil
}

// installs reports whether a Deployment belongs to an installation of the tool,
// however it was installed: Argo CD's repo server, which every installation
// has, or any of Flux's controllers.
func installs(tool string, d *appsv1.Deployment) bool {
	partOf, component := d.Labels["app.kubernetes.io/part-of"], d.Labels["app.kubernetes.io/component"]
	if tool == config.ToolFlux {
		return d.Name == "kustomize-controller" || (partOf == "flux" && strings.HasSuffix(component, "-controller"))
	}
	return d.Name == "argocd-repo-server" || (partOf == "argocd" && component == "repo-server")
}

// managedByGitopsify looks for the server-side apply of an earlier bootstrap.
// It stays there when Flux updates itself, because Flux applies most fields
// with the same values.
func managedByGitopsify(fields []metav1.ManagedFieldsEntry) bool {
	for _, f := range fields {
		if f.Manager == kube.FieldManager && f.Operation == metav1.ManagedFieldsOperationApply {
			return true
		}
	}
	return false
}

// fluxRoot compares the root objects in the cluster with the generated ones:
// same is true when they sync the same path and branch of the same repository,
// and found describes them when the repository or path is another one. With
// another branch neither is set: that is a changed configuration if gitopsify
// installed this Flux, and somebody else's repository if it didn't.
func fluxRoot(ctx context.Context, o Options, file string) (same bool, found string, err error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return false, "", err
	}
	matching := 0
	for _, want := range helm.ManifestObjects(string(data)) {
		var resource string
		var field []string
		switch want.GetKind() {
		case "GitRepository":
			resource, field = "gitrepositories", []string{"spec", "url"}
		case "Kustomization":
			resource, field = "kustomizations", []string{"spec", "path"}
		default:
			continue
		}
		gvr := schema.GroupVersionResource{Group: want.GroupVersionKind().Group, Version: want.GroupVersionKind().Version, Resource: resource}
		live, err := o.Client.Dynamic.Resource(gvr).Namespace(want.GetNamespace()).Get(ctx, want.GetName(), metav1.GetOptions{})
		if apierrors.IsNotFound(err) { // also when the CRD isn't there
			continue
		}
		if err != nil {
			return false, "", fmt.Errorf("looking for an existing Flux: %w", err)
		}
		has, _, _ := unstructured.NestedString(live.Object, field...)
		wants, _, _ := unstructured.NestedString(want.Object, field...)
		if want.GetKind() == "GitRepository" {
			if sameRepo(has, wants) {
				has = wants
			}
			hasRef, _, _ := unstructured.NestedMap(live.Object, "spec", "ref")
			wantsRef, _, _ := unstructured.NestedMap(want.Object, "spec", "ref")
			if has == wants && !reflect.DeepEqual(hasRef, wantsRef) {
				continue
			}
		}
		if want.GetKind() == "Kustomization" {
			hasSource, _, _ := unstructured.NestedStringMap(live.Object, "spec", "sourceRef")
			wantsSource, _, _ := unstructured.NestedStringMap(want.Object, "spec", "sourceRef")
			if hasSource["kind"] != wantsSource["kind"] || hasSource["name"] != wantsSource["name"] ||
				(hasSource["namespace"] != "" && hasSource["namespace"] != want.GetNamespace()) {
				return false, fmt.Sprintf("the Kustomization %s/%s in the cluster already syncs the %s %s",
					want.GetNamespace(), want.GetName(), hasSource["kind"], hasSource["name"]), nil
			}
		}
		if has != wants {
			return false, fmt.Sprintf("the %s %s/%s in the cluster already syncs %s, and the generated one syncs %s",
				want.GetKind(), want.GetNamespace(), want.GetName(), has, wants), nil
		}
		matching++
	}
	return matching == 2, "", nil
}

// sameRepo reports whether two URLs differ only in how the repository is
// reached: https or ssh, with or without a user and ".git". Ports only say
// something about the server when both use the same scheme.
func sameRepo(a, b string) bool {
	if a == b {
		return true
	}
	ua, errA := url.Parse(a)
	ub, errB := url.Parse(b)
	if errA != nil || errB != nil || ua.Host == "" || ub.Host == "" {
		return false
	}
	repo := func(u *url.URL) string { return strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git") }
	return strings.EqualFold(ua.Hostname(), ub.Hostname()) && repo(ua) == repo(ub) &&
		(ua.Scheme != ub.Scheme || ua.Port() == ub.Port())
}
