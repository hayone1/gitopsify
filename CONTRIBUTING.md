# Contributing to gitopsify

Thanks for your interest in gitopsify! Bug reports, feature requests, docs fixes
and code are all welcome.

## Reporting issues

[Open an issue](https://github.com/hayone1/gitopsify/issues/new/choose) and include
the gitopsify version, the command you ran and, if you can, a small manifest that
reproduces the problem.

Please do not post Secrets, kubeconfigs or full cluster dumps. Check for internal
names and hostnames as well. For security issues, see [SECURITY.md](SECURITY.md).

If you tried gitopsify on a real cluster, we would like to hear how it went, even
if everything worked. There is an issue template for that.

## Development

You need:

* the Go version from `go.mod`
* `kubectl` and Helm 3 for the tests
* Node 26 and pnpm if you work on the web UI in `ui/`

Build, test and lint:

```sh
make build test lint
```

If you changed the generated output, update the golden files and review the diff:

```sh
make golden
```

If you changed a command, a flag or the configuration, update the reference docs:

```sh
make docs
```

See [docs/development.md](docs/development.md) for the code layout, end-to-end
tests and releases, and [docs/DESIGN.md](docs/DESIGN.md) for the design.

## Pull requests

* For larger changes, please open an issue first so we can discuss the approach.
* Add a test. For generated output, this is usually a new object in
  `testdata/clusters/clickops.yaml`.
* If the change affects users, add it to the "Unreleased" section of
  [CHANGELOG.md](CHANGELOG.md).
* CodeRabbit reviews pull requests automatically. It is sometimes wrong, so feel
  free to disagree with it. A maintainer makes the final call.

Support for other tools lives in separate repositories. See
[Writing a provider](docs/writing-providers.md).

## License

By contributing, you agree that your contributions are licensed under the
[Apache License 2.0](LICENSE).
