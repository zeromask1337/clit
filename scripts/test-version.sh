#!/bin/sh
set -eu
cd "$(dirname "$0")/.."
plan=$PWD/scripts/next-version.sh
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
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
[ "$(go run -mod=readonly . --version)" = dev ]
go build -mod=readonly -ldflags="-X clit/internal/cli.version=1.11.0" -o "$work/clit" .
[ "$("$work/clit" --version)" = 1.11.0 ]
"$work/clit" commands | grep -q '"version":"1.11.0"'
echo 'Version tests passed'
