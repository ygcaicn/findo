<p align="center">
  <img src="docs/assets/banner.en.svg" alt="findo — Uncover the clutter apps and agents leave behind. Keep the files that matter from being forgotten." width="100%">
</p>

<p align="center"><strong>Uncover the clutter apps and agents leave behind.<br>Keep the files that matter from being forgotten.</strong><br><br>Fast. Lightweight. Native preview. Friendly. Free.<br>Find, preview, select, clean up, and collect files from your macOS terminal.</p>

<p align="center">
  <a href="https://github.com/ygcaicn/findo/actions/workflows/ci.yml"><img src="https://github.com/ygcaicn/findo/actions/workflows/ci.yml/badge.svg" alt="CI"></a>
  <a href="https://github.com/ygcaicn/findo/releases"><img src="https://img.shields.io/github/v/release/ygcaicn/findo?color=5bba9b" alt="GitHub Release"></a>
  <a href="LICENSE"><img src="https://img.shields.io/badge/license-MIT-blue" alt="MIT License"></a>
  <img src="https://img.shields.io/badge/macOS-14%2B-black" alt="macOS 14+">
</p>

<p align="center"><a href="README.md">简体中文</a> · English · <a href="https://github.com/ygcaicn/findo/releases">Downloads</a></p>

findo is a file search CLI / TUI for macOS. Find files using expressions or native `find` arguments, browse a size-sorted list with native Quick Look, select items, then move them to Trash or collect them into a directory. Keyboard, mouse, and the preview panel share the same actions, with the latest 100 undo steps, retained when reopening the same scan roots.

Use queries and rules to surface caches, dependencies, and build artifacts left by apps and agent workflows. Preview the photos, documents, and videos worth keeping, collect them into a clear destination, and reuse indexes to find them again.

## Features

- **Fast interaction, low resource use.** Background work and viewport-only rendering keep navigation, typing, and selection responsive in large lists.
- **Built for lists with 10 million entries.** In a local benchmark with 10M synthetic records, navigation + a deletion-result update + viewport generation took **0.350 ms at P95**, with about **79.44 MiB of live Go heap** for the list. This excludes full disk scans, terminal drawing, and whole-process RSS; see the [benchmark and its scope](docs/performance.md).
- **Free, with no paid feature gates.** MIT licensed: use, modify, and redistribute it.
- **Native preview, a fluid experience.** macOS Quick Look and a native video player option, in a floating panel. Browse, select, collect, move to Trash, and undo directly from the preview, synchronized with the terminal list.
- **Search with intent.** Multiple roots, size and time predicates, glob patterns, regular expressions, Boolean queries, and native `find` conditions.
- **Recognize project resources.** Built-in rules for `node_modules`, Python virtual environments, Rust / Swift / Xcode / Gradle build resources, and package caches.
- **Collect or clean up.** Move selected files into a collection directory with automatic conflict numbering, or move them to macOS Trash. Undo either action, including after reopening the same scan roots.
- **Reuse your scan.** Optional `.fo` indexes, a cached first screen, and FSEvents refresh. Scanning, filtering, and sorting run in the background.
- **Make it yours.** YAML / JSON rules, external resolvers, labels, icons, and English / Simplified Chinese / Traditional Chinese interfaces.

## Install

Requires **macOS 14+**, Apple Silicon or Intel. Prebuilt packages need no Go or Xcode installation.

### Homebrew

```sh
brew tap ygcaicn/findo https://github.com/ygcaicn/findo
brew install ygcaicn/findo/findo
```

Upgrade with `brew update && brew upgrade ygcaicn/findo/findo`.

### curl / GitHub Releases

```sh
curl -fsSL https://github.com/ygcaicn/findo/releases/latest/download/install.sh | sh
```

The installer selects your CPU architecture, pins the resolved release, verifies SHA-256, and installs to `~/.local/bin/findo` without `sudo`. Add this line to your shell profile if needed:

```sh
export PATH="$HOME/.local/bin:$PATH"
```

Run `findo update` to upgrade a curl installation to the latest stable release. Homebrew installations show the brew upgrade command; source/manual installations show manual instructions. Users on `v0.8.0` must rerun the installer once to gain the update command and installation receipt.

You can also rerun the installer. For a specific release (replace the example tag with a published version):

```sh
curl -fsSLo /tmp/findo-install.sh https://github.com/ygcaicn/findo/releases/download/v0.8.0/install.sh
FINDO_VERSION=v0.8.0 sh /tmp/findo-install.sh
```

Set `FINDO_INSTALL_DIR` to choose another absolute installation directory. The binaries use an ad-hoc signature; they are not Developer ID signed or notarized. If macOS blocks a download, review its source and use the system approval flow. [Detailed installation notes (Chinese)](docs/installation.md).

### From source

Requires Go 1.24+ and Xcode Command Line Tools (`xcode-select --install`).

