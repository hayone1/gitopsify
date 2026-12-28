package cli

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/hayone1/gitopsify/internal/ui"
	"github.com/hayone1/gitopsify/pkg/bootstrap"
	"github.com/hayone1/gitopsify/pkg/config"
	"github.com/hayone1/gitopsify/pkg/filter"
	"github.com/hayone1/gitopsify/pkg/kube"
	"github.com/hayone1/gitopsify/pkg/pipeline"
	"github.com/hayone1/gitopsify/pkg/target"
)

func filterRules() [][2]string {
	var out [][2]string
	for _, r := range filter.DefaultRules() {
		out = append(out, [2]string{r.Name, r.Description})
	}
	return out
}

// targetClient connects to an environment's cluster and checks it answers.
func targetClient(o *options, cfg *config.Config, env *config.Environment) (*kube.Client, error) {
	c, err := pipeline.EnvClient(cfg, env.Name, o.connectOptions())
	if errors.Is(err, pipeline.ErrNoEnvCluster) {
		return nil, fmt.Errorf("environment %s has no cluster to connect to: pass --env %s=<kube-context> (or --target-context, --target-kubeconfig, --target-server), or set environments[].cluster in gitopsify.yaml", env.Name, env.Name)
	}
	if err != nil {
		return nil, err
	}
	if _, err := c.Ping(); err != nil {
		return nil, fmt.Errorf("connecting to environment %s (%s): %w", env.Name, c.Context, err)
	}
	return c, nil
}

func newCheck(o *options) *cobra.Command {
	var format string
	cmd := &cobra.Command{
		Use:   "check",
		Short: "Check that the target cluster is ready",
		Long: `Check that the cluster of an environment is ready for what will be deployed to
it.

The following is checked:
  - the cluster serves every kind and API version, or the CRD is migrated
  - the StorageClasses and IngressClasses that are used exist
  - objects that already exist, and the tool that manages them
  - Helm release records that would become out of date
  - the controllers for SealedSecrets and ExternalSecrets are installed

The command exits with status 1 if a check fails.`,
		Example: "  gitopsify check --env uat\n  gitopsify check --env uat=kind-uat --format json",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkFormat(format); err != nil {
				return err
			}
			cfg, err := o.load(cmd)
			if err != nil {
				return err
			}
			env, err := o.envName(cmd, cfg)
			if err != nil {
				return err
			}
			c, err := targetClient(o, cfg, env)
			if err != nil {
				return err
			}
			u := o.ui()
			popts, err := o.pipelineOptions(cfg, u.Step)
			if err != nil {
				return err
			}
			res, err := pipeline.Generate(cmd.Context(), popts)
			if err != nil {
				return err
			}
			u.Step("checking %s (%s)", c.Context, c.Server)
			findings, err := target.Check(cmd.Context(), res.Inventory, cfg, env, c)
			if err != nil {
				return err
			}
			if format != "table" {
				if err := printReport(u, findings, format); err != nil {
					return err
				}
			} else {
				var rows [][]string
				for _, f := range findings {
					rows = append(rows, []string{u.Colorize(string(f.Severity), string(f.Severity)), f.Check, f.Subject, f.Message})
				}
				u.Table([]string{"Severity", "Check", "Subject", "Message"}, rows)
			}
			errs := 0
			for _, f := range findings {
				if f.Severity == target.SeverityError {
					errs++
				}
			}
			if errs > 0 {
				return &exitError{code: 1, msg: fmt.Sprintf("%d checks failed", errs)}
			}
			u.Success("no blocking problems in %s", env.Name)
			return nil
		},
	}
	o.addScope(cmd.Flags())
	o.addSecrets(cmd.Flags())
	o.addEnv(cmd.Flags())
	o.addTarget(cmd.Flags())
	cmd.Flags().StringVar(&format, "format", "table", "output format: table, json or yaml")
	complete(cmd.Flags(), "format", "table", "json", "yaml")
	return cmd
}

