---
name: gitopsify-export
description: Export a tool that was configured by hand (Grafana, or another tool with a gitopsify provider) to Terraform/OpenTofu or Crossplane configuration with gitopsify export. Covers installing the provider, credentials, choosing organizations and objects, adopting or replicating objects, secrets, the first plan, CI with the export file, and exporting again safely. Use when someone wants Grafana dashboards, folders, data sources or alerting (or another tool's objects) managed as code, mentions gitopsify export or gitopsify provider, or asks to bring a tool under Terraform or Crossplane.
---

# Exporting a tool to Terraform or Crossplane

`gitopsify export` reads the objects of a tool through a provider
(`gitopsify-provider-<name>`) and writes configuration that manages the same
objects. See the reference at
<https://github.com/hayone1/gitopsify/blob/main/docs/providers.md>.

Follow these rules:

- Never print credentials or secret values, and never paste them into the
  conversation.
- Never put credentials in `gitopsify-<provider>.yaml`. Use `{env: VAR}` or
  `{file: path}`.
- Don't run `terraform apply`, `kubectl apply` or anything else that changes the
  tool without the person's explicit yes. Reading from the tool is safe. The
  person decides when to apply.

## 1. The provider

```sh
gitopsify provider search            # list the supported tools
gitopsify provider install grafana   # or owner/name if it is not in the index
gitopsify provider info grafana      # show settings and their env variables, kinds and outputs
```

If there is no provider for the tool, say so and point the person to
<https://github.com/hayone1/gitopsify/blob/main/docs/writing-providers.md>.

## 2. Credentials

Settings are read from flags (`--set`), then the export file, then the
environment. `gitopsify provider info` lists the environment variables. Grafana
uses `GRAFANA_URL` and `GRAFANA_AUTH`. Ask the person to set secrets in their own
shell. Don't ask them to paste secrets to you.

For Grafana, the `user:password` of a server admin exports every organization. A
service account token can only read its own organization. You can also configure
one instance per organization, each with its own token.

## 3. Decide, with the person

| Decision | Recommend | Alternatives |
|---|---|---|
| Adopt or replicate | Adopt. The configuration has `import` blocks and the first plan changes nothing | `--no-adopt` to create the same objects in another instance |
| Formats | What they already run. Use Terraform/OpenTofu, or Crossplane 2 if they have a cluster with GitOps | Both |
| Scope | Everything. Run with `--dry-run` first to see it | `--partition`, `--kind`, `--include 'Kind/partition/name'` |
| Secret values the tool returns | `skip`. The person fills in variables or Secrets | `--secret-values local`, which writes git-ignored files and makes the first plan clean |

Then run:

```sh
gitopsify export grafana --dry-run                # show what would be written
gitopsify export grafana -o grafana --save        # write it, and save the choices to gitopsify-grafana.yaml
```

When run in a terminal without arguments, `gitopsify export` prompts for all of
this. Suggest it to people who prefer prompts.

## 4. Read the report together

`<out>/EXPORT_REPORT.md` lists:

- what was exported for each organization
- what was left out and the reason, such as provisioned objects and unmapped
  integrations
- secrets that couldn't be exported, which have to be added by hand later
- the Terraform variables and Kubernetes Secrets to provide
- notes

Go through everything in those sections with the person.

## 5. First plan (Terraform)

```sh
cd <out>/terraform/<instance>/<organization>
terraform init && terraform plan
```

The plan should only have imports, and in-place updates of objects whose secrets
the tool doesn't return to Terraform (Grafana contact points). If the plan adds,
replaces or destroys anything, there is a mapping problem. Stop and show it to the
person. Suggest that they report it to the provider's repository with the plan
output, with secrets redacted. Apply only when the person says so. A second plan
should show no changes.

## 6. Crossplane

Follow `<out>/crossplane/README.md`. Apply `setup/`, create the credentials Secret
with the command in the README, and apply the configuration with `--server-side`.
While adopting, Crossplane only observes the objects. When
`kubectl get managed -A` shows that all of them are Ready and Synced, the person
removes `components/observe-only` from the kustomization.

## 7. CI and exporting again

Commit the output and `gitopsify-<provider>.yaml`. The `.gitignore` keeps secrets
and state out of the repository. In CI, run `gitopsify export --no-input --install`
with the credentials as CI secrets, then open a PR with the changes.

When you export again:

- Names stay the same.
- Terraform never destroys objects because of it. Objects that are no longer
  exported get `removed` blocks.
- The command fails with exit code 3 if the provider couldn't read everything. Use
  `--allow-partial` to export the rest and keep the previous files of the objects
  that couldn't be read.
- Changes made by hand to generated files are overwritten. Keep custom
  configuration in separate files.
