**Uncover the clutter apps and agents leave behind. Keep the files that matter from being forgotten.**

Fast. Lightweight. Native preview. Friendly. Free. findo brings file search, native Quick Look, selection, Trash, and collection into one macOS terminal workflow. Surface caches and build artifacts with queries and rules, then preview and collect the files worth keeping. Browse, select, and organize directly from the floating native preview, synchronized with your terminal.

## Updates in v0.10.0

Rule packs now update independently of the application. Core file and development-project rules ship with findo; the official 1.0.0 pack adds CoreDevice installation delta caches, WeCom caches, and the combined cleanup query.

- Use `findo rule list` for rules grouped by source, and `findo rule sources` for URL, version, and enabled/pinned state. **`--list-rules` has been removed.**
- Subscribe with `rule add <url>`, remove with `rule del <url>`, and update all sources or select a namespace / subscribed URL. Toggle both subscribed and local namespaces with `rule disable` / `rule enable`.
- YAML/JSON packs carry their own namespace, version, update URL, inherited sources, and plain or translated descriptions. Resolve name conflicts explicitly with `rule:clean@namespace`.
- Inspect version history, roll back a cached version, or resume updates with `rule update --unpin`. Updates validate content, compatibility, and dependencies before switching atomically.
- First installation discloses sources and scan scope and asks for trust, defaulting to no. New inherited sources and changed update URLs require confirmation again. Remote packs cannot execute resolvers.
- Load local YAML/JSON automatically from `~/.config/findo/rules.d/`. Searches use local snapshots without fetching rules from the network.

Installers include an official rule snapshot and register its independent update URL. If installation has no interactive terminal, run `findo rule update` afterward to review the sources and confirm trust.

```sh
findo rule list
findo rule sources
findo rule update
findo ~/Program -q 'rule:cleanup@official'
```

Full details: [Rule packages](https://github.com/ygcaicn/findo/blob/v0.10.0/docs/rule-packages.md) · [CHANGELOG](https://github.com/ygcaicn/findo/blob/v0.10.0/CHANGELOG.md#0100--2026-11-28).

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
- The binary archives include `official.yaml` as an offline initial rule snapshot
- GitHub's source archives: source installation

The binaries use an ad-hoc signature and are not Apple Developer ID signed or notarized. macOS download handling may require approval; see the [installation notes](https://github.com/ygcaicn/findo/blob/main/docs/installation.md).

Changes and limitations: [CHANGELOG](https://github.com/ygcaicn/findo/blob/main/CHANGELOG.md) · [Usage](https://github.com/ygcaicn/findo/blob/main/docs/usage.md) · [Performance measurements](https://github.com/ygcaicn/findo/blob/main/docs/performance.md).
