package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"golang.org/x/sync/errgroup"
	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/hayone1/gitopsify/pkg/helm"
	"github.com/hayone1/gitopsify/pkg/kube"
)

// connectFlux adds the generated repository to the Flux that the cluster
// already has. It creates the credentials and the root objects, and changes
// nothing that it didn't create.
func connectFlux(ctx context.Context, o Options) error {
	f, c := o.Config.Output.Flux, o.Client
	file, err := rootFile(o)
	if err != nil {
		return err
	}
	data, err := fluxCredentials(o.Git)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		// The GitRepository names the Secret, so it has to exist, also for a
		// public repository. One that is there is used as it is.
		_, err := c.Kubernetes.CoreV1().Secrets(f.Namespace).Get(ctx, f.SecretName, metav1.GetOptions{})
		if err != nil && !apierrors.IsNotFound(err) {
			return err
		}
		if err == nil {
			data = nil
		}
	}
	secrets := map[string]map[string]any{}
	if data != nil {
		secrets[f.SecretName] = data
	}
	if o.SOPSAgeKeyFile != "" {
		key, err := os.ReadFile(o.SOPSAgeKeyFile)
		if err != nil {
			return err
		}
		secrets[o.Config.Secrets.SOPS.DecryptionSecret] = map[string]any{"age.agekey": string(key)}
	}
	for name := range secrets { // all of them before the first change
		if err := checkSecret(ctx, o, name); err != nil {
			return err
		}
	}
	for name, data := range secrets {
		if err := applySecret(ctx, o, name, data); err != nil {
			return err
		}
	}
	o.log("applying %s", file)
	return applyFile(ctx, c, file, kube.FieldManager)
}

