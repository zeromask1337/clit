#!/bin/sh
# Install a released clit binary for macOS or Linux.
set -eu

repo="zeromask-labs/clit"
action=install
version="${CLIT_VERSION:-}"
install_dir="${CLIT_INSTALL_DIR:-$HOME/.local/bin}"

case "${XDG_DATA_HOME:-}" in
    /*) data_dir="$XDG_DATA_HOME/clit" ;;
    *) data_dir="$HOME/.local/share/clit" ;;
esac

usage() {
    cat <<'EOF'
Install clit from GitHub releases.

Usage: install.sh [--reinstall] [--version VERSION] [--install-dir DIR]
       install.sh --uninstall [--install-dir DIR]

  --reinstall  Install even if the requested version is already present
  --uninstall  Remove only the installer-managed binary and receipt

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
        --uninstall|--reinstall)
            [ "$action" = install ] || die "choose only one lifecycle option"
            action=${1#--}
            shift
            ;;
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

case "$install_dir" in
    /*) ;;
    *) install_dir="$PWD/$install_dir" ;;
esac
target="$install_dir/clit"
receipt="$install_dir/.clit-install.sha256"

brew_advice() {
    die "Homebrew manages clit. Use brew upgrade clit or brew uninstall clit."
}

# Check the physical destination too, including a symlinked opt directory.
physical=$(CDPATH='' cd -P "$install_dir" 2>/dev/null && pwd -P) || physical=$install_dir
# A separate Homebrew installation should not prevent removing our own copy.
active=
if [ "$action" != uninstall ] || [ ! -f "$receipt" ]; then
    active=$(command -v clit || true)
    if command -v brew >/dev/null 2>&1 && brew list --formula clit >/dev/null 2>&1; then
        brew_advice
    fi
fi
for path in "$physical/clit" "$active"; do
    case "$path" in
        */Cellar/clit/*|*/opt/clit/bin/clit) brew_advice ;;
    esac
    if [ -L "$path" ]; then
        case "$(readlink "$path")" in
            */Cellar/clit/*|*/opt/clit/bin/clit) brew_advice ;;
        esac
    fi
done

binary_hash() {
    if command -v sha256sum >/dev/null 2>&1; then
        result=$(sha256sum < "$1") || return 1
    else
        result=$(shasum -a 256 < "$1") || return 1
    fi
    printf '%s\n' "${result%% *}"
}

check_ownership() {
    [ ! -L "$target" ] && [ ! -L "$receipt" ] || die "refusing symlink at $target or $receipt"
    if [ -e "$target" ] || [ -e "$receipt" ]; then
        [ -f "$target" ] && [ -f "$receipt" ] ||
            die "unmanaged install or incomplete receipt at $target. For a legacy script install, move the old binary aside first."
        digest=$(binary_hash "$target") || die "cannot hash $target"
        [ -n "$digest" ] || die "empty checksum for $target"
        printf '%s\n' "$digest" | cmp -s - "$receipt" ||
            die "receipt mismatch. Leaving $target untouched"
    fi
}

check_ownership
if [ "$action" = uninstall ]; then
    if [ -f "$target" ]; then
        rm "$target" "$receipt"
        printf 'Removed %s and its installer receipt. Profiles and sessions preserved.\n' "$target"
    else
        printf 'No installer-managed clit at %s\n' "$target"
    fi
    exit 0
fi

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

if [ "$action" = install ] && [ -x "$target" ] &&
    [ -f "$data_dir/skills/clit/SKILL.md" ] &&
    [ -f "$data_dir/skills/clit/agents/openai.yaml" ] &&
    [ -d "$data_dir/docs" ] &&
    current=$("$target" --version) && [ "$current" = "$version" ]; then
    printf 'clit %s is already installed at %s\n' "$version" "$target"
    exit 0
fi

tag="v$version"
archive="clit_v${version}_${os}_${arch}.tar.gz"
base_url="https://github.com/$repo/releases/download/$tag"

tmp=$(mktemp -d "${TMPDIR:-/tmp}/clit-install.XXXXXX") || die "could not create a temporary directory"
staged=
cleanup() {
    rm -rf "$tmp"
    if [ -n "$staged" ]; then
        rm -rf "$staged"
    fi
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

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
MIIBojANBgkqhkiG9w0BAQEFAAOCAY8AMIIBigKCAYEAkEqA4GESxfzU876RZHnC
o/NIie4tiosY4ijwaweXzeOc7TBjOApWg42i3GAcIy5IEnMiYFbS+KS3FZM14+rT
pzZmjbb2Doqf+wxzBueOTBHHKRc863MWVRiANP5himp55ltUmPs2C7see1+slL07
Envq29sMIdGsh4xnV2egIOdKlIR+OePIARJ4KzuE99vM9bl3r0ms0i8fM/ka9ExE
rzF9gfgLfPSDjEWulEGuh32vfDB8r80sy4199J6mV9XkjoqAZeOJ92Jvai4P2X/Y
NLB4WuWtKP0jtGWUlbkxDzyQwldh2UkHBudYJBb67WYIYDaar04IOJAM2KsTSfTf
cz1siIHdvZlOstOHauvlh0BIoqf3D6c/UkHz+tCzj+OO+4zd0Hke13QODZ1hC+6d
4fnoGdckowpr6fskZAaiHIhQ8h2QJ+zE81MSoQtvI6/PTjbCiLEzOjxr3jl0VLlA
dXi/Dxl4ALsrgXgTpqnJlclGAMgSAKFAqFRbTJDG+Dm9AgMBAAE=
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
staged=$(mktemp -d "$install_dir/.clit.tmp.XXXXXX") || die "could not stage clit"
cp "$source_bin" "$staged/clit" || die "could not copy clit to $install_dir"
chmod 0755 "$staged/clit"
installed=$("$staged/clit" --version) || die "staged binary failed to run"
[ "$installed" = "$version" ] || die "staged binary reported version $installed, expected $version"
binary_hash "$staged/clit" > "$staged/receipt" || die "could not create receipt"
check_ownership
mv -f "$staged/clit" "$target" || die "could not install clit to $install_dir"
mv -f "$staged/receipt" "$receipt" || die "installed clit but could not save $receipt"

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
