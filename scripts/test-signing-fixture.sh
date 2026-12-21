#!/bin/sh
# Pin a disposable key in a temporary installer for offline integration tests.
set -eu
work=$1
openssl genrsa -out "$work/key" 3072 2>/dev/null
openssl rsa -in "$work/key" -pubout -out "$work/public.pem" 2>/dev/null
sed '/^-----BEGIN PUBLIC KEY-----$/,/^-----END PUBLIC KEY-----$/{
/^-----BEGIN PUBLIC KEY-----$/r '"$work"'/public.pem
d
}' install.sh > "$work/install.sh"
