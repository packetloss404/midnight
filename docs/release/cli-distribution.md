# CLI Distribution

GoReleaser is the only producer of Midnight CLI binaries. The release workflow
verifies its five native archives, derives every package-channel artifact from
those archives and their SHA-256 manifest, and signs both the archive and
distribution checksum manifests with Sigstore on protected tag runs.

`tools/distribution-manifests` creates:

- one Homebrew formula for macOS and Linux on amd64 and arm64;
- one Scoop manifest for Windows amd64;
- five OS/CPU-scoped npm packages containing only the native binary; and
- one npm dispatcher package with exact optional dependencies and no install,
  postinstall, or network lifecycle script.

Every release tag requires an approved `MIDNIGHT_NPM_PACKAGE` variable
to build the distribution kit. Package publication remains a separate
opt-in. When enabled, the GitHub-hosted publication job verifies both
Sigstore bundles and every checksum entry, then sends the exact npm
tarballs, formula and Scoop manifest to their channels without repacking.

| Variable | Contract |
|---|---|
| `MIDNIGHT_NPM_PACKAGE` | Approved public npm package name. Its five platform package names are formed by appending `-darwin-x64`, `-darwin-arm64`, `-linux-x64`, `-linux-arm64`, and `-win32-x64`. |
| `MIDNIGHT_HOMEBREW_TAP` | Existing GitHub repository in `owner/homebrew-name` form. The workflow owns only `Formula/midnight.rb`. |
| `MIDNIGHT_SCOOP_BUCKET` | Existing GitHub repository in `owner/repository` form. The workflow owns only the root `midnight.json`. |
| `MIDNIGHT_DISTRIBUTION_PUBLISH` | Set to `true` after channel setup and before pushing the intended release tag. Leave unset for GitHub-only releases. |

The Homebrew and Scoop repositories use separate least-privilege contents-write
secrets, `MIDNIGHT_HOMEBREW_TAP_TOKEN` and `MIDNIGHT_SCOOP_BUCKET_TOKEN`.
Neither token belongs in the source repository or release artifact.

## npm bootstrap and trusted publishing

npm trusted publishing requires each package to exist before its GitHub Actions
publisher can be configured. Bootstrap all six exact names once using a
short-lived granular token with 2FA bypass, stored temporarily as
`MIDNIGHT_NPM_BOOTSTRAP_TOKEN`. Configure each package's trusted publisher for
`packetloss404/midnight`, workflow `release.yml`, action `npm publish`, then
delete the bootstrap secret and revoke the token. Subsequent releases use OIDC
from the GitHub-hosted `publish-distribution` job.

The source repository is public. Verify the generated provenance and registry
integrity on a real trusted-publisher run before reporting that distribution
channel as available.

Do not enable publication from a self-hosted runner: npm trusted publishing and
provenance require a supported cloud-hosted runner. Platform packages publish
before the dispatcher. Reruns preserve an already-published immutable
name/version only if its SHA-512 integrity matches the signed archive.
Prereleases use the npm `next` channel.

## Operator acceptance

### Before the intended tag

1. Follow [release verification](../release-verify.md#before-tagging) for
   key custody, protected refs, public certificate and npm name approval.
   Set `MIDNIGHT_NPM_PACKAGE` even for GitHub-only releases.
2. Run `release.yml` by `workflow_dispatch`. Confirm the unsigned smoke
   run packs six npm tarballs, installs the native package with
   `--ignore-scripts` and checks `midnight version`. Discard these artifacts.
3. Review the formula and Scoop manifest against the intended release,
   tap and bucket. Bootstrap and bind all six npm trusted publishers,
   then revoke the bootstrap token and remove its secret.
4. Restrict each repository token to its own tap or bucket. Protect
   their default branches and retain review evidence.
5. Once all prerequisites pass and the channels are authorized, set
   `MIDNIGHT_DISTRIBUTION_PUBLISH=true` **before pushing the intended tag**.
   If prerequisites are missing, leave the variable unset. A later
   change to the variable does not trigger publication for an earlier tag.

### After the tag build

1. Complete the [offline signing handoff](../release-verify.md#offline-signing-handoff)
   for the exact tag build. Verify the GitHub release assets and both
   Sigstore bundles. Check that `publish-distribution` ran successfully
   before accepting the npm, Homebrew or Scoop updates.
2. On clean hosts, install through each channel and compare `midnight version`
   with the tag. Verify npm provenance, package integrity and the published
   formula and manifest. Retain installation logs and resolved artifact hashes.

No public channel should be documented as available until this clean-host proof
is complete. The immutable GitHub archive remains the recovery distribution
surface if a package channel later drifts or is compromised.
