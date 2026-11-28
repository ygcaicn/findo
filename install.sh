#!/bin/sh
# Install a verified GitHub Release binary. No sudo or developer tools required.
set -eu

fail() { printf 'findo: %s\n' "$*" >&2; exit 1; }

main() {
    repository=${FINDO_REPOSITORY:-ygcaicn/findo}
    version=${FINDO_VERSION:-latest}
    install_dir=${FINDO_INSTALL_DIR:-"$HOME/.local/bin"}
    case "$repository" in
        *[!A-Za-z0-9_./-]*|*..*|/*|*/|*/*/*) fail 'invalid FINDO_REPOSITORY (expected owner/repo)' ;;
        */*) ;;
        *) fail 'invalid FINDO_REPOSITORY (expected owner/repo)' ;;
    esac
    case "$install_dir" in /*) ;; *) fail 'FINDO_INSTALL_DIR must be an absolute path' ;; esac
    [ "$(uname -s)" = Darwin ] || fail 'this release supports macOS only'
    case "$(uname -m)" in
        arm64|aarch64) arch=arm64 ;;
        x86_64|amd64) arch=amd64 ;;
        *) fail 'unsupported CPU architecture' ;;
    esac
    os_major=$(sw_vers -productVersion | cut -d. -f1)
    [ "$os_major" -ge 14 ] || fail 'prebuilt releases require macOS 14 or later'
    for tool in curl shasum tar mktemp install; do
        command -v "$tool" >/dev/null 2>&1 || fail "required command not found: $tool"
    done
    release_root="https://github.com/$repository/releases"
    if [ "$version" = latest ]; then
        latest_url=$(curl --fail --silent --show-error --location --retry 3 \
            --proto '=https' --proto-redir '=https' --tlsv1.2 \
            --output /dev/null --write-out '%{url_effective}' "$release_root/latest")
        case "$latest_url" in
            "$release_root/tag/"*) version=${latest_url#"$release_root/tag/"} ;;
            *) fail 'could not resolve the latest release; set FINDO_VERSION=vX.Y.Z' ;;
        esac
    fi
    case "$version" in v*) ;; *) version="v$version" ;; esac
    printf '%s\n' "$version" | LC_ALL=C /usr/bin/grep -Eq '^v[0-9]+\.[0-9]+\.[0-9]+(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?$' \
        || fail 'invalid version (expected vX.Y.Z or vX.Y.Z-rc.1)'

    archive="findo_darwin_$arch.tar.gz"
    download_root="$release_root/download/$version"
    temporary=$(mktemp -d "${TMPDIR:-/tmp}/findo-install.XXXXXX")
    trap 'rm -rf "$temporary"' EXIT
    trap 'exit 1' HUP INT TERM
    for asset in "$archive" SHA256SUMS; do
        curl --fail --silent --show-error --location --retry 3 \
            --proto '=https' --proto-redir '=https' --tlsv1.2 \
            --output "$temporary/$asset" "$download_root/$asset"
    done
    expected=$(awk -v name="$archive" '$2 == name && length($1) == 64 && $1 !~ /[^0-9a-f]/ { print $1; count++ } END { if (count != 1) exit 1 }' \
        "$temporary/SHA256SUMS") || fail 'missing or ambiguous SHA-256 checksum'
    actual=$(shasum -a 256 "$temporary/$archive")
    actual=${actual%% *}
    [ "$actual" = "$expected" ] || fail 'SHA-256 mismatch; nothing was installed'
    # Extract only the executable into a private directory, never into the destination.
    tar -xzf "$temporary/$archive" -C "$temporary" findo
    has_rule_snapshot=0
    if tar -tzf "$temporary/$archive" | LC_ALL=C /usr/bin/grep -Fxq official.yaml; then
        tar -xzf "$temporary/$archive" -C "$temporary" official.yaml
        [ -f "$temporary/official.yaml" ] && [ ! -L "$temporary/official.yaml" ] || fail 'archive does not contain a regular official rule pack'
        has_rule_snapshot=1
    fi
    if tar -tzf "$temporary/$archive" | LC_ALL=C /usr/bin/grep -Fxq macos-caches.yaml; then
        tar -xzf "$temporary/$archive" -C "$temporary" macos-caches.yaml
        [ -f "$temporary/macos-caches.yaml" ] && [ ! -L "$temporary/macos-caches.yaml" ] || fail 'archive does not contain a regular macOS rule pack'
    fi
    [ -f "$temporary/findo" ] && [ ! -L "$temporary/findo" ] || fail 'archive does not contain a regular findo binary'
    chmod 755 "$temporary/findo"
    installed_version=$("$temporary/findo" --version)
    [ "$installed_version" = "findo ${version#v}" ] || fail 'binary version does not match the release tag'
    mkdir -p "$install_dir"
    [ ! -d "$install_dir/findo" ] || fail 'installation target is a directory'
    [ ! -d "$install_dir/.findo-install" ] || fail 'installation receipt target is a directory'
    # Stage on the destination filesystem so the final replacement is atomic.
    staged=$(mktemp "$install_dir/.findo.XXXXXX")
    trap 'rm -rf "$temporary"; rm -f "$staged"' EXIT
    install -m 755 "$temporary/findo" "$staged"
    receipt_staged=$(mktemp "$install_dir/.findo-install.XXXXXX")
    trap 'rm -rf "$temporary"; rm -f "$staged" "$receipt_staged"' EXIT
    binary_checksum=$(shasum -a 256 "$staged")
    binary_checksum=${binary_checksum%% *}
    printf 'findo-install-v1\nchannel=github\nrepository=%s\nsha256=%s\n' "$repository" "$binary_checksum" > "$receipt_staged"
    chmod 644 "$receipt_staged"
    mv -f "$staged" "$install_dir/findo"
    mv -f "$receipt_staged" "$install_dir/.findo-install"
    printf 'Installed %s to %s/findo\n' "$installed_version" "$install_dir"
    # Refresh official rules, with the verified archive's snapshot as fallback.
    if [ "$has_rule_snapshot" = 1 ] && ! "$install_dir/findo" rule update official \
        --file "$temporary/official.yaml"; then
        printf 'Official rules could not be prepared; run: findo rule update official\n' >&2
    fi
    case ":${PATH:-}:" in
        *":$install_dir:"*) ;;
        *) printf 'Add this directory to PATH in ~/.zshrc or your shell profile:\n  export PATH="%s:$PATH"\n' "$install_dir" ;;
    esac
}

# Parse the complete script before doing work, including when piped into sh.
main "$@"
