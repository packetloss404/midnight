# Repository context for Codex

Public documentation uses anonymized hostnames, IP addresses, and deployment
identifiers. For tasks that require the real operator environment, read the
local-only reports in `.midnight/publication-context/` when that directory is
available. They are intentionally excluded from Git and Docker build contexts.

Never copy identifying details from those reports into tracked files, commit
messages, pull requests, or public issue comments. Ask the operator before
publishing any host-specific evidence.

## Verification

Read the current [backlog](BACKLOG.md) and [feature ledger](docs/feature-verification.md)
before interpreting historical plans. Match the Go patch in `go.mod` and use
the lockfile under `web-next`. Run `make lint`, `make test` and the relevant
database or browser suites for changed paths. Use isolated temporary profiles
for credential tests, including both HOME and USERPROFILE on Windows.

Use a clean, committed Linux checkout for `make package-deb`. A dispatch of
the release workflow is an unsigned smoke test. Never promote its artifacts.
Follow the [release verification guide](docs/release-verify.md) for tags.
