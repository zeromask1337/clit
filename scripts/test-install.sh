#!/bin/sh
# Exercise the installer offline with a miniature release.
set -eu
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
export HOME="$tmp/home" PATH="$tmp/bin:$PATH" CLIT_VERSION=1.2.3
unset CLIT_INSTALL_DIR XDG_DATA_HOME
name=clit_v1.2.3_linux_amd64
mkdir -p "$HOME" "$tmp/bin" "$tmp/$name"
cp -R skills docs "$tmp/$name/"
printf '#!/bin/sh\necho 1.2.3\n' > "$tmp/$name/clit"
cat > "$tmp/bin/uname" <<'STUB'
#!/bin/sh
case "$1" in -s) echo Linux ;; -m) echo x86_64 ;; esac
STUB
cat > "$tmp/bin/curl" <<'STUB'
#!/bin/sh
while [ "$1" != -o ]; do shift; done
cp "$HOME/../${2##*/}" "$2"
STUB
chmod +x "$tmp/bin/"*
pack_release() (
    cd "$tmp"
    tar czf "$name.tar.gz" "$name"
    (sha256sum "$name.tar.gz" 2>/dev/null || shasum -a 256 "$name.tar.gz") > SHA256SUMS
)

pack_release

sh install.sh > "$tmp/log"
test -x "$HOME/.local/bin/clit"
diff -r skills/clit "$HOME/.local/share/clit/skills/clit"
diff -r docs "$HOME/.local/share/clit/docs"
for hint in 'export PATH=' 'clit login' 'clit --help' 'skills/clit/SKILL.md'; do
    grep -Fq "$hint" "$tmp/log"
done

export XDG_DATA_HOME="$tmp/custom data" CLIT_INSTALL_DIR="$tmp/custom bin"
export PATH="$CLIT_INSTALL_DIR:$PATH"
sh install.sh > "$tmp/log"
sh install.sh > "$tmp/log"
test -x "$CLIT_INSTALL_DIR/clit"
diff -r skills/clit "$XDG_DATA_HOME/clit/skills/clit"
diff -r docs "$XDG_DATA_HOME/clit/docs"
if grep -q 'export PATH=' "$tmp/log"; then exit 1; fi

rm "$tmp/$name/skills/clit/SKILL.md"
pack_release
if sh install.sh --install-dir "$tmp/incomplete" > "$tmp/log" 2>&1; then exit 1; fi
grep -q 'archive did not contain the clit skill' "$tmp/log"
test ! -e "$tmp/incomplete/clit"
