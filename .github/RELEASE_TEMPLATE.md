**Uncover the clutter apps and agents leave behind. Keep the files that matter from being forgotten.**

Fast. Lightweight. Native preview. Friendly. Free. findo brings file search, native Quick Look, selection, Trash, and collection into one macOS terminal workflow. Surface caches and build artifacts with queries and rules, then preview and collect the files worth keeping. Browse, select, and organize directly from the floating native preview, synchronized with your terminal.

## Updates in v0.9.0

- Separate query-result caches (`--index`) from complete source-root indexes (`--index-root`). Query caches store all matches and rerun the source query on refresh; ordinary file queries avoid a complete root inventory.
- **Upgrade existing indexes:** open a complete `.fo` from v0.8.x with `findo --index-root ./program.fo` or `findo ./program.fo`. The two index flags are mutually exclusive.
- Exclude paths containing `Library/CloudStorage` by default. Add `--include-cloud` to include them; explicit query exclusions still apply.
- Keep the latest 100 Trash/collection undo steps across restarts for the same scan roots. Restore parents first, reject symlinked parents and conflicts, and verify cross-volume copies before removing sources.
- Preserve incomplete scan checkpoints and valid snapshots when roots disappear or another index fails to save. Throttle automatic compression and flush pending state on exit.
- Fix cached/paged search counts, selection sizes, native find symlink handling, negated root rules, lossless path serialization, and preview cancellation during host preparation.

Full release notes and migration details: [CHANGELOG](https://github.com/ygcaicn/findo/blob/v0.9.0/CHANGELOG.md#090--2026-11-28) · [Index guide](https://github.com/ygcaicn/findo/blob/v0.9.0/docs/indexes.md).

`findo update` remains available for verified curl installations. Homebrew users can run `brew update && brew upgrade ygcaicn/findo/findo`.

Built for responsive interaction with large file lists. A local 10M synthetic-record benchmark measured 0.350 ms P95 for navigation + a deletion-result update + viewport generation, with about 79.44 MiB of live Go heap for the list. This excludes full scans, terminal drawing, native file moves, and whole-process RSS; see the [benchmark scope and reproduction](https://github.com/ygcaicn/findo/blob/main/docs/performance.md).

## Install

Requires macOS 14 or later, on Apple Silicon or Intel.

```sh
# Homebrew (the tap formula updates after this release is published)
brew tap ygcaicn/findo https://github.com/ygcaicn/findo
brew install ygcaicn/findo/findo

# GitHub installer: installs to ~/.local/bin and verifies SHA-256
curl -fsSL https://github.com/ygcaicn/findo/releases/latest/download/install.sh | sh
```

For a pre-release, download its `install.sh` asset and run `FINDO_VERSION=vX.Y.Z-rc.1 sh install.sh` with the actual release tag. Source installation and version pinning: [README](https://github.com/ygcaicn/findo#安装).

## Try it

```sh
findo ~/Downloads
findo ~/Program -q 'rule:node_modules or rule:venv'
findo ~/Downloads -q 'rule:photo or rule:doc' -c ~/Desktop/collection
```

`p` previews, Space selects, `c` moves to the collection directory, `d` moves to Trash, and `u` undoes the latest 100 operations, including after reopening the same scan roots. Trashed files still occupy disk space until Trash is emptied. Selected items hidden by a filter are included in batch operations.

## Assets

- `findo_darwin_arm64.tar.gz`: Apple Silicon
- `findo_darwin_amd64.tar.gz`: Intel
- `SHA256SUMS`: SHA-256 checksums for archives and installer
- `install.sh`: installer for this release
- `findo.rb`: base Homebrew formula with pinned archive URLs and checksums
- `*.bottle.tar.gz` and `findo.bottle.rb`: standard Homebrew bottles and merged formula, added after the Homebrew packaging workflow completes
- GitHub's source archives: source installation

The binaries use an ad-hoc signature and are not Apple Developer ID signed or notarized. macOS download handling may require approval; see the [installation notes](https://github.com/ygcaicn/findo/blob/main/docs/installation.md).

Changes and limitations: [CHANGELOG](https://github.com/ygcaicn/findo/blob/main/CHANGELOG.md) · [Usage](https://github.com/ygcaicn/findo/blob/main/docs/usage.md) · [Performance measurements](https://github.com/ygcaicn/findo/blob/main/docs/performance.md).
