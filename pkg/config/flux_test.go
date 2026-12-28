package config

import (
	"strings"
	"testing"
)

func TestExistingFlux(t *testing.T) {
	no := false
	flux := func(f Flux) *Config {
		c := New()
		c.Output.Tool, c.Output.Repo.URL, c.Output.Flux = ToolFlux, "https://example.com/gitops.git", f
		c.Secrets.SOPS.DecryptionSecret = ""
		c.Default()
		return c
	}
	c := flux(Flux{Install: &no, Namespace: "fluxcd"})
	if err := c.Validate(); err != nil {
		t.Error(err)
	}
	if f := c.Output.Flux; f.Name != "gitopsify" || f.SecretName != "gitopsify" || c.Secrets.SOPS.DecryptionSecret != "gitopsify-sops-keys" {
		t.Errorf("names: %+v, %s", f, c.Secrets.SOPS.DecryptionSecret)
	}
	// A configuration that v0.3.0-rc.2 saved names the Secrets of the Flux it installs.
	if c := flux(Flux{Install: &no, Namespace: "flux-system", SecretName: "flux-system"}); c.Output.Flux.SecretName != "gitopsify" {
		t.Errorf("secretName = %s", c.Output.Flux.SecretName)
	}
	if c := flux(Flux{Install: &no, Name: "team-a"}); c.Output.Flux.SecretName != "team-a" || c.Secrets.SOPS.DecryptionSecret != "team-a-sops-keys" {
		t.Errorf("names: %+v, %s", c.Output.Flux, c.Secrets.SOPS.DecryptionSecret)
	}
	for want, f := range map[string]Flux{
		"output.flux.name can't be flux-system":      {Install: &no, Name: "flux-system"},
		"output.flux.name can only be changed":       {Name: "gitopsify"},
		"output.flux.namespace must be flux-system":  {Namespace: "fluxcd"},
		"output.flux.name must be a DNS label of at": {Install: &no, Name: strings.Repeat("a", 41)},
	} {
		if err := flux(f).Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want %q", err, want)
		}
	}
	// The saved configuration leaves out names that follow the mode.
	b, err := c.Marshal()
	if err != nil || strings.Contains(string(b), "secretName") || strings.Contains(string(b), "decryptionSecret") {
		t.Errorf("saved: %v\n%s", err, b)
	}
}
