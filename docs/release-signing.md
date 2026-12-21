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

## Publish a release

In GitHub Actions, open **Release**, select **Run workflow** on `master`,
choose patch, minor or major and run it. That is the only manual step.
Pushes and tags do not start a release. To dispatch the same workflow from
the terminal, run, for example, `gh workflow run release.yml --ref master -f bump=minor`.

The read-only build job increments the highest stable `vX.Y.Z` tag, runs the
tests, stamps four binaries and checks the Linux executable's version.
Ordinary source builds report `dev`.

A separate runner downloads that build's archives and checksums. It hashes
the four expected files again, compares the manifest byte for byte, signs it
and verifies the signature against the public key in `install.sh`. It never
runs the downloaded binaries. GitHub then publishes the archives, `SHA256SUMS`
and `SHA256SUMS.sig` and tags the tested commit.

## Signing configuration

The `release` environment is restricted to the `master` branch. Only the
signing step receives the encrypted RSA-3072 PEM in `CLIT_SIGNING_PEM` and
the passphrase in `CLIT_SIGNING_PASSPHRASE`. Reuse this pair across releases.
Keep a protected copy of the encrypted private key outside the checkout
and store its passphrase separately. Commit only the public key.

Review changes to the workflow, `scripts/package.sh` and `install.sh` before
merging. Anyone who can change workflows on `master` can use the environment
secrets. There is no separate deployment approval.

## Verify locally

Run `scripts/test-release-signing.sh` to test with a disposable key and a
temporary installer. To rehearse the build without signing or publishing,
run these commands from a checkout with the latest tags.

```sh
git fetch origin --tags
CLIT_VERSION=$(scripts/next-version.sh minor) scripts/package.sh --stage
```

This writes unsigned files to `bin/staging/vVERSION`. For a local signed
build on a trusted host, set `CLIT_SIGNING_KEY` to the absolute path of the
private key and run the same command without `--stage`. OpenSSL prompts
for the passphrase. The verified files go to `bin/release/vVERSION`.

For manual verification, start with a trusted copy of `install.sh` and the
downloaded assets in the same directory. Run from a shell with `set -e`.

```sh
sed -n '/^-----BEGIN PUBLIC KEY-----$/,/^-----END PUBLIC KEY-----$/p' install.sh > release.pem
[ "$(wc -c < SHA256SUMS.sig)" -eq 384 ]
openssl dgst -sha256 -verify release.pem -signature SHA256SUMS.sig SHA256SUMS
shasum -a 256 -c SHA256SUMS
```

## Rotate the key

Generate a new encrypted RSA-3072 key pair and independently verify the
public key exported with `openssl pkey -in "$CLIT_SIGNING_KEY" -pubout`.
Before replacing the two environment secrets,
update the installer to select the old pin only for an explicit list of
previously signed versions and the new pin for everything else. Update the
packager's PEM extraction to select only the new pin. Test both generations
and reject cross-signed fixtures. Distribute the updated installer first.
Older installer copies will reject new releases. Retire the old private key.
If compromised, remove trust in that key, block affected versions and issue
fresh releases from verified sources. Never fall back to unsigned checksums.
