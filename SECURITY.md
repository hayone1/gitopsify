# Security policy

## Supported versions

Security fixes are released for the latest version only. Older releases do not get
backports before 1.0.

## Reporting a vulnerability

Please do not open a public issue. Report vulnerabilities through
[GitHub private vulnerability reporting](https://github.com/hayone1/gitopsify/security/advisories/new)
and include:

* the output of `gitopsify version`
* the steps to reproduce the issue
* the impact

Do not include real credentials, Secrets or cluster dumps.

We aim to reply within a week. After a fix is released we publish an advisory and
credit you, unless you prefer to stay anonymous.

## Scope

Examples of issues we treat as vulnerabilities:

* Secret values written in plain text where the docs say they are not, for example
  in the generated repository (outside `.secrets/`), reports, logs, telemetry or
  the server's database
* A cluster, repository, chart or provider that makes gitopsify write outside the
  output directory or run commands
* Bypassing sign-in, roles, repository allowlists or impersonation on the server,
  or reading another team's runs
* The install scripts or `provider install` accepting a file with the wrong checksum

The following are known limitations and are not vulnerabilities by themselves:

* Providers run with the permissions of the user who runs gitopsify
* The server redacts Helm values based on their name and format. The CLI only warns
  about them

See the known limitations of the [web UI](docs/web-ui.md#known-limits) and the
[CLI](docs/DESIGN.md#13-known-limitations). If you find a way to make one of them
worse than described, please report it.

## More information

* [Secrets](docs/secrets.md)
* [Web UI security](docs/web-ui.md#security)
* [Verifying a download](docs/install.md#verifying-a-download)
