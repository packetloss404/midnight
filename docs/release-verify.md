# Release verification

**Stop before installation.** The first public candidate is
`v0.1.0-alpha.1` (Debian `0.1.0~alpha.1-1`). No trusted fingerprint or
signed release is available yet. The commands below describe the verification
procedure once those prerequisites exist. They are not a release receipt.

## Before tagging

1. Confirm the candidate is on `main` under the [merge policy](governance/merge-policy.md)
   and verify all CI jobs on that commit. Check out that exact commit
   detached in a clean Linux checkout and run `make release-check` and
   `make package-deb`. The package build rejects a dirty tree, untracked
   web environment files and inherited `VITE_*` overrides.
2. Review the [key custody plan](../agile/handoff/governance/RELEASE_KEY_CUSTODY.md)
   and publish the approved primary key fingerprint in the
   [reviewed key list](release/keys/midnight-release-fingerprint.txt)
   and at the reserved HTTPS location below. Configure the
   `midnight-release` GitHub environment with tag restrictions, required
   independent review and the armored public certificate in its
   `MIDNIGHT_RELEASE_PUBLIC_KEY` environment secret. Keep private keys,
   tokens for the hardware device and PINs off GitHub. This supersedes the
   historical secret names in the custody plan.
3. Approve the public CLI name and derived platform packages. Set the
   `MIDNIGHT_NPM_PACKAGE` Actions variable for the publication kit.
   Keep `MIDNIGHT_DISTRIBUTION_PUBLISH` off until the npm publisher,
   Homebrew tap and Scoop bucket are separately authorized and provisioned.
4. Run the [release workflow](../.github/workflows/release.yml) manually
   with the candidate tag as input. This builds a **snapshot** CLI, an
   unsigned Debian package from the changelog and five local OCI images.
   A dispatch has read-only repository permissions, even when run from a tag.
   Expect warnings for unsigned artifacts. Investigate any failures.
