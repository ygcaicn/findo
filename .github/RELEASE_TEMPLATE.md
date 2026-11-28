**Uncover the clutter apps and agents leave behind. Keep the files that matter from being forgotten.**

Fast. Lightweight. Native preview. Friendly. Free. findo brings file search, native Quick Look, selection, Trash, and collection into one macOS terminal workflow. Surface caches and build artifacts with queries and rules, then preview and collect the files worth keeping. Browse, select, and organize directly from the floating native preview, synchronized with your terminal.

## Updates in v0.11.0

- Organize cleanup rules as recursive YAML trees with source roots, queries, references, aggregation groups, and inherited display metadata. Selection and file operations use the actual members of each group. Enterable groups always show `▸` before their name, including with `--icons none`.
- Control inherited namespaces with `extends`: preserve the source namespace, assign a new one, or use `namespace: .` to import into the current namespace. Internal self references, aliases, classifiers, and custom badges follow the mapping; conflicting rules require explicit `override: true`.
- Declare both `url` and `path` for any inherited package. Bundled snapshots resolve relative to their declaring file, including nested dependencies; installation selects the newest valid local, cached, or online version and preserves pinned versions. Existing string and `source` declarations remain supported.
- Ship official rules 1.1.2 and macOS caches 0.3.1. `cleanup@official` now combines app caches, logs, installation caches, and development build output. Both YAML snapshots are bundled for offline installation. These new packs require findo 0.11.0; upgrade the program before updating rules.
- Support executable resolvers and file-operation hooks with separate source and execution consent for each new snapshot. Namespace mapping preserves the original snapshot's authorization and working directory.

```sh
findo rule update official
findo cleanup ~/Program
```

Full details: [Rule packages](https://github.com/ygcaicn/findo/blob/v0.11.0/docs/rule-packages.md) · [CHANGELOG](https://github.com/ygcaicn/findo/blob/v0.11.0/CHANGELOG.md#0110--2026-11-29).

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
- The binary archives include `official.yaml` and `macos-caches.yaml` as offline initial rule snapshots
- GitHub's source archives: source installation

The binaries use an ad-hoc signature and are not Apple Developer ID signed or notarized. macOS download handling may require approval; see the [installation notes](https://github.com/ygcaicn/findo/blob/main/docs/installation.md).

Changes and limitations: [CHANGELOG](https://github.com/ygcaicn/findo/blob/main/CHANGELOG.md) · [Usage](https://github.com/ygcaicn/findo/blob/main/docs/usage.md) · [Performance measurements](https://github.com/ygcaicn/findo/blob/main/docs/performance.md).