// checkConnect fails when the generated repository can't be added to the
// cluster's Flux, or would change something that is already there.
func checkConnect(ctx context.Context, o Options, file string) (warnings []string, err error) {
	f, c := o.Config.Output.Flux, o.Client
	controllers, err := fluxControllers(ctx, c, f.Namespace)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"source-controller", "kustomize-controller"} {
		if d := controllers[name]; d == nil || replicas(d.Spec.Replicas) == 0 {
			return nil, fmt.Errorf("no running Flux %s in the cluster: with output.flux.install: false (--existing-flux), the cluster needs a running Flux. To install one with gitopsify, generate without it", name)
		}
	}
	if _, err := c.Kubernetes.CoreV1().Namespaces().Get(ctx, f.Namespace, metav1.GetOptions{}); err != nil {
		if apierrors.IsNotFound(err) {
			return nil, fmt.Errorf("namespace %s doesn't exist: set output.flux.namespace (--flux-namespace) to the one of the existing Flux (%s) and generate again", f.Namespace, controllers["kustomize-controller"].Namespace)
		}
		return nil, err
	}

	if _, found, err := fluxRoot(ctx, o, file); err != nil {
		return nil, err
	} else if found != "" {
		return nil, fmt.Errorf("%s; nothing was changed in the cluster. Choose another name with output.flux.name (--flux-name) and generate again", found)
	}

	all, err := generatedObjects(o.Dir, o.Env.Name)
	if err != nil {
		return nil, err
	}
	var unserved, taken, outside []string
	vendored, releases := false, false
	for _, u := range all {
		gvk := u.GroupVersionKind()
		if !strings.HasSuffix(gvk.Group, ".toolkit.fluxcd.io") {
			continue
		}
		if u.GetNamespace() != f.Namespace {
			outside = append(outside, gvk.Kind+" "+u.GetNamespace()+"/"+u.GetName())
		}
		if _, err := c.Mapping(gvk); meta.IsNoMatchError(err) {
			if s := gvk.Kind + " " + gvk.GroupVersion().String(); !slices.Contains(unserved, s) {
				unserved = append(unserved, s)
			}
			continue
		} else if err != nil {
			return nil, err
		}
		if gvk.Kind == "HelmRelease" {
			releases = true
			kind, _, _ := unstructured.NestedString(u.Object, "spec", "chart", "spec", "sourceRef", "kind")
			vendored = vendored || kind == "GitRepository"
		}
		// The root objects were compared above.
		if gvk.Kind != "Kustomization" || u.GetName() == f.Name || !strings.HasPrefix(u.GetName(), f.Name+"-") {
			continue
		}
		live, err := c.Dynamic.Resource(schema.GroupVersionResource{Group: gvk.Group, Version: gvk.Version, Resource: "kustomizations"}).
			Namespace(f.Namespace).Get(ctx, u.GetName(), metav1.GetOptions{})
		if apierrors.IsNotFound(err) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if live.GetLabels()["kustomize.toolkit.fluxcd.io/name"] != f.Name && !slices.Contains(taken, u.GetName()) {
			taken = append(taken, u.GetName())
		}
	}
	if len(unserved) > 0 {
		return nil, fmt.Errorf("the cluster's Flux doesn't serve %s, which the generated files use: update Flux, or install the controller that is missing", strings.Join(unserved, ", "))
	}
	if len(taken) > 0 {
		return nil, fmt.Errorf("the cluster already has Flux Kustomizations named %s in namespace %s that belong to something else: choose another output.flux.name (--flux-name) and generate again", strings.Join(taken, ", "), f.Namespace)
	}
	if releases && controllers["helm-controller"] == nil {
		return nil, errors.New("the generated files have HelmReleases, but the cluster's Flux has no helm-controller")
	}
	if hasArg(controllers["kustomize-controller"], "--watch-all-namespaces=false") {
		if ns := controllers["kustomize-controller"].Namespace; ns != f.Namespace {
			return nil, fmt.Errorf("the cluster's Flux only watches its own namespace: set output.flux.namespace (--flux-namespace) to %s and generate again", ns)
		}
		if len(outside) > 0 {
			return nil, fmt.Errorf("the cluster's Flux only watches its own namespace, so it would ignore %s: set helm.mode: manifests and generate again", some(outside))
		}
	}
	if vendored && hasArg(controllers["helm-controller"], "--no-cross-namespace-refs=true", "--no-cross-namespace-refs") {
		return nil, errors.New("the cluster's Flux doesn't allow references to other namespaces (--no-cross-namespace-refs), which the vendored charts in the repository need: " +
			"set helm.repositories for these charts, or helm.mode: manifests, and generate again")
	}
	theirs, err := managedElsewhere(ctx, o, all)
	if err != nil {
		return nil, err
	}
	if len(theirs) > 0 {
		return nil, fmt.Errorf("the cluster's Flux already deploys objects that are also in the generated repository, and both would keep changing them: %s. "+
			"Generate again without them: use adopt.existing: skip-owned (--existing skip-owned), and scope.excludeApps (--exclude-app) for Helm releases", some(theirs))
	}
	for _, name := range []string{"kustomize-controller", "helm-controller"} {
		if hasArg(controllers[name], "--default-service-account") {
			warnings = append(warnings, name+" has a --default-service-account: the ServiceAccount needs permission to create the objects of the apps")
		}
	}
	return warnings, nil
}

// fluxControllers returns the cluster's Flux controllers by component. Those in
// the configured namespace come first, for clusters with several installations.
func fluxControllers(ctx context.Context, c *kube.Client, namespace string) (map[string]*appsv1.Deployment, error) {
	list, err := c.Kubernetes.AppsV1().Deployments(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("looking for the existing Flux: %w", err)
	}
	out := map[string]*appsv1.Deployment{}
	for i := range list.Items {
		d := &list.Items[i]
		name := d.Labels["app.kubernetes.io/component"]
		switch {
		case d.Labels["sharding.fluxcd.io/role"] == "shard":
			continue // only reconciles the objects of its shard
		case d.Labels["app.kubernetes.io/part-of"] == "flux" && strings.HasSuffix(name, "-controller"):
		case d.Namespace == namespace && slices.Contains([]string{"source-controller", "kustomize-controller", "helm-controller"}, d.Name):
			name = d.Name // installed without Flux's labels
		default:
			continue
		}
		if have := out[name]; have == nil || (have.Namespace != namespace && d.Namespace == namespace) {
			out[name] = d
		}
	}
	return out, nil
}

func some(list []string) string {
	if len(list) > 5 {
		return strings.Join(list[:5], ", ") + fmt.Sprintf(" and %d more", len(list)-5)
	}
	return strings.Join(list, ", ")
}

