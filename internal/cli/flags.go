package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"go.opentelemetry.io/otel/trace"

	"github.com/hayone1/gitopsify/internal/telemetry"
	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/discovery"
	"github.com/hayone1/gitopsify/pkg/kube"
	"github.com/hayone1/gitopsify/pkg/pipeline"
)

// DefaultConfigFile is read when --config is not given and it exists.
const DefaultConfigFile = "gitopsify.yaml"

// Environment variables that hold bearer tokens, so they don't show up in
// process listings.
const (
	envSourceToken = "GITOPSIFY_TOKEN"
	envTargetToken = "GITOPSIFY_TARGET_TOKEN"
)

// options holds every flag; each command registers the groups it uses.
type options struct {
	span       trace.Span // the command's, when telemetry is on
	configFile string
	noInput    bool
	noColor    bool
	quiet      bool

	source accessFlags
	target accessFlags

	fromFiles []string

	// scope
	namespaces, excludeNamespaces []string
	selector                      string
	resources                     []string
	noDeps                        bool
	kinds, excludeKinds           []string
	clusterScoped                 string
	disableRules                  []string
	includeManaged                bool
	excludeApps                   []string

	// helm
	helmMode    string
	helmRepos   []string
	artifactHub bool

	// clean, group, order
	cleanStrategy string
	groupBy       string
	groupLabel    string
	noOrder       bool
	waves         []string
	dependsOn     []string

	// secrets
	secrets      string
	allowPlain   bool
	sopsAge      []string
	sealedCert   string
	esoStore     string
	esoStoreKind string

	// transforms
	replace, imageMap, storageClassMap, ingressClassMap, namespaceMap []string

	// output
	output      string
	tool        string
	pattern     string
	layout      string
	repoURL     string
	revision    string
	repoPath    string
	envs        []string
	adopt       bool
	force       bool
	keep        []string
	existing    string
	edited      string
	unmanaged   string
	argoVersion string
	fluxVersion string
	fluxExists  bool
	fluxName    string
	fluxNS      string
	project     string
	noAutoSync  bool
	interactive bool
}

// Flag groups shown as separate sections in --help.
const (
	groupScope     = "Scope"
	groupHelm      = "Helm"
	groupShape     = "Cleaning, grouping and ordering"
	groupTransform = "Environment transforms"
	groupSecrets   = "Secrets"
	groupOutput    = "Output"
	groupGit       = "Git"
	groupSource    = "Source cluster access"
	groupTarget    = "Target cluster access"
	groupBootstrap = "Bootstrap"
)

const groupAnnotation = "gitopsify_group"

// inGroup puts flags into a --help section.
func inGroup(fs *pflag.FlagSet, group string, names ...string) {
	for _, n := range names {
		_ = fs.SetAnnotation(n, groupAnnotation, []string{group})
	}
}

// accessFlags are the kubectl-style flags that say how to reach a cluster.
type accessFlags struct {
	prefix                       string
	kubeconfig, context          string
	server, token, tokenFile     string
	ca, cert, key, tlsServerName string
	proxyURL, as, asUID, timeout string
	asGroups                     []string
	insecure, inCluster          bool
	// tokenEnv holds a token when --token isn't given; what and group
	// describe the flags in --help.
	tokenEnv, what, group string
}

