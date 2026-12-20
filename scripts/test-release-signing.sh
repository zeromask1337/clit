#!/bin/sh
# Exercise packaging and installation offline with a stub Go build and local assets.
set -eu
cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
mkdir "$work/scripts" "$work/stubs"
cp scripts/package.sh "$work/scripts/"
cp -R README.md assets docs skills "$work/"
openssl genrsa -out "$work/key" 3072 2>/dev/null
openssl rsa -in "$work/key" -pubout -out "$work/public.pem" 2>/dev/null
sed '/^-----BEGIN PUBLIC KEY-----$/,/^-----END PUBLIC KEY-----$/{
/^-----BEGIN PUBLIC KEY-----$/r '"$work"'/public.pem
d
}' install.sh > "$work/install.sh"
cd "$work"
export PATH="$work/stubs:$PATH" HOME="$work" TMPDIR="$work"
export CLIT_SIGNING_KEY="$work/key" CLIT_INSTALL_DIR="$work/dest"
cat > stubs/go <<'EOF'
#!/bin/sh
if [ "$1" = run ]; then echo "$CLIT_VERSION"; exit; fi
while [ "$1" != -o ]; do shift; done
printf '#!/bin/sh\necho "%s"\n' "$CLIT_VERSION" > "$2"
EOF
cat > stubs/curl <<'EOF'
#!/bin/sh
while [ "$#" -gt 3 ]; do shift; done
echo "${1##*/}" >> requests
cp "bin/release/v$CLIT_VERSION/${1##*/}" "$3"
EOF
chmod +x stubs/*
install_fixture() {
    sh install.sh
    [ "$("$CLIT_INSTALL_DIR/clit" --version)" = "$CLIT_VERSION" ]
}
reject() {
    echo original > "$CLIT_INSTALL_DIR/clit"
    if sh install.sh > log 2>&1; then echo "Unexpected success: $1"; exit 1; fi
    grep -F "$1" log || { cat log; exit 1; }
    [ "$(cat "$CLIT_INSTALL_DIR/clit")" = original ]
}

for CLIT_VERSION in 1.0.0 1.0.1; do
    export CLIT_VERSION
    sh scripts/package.sh
    install_fixture
done
if grep -q SHA256SUMS.sig requests; then exit 1; fi

CLIT_VERSION=1.0.2
sums=bin/release/v$CLIT_VERSION/SHA256SUMS
if CLIT_SIGNING_KEY='' sh scripts/package.sh 2> log; then exit 1; fi
grep -F CLIT_SIGNING_KEY log
openssl genrsa -out wrong 3072 2>/dev/null
if CLIT_SIGNING_KEY="$work/wrong" sh scripts/package.sh > log 2>&1; then exit 1; fi
[ ! -f "$sums" ]
sh scripts/package.sh
install_fixture
mv "$sums.sig" good.sig
reject 'could not download SHA256SUMS.sig'
openssl dgst -sha256 -sign wrong -out "$sums.sig" "$sums"
reject 'signature verification failed'
cp good.sig "$sums.sig"
dd if=/dev/zero of="$sums.sig" bs=16 count=1 conv=notrunc 2>/dev/null
reject 'signature verification failed'
cp good.sig "$sums.sig"
printf x >> "$sums.sig"
reject 'invalid RSA-3072 signature size'
mv good.sig "$sums.sig"
printf '\n' >> "$sums"
reject 'signature verification failed'
echo 'Release signing tests passed'
