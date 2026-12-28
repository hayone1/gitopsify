// Package bootstrap installs Argo CD or Flux in an environment's cluster and
// points it at the generated repository.
package bootstrap

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/yaml"

	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/helm"
	"github.com/hayone1/gitopsify/pkg/kube"
	"github.com/hayone1/gitopsify/pkg/render"
)

// GitCredentials give the GitOps tool access to a private repository.
type GitCredentials struct {
	Username string
	// Password is a password or access token for HTTPS repositories.
	Password string
	// SSHKeyFile is a private key for SSH repositories.
	SSHKeyFile string
	// KnownHostsFile holds the SSH host keys of the Git server (Flux).
	KnownHostsFile string
}

// Options configure Run.
type Options struct {
	Config *config.Config
	Env    *config.Environment
	Client *kube.Client
	// Dir is the generated repository's root directory for the environment.
	Dir string
	Git GitCredentials
	// SOPSAgeKeyFile is loaded as Flux's decryption key.
	SOPSAgeKeyFile string
	// ReplaceExisting installs over an Argo CD or Flux that gitopsify didn't
	// install in the same namespace, instead of failing with an
	// ExistingInstallError.
	ReplaceExisting bool
	Timeout         time.Duration
	Log             func(format string, args ...any)
	HTTPClient      *http.Client
}

func (o *Options) log(format string, args ...any) {
	if o.Log != nil {
		o.Log(format, args...)
	}
}

// Run bootstraps the configured GitOps tool.
func Run(ctx context.Context, o Options) error {
	if o.Timeout == 0 {
		o.Timeout = 15 * time.Minute
	}
	if o.Config.Output.Tool != config.ToolNone {
		quiet := o
		quiet.Log = nil // callers that check first have shown the warnings
		if err := CheckExisting(ctx, quiet); err != nil {
			return err
		}
	}
	switch o.Config.Output.Tool {
	case config.ToolArgoCD:
		return argoCD(ctx, o)
	case config.ToolFlux:
		if !o.Config.Output.Flux.Installs() {
			return connectFlux(ctx, o)
		}
		return flux(ctx, o)
	}
	return fmt.Errorf("--tool %s has nothing to bootstrap; apply the manifests with apply-%s.sh", o.Config.Output.Tool, o.Env.Name)
}

// rootFile returns the file that hands the cluster to the tool. It is checked
// before installing anything: a missing one (another -o, an environment
// renamed, no generate yet) would show only after the install.
func rootFile(o Options) (string, error) {
	root := filepath.Join(o.Dir, "argocd", o.Env.Name, "root.yaml")
	if o.Config.Output.Tool == config.ToolFlux {
		root = filepath.Join(o.Dir, "clusters", o.Env.Name, "flux-system", "gotk-sync.yaml")
		if !o.Config.Output.Flux.Installs() {
			root = filepath.Join(o.Dir, "clusters", o.Env.Name, "sync.yaml")
		}
	}
	if _, err := os.Stat(root); err != nil {
		return "", fmt.Errorf("%s is missing: generate environment %s into %s first (or pass the right -o)", root, o.Env.Name, o.Dir)
	}
	return root, nil
}

// InstallVersion returns the version of Argo CD or Flux that Run installs: the
// one the generated repository in dir pins. The configuration can have another
// one, for example the default of a newer gitopsify. Flux manages its own
// install from the repository, so a newer one would be downgraded, which its
// CRDs don't allow. Without a release's URL in the repository, for example
// after vendoring the manifests, it is the configured version and pinned is
// false.
func InstallVersion(cfg *config.Config, env *config.Environment, dir string) (version string, pinned bool) {
	file, url := filepath.Join(dir, "argocd", "bootstrap", "kustomization.yaml"), render.ArgoCDInstallURL
	version = cfg.Output.ArgoCD.Version
	if cfg.Output.Tool == config.ToolFlux {
		version, file, url = cfg.Output.Flux.Version, filepath.Join(dir, "clusters", env.Name, "flux-system", "kustomization.yaml"), render.FluxInstallURL
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return version, false
	}
	var k struct {
		Resources []string `json:"resources"`
	}
	if yaml.Unmarshal(b, &k) != nil {
		return version, false
	}
	before, after, _ := strings.Cut(url("VERSION"), "VERSION")
	for _, r := range k.Resources {
		v, isInstall := strings.CutPrefix(r, before)
		v, isFile := strings.CutSuffix(v, after)
		if isInstall && isFile && v != "" {
			return v, true
		}
	}
	return version, false
}

