# Contributing to gitopsify

Reports from real clusters help most: what gitopsify left out, included or
wrote wrongly for yours.

## Reporting a problem

[Open an issue](https://github.com/hayone1/gitopsify/issues/new/choose) with the
version, the command, and the smallest object that shows it.
**Never paste Secrets, kubeconfigs or a whole cluster dump**, and check names
and hostnames before you post a report or manifest. Vulnerabilities go through
[SECURITY.md](SECURITY.md) instead.

## Changing the code

You need the Go version in `go.mod`, plus `kubectl` and Helm 3 for the tests that
build the generated Kustomizations. The web UI (`ui/`) needs Node 26 and pnpm.

```sh
make build test lint
make golden              # after a change to what gitopsify generates
make docs                # after a change to a command, a flag or the configuration
```

- For anything bigger than a fix, open an issue first, so we agree on the
  behaviour before you spend time on it.
- Add a test that fails without your change. For generated output, that is
  usually an object in `testdata/clusters/clickops.yaml` and the golden diff;
  review that diff like code.
- Describe what users will notice under "Unreleased" in
  [CHANGELOG.md](CHANGELOG.md).
- CodeRabbit comments on pull requests automatically. It can be wrong: answer
  what doesn't apply. A person decides.

[docs/development.md](docs/development.md) has the layout, the end-to-end tests
and the release process; [docs/DESIGN.md](docs/DESIGN.md) says why things are the
way they are. To support another tool, [write a provider](docs/writing-providers.md):
it lives in its own repository.

Contributions are licensed under [Apache 2.0](LICENSE), like the rest.
