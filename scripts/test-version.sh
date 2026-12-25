#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
plan=$PWD/scripts/next-version.sh
work=$(mktemp -d)
orig="$work/version.blood.orig"
cp src/version.blood "$orig"
cleanup() {
    cp "$orig" src/version.blood
    rm -rf "$work"
}
trap cleanup EXIT
(
    cd "$work"
    git init -q
    git -c user.name=test -c user.email=test@example.org commit -qm initial --allow-empty
    if "$plan" 2>/dev/null; then exit 1; fi
    for tag in v1.9.9 v1.10.2 v2.0.0-rc.1 v3.0 v04.0.0; do git tag "$tag"; done
    [ "$("$plan")" = 1.10.3 ]
    [ "$("$plan" minor)" = 1.11.0 ]
    [ "$("$plan" major)" = 2.0.0 ]
    if "$plan" invalid 2>/dev/null; then exit 1; fi
)
blood build --dev -o "$work/clit"
[ "$("$work/clit" --version)" = dev ]
"$work/clit" commands | grep -q '"version":"dev"'

printf 'namespace clit\n\npriv const VERSION: str = "1.11.0"\n' > src/version.blood
blood build --dev -o "$work/clit-rel"
[ "$("$work/clit-rel" --version)" = 1.11.0 ]
"$work/clit-rel" commands | grep -q '"version":"1.11.0"'
echo 'Version tests passed'
