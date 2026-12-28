package render

import (
	"strings"
	"testing"

	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"

	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/model"
)

func protectConfig(tool string, change func(*config.Config)) *config.Config {
	cfg := &config.Config{Environments: []config.Environment{{Name: "prod"}}}
	cfg.Output.Tool, cfg.Output.Repo.URL = tool, "https://example.com/gitops.git"
	if change != nil {
		change(cfg)
	}
	cfg.Default()
	return cfg
}

// After a takeover, the repository's own apps manage the source's objects. A
// run that leaves them out must not remove them from the repository.
func TestWriteKeepsWhatItsAppsManage(t *testing.T) {
	existing := false
	for _, c := range []struct {
		name, tool          string
		change              func(*config.Config)
		annotations, labels map[string]string
		protected           bool
	}{
		{"Argo CD", config.ToolArgoCD, nil, map[string]string{"argocd.argoproj.io/tracking-id": "prod-shop:/ConfigMap:shop/a"}, nil, true},
		{"ApplicationSet", config.ToolArgoCD, func(c *config.Config) { c.Output.ArgoCD.Pattern = config.PatternApplicationSet }, map[string]string{"argocd.argoproj.io/tracking-id": "argocd_prod-shop:/ConfigMap:shop/a"}, nil, true},
		{"Flux", config.ToolFlux, nil, nil, map[string]string{"kustomize.toolkit.fluxcd.io/name": "shop", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"}, true},
		{"Flux in another namespace", config.ToolFlux, nil, nil, map[string]string{"kustomize.toolkit.fluxcd.io/name": "shop", "kustomize.toolkit.fluxcd.io/namespace": "team"}, false},
		{"another Kustomization of an existing Flux", config.ToolFlux, func(c *config.Config) { c.Output.Flux.Install = &existing }, nil, map[string]string{"kustomize.toolkit.fluxcd.io/name": "shop", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"}, false},
		{"existing Flux", config.ToolFlux, func(c *config.Config) { c.Output.Flux.Install = &existing }, nil, map[string]string{"kustomize.toolkit.fluxcd.io/name": "gitopsify-shop", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"}, true},
		{"another application", config.ToolArgoCD, nil, map[string]string{"argocd.argoproj.io/tracking-id": "team-shop:/ConfigMap:shop/a"}, nil, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			write := func(managed, force bool) error {
				live := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap",
					"metadata": map[string]any{"name": "a", "namespace": "shop"}}}
				live.SetAnnotations(c.annotations)
				live.SetLabels(c.labels)
				o := &model.Object{Ref: model.RefOf(live), Namespaced: true, Live: live, Out: live.DeepCopy(), App: "shop"}
				inv := &model.Inventory{}
				inv.Add(o)
				if managed {
					o.Exclude("already-gitops-managed", "managed")
				} else {
					inv.Apps = []*model.App{{Name: "shop", Namespace: "shop", Objects: []*model.Object{o}}}
				}
				tree, err := Render(inv, Options{Config: protectConfig(c.tool, c.change)})
				if err != nil {
					t.Fatal(err)
				}
				_, err = tree.Write(dir, WriteOptions{Force: true, IgnoreGuards: force})
				return err
			}
			if err := write(false, false); err != nil {
				t.Fatal(err)
			}
			err := write(true, false)
			if c.protected != (err != nil && strings.Contains(err.Error(), "--include-managed")) {
				t.Errorf("err = %v", err)
			}
			if err := write(true, true); err != nil {
				t.Errorf("with force: %v", err)
			}
		})
	}
}

// Switching between installing Flux and an existing one renames every
// Kustomization, and Flux prunes the old ones.
func TestWriteRefusesAnotherFluxMode(t *testing.T) {
	dir := t.TempDir()
	write := func(install, force bool) error {
		tree, err := Render(&model.Inventory{}, Options{Config: protectConfig(config.ToolFlux, func(c *config.Config) { c.Output.Flux.Install = &install })})
		if err != nil {
			t.Fatal(err)
		}
		_, err = tree.Write(dir, WriteOptions{Force: true, IgnoreGuards: force})
		return err
	}
	for _, c := range []struct{ install, force, ok bool }{
		{true, false, true}, {true, false, true}, {false, false, false}, {false, true, true}, {false, false, true}, {true, false, false},
	} {
		if err := write(c.install, c.force); (err == nil) != c.ok {
			t.Errorf("install %v, force %v: err = %v", c.install, c.force, err)
		}
	}
}

// Another tool can have an app of the same name. Its objects were never in the
// repository, so leaving them out removes nothing.
func TestWriteAllowsOthersAppOfTheSameName(t *testing.T) {
	dir := t.TempDir()
	object := func(name string) *model.Object {
		live := &unstructured.Unstructured{Object: map[string]any{"apiVersion": "v1", "kind": "ConfigMap", "metadata": map[string]any{"name": name, "namespace": "shop"}}}
		return &model.Object{Ref: model.RefOf(live), Namespaced: true, Live: live, Out: live.DeepCopy(), App: "shop"}
	}
	for _, names := range [][]string{{"a", "b"}, {"a"}} { // b was deleted from the cluster
		inv := &model.Inventory{}
		app := &model.App{Name: "shop", Namespace: "shop"}
		for _, n := range names {
			o := object(n)
			inv.Add(o)
			app.Objects = append(app.Objects, o)
		}
		inv.Apps = []*model.App{app}
		theirs := object("theirs")
		theirs.Live.SetLabels(map[string]string{"kustomize.toolkit.fluxcd.io/name": "shop", "kustomize.toolkit.fluxcd.io/namespace": "flux-system"})
		inv.Add(theirs)
		theirs.Exclude("already-gitops-managed", "managed")
		tree, err := Render(inv, Options{Config: protectConfig(config.ToolFlux, nil)})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tree.Write(dir, WriteOptions{Force: true}); err != nil {
			t.Error(err)
		}
	}
}