func (a *accessFlags) add(fs *pflag.FlagSet) {
	p, w := a.prefix, a.what
	fs.StringVar(&a.kubeconfig, p+"kubeconfig", "", "kubeconfig of the "+w+", or several files separated like in $KUBECONFIG")
	fs.StringVar(&a.context, p+"context", "", "kubeconfig context of the "+w+" (default: the current context)")
	fs.StringVar(&a.server, p+"server", "", "API server URL of the "+w+". Overrides the kubeconfig")
	fs.StringVar(&a.token, p+"token", "", "bearer token for the "+w+" (or $"+a.tokenEnv+"). It is never written to files")
	fs.StringVar(&a.tokenFile, p+"token-file", "", "file that contains a bearer token for the "+w)
	fs.StringVar(&a.cert, p+"client-certificate", "", "client certificate file (PEM) for the "+w)
	fs.StringVar(&a.key, p+"client-key", "", "client key file (PEM) for the "+w)
	fs.StringVar(&a.ca, p+"certificate-authority", "", "CA file (PEM) to verify the API server certificate of the "+w)
	fs.BoolVar(&a.insecure, p+"insecure-skip-tls-verify", false, "do not verify the API server certificate of the "+w+". Only use this for test clusters")
	fs.StringVar(&a.tlsServerName, p+"tls-server-name", "", "server name to expect in the API server certificate of the "+w)
	fs.StringVar(&a.proxyURL, p+"proxy-url", "", "HTTP, HTTPS or SOCKS5 proxy for the API server of the "+w)
	fs.StringVar(&a.as, p+"as", "", "user to impersonate on the "+w)
	fs.StringArrayVar(&a.asGroups, p+"as-group", nil, "group to impersonate on the "+w+" (repeatable)")
	fs.StringVar(&a.asUID, p+"as-uid", "", "UID to impersonate on the "+w)
	fs.BoolVar(&a.inCluster, p+"in-cluster", false, "use the ServiceAccount of the pod that gitopsify runs in to connect to the "+w)
	fs.StringVar(&a.timeout, p+"request-timeout", "", "timeout for each API request to the "+w+", e.g. 30s")
	inGroup(fs, a.group, a.names()...)
}

func (a *accessFlags) names() []string {
	var out []string
	for _, n := range []string{"kubeconfig", "context", "server", "token", "token-file", "client-certificate", "client-key",
		"certificate-authority", "insecure-skip-tls-verify", "tls-server-name", "proxy-url", "as", "as-group", "as-uid",
		"in-cluster", "request-timeout"} {
		out = append(out, a.prefix+n)
	}
	return out
}

// set reports whether any of the access flags was given.
func (a *accessFlags) set(fs *pflag.FlagSet) bool {
	for _, n := range a.names() {
		if f := fs.Lookup(n); f != nil && f.Changed {
			return true
		}
	}
	return false
}

// applyTo copies the given access flags over the configuration.
func (a *accessFlags) applyTo(fs *pflag.FlagSet, acc *config.Access) {
	set := func(n string) bool { f := fs.Lookup(a.prefix + n); return f != nil && f.Changed }
	str := func(n string, dst *string, v string) {
		if set(n) {
			*dst = v
		}
	}
	str("kubeconfig", &acc.Kubeconfig, a.kubeconfig)
	str("context", &acc.Context, a.context)
	str("server", &acc.APIServer, a.server)
	str("token-file", &acc.TokenFile, a.tokenFile)
	str("client-certificate", &acc.ClientCertificate, a.cert)
	str("client-key", &acc.ClientKey, a.key)
	str("certificate-authority", &acc.CertificateAuthority, a.ca)
	str("tls-server-name", &acc.TLSServerName, a.tlsServerName)
	str("proxy-url", &acc.ProxyURL, a.proxyURL)
	str("as", &acc.Impersonate, a.as)
	str("as-uid", &acc.ImpersonateUID, a.asUID)
	str("request-timeout", &acc.Timeout, a.timeout)
	if set("as-group") {
		acc.ImpersonateGroups = a.asGroups
	}
	if set("insecure-skip-tls-verify") {
		acc.InsecureSkipTLSVerify = a.insecure
	}
	if set("in-cluster") {
		acc.InCluster = a.inCluster
	}
	// A flag overrides the configuration, including the setting it can't
	// be combined with (the configuration's other half goes).
	if set("certificate-authority") {
		acc.InsecureSkipTLSVerify = false
	}
	if set("insecure-skip-tls-verify") && a.insecure {
		acc.CertificateAuthority = ""
	}
	if set("in-cluster") && a.inCluster {
		acc.Kubeconfig, acc.Context = "", ""
	}
	if (set("context") || set("kubeconfig")) && !set("in-cluster") {
		acc.InCluster = false
	}
	if set("token-file") {
		acc.Token = ""
	}
	// Flag, then environment, then configuration.
	switch {
	case set("token"):
		acc.Token, acc.TokenFile = a.token, ""
	case !set("token-file") && os.Getenv(a.tokenEnv) != "":
		acc.Token, acc.TokenFile = os.Getenv(a.tokenEnv), ""
	}
}

