#!/bin/sh
# CI splits packaging across native runners and a signing runner.
# A local invocation builds all targets and signs (or stages with --stage).
set -eu
cd "$(dirname "$0")/.."
export COPYFILE_DISABLE=1 LC_ALL=C
version=${CLIT_VERSION:?Set CLIT_VERSION to the planned release version}
if ! printf '%s\n' "$version" | awk -F. '
    NF != 3 || NR != 1 { exit 1 }
    { for (i = 1; i <= 3; i++) if ($i !~ /^(0|[1-9][0-9]*)$/) exit 1 }
'; then
    echo "Expected CLIT_VERSION in X.Y.Z format" >&2
    exit 1
fi

mode=${1:-}
archive_target=${2:-}
unsigned="bin/staging/v$version"
output="bin/release/v$version"
sign=yes
all_targets="darwin/arm64 linux/arm64 linux/amd64"

case "$mode" in
    --archive)
        [ -n "$archive_target" ] || { echo "Usage: scripts/package.sh --archive <os>/<arch>" >&2; exit 1; }
        output=$unsigned
        sign=no
        targets="$archive_target"
        ;;
    --finalize-stage)
        output=$unsigned
        sign=no
        targets="$all_targets"
        ;;
    --stage)
        output=$unsigned
        sign=no
        targets="$all_targets"
        ;;
    --sign)
        targets="$all_targets"
        ;;
    '')
        case "$version" in 1.0.0|1.0.1) sign=no ;; esac
        targets="$all_targets"
        ;;
    *)
        echo "Usage: scripts/package.sh [--stage | --archive <os>/<arch> | --finalize-stage | --sign]" >&2
        exit 1
        ;;
esac

if [ "$sign" = yes ]; then
    : "${CLIT_SIGNING_KEY:?Set CLIT_SIGNING_KEY to the release private key path}"
fi

mkdir -p "$output"
stage=$(mktemp -d "$output/.pack.XXXXXX")
version_backup=""
cleanup() {
    if [ -n "$version_backup" ] && [ -f "$version_backup" ]; then
        cp "$version_backup" src/version.blood
    fi
    rm -rf "$stage"
}
trap cleanup EXIT

if [ "$mode" != --sign ] && [ "$mode" != --finalize-stage ] && [ -f src/version.blood ]; then
    version_backup="$stage/version.blood.orig"
    cp src/version.blood "$version_backup"
    printf 'namespace clit\n\npriv const VERSION: str = "%s"\n' "$version" > src/version.blood
fi

for target in $targets; do
    os=${target%/*}
    arch=${target#*/}
    name="clit_v${version}_${os}_${arch}"
    if [ "$mode" = --sign ] || [ "$mode" = --finalize-stage ]; then
        cp "$unsigned/$name.tar.gz" "$stage/"
        continue
    fi
    printf 'Building %s\n' "$name"
    mkdir "$stage/$name"
    if [ "$mode" = --archive ]; then
        blood build -o "$stage/$name/clit"
    else
        blood_target=""
        case "$target" in
            darwin/arm64) blood_target=macos-arm64 ;;
            linux/arm64)  blood_target=linux-arm64 ;;
            linux/amd64)  blood_target=linux-x64 ;;
            *) echo "Unsupported target: $target" >&2; exit 1 ;;
        esac
        blood build --target "$blood_target" -o "$stage/$name/clit"
    fi
    cp README.md "$stage/$name/"
    mkdir -p "$stage/$name/assets" "$stage/$name/skills/clit/agents" "$stage/$name/docs"
    cp assets/icon.gif "$stage/$name/assets/"
    cp skills/clit/SKILL.md "$stage/$name/skills/clit/"
    cp skills/clit/agents/openai.yaml "$stage/$name/skills/clit/agents/"
    cp docs/*.md "$stage/$name/docs/"
    tar -czf "$stage/$name.tar.gz" -C "$stage" "$name"
done

if [ "$mode" = --archive ]; then
    mv "$stage"/*.tar.gz "$output/"
    exit 0
fi

checksum() {
    if command -v sha256sum >/dev/null 2>&1; then
        sha256sum "$@"
    else
        shasum -a 256 "$@"
    fi
}
(cd "$stage" && checksum clit_*.tar.gz > SHA256SUMS && checksum -c SHA256SUMS)
if [ "$mode" = --sign ]; then
    cmp "$unsigned/SHA256SUMS" "$stage/SHA256SUMS"
fi
if [ "$sign" = yes ]; then
    # Check against the same key that users receive in the standalone installer.
    sed -n '/^-----BEGIN PUBLIC KEY-----$/,/^-----END PUBLIC KEY-----$/p' install.sh > "$stage/release.pem"
    set --
    if [ -n "${CLIT_SIGNING_PASSPHRASE:-}" ]; then
        set -- -passin env:CLIT_SIGNING_PASSPHRASE
    fi
    openssl dgst -sha256 "$@" -sign "$CLIT_SIGNING_KEY" -out "$stage/SHA256SUMS.sig" "$stage/SHA256SUMS"
    [ "$(wc -c < "$stage/SHA256SUMS.sig")" -eq 384 ] || exit 1
    openssl dgst -sha256 -verify "$stage/release.pem" -signature "$stage/SHA256SUMS.sig" "$stage/SHA256SUMS"
fi
mv "$stage"/*.tar.gz "$stage"/SHA256SUMS* "$output/"
