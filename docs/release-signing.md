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

## Rehearse and publish

**CI** runs Blood, version, installer, signing and Homebrew tests on every PR.
PRs to `master` that change release inputs also stage the three archives in
parallel (`darwin_arm64`, `linux_arm64`, `linux_amd64`). This checks the target
platform and bundled files in every archive and runs `--version` and `commands`
on each runner's native binary. Ordinary source builds still report `dev`.

1. In Actions, run **Release** on `master` with patch, minor or major.
   Leave **dry_run** checked to run the same tests and packaging checks and
   keep the unsigned archives and checksums for one day. The summary shows
   the commit, the version calculated from the highest stable tag and any
   release notes already in the checkout.
   PRs and rehearsals use disposable test keys only. They cannot enter the
   signing or tap jobs, tag a release or publish.
2. Review the planned version and include `.github/releases/vX.Y.Z.md`
   in a PR. Describe user-visible changes and any upgrade steps as Markdown
   bullets starting with `- `. Publication requires at least one such bullet.
   See the [v1.1.1 example](https://github.com/zeromask-labs/clit/blob/master/.github/releases/v1.1.1.md).
3. After the notes land, run **Release** on `master` with the same bump
   and **dry_run** unchecked. This retests and rebuilds the selected commit.
   Pushes and tags never publish a release.

For example, rehearse a patch with
`gh workflow run release.yml --ref master -f bump=patch -f dry_run=true`.
Use `-f dry_run=false` only when ready to publish.

A separate runner downloads that build's archives and checksums. It hashes
the three expected files again, compares the manifest byte for byte, signs it
and verifies the signature against the public key in `install.sh`. It never
runs the downloaded binaries. GitHub then publishes the archives, `SHA256SUMS`
and `SHA256SUMS.sig`, tags the tested commit and uses its notes file verbatim.

## Homebrew setup and recovery

After GitHub publication, **Homebrew** downloads the published assets with
read access to Clit. It verifies the signature against the installer pin
and hashes all three named archives to reproduce the signed manifest exactly.
It never runs code from the downloads. It proposes `Formula/clit.rb` on a
`clit-vX.Y.Z` branch against `zeromask1337/homebrew-tap:master`. Review the
three URLs and digests before merging the tap PR. The formula installs the
binary plus `share/clit/skills/clit/` and `share/clit/docs/` from the same
archive. Check the installed formula with `brew test zeromask1337/tap/clit`.

In Clit's repository settings, create a separate `homebrew` environment
restricted to `master`. Add `HOMEBREW_TAP_TOKEN` there as an environment
secret. Use a fine-grained personal access token limited to
`zeromask1337/homebrew-tap` with read and write access to
[Contents](https://docs.github.com/en/rest/repos/contents#create-or-update-file-contents)
and [Pull requests](https://docs.github.com/en/rest/pulls/pulls#create-a-pull-request).
Only the proposal step receives this token. Missing credentials fail the job
without falling back to Clit's token or a local GitHub login.

If the tap job fails, the GitHub release stays published. Fix the problem
and dispatch **Homebrew** alone on `master` for the latest signed stable tag.
For the initial backfill while `v1.1.0` is latest, run
`gh workflow run homebrew.yml --ref master -f tag=v1.1.0`.
This needs no signing key or new release. Retries reuse a matching branch
and open PR, and stop if the tap is already up to date. Inspect conflicting
branch changes manually. The workflow rejects older releases.

## Signing configuration

The `release` environment is restricted to the `master` branch. Only the
signing step receives the encrypted RSA-3072 PEM in `CLIT_SIGNING_PEM` and
the passphrase in `CLIT_SIGNING_PASSPHRASE`. Reuse this pair across releases.
Keep a protected copy of the encrypted private key outside the checkout
and store its passphrase separately. Commit only the public key.

Review changes to the workflows, release scripts and `install.sh` before
merging. Anyone who can change workflows on `master` can use the environment
secrets. There is no separate deployment approval.

## Verify locally

Run `scripts/test-release-signing.sh` to test with a disposable key and a
temporary installer. To rehearse the build without signing or publishing,
run these commands from a checkout with the latest tags.

```sh
git fetch origin --tags
CLIT_VERSION=$(scripts/next-version.sh minor) scripts/stage-release.sh
```

This writes unsigned files to `bin/staging/vVERSION`. For a local signed
build on a trusted host, set `CLIT_SIGNING_KEY` to the absolute path of the
private key and run `CLIT_VERSION=$(scripts/next-version.sh minor) scripts/package.sh`.
OpenSSL prompts for the passphrase. The verified files go to `bin/release/vVERSION`.

Run `ruby scripts/test-homebrew.rb` for offline tests with a temporary key
and a fake tap API. To preview a real formula, download the six assets once
or use an existing directory containing them. Rendering works offline and
requires no tap credential. Only `--propose` enables writes.

```sh
gh release download v1.1.0 --dir bin/assets/v1.1.0
ruby scripts/homebrew.rb v1.1.0 bin/assets/v1.1.0 > bin/clit.rb && ruby -c bin/clit.rb
```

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
packager's and Homebrew verifier's PEM extraction accordingly. Test both generations
and reject cross-signed fixtures. Distribute the updated installer first.
Older installer copies will reject new releases. Retire the old private key.
If compromised, remove trust in that key, block affected versions and issue
fresh releases from verified sources. Never fall back to unsigned checksums.
