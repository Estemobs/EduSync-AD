# Contributing

Thank you for wanting to contribute to EduSync AD!

## Development

You need Go 1.27+ and Task (`go install github.com/go-task/task/v3/cmd/task@latest`).
On Linux, also install the development packages of GTK 4 and WebKitGTK 6.0.

```bash
task setup
task dev             # desktop application
task --list          # all commands
task build:all       # cross-build → dist/
```

## Where things are

- [Architecture](docs/ARCHITECTURE.md): packages, UI flow, formats inherited from 1.x
- [AD test environment](docs/AD_TEST_ENV.md): a Samba domain controller in a container, and the browser tests
- [Benchmarks](docs/BENCHMARKS.md): figures and how to measure them
- [Status](docs/STATUS.md): progress of each module
- [`CLAUDE.md`](CLAUDE.md) / [`AGENTS.md`](AGENTS.md): context for AI tools

## Checks before a PR

```bash
task lint && task test
```

## Pull requests

1. Describe the problem solved and test in simulation mode.
2. Keep the PR small and focused.
3. Mention the related issue in the description.

## License

This project is under the MIT license.
