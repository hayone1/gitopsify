package render

import (
	"path"
	"strings"
)

// protectManaged stops a run from dropping what this repository already
// deployed. After a takeover the source's objects are managed by the
// repository's own apps, and the rule for managed objects excludes them:
// without their files, the GitOps tool would delete them.
func (r *renderer) protectManaged(l layout) {
	for _, o := range r.inv.Objects {
		if !o.Excluded || !strings.HasPrefix(o.Reason, "already-gitops-managed") {
			continue
		}
		app, _, _ := strings.Cut(o.Live.GetAnnotations()["argocd.argoproj.io/tracking-id"], ":")
		if app == "" {
			app = o.Live.GetLabels()["argocd.argoproj.io/instance"]
		}
		if _, name, ok := strings.Cut(app, "_"); ok { // apps in any namespace
			app = name
		}
		kustomization := o.Live.GetLabels()["kustomize.toolkit.fluxcd.io/name"]
		for _, env := range l.envs {
			var files []string
			if name, ok := strings.CutPrefix(app, env.Name+"-"); ok {
				dir := l.envDir("argocd", env.Name)
				files = append(files, path.Join(dir, "apps", name+".yaml"), path.Join(dir, "config", name+".json"))
				if name == "all" {
					files = append(files, path.Join(dir, "all", "kustomization.yaml"))
				}
			}
			if kustomization != "" {
				name := strings.TrimPrefix(kustomization, r.cfg.Output.Flux.Name+"-")
				files = append(files, path.Join("clusters", env.Name, "apps", name+".yaml"))
			}
			for _, f := range files {
				r.tree.Protect(l.file(f), "this repository's own apps manage objects in the source cluster, which are skipped by default, "+
					"so the GitOps tool could delete them. To export them again, use --include-managed. To write the output without them, use --force")
			}
		}
	}
}
