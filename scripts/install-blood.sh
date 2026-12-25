#!/bin/sh
# Install the pinned Blood toolchain for CI and release runners.
set -eu

BLOOD_VERSION=0.0.22
BLOOD_TAG="v$BLOOD_VERSION"

os=$(uname -s)
arch=$(uname -m)
case "$os/$arch" in
    Darwin/arm64)
        asset="blood-${BLOOD_VERSION}-macos-arm64.tar.gz"
        sha="c25990eff1787df0a1be04a66173f5f46c32d0c9c90766ec3b28a70d6f17d5c4"
        ;;
    Linux/x86_64|Linux/amd64)
        asset="blood-${BLOOD_VERSION}-linux-x86_64.tar.gz"
        sha="f2189452575967f00d754e8a9c67dc6a915f9d8e8110b65514dcf52547e20b7b"
        ;;
    Linux/aarch64|Linux/arm64)
        asset="blood-${BLOOD_VERSION}-linux-arm64.tar.gz"
        sha="2a40114ff137097ea3910351f8859762712af567d5d4387ccf92ed15071da468"
        ;;
    *)
        echo "Unsupported host for Blood $BLOOD_VERSION: $os/$arch" >&2
        exit 1
        ;;
esac

dest="${BLOOD_HOME:-$HOME/.blood}/toolchains/$BLOOD_TAG"
if [ ! -x "$dest/blood" ]; then
    tmp=$(mktemp -d)
    trap 'rm -rf "$tmp"' EXIT
    url="https://github.com/anomalyco/blood/releases/download/$BLOOD_TAG/$asset"
    curl -fsSL "$url" -o "$tmp/$asset"
    if command -v sha256sum >/dev/null 2>&1; then
        actual=$(sha256sum "$tmp/$asset" | awk '{print $1}')
    else
        actual=$(shasum -a 256 "$tmp/$asset" | awk '{print $1}')
    fi
    if [ "$actual" != "$sha" ]; then
        echo "Blood checksum mismatch for $asset: got $actual, expected $sha" >&2
        exit 1
    fi
    mkdir -p "$dest"
    tar -xzf "$tmp/$asset" -C "$dest"
    chmod +x "$dest/blood"
fi

if [ -n "${GITHUB_PATH:-}" ]; then
    printf '%s\n' "$dest" >> "$GITHUB_PATH"
fi
export PATH="$dest:$PATH"
blood --version