func (o *Options) version(configured string) string {
	v, pinned := InstallVersion(o.Config, o.Env, o.Dir)
	switch {
	case !pinned:
		o.log("could not read a version from the repository's kustomization.yaml, using the standard manifests of %s, the version in the configuration", v)
	case v != configured:
		o.log("using version %s, which the repository pins (the configuration has %s)", v, configured)
	}
	return v
}

// argoDeployments must be ready before the root application is applied. Without
// Redis, whose image comes from another registry, the repo server can't
// generate manifests: syncs then only fail with "context deadline exceeded".
var argoDeployments = []string{"argocd-redis", "argocd-server", "argocd-repo-server", "argocd-applicationset-controller"}

func argoCD(ctx context.Context, o Options) error {
	a := o.Config.Output.ArgoCD
	c := o.Client
	version := o.version(a.Version)
	o.log("installing Argo CD %s in namespace %s", version, a.Namespace)
	objs, err := fetch(ctx, o, render.ArgoCDInstallURL(version))
	if err != nil {
		return err
	}
	ns := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "Namespace", "metadata": map[string]any{"name": a.Namespace}}}
	if err := applyAll(ctx, c, append([]*unstructured.Unstructured{ns}, objs...), a.Namespace, "argocd"); err != nil {
		return err
	}
	restartAppSet := false
	for _, f := range []string{"argocd-cm.yaml", "argocd-cmd-params-cm.yaml"} {
		p := filepath.Join(o.Dir, "argocd", "bootstrap", f)
		if _, err := os.Stat(p); err != nil {
			continue
		}
		// A separate field manager: applying only these keys as the manager
		// that applied the install would remove the install's labels, and
		// Argo CD ignores ConfigMaps without them.
		if err := applyFile(ctx, c, p, settingsFieldManager); err != nil {
			return err
		}
		restartAppSet = restartAppSet || f == "argocd-cmd-params-cm.yaml"
	}
	if restartAppSet {
		if err := restart(ctx, c, a.Namespace, "argocd-applicationset-controller"); err != nil {
			return err
		}
	}
	if err := argoRepoSecret(ctx, o); err != nil {
		return err
	}
	o.log("waiting for Argo CD to become ready")
	if err := waitReady(ctx, c, a.Namespace, argoDeployments, []string{"argocd-application-controller"}, o.Timeout); err != nil {
		return err
	}
	root := filepath.Join(o.Dir, "argocd", o.Env.Name, "root.yaml")
	o.log("applying %s", root)
	if err := applyFile(ctx, c, root, kube.FieldManager); err != nil {
		return err
	}
	o.log("done. Initial admin password: kubectl -n %s get secret argocd-initial-admin-secret -o jsonpath='{.data.password}' | base64 -d", a.Namespace)
	return nil
}

func argoRepoSecret(ctx context.Context, o Options) error {
	g := o.Git
	if g.Password == "" && g.SSHKeyFile == "" {
		return nil
	}
	data := map[string]any{"type": "git", "url": o.Config.Output.Repo.URL}
	if url := o.Env.RepoURL; url != "" && o.Config.Output.Layout == config.LayoutRepoPerEnv {
		data["url"] = url
	}
	if g.SSHKeyFile != "" {
		key, err := os.ReadFile(g.SSHKeyFile)
		if err != nil {
			return err
		}
		data["sshPrivateKey"] = string(key)
	} else {
		user := g.Username
		if user == "" {
			user = "git"
		}
		data["username"], data["password"] = user, g.Password
	}
	s := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata": map[string]any{
			"name": "gitopsify-repo", "namespace": o.Config.Output.ArgoCD.Namespace,
			"labels": map[string]any{"argocd.argoproj.io/secret-type": "repository"},
		},
		"stringData": data,
	}}
	o.log("registering repository %s", data["url"])
	if _, err := o.Client.Apply(ctx, s, kube.ApplyOptions{Force: true}); err != nil {
		return err
	}
	if g.SSHKeyFile != "" && g.KnownHostsFile != "" {
		return argoKnownHosts(ctx, o)
	}
	return nil
}