func (o *options) addGlobal(fs *pflag.FlagSet) {
	fs.StringVarP(&o.configFile, "config", "c", "", "configuration file (default ./gitopsify.yaml if it exists)")
	fs.BoolVar(&o.noInput, "no-input", false, "disable prompts, and fail if input is needed")
	fs.BoolVar(&o.noColor, "no-color", false, "disable colors. You can also set $NO_COLOR")
	fs.BoolVarP(&o.quiet, "quiet", "q", false, "only print results and errors")
	o.source = accessFlags{what: "source cluster", group: groupSource, tokenEnv: envSourceToken}
	o.source.add(fs)
}

// addTarget registers the access flags of the environment a command acts on.
func (o *options) addTarget(fs *pflag.FlagSet) {
	o.target = accessFlags{prefix: "target-", what: "target cluster", group: groupTarget, tokenEnv: envTargetToken}
	o.target.add(fs)
}

func (o *options) addScope(fs *pflag.FlagSet) {
	fs.StringArrayVar(&o.fromFiles, "from-file", nil, "read the source objects from YAML or JSON files or directories instead of a cluster, e.g. the output of kubectl get -A -o yaml. Use \"-\" for stdin (repeatable)")
	fs.StringSliceVarP(&o.namespaces, "namespace", "n", nil, "migrate only these namespaces (globs, repeatable)")
	fs.StringSliceVar(&o.excludeNamespaces, "exclude-namespace", nil, "skip these namespaces (globs, repeatable)")
	fs.StringVarP(&o.selector, "selector", "l", "", "migrate objects that match this label selector, and their dependencies")
	fs.StringArrayVarP(&o.resources, "resource", "r", nil, "migrate specific objects and their dependencies, as kind[.group]/[namespace/]name or helm/namespace/release (repeatable)")
	fs.BoolVar(&o.noDeps, "no-deps", false, "do not add dependencies when using --resource or --selector")
	fs.StringSliceVar(&o.kinds, "kind", nil, "migrate only these kinds, e.g. Deployment, ingress.networking.k8s.io or svc (repeatable)")
	fs.StringSliceVar(&o.excludeKinds, "exclude-kind", nil, "skip these kinds (repeatable)")
	fs.StringVar(&o.clusterScoped, "cluster-scoped", "", "cluster-scoped objects to migrate: auto, all or none")
	fs.StringSliceVar(&o.disableRules, "disable-rule", nil, "disable a built-in exclusion rule, or \"*\" for all. Run \"gitopsify rules\" to list them (repeatable)")
	fs.BoolVar(&o.includeManaged, "include-managed", false, "also migrate objects that Argo CD or Flux already manages")
	fs.StringSliceVar(&o.excludeApps, "exclude-app", nil, "skip these apps after grouping (globs, repeatable)")
	inGroup(fs, groupScope, "from-file", "namespace", "exclude-namespace", "selector", "resource", "no-deps", "kind",
		"exclude-kind", "cluster-scoped", "disable-rule", "include-managed", "exclude-app")

	fs.StringVar(&o.helmMode, "helm-mode", "", "how to export Helm releases: auto, chart, vendor or manifests")
	fs.StringArrayVar(&o.helmRepos, "helm-repo", nil, "repository of a chart, as chart=https://... or chart=oci://... (repeatable)")
	fs.BoolVar(&o.artifactHub, "artifacthub", false, "search Artifact Hub for charts with an unknown repository")
	inGroup(fs, groupHelm, "helm-mode", "helm-repo", "artifacthub")

	fs.StringVar(&o.cleanStrategy, "clean", "", "cleaning strategy: auto, managed-fields, heuristic or minimal")
	fs.StringVar(&o.groupBy, "group-by", "", "how to group objects into apps: namespace, label or single")
	fs.StringVar(&o.groupLabel, "group-label", "", "label to use with --group-by label (default app.kubernetes.io/part-of)")
	fs.BoolVar(&o.noOrder, "no-order", false, "do not order apps with sync waves or dependsOn")
	fs.StringArrayVar(&o.waves, "wave", nil, "wave of an app, as app=N (globs, repeatable)")
	fs.StringArrayVar(&o.dependsOn, "depends-on", nil, "dependencies of an app, as app=dep1,dep2 (repeatable)")
	inGroup(fs, groupShape, "clean", "group-by", "group-label", "no-order", "wave", "depends-on")

	fs.StringArrayVar(&o.replace, "replace", nil, "replace a string in all objects and Helm values, as from=to (repeatable)")
	fs.StringArrayVar(&o.imageMap, "image-registry", nil, "replace an image prefix, as from=to, e.g. test.azurecr.io=uat.azurecr.io (repeatable)")
	fs.StringArrayVar(&o.storageClassMap, "storage-class", nil, "replace a StorageClass, as from=to (repeatable)")
	fs.StringArrayVar(&o.ingressClassMap, "ingress-class", nil, "replace an IngressClass, as from=to (repeatable)")
	fs.StringArrayVar(&o.namespaceMap, "namespace-map", nil, "rename a namespace, as from=to (repeatable)")
	inGroup(fs, groupTransform, "replace", "image-registry", "storage-class", "ingress-class", "namespace-map")

	complete(fs, "cluster-scoped", "auto", "all", "none")
	complete(fs, "helm-mode", config.HelmAuto, config.HelmChart, config.HelmVendor, config.HelmManifests)
	complete(fs, "clean", config.CleanAuto, config.CleanManagedFields, config.CleanHeuristic, config.CleanMinimal)
	complete(fs, "group-by", config.GroupByNamespace, config.GroupByLabel, config.GroupSingle)
	complete(fs, "disable-rule", append(ruleNames(), "*")...)
}

