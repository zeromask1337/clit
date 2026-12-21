#!/bin/sh
# CI splits packaging across runners. A local invocation does both steps.
set -eu
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOFLAGS='' GOWORK=off COPYFILE_DISABLE=1 LC_ALL=C
version=${CLIT_VERSION:?Set CLIT_VERSION to the planned release version}
if ! printf '%s\n' "$version" | awk -F. '
    NF != 3 || NR != 1 { exit 1 }
    { for (i = 1; i <= 3; i++) if ($i !~ /^(0|[1-9][0-9]*)$/) exit 1 }
'; then
    echo "Expected CLIT_VERSION in X.Y.Z format" >&2
    exit 1
fi
mode=${1:-}
unsigned="bin/staging/v$version"
output="bin/release/v$version"
sign=yes
case "$mode" in
    --stage) output=$unsigned; sign=no ;;
    --sign) ;;
    '') case "$version" in 1.0.0|1.0.1) sign=no ;; esac ;;
    *) echo "Usage: scripts/package.sh [--stage | --sign]" >&2; exit 1 ;;
esac
if [ "$sign" = yes ]; then
    : "${CLIT_SIGNING_KEY:?Set CLIT_SIGNING_KEY to the release private key path}"
fi
mkdir -p "$output"
stage=$(mktemp -d "$output/.pack.XXXXXX")
trap 'rm -rf "$stage"' EXIT

for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
    os=${target%/*}
    arch=${target#*/}
    name="clit_v${version}_${os}_${arch}"
    if [ "$mode" = --sign ]; then
        # The signing runner only handles the four expected archives as data.
        cp "$unsigned/$name.tar.gz" "$stage/"
        continue
    fi
    printf 'Building %s\n' "$name"
    mkdir "$stage/$name"
    GOOS=$os GOARCH=$arch go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w -X clit/internal/cli.version=$version" -o "$stage/$name/clit" .
    cp README.md "$stage/$name/"
    mkdir -p "$stage/$name/assets" "$stage/$name/skills/clit/agents" "$stage/$name/docs"
    cp assets/icon.gif "$stage/$name/assets/"
    cp skills/clit/SKILL.md "$stage/$name/skills/clit/"
    cp skills/clit/agents/openai.yaml "$stage/$name/skills/clit/agents/"
    cp docs/*.md "$stage/$name/docs/"
    tar -czf "$stage/$name.tar.gz" -C "$stage" "$name"
done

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
