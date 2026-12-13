# `docs/release/keys/` — release-signing fingerprint index

This directory is the in-repo publication point for public
fingerprints of keys that sign Midnight `.deb` artifacts.

Trust status: no trusted release-signing fingerprint is currently
published here. `midnight-release-fingerprint.txt` contains only
comments and an explicitly untrusted all-zero example. Operators must
not trust or deploy signed `.deb` artifacts until a real fingerprint is
published here and on the project website.

## Contents

| File | Purpose | Lifecycle |
|---|---|---|
| `midnight-release-fingerprint.txt` | Active release-key fingerprint(s); one signing identity per non-comment line. Currently has no active trusted line. | Created during release-key provisioning; rotated annually or on incident. |
| `REVOKED-<fingerprint>.txt`        | Revocation certificate for a previously trusted fingerprint. | Written immediately on suspected compromise; never deleted (history is the trust signal). |
| `.gitignore`                       | Defense-in-depth: refuse to commit private key material that may accidentally land here. | n/a |
| `README.md` (this file)            | Operator orientation. | Updated when the policy changes. |

## How operators use this directory

1. Compare the reviewed fingerprint list against the reserved HTTPS
   location using the [operator verification steps](../../release-verify.md#published-key-fingerprint).
   Stop if either copy is unavailable, the bytes differ or no active
   fingerprint is present. The tag workflow compares the website copy.
   The local verifier relies on the supplied list and does not retrieve
   the website copy.
2. Obtain the public certificate independently. Check its full primary
   fingerprint against the approved record and the active list before
   importing it into an isolated GPG keyring. A matching
   `REVOKED-<fingerprint>.txt` in this directory invalidates trust even
   if the list still contains that fingerprint.
3. Follow [release verification](../../release-verify.md#verify-the-alpha-release-end-to-end).
   The [local verifier](../../../tools/release-verify/debian.go) checks
   the OpenPGP signature on the matching `.changes`, the signer against
   the local list and adjacent revocations, and the Debian version and
   package digests. Treat any verification error as a stop condition.
   Check the command exit status. Diagnostics are plain text and do not
   provide a stable typed failure code.

## Publication and custody

The website publication path is reserved at
`https://deployatmidnight.com/release/keys/midnight-release-fingerprint.txt`.
Publish matching reviewed copies before a release tag. Configure the public
certificate in the protected `midnight-release` environment. Keep private
material and PINs offline. The release manager signs the exact tag build's
`.changes` after inspecting that build. See the
[offline handoff](../../release-verify.md#offline-signing-handoff).

## Lifecycle

```
provision (YubiKey)
    │
    ▼
publish fingerprint  ──►  in-repo (this file) + project website mirror
    │
    ▼
operate              ──►  operators verify repo and website copies match
    │
    ├── annual rotation (365d) ──►  publish overlap window (30d) ──► retire old line
    │
    └── compromise            ──►  publish REVOKED-<fingerprint>.txt
                                   tombstone tag v0.1.0-alpha-revoked
                                   notify partner mailing list + GitHub Discussions
                                   change Fulcio identity (workflow path)
```

The full lifecycle is documented in
[`RELEASE_KEY_CUSTODY.md`](../../../agile/handoff/governance/RELEASE_KEY_CUSTODY.md)
Steps 5–9.

## What MUST NOT be committed here

- **Private GPG material** of any kind (`*.gpg`, `*.asc` for secret
  blocks, `secring.gpg`, etc.). The `.gitignore` in this directory
  refuses these patterns; defense-in-depth.
- **Unapproved fingerprints** that have not completed release-key
  witness review.
- **Revocation certs without a tombstone tag** — every `REVOKED-*.txt`
  has a corresponding `v*-revoked` tag in the repo; the two land in
  the same commit.
