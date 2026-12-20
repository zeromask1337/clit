#!/bin/sh
# Install a released clit binary for macOS or Linux.
set -eu

repo="zeromask1337/clit"
version="${CLIT_VERSION:-}"
install_dir="${CLIT_INSTALL_DIR:-$HOME/.local/bin}"

usage() {
    cat <<'EOF'
Install clit from GitHub releases.

Usage: install.sh [--version VERSION] [--install-dir DIR]

Environment:
  CLIT_VERSION      Release version, with or without a leading "v" (default: latest)
  CLIT_INSTALL_DIR  Destination directory (default: ~/.local/bin)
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

case "$version" in
    1.0.0|1.0.1)
        printf 'Warning: clit %s predates signing. Checking archive checksum only.\n' "$version" >&2
        ;;
    *)
        command -v openssl >/dev/null 2>&1 || die "openssl is required for signature verification"
        cat > "$tmp/release.pem" <<'PEM'
-----BEGIN PUBLIC KEY-----
PROVISION_RELEASE_KEY_BEFORE_MERGE
-----END PUBLIC KEY-----
PEM
        curl -fsSL --proto '=https' --proto-redir '=https' "$base_url/SHA256SUMS.sig" -o "$tmp/SHA256SUMS.sig" ||
            die "could not download SHA256SUMS.sig"
        # Some OpenSSL versions ignore extra bytes after an RSA signature.
        [ "$(wc -c < "$tmp/SHA256SUMS.sig")" -eq 384 ] || die "invalid RSA-3072 signature size"
        openssl dgst -sha256 -verify "$tmp/release.pem" -signature "$tmp/SHA256SUMS.sig" "$tmp/SHA256SUMS" >/dev/null ||
            die "SHA256SUMS signature verification failed"
        ;;
esac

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
source_bin="$tmp/clit_v${version}_${os}_${arch}/clit"
[ -f "$source_bin" ] || die "archive did not contain clit"

mkdir -p "$install_dir" || die "could not create $install_dir"
staged="$install_dir/.clit.tmp.$$"
cp "$source_bin" "$staged" || die "could not copy clit to $install_dir"
chmod 0755 "$staged"
mv -f "$staged" "$install_dir/clit" || die "could not install clit to $install_dir"
staged=

installed=$("$install_dir/clit" --version) || die "installed binary failed to run"
[ "$installed" = "$version" ] || die "installed binary reported version $installed, expected $version"

printf 'Installed clit %s to %s/clit\n' "$version" "$install_dir"
case ":${PATH:-}:" in
    *":$install_dir:"*) ;;
    *) printf 'Add %s to PATH before running clit.\n' "$install_dir" ;;
esac
