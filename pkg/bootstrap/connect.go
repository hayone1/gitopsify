package bootstrap

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime/schema"

	"github.com/hayone1/gitopsify/pkg/config"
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
	warnings, err := checkConnect(ctx, o, file)
	if err != nil {
		return err
	}
	for _, w := range warnings {
		o.log("warning: %s", w)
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
	if data != nil {
		if err := applySecret(ctx, o, f.SecretName, data); err != nil {
			return err
		}
	}
	if o.SOPSAgeKeyFile != "" {
		key, err := os.ReadFile(o.SOPSAgeKeyFile)
		if err != nil {
			return err
		}
		if err := applySecret(ctx, o, o.Config.Secrets.SOPS.DecryptionSecret, map[string]any{"age.agekey": string(key)}); err != nil {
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
	controllers, err := fluxControllers(ctx, c)
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"source-controller", "kustomize-controller"} {
		if controllers[name] == nil {
			return nil, fmt.Errorf("no Flux %s in the cluster: with output.flux.install: false (--existing-flux), the cluster needs a running Flux. To install one with gitopsify, generate without it", name)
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

	objs, err := fluxObjects(o.Dir)
	if err != nil {
		return nil, err
	}
	var unserved, taken []string
	vendored, releases := false, false
	for _, u := range objs {
		gvk := u.GroupVersionKind()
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
	if ns := controllers["kustomize-controller"].Namespace; ns != f.Namespace && hasArg(controllers["kustomize-controller"], "--watch-all-namespaces=false") {
		return nil, fmt.Errorf("the cluster's Flux only watches its own namespace: set output.flux.namespace (--flux-namespace) to %s and generate again", ns)
	}
	if vendored && hasArg(controllers["helm-controller"], "--no-cross-namespace-refs=true", "--no-cross-namespace-refs") {
		return nil, errors.New("the cluster's Flux doesn't allow references to other namespaces (--no-cross-namespace-refs), which the vendored charts in the repository need: " +
			"set helm.repositories for these charts, or helm.mode: manifests, and generate again")
	}
	for _, name := range []string{"kustomize-controller", "helm-controller"} {
		if hasArg(controllers[name], "--default-service-account") {
			warnings = append(warnings, name+" has a --default-service-account: the ServiceAccount needs permission to create the objects of the apps")
		}
	}
	return warnings, nil
}

// fluxControllers returns the cluster's Flux controllers by component.
func fluxControllers(ctx context.Context, c *kube.Client) (map[string]*appsv1.Deployment, error) {
	list, err := c.Kubernetes.AppsV1().Deployments(metav1.NamespaceAll).List(ctx, metav1.ListOptions{})
	if err != nil {
		return nil, fmt.Errorf("looking for the existing Flux: %w", err)
	}
	out := map[string]*appsv1.Deployment{}
	for i := range list.Items {
		d := &list.Items[i]
		if !installs(config.ToolFlux, d) {
			// Installed without Flux's labels: known by name.
			if d.Name != "source-controller" && d.Name != "helm-controller" {
				continue
			}
		}
		name := d.Labels["app.kubernetes.io/component"]
		if name == "" {
			name = d.Name
		}
		out[name] = d
	}
	return out, nil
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

// fluxObjects returns the Flux objects in a generated repository.
func fluxObjects(dir string) ([]*unstructured.Unstructured, error) {
	var out []*unstructured.Unstructured
	for _, sub := range []string{"apps", "clusters"} {
		err := filepath.WalkDir(filepath.Join(dir, sub), func(p string, d fs.DirEntry, err error) error {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil || d.IsDir() || filepath.Ext(p) != ".yaml" {
				return err
			}
			data, err := os.ReadFile(p)
			if err != nil || !bytes.Contains(data, []byte(".toolkit.fluxcd.io/v")) {
				return err
			}
			for _, u := range helm.ManifestObjects(string(data)) {
				if strings.HasSuffix(u.GroupVersionKind().Group, ".toolkit.fluxcd.io") {
					out = append(out, u)
				}
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return out, nil
}

// applySecret writes a Secret in Flux's namespace, unless something other than
// gitopsify created it: it could hold the credentials of other repositories.
func applySecret(ctx context.Context, o Options, name string, data map[string]any) error {
	ns := o.Config.Output.Flux.Namespace
	live, err := o.Client.Kubernetes.CoreV1().Secrets(ns).Get(ctx, name, metav1.GetOptions{})
	if err != nil && !apierrors.IsNotFound(err) {
		return err
	}
	if err == nil && !managedByGitopsify(live.ManagedFields) {
		return fmt.Errorf("the Secret %s/%s already exists and gitopsify did not create it: leave out the option to use it as it is, or change output.flux.secretName or secrets.sops.decryptionSecret and generate again", ns, name)
	}
	_, err = o.Client.Apply(ctx, &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata":   map[string]any{"name": name, "namespace": ns},
		"stringData": data,
	}}, kube.ApplyOptions{Force: true})
	return err
}