func newDiff(o *options) *cobra.Command {
	var exitCode, showUnchanged, noHelmTemplate bool
	var format string
	cmd := &cobra.Command{
		Use:   "diff",
		Short: "Show what the first sync will change in the target cluster",
		Long: `Show the differences between the generated objects and the objects in the
cluster of an environment. Each object is applied with a server-side dry run,
using a new field manager like Argo CD and Flux do, and the result is compared
with the live object.

Run this command before a takeover. If there are no differences, the first sync
will not change anything.

Helm apps are rendered with "helm template" if helm is installed.`,
		Example: "  gitopsify diff --env prod\n\n  # Fail a CI job if there are differences\n  gitopsify diff --env prod --exit-code",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := checkFormat(format); err != nil {
				return err
			}
			cfg, err := o.load(cmd)
			if err != nil {
				return err
			}
			env, err := o.envName(cmd, cfg)
			if err != nil {
				return err
			}
			c, err := targetClient(o, cfg, env)
			if err != nil {
				return err
			}
			u := o.ui()
			popts, err := o.pipelineOptions(cfg, u.Step)
			if err != nil {
				return err
			}
			res, err := pipeline.Generate(cmd.Context(), popts)
			if err != nil {
				return err
			}
			u.Step("dry-running against %s (%s)", c.Context, c.Server)
			changes, notes, err := target.Diff(cmd.Context(), res.Inventory, cfg, env, c, target.DiffOptions{HelmTemplate: !noHelmTemplate})
			if err != nil {
				return err
			}
			for _, n := range notes {
				u.Warn("%s", n)
			}
			if format != "table" {
				if err := printReport(u, changes, format); err != nil {
					return err
				}
			}
			counts := map[string]int{}
			for _, ch := range changes {
				counts[ch.Action]++
				if format != "table" {
					continue
				}
				switch ch.Action {
				case target.ActionUpdate:
					u.Printf("%s %s %s\n", u.Colorize("warning", "~"), ch.Object, u.Dim("("+ch.App+")"))
					for _, line := range strings.Split(strings.TrimRight(ch.Diff, "\n"), "\n") {
						switch {
						case strings.HasPrefix(line, "+") && !strings.HasPrefix(line, "+++"):
							line = u.Colorize("ok", line)
						case strings.HasPrefix(line, "-") && !strings.HasPrefix(line, "---"):
							line = u.Colorize("error", line)
						}
						u.Printf("    %s\n", line)
					}
				case target.ActionCreate:
					msg := ""
					if ch.Message != "" {
						msg = " " + u.Dim("("+ch.Message+")")
					}
					u.Printf("%s %s %s%s\n", u.Colorize("ok", "+"), ch.Object, u.Dim("("+ch.App+")"), msg)
				case target.ActionError:
					u.Printf("%s %s: %s\n", u.Colorize("error", "✗"), ch.Object, ch.Message)
				case target.ActionUnchanged:
					if showUnchanged {
						u.Printf("  %s %s\n", ch.Object, u.Dim("unchanged"))
					}
				}
			}
			summary := fmt.Sprintf("%d to create, %d to change, %d unchanged, %d errors", counts[target.ActionCreate], counts[target.ActionUpdate], counts[target.ActionUnchanged], counts[target.ActionError])
			if format == "table" {
				u.Heading(summary)
			} else {
				u.Step("%s", summary)
			}
			if counts[target.ActionError] > 0 {
				return &exitError{code: 1}
			}
			if exitCode && counts[target.ActionCreate]+counts[target.ActionUpdate] > 0 {
				return &exitError{code: 2}
			}
			return nil
		},
	}
	o.addScope(cmd.Flags())
	o.addSecrets(cmd.Flags())
	o.addEnv(cmd.Flags())
	o.addTarget(cmd.Flags())
	cmd.Flags().BoolVar(&exitCode, "exit-code", false, "exit with status 2 if the sync would change anything")
	cmd.Flags().BoolVar(&showUnchanged, "show-unchanged", false, "also list unchanged objects")
	cmd.Flags().BoolVar(&noHelmTemplate, "no-helm-template", false, "compare Helm apps using the manifests stored in the Helm release instead of helm template")
	cmd.Flags().StringVar(&format, "format", "table", "output format: table, json or yaml")
	complete(cmd.Flags(), "format", "table", "json", "yaml")
	return cmd
}