// argoKnownHosts adds the Git server's host keys to the ones Argo CD ships
// with (GitHub, GitLab, Bitbucket, Azure DevOps).
func argoKnownHosts(ctx context.Context, o Options) error {
	extra, err := os.ReadFile(o.Git.KnownHostsFile)
	if err != nil {
		return err
	}
	ns := o.Config.Output.ArgoCD.Namespace
	cm, err := o.Client.Kubernetes.CoreV1().ConfigMaps(ns).Get(ctx, "argocd-ssh-known-hosts-cm", metav1.GetOptions{})
	if err != nil {
		return fmt.Errorf("reading Argo CD's known hosts: %w", err)
	}
	merged := MergeKnownHosts(cm.Data["ssh_known_hosts"], string(extra))
	if merged == cm.Data["ssh_known_hosts"] {
		return nil
	}
	o.log("adding %s to Argo CD's SSH known hosts", o.Git.KnownHostsFile)
	u := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "ConfigMap",
		"metadata": map[string]any{"name": "argocd-ssh-known-hosts-cm", "namespace": ns},
		"data":     map[string]any{"ssh_known_hosts": merged},
	}}
	_, err = o.Client.Apply(ctx, u, kube.ApplyOptions{Force: true, FieldManager: settingsFieldManager})
	return err
}

// MergeKnownHosts appends the entries of extra that existing lacks, ignoring
// comments and blank lines.
func MergeKnownHosts(existing, extra string) string {
	have := map[string]bool{}
	for _, l := range strings.Split(existing, "\n") {
		have[strings.TrimSpace(l)] = true
	}
	out := strings.TrimRight(existing, "\n")
	for _, l := range strings.Split(extra, "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") || have[l] {
			continue
		}
		have[l] = true
		if out != "" {
			out += "\n"
		}
		out += l
	}
	if out != "" {
		out += "\n"
	}
	return out
}

func flux(ctx context.Context, o Options) error {
	f := o.Config.Output.Flux
	c := o.Client
	version := o.version(f.Version)
	o.log("installing Flux %s in namespace %s", version, f.Namespace)
	objs, err := fetch(ctx, o, render.FluxInstallURL(version))
	if err != nil {
		return err
	}
	if err := applyAll(ctx, c, objs, f.Namespace, "flux-system"); err != nil {
		return err
	}
	o.log("waiting for Flux to become ready")
	if err := waitReady(ctx, c, f.Namespace, []string{"source-controller", "kustomize-controller", "helm-controller", "notification-controller"}, nil, o.Timeout); err != nil {
		return err
	}
	data, err := fluxCredentials(o.Git)
	if err != nil {
		return err
	}
	secret := &unstructured.Unstructured{Object: map[string]any{
		"apiVersion": "v1", "kind": "Secret",
		"metadata":   map[string]any{"name": f.SecretName, "namespace": f.Namespace},
		"stringData": data,
	}}
	if _, err := c.Apply(ctx, secret, kube.ApplyOptions{Force: true}); err != nil {
		return err
	}
	if o.SOPSAgeKeyFile != "" {
		key, err := os.ReadFile(o.SOPSAgeKeyFile)
		if err != nil {
			return err
		}
		s := &unstructured.Unstructured{Object: map[string]any{
			"apiVersion": "v1", "kind": "Secret",
			"metadata":   map[string]any{"name": o.Config.Secrets.SOPS.DecryptionSecret, "namespace": f.Namespace},
			"stringData": map[string]any{"age.agekey": string(key)},
		}}
		if _, err := c.Apply(ctx, s, kube.ApplyOptions{Force: true}); err != nil {
			return err
		}
	}
	sync := filepath.Join(o.Dir, "clusters", o.Env.Name, "flux-system", "gotk-sync.yaml")
	o.log("applying %s", sync)
	return applyFile(ctx, c, sync, kube.FieldManager)
}

// fluxCredentials returns the data of a GitRepository's Secret, empty without
// credentials.
func fluxCredentials(g GitCredentials) (map[string]any, error) {
	data := map[string]any{}
	switch {
	case g.SSHKeyFile != "":
		key, err := os.ReadFile(g.SSHKeyFile)
		if err != nil {
			return nil, err
		}
		data["identity"] = string(key)
		if g.KnownHostsFile == "" {
			//lint:ignore ST1005 a product name
			return nil, fmt.Errorf("Flux needs the Git server's host keys for SSH: pass --known-hosts (for example from ssh-keyscan)")
		}
		kh, err := os.ReadFile(g.KnownHostsFile)
		if err != nil {
			return nil, err
		}
		data["known_hosts"] = string(kh)
	case g.Password != "":
		user := g.Username
		if user == "" {
			user = "git"
		}
		data["username"], data["password"] = user, g.Password
	}
	return data, nil
}