func (o *options) addSecrets(fs *pflag.FlagSet) {
	fs.StringVar(&o.secrets, "secrets", "", "how to handle Secrets: skip, local, plain, sops, sealed-secrets or external-secrets")
	fs.BoolVar(&o.allowPlain, "allow-plain-secrets", false, "allow --secrets plain, which writes Secrets without encryption")
	fs.StringSliceVar(&o.sopsAge, "sops-age", nil, "age recipient for --secrets sops (repeatable)")
	fs.StringVar(&o.sealedCert, "sealed-secrets-cert", "", "certificate file of the sealed-secrets controller (default: fetched from the cluster of the environment)")
	fs.StringVar(&o.esoStore, "eso-store", "", "name of the SecretStore for --secrets external-secrets")
	fs.StringVar(&o.esoStoreKind, "eso-store-kind", "", "kind of the store: SecretStore or ClusterSecretStore")
	inGroup(fs, groupSecrets, "secrets", "allow-plain-secrets", "sops-age", "sealed-secrets-cert", "eso-store", "eso-store-kind")
	complete(fs, "secrets", config.SecretsSkip, config.SecretsLocal, config.SecretsPlain, config.SecretsSOPS, config.SecretsSealedSecrets, config.SecretsExternalSecrets)
	complete(fs, "eso-store-kind", "SecretStore", "ClusterSecretStore")
}