// managedElsewhere returns the generated objects that something else deploys
// with Flux: another Kustomization, or another HelmRelease of the same Helm
// release.
func managedElsewhere(ctx context.Context, o Options, objs []*unstructured.Unstructured) ([]string, error) {
	f, c := o.Config.Output.Flux, o.Client
	ours := map[string]bool{} // HelmReleases
	apps := map[string]bool{f.Name: true}
	release := map[string]string{}
	for _, u := range objs {
		if u.GetKind() == "Kustomization" && u.GetNamespace() == f.Namespace {
			apps[u.GetName()] = true
		}
		if u.GetKind() == "HelmRelease" {
			ours[u.GetNamespace()+"/"+u.GetName()] = true
			release[helmReleaseKey(u)] = u.GetNamespace() + "/" + u.GetName()
		}
	}
	var mu sync.Mutex
	found := map[string]bool{}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(8)
	for _, u := range objs {
		if u.GetNamespace() == f.Namespace && strings.HasPrefix(u.GroupVersionKind().Group, "kustomize.toolkit") {
			continue // compared by name before
		}
		g.Go(func() error {
			live, err := c.Get(gctx, u)
			if err != nil {
				if meta.IsNoMatchError(err) {
					return nil // its CRD comes with the apps
				}
				return err
			}
			if live == nil {
				return nil
			}
			l := live.GetLabels()
			by := ""
			if ns, name := l["kustomize.toolkit.fluxcd.io/namespace"], l["kustomize.toolkit.fluxcd.io/name"]; name != "" &&
				(ns != f.Namespace || !apps[name]) && !abandoned(gctx, o, ns, name) {
				by = "Kustomization " + ns + "/" + name
			}
			if ns, name := l["helm.toolkit.fluxcd.io/namespace"], l["helm.toolkit.fluxcd.io/name"]; name != "" && !ours[ns+"/"+name] {
				by = "HelmRelease " + ns + "/" + name
			}
			if by != "" {
				mu.Lock()
				defer mu.Unlock()
				found[fmt.Sprintf("%s %s (%s)", u.GetKind(), strings.TrimPrefix(u.GetNamespace()+"/"+u.GetName(), "/"), by)] = true
			}
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, fmt.Errorf("looking for objects that the existing Flux deploys: %w", err)
	}
	if len(release) > 0 {
		list, err := c.Dynamic.Resource(schema.GroupVersionResource{Group: "helm.toolkit.fluxcd.io", Version: "v2", Resource: "helmreleases"}).List(ctx, metav1.ListOptions{})
		if err != nil {
			return nil, fmt.Errorf("listing the HelmReleases in the cluster: %w", err)
		}
		for i := range list.Items {
			u := &list.Items[i]
			key := u.GetNamespace() + "/" + u.GetName()
			if mine := release[helmReleaseKey(u)]; mine != "" && mine != key {
				found[fmt.Sprintf("Helm release %s (HelmRelease %s)", helmReleaseKey(u), key)] = true
			}
		}
	}
	return slices.Sorted(maps.Keys(found)), nil
}

// abandoned reports whether nobody else deploys the objects with a
// Kustomization's labels: it no longer exists, and left the labels behind, or it
// is one of this repository's, from before the objects moved to another app.
func abandoned(ctx context.Context, o Options, ns, name string) bool {
	f := o.Config.Output.Flux
	live, err := o.Client.Dynamic.Resource(schema.GroupVersionResource{Group: "kustomize.toolkit.fluxcd.io", Version: "v1", Resource: "kustomizations"}).
		Namespace(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil {
		return apierrors.IsNotFound(err)
	}
	return ns == f.Namespace && live.GetLabels()["kustomize.toolkit.fluxcd.io/name"] == f.Name
}

// helmReleaseKey is the storage namespace and name of the Helm release that a
// HelmRelease manages, with helm-controller's defaults.
func helmReleaseKey(u *unstructured.Unstructured) string {
	str := func(field string) string {
		s, _, _ := unstructured.NestedString(u.Object, "spec", field)
		return s
	}
	ns, name := u.GetNamespace(), u.GetName()
	if s := str("storageNamespace"); s != "" {
		ns = s
	}
	if s := str("targetNamespace"); s != "" {
		name = s + "-" + name
	}
	if s := str("releaseName"); s != "" {
		name = s
	}
	return ns + "/" + name
}

// hasArg reports whether a container of the Deployment has one of the
// arguments. An argument without a value matches any value.
func hasArg(d *appsv1.Deployment, args ...string) bool {
	if d == nil {
		return false
	}
	for _, c := range d.Spec.Template.Spec.Containers {
		for _, a := range c.Args {
			for _, want := range args {
				if a == want || (!strings.Contains(want, "=") && strings.HasPrefix(a, want+"=") && want != "--no-cross-namespace-refs") {
					return true
				}
			}
		}
	}
	return false
}

// generatedObjects returns the objects that a generated repository deploys to an
// environment. An object that the environment leaves out isn't one of them.
func generatedObjects(dir, env string) ([]*unstructured.Unstructured, error) {
	byID := map[string]*unstructured.Unstructured{}
	deleted := map[string]bool{}
	add := func(p string) error {
		data, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, u := range helm.ManifestObjects(string(data)) {
			id := u.GroupVersionKind().GroupKind().String() + " " + u.GetNamespace() + "/" + u.GetName()
			switch {
			case u.GetName() == "" || u.GetAPIVersion() == "":
			case u.Object["$patch"] == "delete":
				deleted[id] = true
			case byID[id] == nil:
				byID[id] = u
			}
		}
		return nil
	}
	files, err := filepath.Glob(filepath.Join(dir, "clusters", env, "*.yaml"))
	if err != nil {
		return nil, err
	}
	apps, err := filepath.Glob(filepath.Join(dir, "clusters", env, "apps", "*.yaml"))
	if err != nil {
		return nil, err
	}
	files = append(files, apps...)
	for _, p := range apps {
		// The directory that Flux builds, and the base it refers to.
		app := filepath.Join(dir, "apps", strings.TrimSuffix(filepath.Base(p), ".yaml"))
		dirs := []string{app}
		if overlay := filepath.Join(app, "envs", env); isDir(overlay) {
			dirs = []string{overlay}
			if k, err := os.ReadFile(filepath.Join(overlay, "kustomization.yaml")); err == nil && bytes.Contains(k, []byte("base")) {
				dirs = append(dirs, filepath.Join(app, "base"))
			}
		}
		for _, d := range dirs {
			list, err := filepath.Glob(filepath.Join(d, "*.yaml"))
			if err != nil {
				return nil, err
			}
			files = append(files, list...)
		}
	}
	for _, p := range files {
		if b := filepath.Base(p); b == "kustomization.yaml" || b == "kustomizeconfig.yaml" || b == "values.yaml" {
			continue
		}
		if err := add(p); err != nil {
			return nil, err
		}
	}
	var out []*unstructured.Unstructured
	for _, id := range slices.Sorted(maps.Keys(byID)) {
		if !deleted[id] {
			out = append(out, byID[id])
		}
	}
	return out, nil
}

func isDir(p string) bool {
	i, err := os.Stat(p)
	return err == nil && i.IsDir()
}

// labelFluxName names the root objects that a Secret of connectFlux belongs to.
const labelFluxName = "gitopsify.io/flux-name"

// checkSecret fails if a Secret in Flux's namespace belongs to something else:
// it could hold the credentials of other repositories.
func checkSecret(ctx context.Context, o Options, name string) error {
	f := o.Config.Output.Flux
	live, err := o.Client.Kubernetes.CoreV1().Secrets(f.Namespace).Get(ctx, name, metav1.GetOptions{})
	if apierrors.IsNotFound(err) {
		return nil
	}
	if err != nil {
		return err
	}
	if live.Labels[labelFluxName] != f.Name {
		return fmt.Errorf("the Secret %s/%s already exists and doesn't belong to this repository: leave out the option to use it as it is, or change output.flux.secretName or secrets.sops.decryptionSecret and generate again", f.Namespace, name)
	}
	return nil
}

func applySecret(ctx context.Context, o Options, name string, data map[string]any) error {
	f := o.Config.Output.Flux
	_, err := o.Client.Apply(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata":   map[string]any{"name": name, "namespace": f.Namespace, "labels": map[string]any{labelFluxName: f.Name}},
		"stringData": data,
	}}, kube.ApplyOptions{Force: true})
	return err
}
