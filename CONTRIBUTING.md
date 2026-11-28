# Contributing

Bug reports and focused pull requests are welcome. The full [development guide](docs/development.md) is currently in Chinese.

Build on macOS with Go 1.24+ and Xcode Command Line Tools. cgo is required for native integrations and SQLite.

```sh
make build
make check
make distribution-check
python3 scripts/terminal-smoke.py
```

For a bug report, include your macOS version, CPU architecture, terminal app, `findo --version`, the command or query, expected behavior, and reproduction steps. Redact private paths and configuration. Use test-created files when reproducing file operations.

Keep native file operations consistent between the TUI and preview. Collection moves files, Trash uses the macOS API, and undo must never overwrite an existing file. Preserve selection and file-identity checks when changing queries or refresh behavior.

Default tests do not open GUI windows or use the real Trash. Optional native integration tests require explicit environment variables; see the development guide before enabling them.

By contributing, you agree to license your contributions under the project's [MIT License](LICENSE).