func (o *options) addOutput(fs *pflag.FlagSet) {
	fs.StringVarP(&o.output, "output", "o", "", "output directory (default ./gitops)")
	fs.StringVar(&o.tool, "tool", "", "GitOps tool: none, argocd or flux")
	fs.StringVar(&o.pattern, "pattern", "", "Argo CD pattern: app-of-apps, applicationset or single")
	fs.StringVar(&o.layout, "layout", "", "environment layout: folder-per-env or repo-per-env")
	fs.StringVar(&o.repoURL, "repo-url", "", "URL of the Git repository for the output")
	fs.StringVar(&o.revision, "revision", "", "Git branch (default main)")
	fs.StringVar(&o.repoPath, "repo-path", "", "directory of the output inside the repository")
	fs.StringArrayVar(&o.envs, "env", nil, "target environment, as name or name=context (repeatable)")
	fs.BoolVar(&o.adopt, "adopt", false, "generate sync settings that are safe for a cluster that already runs these objects")
	fs.StringVar(&o.existing, "existing", "", "what to do with objects that already exist in the cluster of an environment: include, skip-owned (skip objects that another tool manages) or skip (default include)")
	fs.BoolVar(&o.force, "force", false, "write to a non-empty directory that gitopsify did not create, overwriting existing files if needed. Also required to remove environments that are no longer generated")
	fs.StringArrayVar(&o.keep, "keep", nil, "output paths that are never written or removed. In globs, * matches within a directory and ** matches across directories (repeatable)")
	fs.StringVar(&o.edited, "edited", "", "what to do with generated files that were changed by hand: overwrite (with a warning), keep or fail (default overwrite)")
	fs.StringVar(&o.unmanaged, "unmanaged", "", "what to do with files at output paths that gitopsify did not write: fail, overwrite or keep (default fail, or overwrite with --force)")
	fs.StringVar(&o.argoVersion, "argocd-version", "", "Argo CD version to install (default "+config.DefaultArgoCDVersion+")")
	fs.StringVar(&o.fluxVersion, "flux-version", "", "Flux version to install (default "+config.DefaultFluxVersion+")")
	fs.BoolVar(&o.fluxExists, "existing-flux", false, "add the apps to a Flux that is already in the cluster instead of installing Flux")
	fs.StringVar(&o.fluxName, "flux-name", "", "with --existing-flux: name of the GitRepository and root Kustomization, and prefix of the Kustomizations of the apps (default gitopsify)")
	fs.StringVar(&o.fluxNS, "flux-namespace", "", "with --existing-flux: namespace of the existing Flux (default flux-system)")
	fs.StringVar(&o.project, "project", "", "Argo CD project (default gitopsify)")
	fs.BoolVar(&o.noAutoSync, "no-auto-sync", false, "do not enable automated sync for Argo CD Applications")
	inGroup(fs, groupOutput, "output", "tool", "pattern", "layout", "repo-url", "revision", "repo-path", "env", "adopt",
		"existing", "force", "keep", "edited", "unmanaged", "argocd-version", "flux-version", "existing-flux", "flux-name", "flux-namespace", "project", "no-auto-sync")
	complete(fs, "edited", config.MergeOverwrite, config.MergeKeep, config.MergeFail)
	complete(fs, "existing", config.ExistingInclude, config.ExistingSkipOwned, config.ExistingSkip)
	complete(fs, "unmanaged", config.MergeFail, config.MergeOverwrite, config.MergeKeep)
	complete(fs, "tool", config.ToolNone, config.ToolArgoCD, config.ToolFlux)
	complete(fs, "pattern", config.PatternAppOfApps, config.PatternApplicationSet, config.PatternSingle)
	complete(fs, "layout", config.LayoutFolderPerEnv, config.LayoutRepoPerEnv)
}

// addEnv registers --env for commands that act on one environment.
func (o *options) addEnv(fs *pflag.FlagSet) {
	fs.StringArrayVar(&o.envs, "env", nil, "environment to use, as name or name=context (default: the first environment)")
	inGroup(fs, groupTarget, "env")
}