func newAdopt(o *options) *cobra.Command {
	var helmRecords, backupDir string
	var dryRun, yes bool
	cmd := &cobra.Command{
		Use:   "adopt",
		Short: "Back up and remove old Helm release records before a takeover",
		Long: `Back up the Helm release records in the cluster of an environment before a
takeover, and optionally delete them.

When Argo CD or plain manifests take over objects that were installed with Helm,
the release records stay in the cluster and become out of date. A later "helm
upgrade" would then conflict with the GitOps tool. By default, the records are
only backed up. Use --helm-records backup-delete to delete them after the
backup. With Flux, the records are kept because HelmReleases reuse them.

Use "generate --adopt" to generate sync settings that are safe for a takeover.`,
		Example: "  gitopsify adopt -o gitops --env prod --helm-records backup-delete",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := o.loadForBootstrap(cmd)
			if err != nil {
				return err
			}
			env, err := o.envName(cmd, cfg)
			if err != nil {
				return err
			}
			switch helmRecords {
			case target.HelmRecordsKeep, target.HelmRecordsBackup, target.HelmRecordsBackupDelete:
			default:
				return fmt.Errorf("--helm-records must be keep, backup or backup-delete")
			}
			if helmRecords == target.HelmRecordsBackupDelete {
				if o.configFile == "" && !fileExists(DefaultConfigFile) {
					// Flux HelmReleases keep using the records: deleting
					// them makes Flux install every release again.
					return fmt.Errorf("--helm-records backup-delete needs to know the GitOps tool that takes over: pass -o <the generated repository> or -c gitopsify.yaml")
				}
				if backupDir == "" {
					return fmt.Errorf("--helm-records backup-delete needs a --backup-dir: the records are deleted only after they are backed up")
				}
			}
			c, err := targetClient(o, cfg, env)
			if err != nil {
				return err
			}
			u := o.ui()
			if helmRecords == target.HelmRecordsBackupDelete && !dryRun && !yes {
				ok, err := u.Confirm(fmt.Sprintf("Delete stale Helm release records in %s?", c.Context), "They are backed up to "+backupDir+" first.", false)
				if err != nil {
					return err
				}
				if !ok {
					return &exitError{code: 1, msg: "not confirmed (pass --yes when running without a terminal)"}
				}
			}
			popts, err := o.pipelineOptions(cfg, u.Step)
			if err != nil {
				return err
			}
			res, err := pipeline.Scan(cmd.Context(), popts)
			if err != nil {
				return err
			}
			out, err := target.Adopt(cmd.Context(), res.Inventory, cfg, env, c, target.AdoptOptions{
				HelmRecords: helmRecords, BackupDir: backupDir, DryRun: dryRun, Log: u.Step,
			})
			if err != nil {
				return err
			}
			prefix := ""
			if dryRun {
				prefix = "(dry run) "
			}
			u.Success("%sbacked up %d, deleted %d Helm release records; kept the records of %d releases", prefix, len(out.BackedUp), len(out.Deleted), len(out.Kept))
			return nil
		},
	}
	o.addScope(cmd.Flags())
	o.addEnv(cmd.Flags())
	o.addTarget(cmd.Flags())
	cmd.Flags().StringVar(&helmRecords, "helm-records", target.HelmRecordsBackup, "what to do with the Helm release records: keep, backup or backup-delete")
	cmd.Flags().StringVar(&backupDir, "backup-dir", filepath.Join(".gitopsify-backup", "helm-records"), "directory to write the backups to")
	cmd.Flags().BoolVar(&dryRun, "dry-run", false, "show what would be backed up and deleted, without doing it")
	cmd.Flags().BoolVarP(&yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().StringVarP(&o.output, "output", "o", "", "directory of the generated repository. Its gitopsify.yaml sets the GitOps tool")
	return cmd
}

type bootstrapFlags struct {
	gitUser     string
	gitToken    string
	sshKey      string
	knownHosts  string
	sopsAgeKey  string
	timeout     time.Duration
	yes         bool
	wait        bool
	waitTimeout time.Duration
	waitFor     string
	replace     bool
}

