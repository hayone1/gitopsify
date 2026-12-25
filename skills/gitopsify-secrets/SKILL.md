---
name: gitopsify-secrets
description: Choose how to migrate Kubernetes Secrets with gitopsify without plain-text credentials in Git, and carry it out. Covers Sealed Secrets, SOPS with age or KMS, External Secrets Operator with AWS Secrets Manager, Google Secret Manager, Azure Key Vault or Vault, and creating Secrets by hand. Use when picking --secrets, when MIGRATION_REPORT.md lists Secrets that need action, or when Secrets are missing after a sync.
---

# Secrets in a gitopsify migration

gitopsify doesn't write Secret data to Git in plain text unless you use
`--secrets plain --allow-plain-secrets`. Secrets that it doesn't migrate are listed
under "Secrets that need action" in `MIGRATION_REPORT.md`.

Follow these rules:

- Never print Secret values or paste them into the conversation. Work with files and
  pipes.
- Never run `git add -f` on anything under `.secrets/`.
- Delete `.secrets/` and key files when you are done.

## Choose a strategy

| The team has... | Use | Why |
|---|---|---|
| Nothing in particular | `sealed-secrets` | It needs no external service and works with Argo CD and Flux. Secrets are sealed for each environment with the key of its cluster |
| A cloud secret manager or Vault | `external-secrets` | Secrets stay in the manager, and Git only has references to them |
| Flux and age/KMS keys already | `sops` | Flux can decrypt SOPS files itself. Argo CD needs KSOPS or helm-secrets, so use one of the other strategies there |
| Few Secrets and strict separation | `local`, then create them by hand | gitopsify writes them to the git-ignored `.secrets/` directory |
| Secrets someone else provisions | `skip` | They are listed in the report and nothing is written |

Use `secrets.overrides` to combine strategies, for example `local` for one namespace.
Helm values that look like credentials are reported separately because they are not
Secret objects. Move them to Secrets that the chart references.

## Sealed Secrets

The controller must run in each target cluster before you run `generate`, because the
Secrets are sealed with the public key of that cluster:

```sh
helm repo add sealed-secrets https://bitnami-labs.github.io/sealed-secrets
helm install sealed-secrets sealed-secrets/sealed-secrets -n kube-system \
  --set fullnameOverride=sealed-secrets-controller --kube-context uat
gitopsify generate --secrets sealed-secrets --env uat=uat
```

gitopsify gets the certificate through the API server. This can be blocked, for
example in private GKE clusters or by strict network policies. In that case, get the
certificate with
`kubeseal --controller-namespace kube-system --fetch-cert --context uat > uat-cert.pem`
and pass it with `--sealed-secrets-cert uat-cert.pem`.

The private key of the controller
(`kubectl -n kube-system get secret -l sealedsecrets.bitnami.com/sealed-secrets-key -o yaml`)
has to be backed up to the team's vault. Without it, the sealed Secrets can't be
decrypted after a cluster rebuild. Ask the person where it should go, and don't store
it yourself.

## SOPS with age

```sh
age-keygen -o age.key                       # keep age.key out of Git and store it in the team vault
gitopsify generate --tool flux --env uat=uat --repo-url https://github.com/acme/gitops.git \
  --secrets sops --sops-age "$(age-keygen -y age.key)" --push
gitopsify bootstrap -c gitops/gitopsify.yaml --env uat --sops-age-key age.key
```

gitopsify writes `.sops.yaml` and only encrypts `data` and `stringData`. To use KMS,
GCP KMS, Azure Key Vault or PGP recipients instead of `age`, set them in
`secrets.sops`. The person can edit encrypted Secrets later with
`sops apps/<app>/.../secret-x.yaml`.

## External Secrets Operator

1. Install ESO in the target (`helm install external-secrets
   external-secrets/external-secrets -n external-secrets --create-namespace`).
2. Create the store that the ExternalSecrets use (`--eso-store` and
   `--eso-store-kind`, default `ClusterSecretStore/default`). If possible, use the
   workload identity of the cloud instead of static keys.
3. Run `gitopsify generate --secrets external-secrets --eso-store <name>`. The remote
   keys are set by `secrets.externalSecrets.keyTemplate`
   (`{{ .Namespace }}/{{ .Name }}` by default).
4. Load the values into the secret manager. gitopsify writes them to
   `.secrets/external-secrets/<namespace>/<name>.json` in the output directory. With the person's
   go-ahead, push each file without printing it:

```sh
f=gitops/.secrets/external-secrets/shop/web-db.json
aws secretsmanager create-secret --name shop/web-db --secret-string "file://$f"
gcloud secrets create shop-web-db --data-file="$f"            # GCP names can't contain "/", so set keyTemplate
az keyvault secret set --vault-name acme-kv --name shop-web-db --file "$f"
vault kv put secret/shop/web-db @"$f"
```

Some secret managers don't allow `/` in names. Check which key names the store expects,
and set `keyTemplate` before you generate.

## local and skip

`local` writes Secrets to `.secrets/<namespace>/<name>.yaml` in the output directory.
After the person has confirmed the target context, apply them:

```sh
kubectl --context uat apply --server-side -f gitops/.secrets/shop/   # the namespaces must exist, so wait until the namespaces app has synced
```

Do this before or right after the bootstrap. Pods wait for missing Secrets and start
when they exist. Start with the image pull secrets
(`kubernetes.io/dockerconfigjson`), because images can't be pulled without them.

`skip` doesn't write anything. The Secrets are only listed in the report.

## Afterwards

- When everything is in place, confirm with the person and delete the `.secrets`
  directory in the output directory (`rm -rf gitops/.secrets`). Check that it is gone.
- Suggest rotating credentials that were copied to a laptop. Strict policies treat
  them as exposed.
- TLS Secrets issued by cert-manager are never migrated. cert-manager issues new ones
  in the target from the migrated Certificates.
- ServiceAccount tokens and Helm release records are also never migrated. The target
  creates its own.
