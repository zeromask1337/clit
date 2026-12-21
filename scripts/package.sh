#!/bin/sh
# Build the public archives without any local profile files or test credentials.
set -eu
cd "$(dirname "$0")/.."
export CGO_ENABLED=0 GOFLAGS='' GOWORK=off COPYFILE_DISABLE=1
version=$(go run -mod=readonly . --version)
case "$version" in
    1.0.0|1.0.1) sign=no ;;
    *) sign=yes
       : "${CLIT_SIGNING_KEY:?Set CLIT_SIGNING_KEY to the release private key path}" ;;
esac
output="bin/release/v$version"
mkdir -p "$output"
stage=$(mktemp -d "$output/.pack.XXXXXX")
trap 'rm -rf "$stage"' EXIT

for target in darwin/arm64 darwin/amd64 linux/arm64 linux/amd64; do
    os=${target%/*}
    arch=${target#*/}
    name="clit_v${version}_${os}_${arch}"
    printf 'Building %s\n' "$name"
    mkdir "$stage/$name"
    GOOS=$os GOARCH=$arch go build -mod=readonly -trimpath -buildvcs=false -ldflags="-s -w" -o "$stage/$name/clit" .
    cp README.md "$stage/$name/"
    mkdir -p "$stage/$name/assets" "$stage/$name/skills/clit/agents" "$stage/$name/docs"
    cp assets/icon.gif "$stage/$name/assets/"
    cp skills/clit/SKILL.md "$stage/$name/skills/clit/"
    cp skills/clit/agents/openai.yaml "$stage/$name/skills/clit/agents/"
    cp docs/*.md "$stage/$name/docs/"
    tar -czf "$stage/$name.tar.gz" -C "$stage" "$name"
done

(cd "$stage" && shasum -a 256 clit_*.tar.gz > SHA256SUMS && shasum -a 256 -c SHA256SUMS)
if [ "$sign" = yes ]; then
    # Check against the same key that users receive in the standalone installer.
    sed -n '/^-----BEGIN PUBLIC KEY-----$/,/^-----END PUBLIC KEY-----$/p' install.sh > "$stage/release.pem"
    openssl dgst -sha256 -sign "$CLIT_SIGNING_KEY" -out "$stage/SHA256SUMS.sig" "$stage/SHA256SUMS"
    [ "$(wc -c < "$stage/SHA256SUMS.sig")" -eq 384 ] || exit 1
    openssl dgst -sha256 -verify "$stage/release.pem" -signature "$stage/SHA256SUMS.sig" "$stage/SHA256SUMS"
fi
mv "$stage"/*.tar.gz "$stage"/SHA256SUMS* "$output/"
