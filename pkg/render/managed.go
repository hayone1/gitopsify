package render

import (
	"errors"
	"fmt"
	"path"
	"strings"

	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/group"
	"github.com/hayone1/gitopsify/pkg/model"
)

// ErrOwnApps is returned by Tree.Write for a run that would remove what the
// repository's own apps deploy.
var ErrOwnApps = errors.New("the source cluster gets these objects from this repository, and objects that Argo CD or Flux manages are skipped by default")

// guardOwnApps stops a run from dropping what this repository deployed to the
// source cluster. After a takeover the source's objects are managed by the
// repository's own apps, and the rule for managed objects excludes them:
// without their files, the GitOps tool would delete them.
func (r *renderer) guardOwnApps(l layout) {
	// The excluded objects by the app that manages them.
	managed := map[string][]*model.Object{}
	for _, o := range r.inv.Objects {
		if !o.Excluded || !strings.HasPrefix(o.Reason, "already-gitops-managed") {
			continue
		}
		if m := r.manager(o); m != "" {
			managed[m] = append(managed[m], o)
		}
	}
	if len(managed) == 0 {
		return
	}
	apps := l.file("apps") + "/"
	r.tree.Guard(func(removed map[string]bool) error {
		for p := range removed {
			rest, ok := strings.CutPrefix(p, apps)
			name, file, isApp := strings.Cut(rest, "/")
			if !ok || !isApp {
				continue
			}
			for _, env := range l.envs {
				for _, o := range managed[r.appOf(env, name)] {
					if !generatedFrom(path.Base(file), o) {
						continue
					}
					return fmt.Errorf("%w: this run would remove %s, for example, and the GitOps tool could then delete the object. "+
						"To export them again, use scope.includeAlreadyManaged (--include-managed), and exclude what other repositories manage. To remove them, use --force", ErrOwnApps, p)
				}
			}
		}
		return nil
	})
}

// manager names the Argo CD application or Flux Kustomization that an object
// belongs to, as appOf does.
func (r *renderer) manager(o *model.Object) string {
	a, l := o.Live.GetAnnotations(), o.Live.GetLabels()
	switch r.cfg.Output.Tool {
	case config.ToolArgoCD:
		app, _, _ := strings.Cut(a["argocd.argoproj.io/tracking-id"], ":")
		if app == "" {
			app = l["argocd.argoproj.io/instance"]
		}
		if _, name, ok := strings.Cut(app, "_"); ok { // apps in any namespace
			app = name
		}
		return app
	case config.ToolFlux:
		if l["kustomize.toolkit.fluxcd.io/namespace"] == r.cfg.Output.Flux.Namespace {
			return l["kustomize.toolkit.fluxcd.io/name"]
		}
	}
	return ""
}

// appOf is the name of the Argo CD application or Flux Kustomization that
// deploys an app.
func (r *renderer) appOf(env config.Environment, app string) string {
	if r.cfg.Output.Tool == config.ToolFlux {
		return group.FluxName(r.cfg.Output.Flux, app)
	}
	if r.cfg.Output.ArgoCD.Pattern == config.PatternSingle {
		app = "all"
	}
	return group.Name(env.Name + "-" + app)
}

// generatedFrom reports whether a removed file of an app is one that the
// object came from: its manifest, or the values of the chart that renders it.
func generatedFrom(file string, o *model.Object) bool {
	if file == "values.yaml" || file == "helmrelease.yaml" {
		return true
	}
	name := fileName(&model.Object{Ref: o.Ref, Namespaced: o.Namespaced}, &model.App{Namespace: o.Ref.Namespace})
	return file == name || file == fileName(&model.Object{Ref: o.Ref, Namespaced: o.Namespaced}, &model.App{})
}