func (b *bootstrapFlags) add(cmd *cobra.Command) {
	cmd.Flags().StringVar(&b.gitUser, "git-username", "", "username for an HTTPS repository (default git)")
	cmd.Flags().StringVar(&b.gitToken, "git-token", "", "password or token for an HTTPS repository (or $GITOPSIFY_GIT_TOKEN)")
	cmd.Flags().StringVar(&b.sshKey, "ssh-key", "", "private key file for an SSH repository")
	cmd.Flags().StringVar(&b.knownHosts, "known-hosts", "", "known_hosts file for the Git server, e.g. from ssh-keyscan. Required for Flux over SSH, and for Argo CD if the host is not GitHub, GitLab, Bitbucket or Azure DevOps")
	cmd.Flags().StringVar(&b.sopsAgeKey, "sops-age-key", "", "age key file that Flux uses to decrypt SOPS files")
	cmd.Flags().DurationVar(&b.timeout, "timeout", 15*time.Minute, "maximum time to wait for Argo CD or Flux to start, including image pulls")
	cmd.Flags().BoolVarP(&b.yes, "yes", "y", false, "do not ask for confirmation")
	cmd.Flags().BoolVar(&b.wait, "wait", false, "wait until all apps are synced and healthy after the bootstrap")
	cmd.Flags().DurationVar(&b.waitTimeout, "wait-timeout", 20*time.Minute, "maximum time to wait with --wait")
	cmd.Flags().StringVar(&b.waitFor, "wait-for", "healthy", "status to wait for with --wait: healthy, or synced (applied, health is not checked)")
	cmd.Flags().BoolVar(&b.replace, "replace-existing", false, "install over an Argo CD or Flux in the same namespace that gitopsify did not install. A Flux that syncs another repository then deletes the objects that it deployed from there")
	inGroup(cmd.Flags(), groupBootstrap, "replace-existing", "git-username", "git-token", "ssh-key", "known-hosts", "sops-age-key", "timeout", "yes", "wait", "wait-timeout", "wait-for")
	complete(cmd.Flags(), "wait-for", "healthy", "synced")
}

func runBootstrap(cmd *cobra.Command, o *options, u *ui.UI, cfg *config.Config, env *config.Environment, b bootstrapFlags) error {
	c, err := targetClient(o, cfg, env)
	if err != nil {
		return err
	}
	if cfg.Output.Tool == config.ToolNone {
		return fmt.Errorf("--tool none has nothing to bootstrap; apply %s", filepath.Join(envDir(cfg, env.Name), "apply-"+env.Name+".sh"))
	}
	connect := cfg.Output.Tool == config.ToolFlux && !cfg.Output.Flux.Installs()
	if connect && b.replace {
		return fmt.Errorf("--replace-existing can't be used with output.flux.install: false (--existing-flux), which never replaces the existing Flux")
	}
	version, pinned := bootstrap.InstallVersion(cfg, env, envDir(cfg, env.Name))
	if !pinned {
		version += " (the version in the configuration; the repository doesn't name one)"
	}
	question := fmt.Sprintf("Install %s %s into %s and sync %s?", cfg.Output.Tool, version, c.Context, repoURLOf(cfg, env))
	if connect {
		question = fmt.Sprintf("Add %s to the Flux in %s?", repoURLOf(cfg, env), c.Context)
	}
	if err := checkInstall(cmd.Context(), c, cfg, env, b, u.Warn); err != nil {
		return err
	}
	if !b.yes {
		if b.replace {
			u.Warn("--replace-existing: an Argo CD or Flux that is already there is replaced, and Flux deletes what it deployed from another repository")
		}
		ok, err := u.Confirm(question, "Context "+c.Context+" at "+c.Server, true)
		if err != nil {
			return err
		}
		if !ok || !u.Interactive {
			return &exitError{code: 1, msg: "not confirmed (pass --yes when running without a terminal)"}
		}
	}
	token := b.gitToken
	if token == "" {
		token = envOr("GITOPSIFY_GIT_TOKEN", "")
	}
	err = bootstrap.Run(cmd.Context(), bootstrap.Options{
		Config: cfg, Env: env, Client: c, Dir: envDir(cfg, env.Name),
		Git: bootstrap.GitCredentials{Username: b.gitUser, Password: token, SSHKeyFile: config.ExpandHome(b.sshKey),
			KnownHostsFile: config.ExpandHome(b.knownHosts)},
		SOPSAgeKeyFile: config.ExpandHome(b.sopsAgeKey),
		Timeout:        b.timeout,
		Log:            u.Step,

		ReplaceExisting: b.replace,
	})
	if err != nil {
		return existingInstallHelp(err, env.Name)
	}
	u.Success("%s is syncing %s into %s", cfg.Output.Tool, repoURLOf(cfg, env), c.Context)
	if !b.wait {
		file := o.configFor(cfg)
		u.Step("follow it with: gitopsify status%s --env %s", configArg(file), env.Name)
		if note := accessNote(file, cfg, env.Name, false); note != "" {
			u.Step("%s", note)
		}
		return nil
	}
	st, err := waitSynced(cmd.Context(), u, cfg, env, c, envDir(cfg, env.Name), b.waitTimeout, b.waitFor)
	if err != nil {
		printStatus(u, st)
		return &exitError{code: 1, msg: err.Error()}
	}
	u.Success("%d objects %s in %s", len(st), map[string]string{"synced": "synced", "healthy": "synced and healthy"}[b.waitFor], env.Name)
	return nil
}

