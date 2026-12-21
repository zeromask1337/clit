#!/bin/sh
# Use a checkout with all release tags fetched.
set -eu
tags=$(git tag --sort=-version:refname --list 'v*')
latest=$(printf '%s\n' "$tags" | awk '/^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$/ {print substr($0, 2); exit}')
[ -n "$latest" ] || { echo "No stable release tag found. Fetch tags first." >&2; exit 1; }
major=${latest%%.*}
minor=${latest%.*}
minor=${minor#*.}
patch=${latest##*.}
case "${1:-patch}" in
    major) echo "$((major + 1)).0.0" ;;
    minor) echo "$major.$((minor + 1)).0" ;;
    patch) echo "$major.$minor.$((patch + 1))" ;;
    *) echo "Expected patch, minor or major" >&2; exit 1 ;;
esac