// load builds the configuration: the file (if any), then flags that were set.
func (o *options) load(cmd *cobra.Command) (*config.Config, error) {
	cfg := &config.Config{}
	path := o.configFile
	if path == "" {
		if _, err := os.Stat(DefaultConfigFile); err == nil {
			path = DefaultConfigFile
		}
	}
	if path != "" {
		var err error
		if cfg, err = config.Load(path); err != nil {
			return nil, err
		}
		// The gitopsify.yaml an output keeps describes that output: it
		// writes into the folder it sits in (older copies name a folder
		// relative to wherever they were made).
		if dir := filepath.Dir(path); fileExists(filepath.Join(dir, ".gitopsify", "generated.txt")) {
			cfg.Output.Dir = dir
		}
	}
	if err := o.apply(cmd.Flags(), cfg); err != nil {
		return nil, err
	}
	cfg.Default()
	if err := o.applyTarget(cmd.Flags(), cfg); err != nil {
		return nil, err
	}
	return cfg, nil
}

func (o *options) apply(fs *pflag.FlagSet, cfg *config.Config) error {
	set := func(name string) bool { f := fs.Lookup(name); return f != nil && f.Changed }
	o.source.applyTo(fs, &cfg.Source.Access)
	sc := &cfg.Scope
	if set("namespace") {
		sc.Namespaces = o.namespaces
	}
	if set("exclude-namespace") {
		sc.ExcludeNamespaces = o.excludeNamespaces
	}
	if set("selector") {
		sc.LabelSelector = o.selector
	}
	if set("resource") {
		sc.Resources = o.resources
	}
	if set("no-deps") {
		v := !o.noDeps
		sc.IncludeDependencies = &v
	}
	if set("kind") {
		sc.Kinds = o.kinds
	}
	if set("exclude-kind") {
		sc.ExcludeKinds = o.excludeKinds
	}
	if set("cluster-scoped") {
		sc.ClusterScoped = o.clusterScoped
	}
	if set("disable-rule") {
		sc.DisableDefaultRules = append(sc.DisableDefaultRules, o.disableRules...)
	}
	if set("include-managed") {
		sc.IncludeAlreadyManaged = o.includeManaged
	}
	if set("exclude-app") {
		sc.ExcludeApps = append(sc.ExcludeApps, o.excludeApps...)
	}
	if set("helm-mode") {
		cfg.Helm.Mode = o.helmMode
	}
	if set("helm-repo") {
		if cfg.Helm.Repositories == nil {
			cfg.Helm.Repositories = map[string]string{}
		}
		for _, kv := range o.helmRepos {
			k, v, err := pair("--helm-repo", kv)
			if err != nil {
				return err
			}
			cfg.Helm.Repositories[k] = v
		}
	}
	if set("artifacthub") && o.artifactHub {
		if cfg.Helm.Resolvers == nil {
			cfg.Helm.Resolvers = []string{"local"}
		}
		cfg.Helm.Resolvers = append(cfg.Helm.Resolvers, "artifacthub")
	}
	if set("clean") {
		cfg.Clean.Strategy = o.cleanStrategy
	}
	if set("group-by") {
		cfg.Grouping.By = o.groupBy
	}
	if set("group-label") {
		cfg.Grouping.Label = o.groupLabel
	}
	if set("no-order") {
		v := !o.noOrder
		cfg.Ordering.Enabled = &v
	}
	if set("wave") {
		if cfg.Ordering.Waves == nil {
			cfg.Ordering.Waves = map[string]int{}
		}
		for _, kv := range o.waves {
			k, v, err := pair("--wave", kv)
			if err != nil {
				return err
			}
			n, err := strconv.Atoi(v)
			if err != nil {
				return fmt.Errorf("--wave %s: %q is not a number", kv, v)
			}
			cfg.Ordering.Waves[k] = n
		}
	}
	if set("depends-on") {
		if cfg.Ordering.DependsOn == nil {
			cfg.Ordering.DependsOn = map[string][]string{}
		}
		for _, kv := range o.dependsOn {
			k, v, err := pair("--depends-on", kv)
			if err != nil {
				return err
			}
			cfg.Ordering.DependsOn[k] = append(cfg.Ordering.DependsOn[k], strings.Split(v, ",")...)
		}
	}
	if err := o.applyTransforms(set, cfg); err != nil {
		return err
	}
	if set("secrets") {
		cfg.Secrets.Strategy = o.secrets
	}
	if set("allow-plain-secrets") {
		cfg.Secrets.AllowPlain = o.allowPlain
	}
	if set("sops-age") {
		cfg.Secrets.SOPS.Age = o.sopsAge
	}
	if set("sealed-secrets-cert") {
		cfg.Secrets.SealedSecrets.CertFile = o.sealedCert
	}
	if set("eso-store") {
		cfg.Secrets.ExternalSecrets.StoreName = o.esoStore
	}
	if set("eso-store-kind") {
		cfg.Secrets.ExternalSecrets.StoreKind = o.esoStoreKind
	}
	out := &cfg.Output
	if set("output") {
		out.Dir = config.ExpandHome(o.output)
	}
	if set("tool") {
		out.Tool = o.tool
	}
	if set("pattern") {
		out.ArgoCD.Pattern = o.pattern
	}
	if set("layout") {
		out.Layout = o.layout
	}
	if set("repo-url") {
		out.Repo.URL = o.repoURL
	}
	if set("revision") {
		out.Repo.Revision = o.revision
	}
	if set("repo-path") {
		out.Repo.Path = o.repoPath
	}
	if set("argocd-version") {
		out.ArgoCD.Version = o.argoVersion
	}
	if set("flux-version") {
		out.Flux.Version = o.fluxVersion
	}
	for _, f := range []string{"existing-flux", "flux-name", "flux-namespace"} {
		if set(f) && out.Tool != config.ToolFlux {
			return fmt.Errorf("--%s needs --tool flux", f)
		}
	}
	if set("existing-flux") {
		v := !o.fluxExists
		out.Flux.Install = &v
	}
	if set("flux-name") {
		out.Flux.Name = o.fluxName
	}
	if set("flux-namespace") {
		out.Flux.Namespace = o.fluxNS
	}
	if set("project") {
		out.ArgoCD.Project = o.project
	}
	if set("no-auto-sync") {
		v := !o.noAutoSync
		out.ArgoCD.AutoSync = &v
	}
	if set("adopt") {
		cfg.Adopt.Enabled = o.adopt
	}
	if set("existing") {
		cfg.Adopt.Existing = o.existing
	}
	if set("keep") || set("edited") || set("unmanaged") {
		if out.Merge == nil {
			out.Merge = &config.Merge{}
		}
		if set("keep") {
			for _, k := range o.keep {
				if !slices.Contains(out.Merge.Keep, k) {
					out.Merge.Keep = append(out.Merge.Keep, k)
				}
			}
		}
		if set("edited") {
			out.Merge.Edited = o.edited
		}
		if set("unmanaged") {
			out.Merge.Unmanaged = o.unmanaged
		}
	}
	// --env defines environments on commands that generate; elsewhere it
	// selects one (see envName).
	if set("env") && fs.Lookup("tool") != nil {
		var envs []config.Environment
		seen := map[string]bool{}
		for _, e := range o.envs {
			name, ctx, _ := strings.Cut(e, "=")
			if seen[name] {
				return fmt.Errorf("--env %s is given twice", name)
			}
			seen[name] = true
			env := config.Environment{Name: name}
			if existing, err := cfg.Env(name); err == nil {
				env = *existing
			}
			if ctx != "" {
				env.Cluster.Context = ctx
			}
			envs = append(envs, env)
		}
		cfg.Environments = envs
	}
	return nil
}

