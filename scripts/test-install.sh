#!/bin/sh
# Offline installer integration tests. Only use generated fixtures.
set -eu
cd "$(dirname "$0")/.."
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
export HOME="$root/home" TMPDIR="$root" PATH="$root/bin:/usr/bin:/bin"
export XDG_DATA_HOME="$root/data" CLIT_INSTALL_DIR="$root/custom bin" CLIT_VERSION=1.2.3
sh scripts/test-signing-fixture.sh "$root"
export fixture="$root/fixture"
mkdir -p "$root/bin" "$HOME/.clit" "$XDG_DATA_HOME/clit/docs" "$fixture"
echo session > "$HOME/.clit/session"
echo mine > "$XDG_DATA_HOME/clit/docs/mine"

cat > "$root/bin/curl" <<'STUB'
#!/bin/sh
set -eu
echo download >> "$fixture/log"
while [ "$#" -gt 0 ]; do
    case "$1" in
        https://*/latest) echo https://github.com/example/releases/tag/v1.2.3; exit ;;
        https://*) file=${1##*/} ;;
        -o) output=$2; shift ;;
    esac
    shift
done
cp "$fixture/$file" "$output"
STUB
chmod +x "$root/bin/curl"

release() (
    project=$PWD
    cd "$fixture"
    os=$(uname -s | tr '[:upper:]' '[:lower:]')
    case "$(uname -m)" in
        arm64|aarch64) arch=arm64 ;;
        *) arch=amd64 ;;
    esac
    name="clit_v${1}_${os}_${arch}"
    mkdir -p "$name"
    cp -R "$project/skills" "$project/docs" "$name/"
    if [ "${3:-}" = incomplete ]; then rm "$name/skills/clit/SKILL.md"; fi
    # shellcheck disable=SC2016 # The fixture checks its own arguments.
    printf '#!/bin/sh\n[ "$1" = --version ] || exit 1\n%s\n' "$2" > "$name/clit"
    tar -czf "$name.tar.gz" "$name"
    shasum -a 256 "$name.tar.gz" > SHA256SUMS
    openssl dgst -sha256 -sign "$root/key" -out SHA256SUMS.sig SHA256SUMS
)

reason=
reject() {
    if sh "$root/install.sh" "$@" > "$root/output" 2>&1; then
        echo "unexpected success: $*" >&2
        exit 1
    fi
    grep -q "$reason" "$root/output" || { cat "$root/output"; exit 1; }
}

bin="$CLIT_INSTALL_DIR/clit"
receipt="$CLIT_INSTALL_DIR/.clit-install.sha256"
release 1.2.3 'echo 1.2.3'
(
    unset CLIT_INSTALL_DIR XDG_DATA_HOME
    sh "$root/install.sh" > "$root/output"
    test -x "$HOME/.local/bin/clit"
    diff -r skills/clit "$HOME/.local/share/clit/skills/clit"
    diff -r docs "$HOME/.local/share/clit/docs"
    for hint in 'export PATH=' 'clit login' 'clit --help' 'skills/clit/SKILL.md'; do
        grep -Fq "$hint" "$root/output"
    done
    sh "$root/install.sh" --uninstall
)

PATH="$CLIT_INSTALL_DIR:$PATH" sh "$root/install.sh" > "$root/output"
if grep -q 'export PATH=' "$root/output"; then exit 1; fi
diff -r skills/clit "$XDG_DATA_HOME/clit/skills/clit"
cmp docs/account.md "$XDG_DATA_HOME/clit/docs/account.md"
rm "$XDG_DATA_HOME/clit/skills/clit/SKILL.md"
sh "$root/install.sh"
diff -r skills/clit "$XDG_DATA_HOME/clit/skills/clit"
echo unrelated > "$CLIT_INSTALL_DIR/other"
rm "$fixture/log"
sh "$root/install.sh"
[ ! -e "$fixture/log" ]
CLIT_VERSION='' sh "$root/install.sh"
[ "$(cat "$fixture/log")" = download ]
sh "$root/install.sh" --reinstall
[ "$(wc -l < "$fixture/log")" -eq 4 ]

release 2 'echo 2' incomplete
reason='archive did not contain the clit skill' reject --version 2
[ "$("$bin" --version)" = 1.2.3 ]
release 2 'exit 1'
reason='failed to run' reject --version 2
release 2 'echo 20'
reason='reported version' reject --version 2
[ "$("$bin" --version)" = 1.2.3 ]
release 2 'echo 2'
sh "$root/install.sh" --version v2
[ "$("$bin" --version)" = 2 ]

cp "$bin" "$root/original"
echo changed >> "$bin"
reason='receipt mismatch' reject --uninstall
reason='receipt mismatch' reject
cp "$root/original" "$bin"
sh "$root/install.sh" --uninstall
sh "$root/install.sh" --uninstall
[ ! -e "$bin" ] && [ ! -e "$receipt" ] || exit 1
[ "$(cat "$HOME/.clit/session")" = session ]
[ "$(cat "$XDG_DATA_HOME/clit/docs/mine")" = mine ]
[ "$(cat "$CLIT_INSTALL_DIR/other")" = unrelated ]

legacy="$HOME/.local/bin"
mkdir -p "$legacy"
cp "$root/original" "$legacy/clit"
reason=legacy reject --install-dir "$legacy"
reason=legacy reject --install-dir "$legacy" --uninstall
ln -s "$legacy/clit" "$bin"
reason=symlink reject --uninstall
rm "$bin"
ln -s "$legacy/clit" "$receipt"
reason=symlink reject
rm "$receipt"
[ "$("$legacy/clit" --version)" = 2 ]
ln -s ../Cellar/clit/2/bin/clit "$bin"
reason='brew upgrade clit' reject --uninstall
[ -L "$bin" ]
rm "$bin"
printf '#!/bin/sh\nexit 0\n' > "$root/bin/brew"
chmod +x "$root/bin/brew"
reason='brew upgrade clit' reject
[ ! -e "$bin" ]
echo 'Installer tests passed'
