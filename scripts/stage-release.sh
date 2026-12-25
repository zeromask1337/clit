#!/bin/sh
# Stage and smoke-test a native release archive on the matching host runner.
set -eu
cd "$(dirname "$0")/.."

target=""
if [ "${1:-}" = --target ]; then
    target=${2:?Usage: scripts/stage-release.sh [--target <os>/<arch>]}
else
    os=$(uname -s | tr '[:upper:]' '[:lower:]')
    case "$(uname -m)" in
        arm64|aarch64) arch=arm64 ;;
        x86_64|amd64)  arch=amd64 ;;
        *) echo "Unsupported host architecture: $(uname -m)" >&2; exit 1 ;;
    esac
    target="$os/$arch"
fi

scripts/package.sh --archive "$target"

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tag=v${CLIT_VERSION:?}
os=${target%/*}
arch=${target#*/}
name="clit_${tag}_${os}_${arch}"
tar -xzf "bin/staging/$tag/$name.tar.gz" -C "$work"
bundle="$work/$name"
test -x "$bundle/clit"

info=$(file "$bundle/clit")
case "$os/$arch" in
    darwin/arm64) printf '%s\n' "$info" | grep -Eq 'Mach-O.*arm64' ;;
    linux/arm64)  printf '%s\n' "$info" | grep -Eq 'ELF.*(ARM aarch64|aarch64)' ;;
    linux/amd64)  printf '%s\n' "$info" | grep -Eq 'ELF.*x86-64' ;;
    *) echo "Unsupported target: $target" >&2; exit 1 ;;
esac

for f in README.md assets/icon.gif skills/clit/SKILL.md skills/clit/agents/openai.yaml docs/*.md; do
    cmp "$f" "$bundle/$f"
done

native="$bundle/clit"
test "$("$native" --version)" = "$CLIT_VERSION"
"$native" commands > "$work/commands"
grep -Fq "\"version\":\"$CLIT_VERSION\"" "$work/commands"
echo "Verified and smoke tested $name"
