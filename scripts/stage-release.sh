#!/bin/sh
# Exercise the exact unsigned archives handed to the signing runner.
set -eu
cd "$(dirname "$0")/.."
scripts/package.sh --stage

work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
tag=v${CLIT_VERSION:?}
for target in darwin_arm64 darwin_amd64 linux_arm64 linux_amd64; do
    name="clit_${tag}_$target"
    tar -xzf "bin/staging/$tag/$name.tar.gz" -C "$work"
    bundle="$work/$name"
    test -x "$bundle/clit"
    go version -m "$bundle/clit" > "$work/build"
    grep -Fq "GOOS=${target%_*}" "$work/build"
    grep -Fq "GOARCH=${target#*_}" "$work/build"
    for file in README.md assets/icon.gif skills/clit/SKILL.md skills/clit/agents/openai.yaml docs/*.md; do
        cmp "$file" "$bundle/$file"
    done
done

host="$(go env GOHOSTOS)_$(go env GOHOSTARCH)"
native="$work/clit_${tag}_$host/clit"
test "$("$native" --version)" = "$CLIT_VERSION"
"$native" commands > "$work/commands"
grep -Fq "\"version\":\"$CLIT_VERSION\"" "$work/commands"
echo "Verified all four archives and smoke tested $tag on $host"