```sh
git clone https://github.com/ygcaicn/findo.git
cd findo
make build
./bin/findo ~/Downloads
make install  # Installs to your Go bin directory; add it to PATH.
```

The build includes Objective-C bridges and SQLite, and requires cgo. The Makefile enables it automatically.

## Quick start

```sh
# Browse your downloads, largest first
findo ~/Downloads

# MP4s or PDFs larger than 1 GiB, modified more than 7 days ago
findo ~/Downloads -q '(match:*.mp4 or match:*.pdf) size:+1G mtime:+7d'

# Project dependencies and Python virtual environments
findo ~/Program -q 'rule:node_modules or rule:venv'

# Find photos and documents; press c to move selected files into a collection
findo ~/Downloads ~/Documents -q 'rule:photo or rule:doc' -c ~/Desktop/collection

# Native find conditions; show the plan without entering the TUI
findo ~/Downloads -type f -iname '*.mov' -size +100M --explain

# Cache all matches for this query and opt into automatic refresh
findo ~ --index -q 'rule:doc' --auto-refresh

# Save complete source-root metadata for reuse across queries
findo ~/Program --index-root -q 'rule:venv'
```

Press `/` to filter scanned items. Queries support implicit AND, `or`, `!`, and parentheses. `name/iname` match names and `path/ipath` match paths, with case-sensitive/insensitive variants; `match/imath` are aliases for `path/ipath`. `regex:` follows system find; `re:` uses Go regular expressions. Plain terms match full-path substrings. `type:` accepts only `f` and `d`, which can be mixed: `findo /Applications -q '(type:d ipath:*.app maxdepth:3) or (type:f iname:*.so)'`. Filtering within the list never expands the scan scope.

Startup queries implicitly add `!Library/CloudStorage` by default. Pass `--include-cloud` to remove this default exclusion, for example `findo ~ --include-cloud -q 'rule:doc'`.

| Key | Action |
| --- | --- |
| `j` / `k`, arrows | Navigate; `100j` / `100k` move multiple rows |
| Space / Tab | Toggle selection |
| `h` / `l`, `←` / `→` | Go back / enter a group |
| Shift + arrows / `J` / `K` | Select while moving |
| `p` | Toggle preview; Enter opens a group or previews a file |
| `c` | Move to the collection directory |
| `d` / Backspace | Move to Trash |
| `u` | Undo a collection or Trash operation, up to 100 steps |
| `/` / `a` / `s` | Filter / select all / change sort |
| `r` / `Shift+R` | Refresh / toggle automatic refresh (off by default) |
| `o` / `x` / `y` | Reveal in Finder / open / copy path |
| `?` / `q` | Help / close preview, then quit |

With a selection, `c` and `d` act on **all selected items, including items hidden by the current filter**. Otherwise they act on the current item. Collection moves files; the default destination is `~/Desktop/collect_YYYYMMDD.HHMMSS`, created on first use. Undo records persist for the same scan roots, retain the latest 100 steps, and never overwrite a conflicting file. Trashed files occupy disk space until Trash is emptied.

## Rule packages

Core file and project rules ship with findo. App rules update independently through versioned YAML packages with a namespace, update URL, and optional inherited sources. The official pack inherits [macOS app caches and logs](rules/macos-caches.yaml); `cleanup` combines them with installation caches and development build output. Both fixed official sources are trusted by default and refreshed when installing or updating findo. Third-party sources require a trust confirmation, defaulting to no.

```sh
findo rule list
findo rule sources
findo rule update  # or append a namespace / subscribed URL
findo rule disable official
findo rule enable official
findo rule add https://example.com/team.yaml
findo rule del https://example.com/team.yaml
findo cleanup ~/Program
```

Local files in `~/.config/findo/rules.d/` load automatically. Use `rule:clean@namespace` to select a rule when names collide. See [rule packages, inheritance, and rollback](docs/rule-packages.md) (Chinese).

## Documentation and contributing

Custom rules: [authoring guide](docs/rule-authoring.md) · [v1 rule specification](docs/rule-spec.md) · [runnable examples](examples/recursive-rules/README.md).

The detailed guides are currently in Chinese: [Usage](docs/usage.md), [rules](docs/rules.md), [indexes](docs/indexes.md), [architecture](docs/architecture.md), [development](docs/development.md), and [release process](docs/releasing.md).

[Performance](docs/performance.md) and [memory](docs/memory.md) reports explain their measurement scope and reproduction steps. Logical file sizes are not estimates of reclaimable disk space.

Run `make check` for formatting, race tests, and vet; `make distribution-check` validates the installer and release metadata. See [CONTRIBUTING](CONTRIBUTING.md), report bugs in [Issues](https://github.com/ygcaicn/findo/issues), or send a PR.

Licensed under the [MIT License](LICENSE).