// applyTarget copies the --target-* flags of generating commands onto their
// only environment. Commands acting on one environment apply them in envName.
func (o *options) applyTarget(fs *pflag.FlagSet, cfg *config.Config) error {
	if o.target.prefix == "" || fs.Lookup("tool") == nil {
		return nil
	}
	if len(cfg.Environments) != 1 {
		if o.target.set(fs) {
			return errors.New("--target-* flags need exactly one environment; set the others' access in gitopsify.yaml (environments[].cluster)")
		}
		return nil
	}
	o.target.applyTo(fs, &cfg.Environments[0].Cluster.Access)
	return nil
}

func (o *options) applyTransforms(set func(string) bool, cfg *config.Config) error {
	for _, f := range []struct {
		flag, typ string
		values    []string
	}{
		{"replace", "replace", o.replace},
		{"image-registry", "image", o.imageMap},
		{"storage-class", "storageClass", o.storageClassMap},
		{"ingress-class", "ingressClass", o.ingressClassMap},
		{"namespace-map", "namespace", o.namespaceMap},
	} {
		if !set(f.flag) {
			continue
		}
		m := map[string]string{}
		for _, kv := range f.values {
			k, v, err := pair("--"+f.flag, kv)
			if err != nil {
				return err
			}
			switch f.typ {
			case "replace", "image":
				cfg.Transforms = append(cfg.Transforms, config.Transform{Type: f.typ, From: k, To: v})
			default:
				m[k] = v
			}
		}
		if len(m) > 0 {
			cfg.Transforms = append(cfg.Transforms, config.Transform{Type: f.typ, Map: m})
		}
	}
	return nil
}