// fetch downloads a multi-document manifest.
func fetch(ctx context.Context, o Options, url string) ([]*unstructured.Unstructured, error) {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Minute)
	defer cancel()
	hc := o.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: 2 * time.Minute}
	}
	delay := fetchDelay
	for attempt := 1; ; attempt++ {
		b, retry, err := get(ctx, hc, url)
		if err == nil {
			return helm.ManifestObjects(string(b)), nil
		}
		if !retry || attempt == fetchAttempts {
			return nil, err
		}
		o.log("%v; trying again in %s", err, delay)
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %w", ctx.Err(), err)
		case <-time.After(delay):
		}
		delay *= 2
	}
}

// Temporary errors of the server that has the manifests are retried for about a
// minute (2, 4, 8, 16 and 32 seconds). GitHub's 503s can outlast a few seconds.
const fetchAttempts = 6

var fetchDelay = 2 * time.Second

// get reads url and reports whether an error is worth another attempt.
func get(ctx context.Context, hc *http.Client, url string) (body []byte, retry bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, false, err
	}
	resp, err := hc.Do(req)
	if err != nil {
		return nil, ctx.Err() == nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		retry = resp.StatusCode >= 500 || resp.StatusCode == http.StatusTooManyRequests
		return nil, retry, fmt.Errorf("GET %s: %s", url, resp.Status)
	}
	b, err := io.ReadAll(resp.Body)
	return b, err != nil && ctx.Err() == nil, err
}

// applyAll applies CRDs first and waits for them, then everything else.
// Namespaced objects without a namespace go to namespace; references to the
// upstream default namespace are rewritten when they differ.
func applyAll(ctx context.Context, c *kube.Client, objs []*unstructured.Unstructured, namespace, upstreamNS string) error {
	var crds, rest []*unstructured.Unstructured
	for _, u := range objs {
		if u.GetKind() == "CustomResourceDefinition" {
			crds = append(crds, u)
		} else {
			rest = append(rest, u)
		}
	}
	var names []string
	for _, u := range crds {
		if _, err := c.Apply(ctx, u, kube.ApplyOptions{Force: true}); err != nil {
			return fmt.Errorf("applying CRD %s: %w", u.GetName(), err)
		}
		names = append(names, u.GetName())
	}
	if err := c.WaitForCRDs(ctx, names, 2*time.Minute); err != nil {
		return err
	}
	for _, u := range rest {
		m, err := c.Mapping(u.GroupVersionKind())
		if err != nil {
			return fmt.Errorf("%s %s: %w", u.GetKind(), u.GetName(), err)
		}
		if m.Scope.Name() == meta.RESTScopeNameNamespace && u.GetNamespace() == "" {
			u.SetNamespace(namespace)
		}
		if namespace != upstreamNS {
			subjects, _, _ := unstructured.NestedSlice(u.Object, "subjects")
			for _, s := range subjects {
				if sm, ok := s.(map[string]any); ok && sm["namespace"] == upstreamNS {
					sm["namespace"] = namespace
				}
			}
			if subjects != nil {
				_ = unstructured.SetNestedSlice(u.Object, subjects, "subjects")
			}
		}
		if _, err := c.Apply(ctx, u, kube.ApplyOptions{Force: true}); err != nil {
			return fmt.Errorf("applying %s %s: %w", u.GetKind(), u.GetName(), err)
		}
	}
	return nil
}

// settingsFieldManager owns the keys gitopsify adds to upstream objects.
const settingsFieldManager = "gitopsify-settings"

func applyFile(ctx context.Context, c *kube.Client, path, fieldManager string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, u := range helm.ManifestObjects(string(data)) {
		if _, err := c.Apply(ctx, u, kube.ApplyOptions{Force: true, FieldManager: fieldManager}); err != nil {
			return fmt.Errorf("applying %s %s from %s: %w", u.GetKind(), u.GetName(), path, err)
		}
	}
	return nil
}