5. Only after verification and approval, create an annotated tag on the
   exact verified main commit and push that tag once. Check that the
   tag is protected and absent before pushing. The tag workflow signs
   packages and checksums, copies the attested image indexes to GHCR,
   verifies signatures, then creates the GitHub prerelease. Review
   [Actions](https://github.com/packetloss404/midnight/actions/workflows/release.yml)
   and the [release feed](https://github.com/packetloss404/midnight/releases).
   Never replace an existing tag or overwrite published bytes. If publication
   fails partway through, reconcile any published digests before retrying.
   Restrict GHCR writes to this workflow. An independent publisher can race
   the final registry check and copy.

## Offline signing handoff

The tag run uploads `midnight-build-<tag>` for seven days. Leave the
`midnight-release` job pending approval. A release manager downloads the
artifact for this exact run, checks the commit, version, checksums and
contents against the approved build, and signs the original, unmodified
`.changes` with the designated hardware key. The file already records the
hashes of the packages and build information. From the artifact directory
in Bash, with the approved primary fingerprint in `MIDNIGHT_RELEASE_GPG_KEYID`,
the release manager runs the following commands.

```bash
set -euo pipefail
shopt -s nullglob
changes=(midnight_*_*.changes)
test "${#changes[@]}" -eq 1
gpg --local-user "$MIDNIGHT_RELEASE_GPG_KEYID" --output approved.changes --clearsign "${changes[0]}"
gpg --decrypt approved.changes | cmp - "${changes[0]}"
gh secret set MIDNIGHT_SIGNED_CHANGES --env midnight-release --repo packetloss404/midnight < approved.changes
```

Use an **environment** secret for the signed public text. GitHub reads
[environment secrets when the job starts](https://docs.github.com/en/actions/reference/security/secrets).
Approve only that run, keep other releases paused and clear the signed text
afterward. The job compares the authenticated plaintext byte for byte with
its own build and checks the primary fingerprint and package hashes before
registry writes. Any rebuild needs a new comparison and signature.
A missing or stale handoff blocks publication.

## Published key fingerprint

Use a trusted checkout and an independently obtained public certificate.
Compare the full primary fingerprint with the operator's approved record.
A commented example or an empty list authorizes nothing. Stop on a mismatch,
a revoked key, or a missing record. The workflow also compares the website
copy. The local verifier reads the reviewed file and adjacent revocations.

```bash
set -euo pipefail
pins=docs/release/keys/midnight-release-fingerprint.txt
curl -fsS --proto '=https' https://deployatmidnight.com/release/keys/midnight-release-fingerprint.txt | cmp - "$pins"
grep -Ev '^[[:space:]]*(#|$)' "$pins"
gpg --show-keys --fingerprint "$APPROVED_PUBLIC_KEY_FILE"
```

After checking the fingerprint, import that public certificate into an
isolated keyring. Keep the same shell and trusted checkout for the steps below.

```bash
export GNUPGHOME
GNUPGHOME=$(mktemp -d)
gpg --batch --import "$APPROVED_PUBLIC_KEY_FILE"
```

## Verify the alpha release end-to-end

Use GitHub CLI, Go as pinned in `go.mod`, GNU coreutils, GnuPG, jq and the
[approved Cosign binary](../versions.yaml). Verify its SHA-256 for your
platform before use. Substitute the exact approved tag in this example.
Check the tag's commit against the reviewed merge independently.

```bash
set -euo pipefail
tag=v0.1.0-alpha.1
version=${tag#v}
repo=packetloss404/midnight
identity="https://github.com/$repo/.github/workflows/release.yml@refs/tags/$tag"
issuer=https://token.actions.githubusercontent.com
work=$(mktemp -d)
gh release download "$tag" --repo "$repo" --dir "$work" --pattern "midnight-release-$tag.tar.gz*"
(
  cd "$work"
  cosign verify-blob --bundle "midnight-release-$tag.tar.gz.sigstore.json" \
    --certificate-identity "$identity" --certificate-oidc-issuer "$issuer" "midnight-release-$tag.tar.gz"
  mkdir release
  tar --no-same-owner -xzf "midnight-release-$tag.tar.gz" -C release
  test -z "$(find release -type l -print -quit)"
)
dir="$work/release"
```

The signature covers the entire archive. Authenticate the enclosed manifests
before relying on them. Use the exact release identity and issuer for the
public Sigstore service.

```bash
(
  cd "$dir"
  for name in SHA256SUMS DISTRIBUTION_SHA256SUMS; do
    manifest="midnight_${version}_$name"
    cosign verify-blob --bundle "$manifest.sigstore.json" \
      --certificate-identity "$identity" --certificate-oidc-issuer "$issuer" "$manifest"
    sha256sum --check "$manifest"
  done
)
```

Refresh the live image signatures instead of trusting a stored report.
Require an exact GHCR repository for every component. Record the verified
JSON in a separate copy if preserving the original bundle contents.

```bash
for component in server worker agent buildkit registry; do
  ref=$(sed -n "s/^$component=//p" "$dir/image-digests.txt")
  [[ "$ref" == "ghcr.io/packetloss404/midnight-$component@sha256:"* ]]
  cosign verify --certificate-identity "$identity" --certificate-oidc-issuer "$issuer" \
    --output json "$ref" > "$work/$component.verify.json"
  mv -T "$work/$component.verify.json" "$dir/cosign/$component.verify.json"
done
go run ./tools/release-verify --artifacts-dir "$dir" --tag "$tag" \
  --report "$work/verified.json"
jq -e '.overall_status == "pass"' "$work/verified.json"
```

The verifier checks the GPG signature on the matching `.changes` and
the signed version, filename, SHA-256 and size of the matching amd64
main and debug packages. A
detached package signature alone is insufficient.
It follows each index digest into the attestation manifest and its in-toto
SPDX and SLSA statements. Their subject must match the Linux amd64 image.
It also checks the digest recorded in the Cosign report. Only the live
Cosign commands authenticate that report. The `--tag` argument constrains the
Debian upstream version. Separately check the CLI version, source commit
and release tag before installation.

Never use `--allow-unsigned-deb` or `--allow-missing-supplychain` as a
release acceptance check. The former permits unverified packages. The latter
permits missing evidence during a smoke test or before registry signatures
exist. A warning is insufficient for release. See the
[operator installation guide](install/operator-install-path.md) for the
remaining runtime and health checks.