const existingDocs = "https://github.com/hayone1/gitopsify/blob/main/docs/gitops-tools.md#clusters-that-already-have-argo-cd-or-flux"

// checkInstall fails if the cluster has an Argo CD or Flux that a bootstrap
// would overwrite.
func checkInstall(ctx context.Context, c *kube.Client, cfg *config.Config, env *config.Environment, b bootstrapFlags, warn func(string, ...any)) error {
	return existingInstallHelp(bootstrap.CheckExisting(ctx, bootstrap.Options{
		Config: cfg, Env: env, Client: c, Dir: envDir(cfg, env.Name), ReplaceExisting: b.replace, Log: warn,
	}), env.Name)
}

// existingInstallHelp adds what to do about an Argo CD or Flux that was there
// before.
func existingInstallHelp(err error, env string) error {
	var existing *bootstrap.ExistingInstallError
	if !errors.As(err, &existing) {
		return err
	}
	var help string
	if existing.Tool == config.ToolArgoCD {
		help = fmt.Sprintf("To use that Argo CD, add the repository to it and apply argocd/%s/root.yaml.", env)
	} else {
		help = "To add the apps to that Flux, generate with --existing-flux into another output directory and repository. Do not apply gotk-sync.yaml, because Flux would delete what it deploys now."
	}
	if existing.Namespace == "" {
		help += " To install over it, pass --replace-existing."
	}
	return fmt.Errorf("%w. %s See %s", err, help, existingDocs)
}

// repoURLOf returns the repository an environment syncs from.
func repoURLOf(cfg *config.Config, env *config.Environment) string {
	if cfg.Output.Layout == config.LayoutRepoPerEnv && env.RepoURL != "" {
		return env.RepoURL
	}
	return cfg.Output.Repo.URL
}

func newBootstrap(o *options) *cobra.Command {
	var b bootstrapFlags
	cmd := &cobra.Command{
		Use:   "bootstrap",
		Short: "Install Argo CD or Flux and connect it to the generated repository",
		Long: `Install Argo CD or Flux in the cluster of an environment and connect it to the
generated repository. Push the repository before you run this command.

This command installs the pinned release, applies the settings that the
generated apps need, adds the repository credentials, and applies the root
object (argocd/<env>/root.yaml or clusters/<env>/flux-system).

With --tool flux --existing-flux, the repository has no Flux installation. This
command then only adds the repository to the Flux that the cluster already has
(clusters/<env>/sync.yaml).

Otherwise, if the cluster already has an Argo CD or Flux that gitopsify did not install, or a
Flux that syncs another repository, the command fails without changing the cluster.

It does not need access to the source cluster.`,
		Example: `  gitopsify bootstrap --env uat --git-token "$GITHUB_TOKEN"
  gitopsify bootstrap --env uat --ssh-key ~/.ssh/deploy --known-hosts known_hosts`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := o.loadForBootstrap(cmd)
			if err != nil {
				return err
			}
			env, err := o.envName(cmd, cfg)
			if err != nil {
				return err
			}
			return runBootstrap(cmd, o, o.ui(), cfg, env, b)
		},
	}
	o.addEnv(cmd.Flags())
	o.addTarget(cmd.Flags())
	cmd.Flags().StringVarP(&o.output, "output", "o", "", "directory of the generated repository (default: the output directory in the configuration)")
	b.add(cmd)
	return cmd
}

// loadForBootstrap reads the configuration, falling back to the copy
// generate wrote into the output directory.
func (o *options) loadForBootstrap(cmd *cobra.Command) (*config.Config, error) {
	if o.configFile == "" && o.output != "" {
		if p := filepath.Join(o.output, DefaultConfigFile); fileExists(p) {
			o.configFile = p
		}
	}
	cfg, err := o.load(cmd)
	if err != nil {
		return nil, err
	}
	if o.output != "" {
		cfg.Output.Dir = config.ExpandHome(o.output)
	}
	return cfg, nil
}

// checkFormat validates --format before any work.
func checkFormat(format string) error {
	switch format {
	case "table", "json", "yaml":
		return nil
	}
	return fmt.Errorf("--format must be table, json or yaml, not %q", format)
}