func restart(ctx context.Context, c *kube.Client, ns, name string) error {
	patch := fmt.Sprintf(`{"spec":{"template":{"metadata":{"annotations":{"kubectl.kubernetes.io/restartedAt":%q}}}}}`, time.Now().Format(time.RFC3339))
	_, err := c.Kubernetes.AppsV1().Deployments(ns).Patch(ctx, name, types.StrategicMergePatchType, []byte(patch), metav1.PatchOptions{FieldManager: kube.FieldManager})
	if apierrors.IsNotFound(err) {
		return nil
	}
	return err
}

func waitReady(ctx context.Context, c *kube.Client, ns string, deployments, statefulSets []string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for {
		var pending []string
		for _, d := range deployments {
			dep, err := c.Kubernetes.AppsV1().Deployments(ns).Get(ctx, d, metav1.GetOptions{})
			if err != nil || !deploymentReady(dep) {
				pending = append(pending, "deployment/"+d)
			}
		}
		for _, s := range statefulSets {
			sts, err := c.Kubernetes.AppsV1().StatefulSets(ns).Get(ctx, s, metav1.GetOptions{})
			if err != nil || !statefulSetReady(sts) {
				pending = append(pending, "statefulset/"+s)
			}
		}
		if len(pending) == 0 {
			return nil
		}
		if time.Now().After(deadline) {
			msg := fmt.Sprintf("timed out after %s waiting for %s in namespace %s", timeout, strings.Join(pending, ", "), ns)
			if why := podProblems(ctx, c, ns); why != "" {
				msg += ": " + why
			}
			return errors.New(msg)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(3 * time.Second):
		}
	}
}

// podProblems describes the pods of a namespace that aren't running and
// ready: image pulls that fail, crash loops, pods that can't be scheduled.
func podProblems(ctx context.Context, c *kube.Client, ns string) string {
	pods, err := c.Kubernetes.CoreV1().Pods(ns).List(ctx, metav1.ListOptions{})
	if err != nil {
		return ""
	}
	var out []string
	for _, p := range pods.Items {
		var why []string
		for _, cond := range p.Status.Conditions {
			if cond.Type == corev1.PodScheduled && cond.Status != corev1.ConditionTrue && cond.Message != "" {
				why = append(why, "not scheduled: "+cond.Message)
			}
		}
		for _, cs := range append(p.Status.InitContainerStatuses, p.Status.ContainerStatuses...) {
			switch {
			case cs.State.Waiting != nil && cs.State.Waiting.Reason == "ContainerCreating":
				why = append(why, cs.Name+" still being created (pulling its image? kubelet pulls one image at a time, so slow registries add up)")
			case cs.State.Waiting != nil && cs.State.Waiting.Reason != "" && cs.State.Waiting.Reason != "PodInitializing":
				why = append(why, fmt.Sprintf("%s %s: %s", cs.Name, cs.State.Waiting.Reason, cs.State.Waiting.Message))
			case cs.LastTerminationState.Terminated != nil && cs.RestartCount > 0:
				t := cs.LastTerminationState.Terminated
				why = append(why, fmt.Sprintf("%s restarted %d times, last %s (exit %d)", cs.Name, cs.RestartCount, t.Reason, t.ExitCode))
			case !cs.Ready && cs.State.Running != nil:
				why = append(why, cs.Name+" running but not ready")
			}
		}
		if len(why) > 0 {
			out = append(out, p.Name+": "+strings.Join(why, "; "))
		}
	}
	sort.Strings(out)
	if len(out) > 5 {
		out = append(out[:5], fmt.Sprintf("and %d more", len(out)-5))
	}
	return strings.Join(out, " | ")
}

// deploymentReady reports whether a rollout is complete, as kubectl rollout
// status does. While an update can't start its new pod, the old one is still
// available.
func deploymentReady(d *appsv1.Deployment) bool {
	n, s := replicas(d.Spec.Replicas), d.Status
	return s.ObservedGeneration >= d.Generation && s.UpdatedReplicas >= n && s.Replicas <= s.UpdatedReplicas && s.AvailableReplicas >= n
}

func statefulSetReady(d *appsv1.StatefulSet) bool {
	n, s := replicas(d.Spec.Replicas), d.Status
	return s.ObservedGeneration >= d.Generation && s.UpdatedReplicas >= n && s.ReadyReplicas >= n
}

func replicas(r *int32) int32 {
	if r == nil {
		return 1
	}
	return *r
}
