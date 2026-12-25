# Security policy

gitopsify reads clusters, including their Secrets, and writes repositories that
get deployed. Please report anything that could expose or change what it
shouldn't.

## Reporting a vulnerability

Use [private vulnerability reporting](https://github.com/hayone1/gitopsify/security/advisories/new)
on GitHub. Please don't open a public issue, and leave real credentials,
Secrets and cluster dumps out of the report: a made-up example that shows the
problem is enough.

Say which version (`gitopsify version`), what you ran or sent, what happened,
and what someone could do with it. You should hear back within a week. Once a
fix is released, the advisory is published and credits you, unless you'd rather
not be named.

## Supported versions

Fixes go into the latest release. There are no backports before 1.0.

## What counts

For example:

- Secret values from a cluster written in clear where the documentation says
  they aren't: the repository outside `.secrets/`, reports, logs, the server's
  database, telemetry;
- a cluster, repository, chart or provider answer that makes gitopsify write
  outside its output directory or run commands;
- on the team server: getting around sign-in, roles, repository allowlists or
  impersonation, or reading another team's runs;
- an installer or `provider install` accepting a file that doesn't match its
  checksum.

Documented limits don't, on their own: providers run with the permissions of
whoever runs gitopsify, and Helm values are redacted by name and shape
([web UI: known limits](docs/web-ui.md#known-limits),
[design: known limitations](docs/DESIGN.md#13-known-limitations)). A way to make
one of them worse than described does count.

How the parts are protected: [Secrets](docs/secrets.md) for the CLI,
[Security](docs/web-ui.md#security) for the server, and
[checking where a download came from](docs/install.md#checking-where-a-download-came-from).
