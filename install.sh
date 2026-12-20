#!/bin/sh
# Install a released clit binary for macOS or Linux.
set -eu

repo="zeromask1337/clit"
version="${CLIT_VERSION:-}"
install_dir="${CLIT_INSTALL_DIR:-$HOME/.local/bin}"

case "${XDG_DATA_HOME:-}" in
    /*) data_dir="$XDG_DATA_HOME/clit" ;;
    *) data_dir="$HOME/.local/share/clit" ;;
esac

usage() {
    cat <<'EOF'
Install clit from GitHub releases.

Usage: install.sh [--version VERSION] [--install-dir DIR]

Environment:
  CLIT_VERSION      Release version, with or without a leading "v" (default: latest)
  CLIT_INSTALL_DIR  Binary directory (default: ~/.local/bin)
  XDG_DATA_HOME     Base for clit/skills and clit/docs (default: ~/.local/share)
EOF
}

die() {
    printf 'clit installer: %s\n' "$*" >&2
    exit 1
}

while [ "$#" -gt 0 ]; do
    case "$1" in
        --version)
            [ "$#" -ge 2 ] || die "--version requires a value"
            version=$2
            shift 2
            ;;
        --version=*)
            version=${1#--version=}
            shift
            ;;
        --install-dir)
            [ "$#" -ge 2 ] || die "--install-dir requires a value"
            install_dir=$2
            shift 2
            ;;
        --install-dir=*)
            install_dir=${1#--install-dir=}
            shift
            ;;
        -h|--help)
            usage
            exit 0
            ;;
        *)
            die "unknown argument: $1 (try --help)"
            ;;
    esac
done

[ -n "$install_dir" ] || die "install directory cannot be empty"
case "$install_dir" in
    "~") install_dir=$HOME ;;
    \~/*) install_dir="$HOME/${install_dir#\~/}" ;;
esac

os=$(uname -s | tr '[:upper:]' '[:lower:]')
case "$os" in
    darwin|linux) ;;
    *) die "unsupported operating system: $os (supported: macOS, Linux)" ;;
esac

machine=$(uname -m)
case "$machine" in
    x86_64|amd64) arch=amd64 ;;
    arm64|aarch64) arch=arm64 ;;
    *) die "unsupported architecture: $machine (supported: arm64, amd64)" ;;
esac

command -v curl >/dev/null 2>&1 || die "curl is required"
command -v tar >/dev/null 2>&1 || die "tar is required"

if [ -z "$version" ]; then
    printf 'Finding the latest clit release...\n'
    latest=$(curl -fsSLI --proto '=https' --proto-redir '=https' -o /dev/null -w '%{url_effective}' "https://github.com/$repo/releases/latest") ||
        die "could not resolve the latest release"
    version=${latest##*/}
    [ -n "$version" ] || die "could not determine the latest release version"
fi
version=${version#v}
case "$version" in
    ''|*[!0-9A-Za-z._-]*) die "invalid version: $version" ;;
esac

tag="v$version"
archive="clit_v${version}_${os}_${arch}.tar.gz"
base_url="https://github.com/$repo/releases/download/$tag"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/clit-install.XXXXXX") || die "could not create a temporary directory"
staged=
cleanup() {
    rm -rf "$tmp"
    if [ -n "$staged" ]; then
        rm -f "$staged"
    fi
}
trap cleanup EXIT HUP INT TERM

printf 'Downloading clit %s for %s/%s...\n' "$version" "$os" "$arch"
curl -fsSL --proto '=https' --proto-redir '=https' "$base_url/$archive" -o "$tmp/$archive" ||
    die "could not download $archive"
curl -fsSL --proto '=https' --proto-redir '=https' "$base_url/SHA256SUMS" -o "$tmp/SHA256SUMS" ||
    die "could not download SHA256SUMS"

printf 'Verifying SHA-256 checksum...\n'
expected=$(awk -v file="$archive" '$2 == file || $2 == ("*" file) { print tolower($1); exit }' "$tmp/SHA256SUMS")
[ -n "$expected" ] || die "no checksum found for $archive"
if command -v sha256sum >/dev/null 2>&1; then
    actual=$(sha256sum "$tmp/$archive" | awk '{ print tolower($1) }')
elif command -v shasum >/dev/null 2>&1; then
    actual=$(shasum -a 256 "$tmp/$archive" | awk '{ print tolower($1) }')
else
    die "neither sha256sum nor shasum is available for checksum verification"
fi
[ "$actual" = "$expected" ] || die "checksum mismatch for $archive"

tar -xzf "$tmp/$archive" -C "$tmp" || die "could not extract $archive"
bundle="$tmp/clit_v${version}_${os}_${arch}"
source_bin="$bundle/clit"
[ -f "$source_bin" ] || die "archive did not contain clit"
[ -f "$bundle/skills/clit/SKILL.md" ] || die "archive did not contain the clit skill"
[ -d "$bundle/docs" ] || die "archive did not contain docs"

printf 'Installing clit in %s...\n' "$install_dir"
mkdir -p "$install_dir" || die "could not create $install_dir"
staged="$install_dir/.clit.tmp.$$"
cp "$source_bin" "$staged" || die "could not copy clit to $install_dir"
chmod 0755 "$staged"
mv -f "$staged" "$install_dir/clit" || die "could not install clit to $install_dir"
staged=

installed=$("$install_dir/clit" --version) || die "installed binary failed to run"
[ "$installed" = "$version" ] || die "installed binary reported version $installed, expected $version"

printf 'Installing agent skill and docs in %s...\n' "$data_dir"
for dir in skills/clit docs; do
    mkdir -p "$data_dir/$dir" || die "could not create $data_dir/$dir"
    cp -R "$bundle/$dir/." "$data_dir/$dir/" || die "could not install $dir"
done

printf 'Installed clit %s to %s/clit\n' "$version" "$install_dir"
case ":${PATH:-}:" in
    *":$install_dir:"*) ;;
    *)
        quoted_dir=$(printf '%s' "$install_dir" | sed "s/'/'\\\\''/g")
        printf "Add this line to your shell profile and run it now:\\n  export PATH='%s':\"\$PATH\"\\n" "$quoted_dir"
        ;;
esac
printf 'Run clit --help for commands or clit login to sign in privately in your terminal.\n'
printf 'Agent skill: %s/skills/clit/SKILL.md\nDocs: %s/docs/\n' "$data_dir" "$data_dir"
