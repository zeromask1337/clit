# Release signing

The standalone installer pins an RSA-3072 public key. It verifies the raw detached
signature `SHA256SUMS.sig` over the exact bytes of `SHA256SUMS` with SHA-256
before reading the archive digest. Missing OpenSSL, missing assets and invalid
signatures stop installation. The archive name in the manifest includes the
version and platform.

Only 1.0.0 and 1.0.1 predate signing. They retain checksum-only packaging and
installation with an installer warning. Never reuse these tags or extend the
exception for a failed release. The installer and GitHub's latest redirect
remain trust inputs. To prevent rollback to an unsigned release, use a reviewed
installer and specify a known signed version with `--version`.

## Activate before merging

1. Have the release maintainer provision a dedicated RSA-3072 signing key on a
   protected signing host. Keep the encrypted private PEM outside the checkout
   with owner-only access and a separately protected backup. Restrict signing
   to reviewed release code. Never expose the key to pull request builds.
2. Export the public PEM with `openssl pkey -in "$CLIT_SIGNING_KEY" -pubout`,
   where `CLIT_SIGNING_KEY` is the absolute private key path. Replace the entire
   placeholder PEM block in `install.sh`. Have a second maintainer compare the
   exported public key with the pin over an independent channel. Commit only
   the public key.
3. Run `scripts/test-release-signing.sh` for offline tests with disposable keys.
   These tests substitute their own pin. Separately rehearse packaging with the
   real pin and a fresh version on the protected host before publishing.
   Merge the pinned installer before marking the first signed release latest.

## Package and verify

Bump the CLI version to match the new tag. From a clean reviewed checkout,
set `CLIT_SIGNING_KEY` as above, export it and run `scripts/package.sh`.
OpenSSL can prompt for the passphrase. Packaging checks the signature against
the installer pin before moving files into `bin/release/vVERSION`. Only upload
after a successful run. Include all four archives, `SHA256SUMS` and
`SHA256SUMS.sig` together. Verify the staged downloads before publication.

For manual verification, start with a trusted copy of `install.sh` and the
downloaded assets in the same directory. Run from a shell with `set -e`.

```sh
sed -n '/^-----BEGIN PUBLIC KEY-----$/,/^-----END PUBLIC KEY-----$/p' install.sh > release.pem
[ "$(wc -c < SHA256SUMS.sig)" -eq 384 ]
openssl dgst -sha256 -verify release.pem -signature SHA256SUMS.sig SHA256SUMS
shasum -a 256 -c SHA256SUMS
```

## Rotate the key

Provision and review a new key as above. Before the first release with it,
update the installer to select the old pin only for an explicit list of
previously signed versions and the new pin for everything else. Update the
packager's PEM extraction to select only the new pin. Test both generations
and reject cross-signed fixtures. Distribute the updated installer first.
Older installer copies will reject new releases. Retire the old private key.
If compromised, remove trust in that key, block affected versions and issue
fresh releases from verified sources. Never fall back to unsigned checksums.