func pair(flag, kv string) (string, string, error) {
	k, v, ok := strings.Cut(kv, "=")
	if !ok || k == "" {
		return "", "", fmt.Errorf("%s %q: expected key=value", flag, kv)
	}
	return k, v, nil
}

// connectOptions are the options of every cluster connection.
func (o *options) connectOptions() kube.ConnectOptions {
	return kube.ConnectOptions{NoInput: !o.ui().Interactive, WrapTransport: telemetry.Transport}
}

// pipelineOptions returns the pipeline options for the source: a cluster, or
// the --from-file objects.
func (o *options) pipelineOptions(cfg *config.Config, log func(string, ...any)) (pipeline.Options, error) {
	opts := pipeline.Options{Config: cfg, Log: log, Version: Version, Connect: o.connectOptions()}
	if len(o.fromFiles) > 0 {
		objs, err := discovery.ReadObjects(o.fromFiles)
		if err != nil {
			return opts, err
		}
		if len(objs) == 0 {
			return opts, fmt.Errorf("no Kubernetes objects found in %s", strings.Join(o.fromFiles, ", "))
		}
		opts.Offline = objs
		opts.OfflineName = strings.Join(o.fromFiles, ", ")
	}
	return opts, nil
}

// envName returns the environment a single-environment command acts on, with
// the --target-* flags applied.
func (o *options) envName(cmd *cobra.Command, cfg *config.Config) (*config.Environment, error) {
	if len(o.envs) > 1 {
		return nil, errors.New("--env can be given once for this command")
	}
	e := &cfg.Environments[0]
	if len(o.envs) == 1 {
		name, ctx, _ := strings.Cut(o.envs[0], "=")
		var err error
		if e, err = cfg.Env(name); err != nil {
			// Without configured environments, --env defines the one to use.
			if len(cfg.Environments) != 1 || cfg.Environments[0].Name != "default" {
				return nil, err
			}
			cfg.Environments[0].Name = name
			e = &cfg.Environments[0]
		}
		if ctx != "" {
			e.Cluster.Context = ctx
		}
	}
	if o.target.prefix != "" {
		o.target.applyTo(cmd.Flags(), &e.Cluster.Access)
	}
	if err := e.Cluster.Access.Validate(); err != nil {
		return nil, fmt.Errorf("environment %s: %w", e.Name, err)
	}
	return e, nil
}

// complete records the fixed shell completions of a flag of a flag set;
// registerCompletions attaches them to the command that has the set. (Flags
// of the same name differ between commands: --format, --tool.)
func complete(fs *pflag.FlagSet, name string, values ...string) {
	if completions[fs] == nil {
		completions[fs] = map[string][]string{}
	}
	completions[fs][name] = values
}

var completions = map[*pflag.FlagSet]map[string][]string{}
