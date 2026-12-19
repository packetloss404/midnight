# ADR-0044: Build and deploy the public site and docs independently

- Status: Accepted
- Date: 2026-12-18

## Context

The Midnight platform and its public site have lived in
separate repositories. Public API examples and CLI descriptions need to be
reviewable alongside the interfaces they describe. The landing page and the
documentation can be released at different times.

## Decision

Place the reviewed public application source in `website/`, with a shared npm
lockfile and separate site and documentation app roots. Keep their original
public paths under the same hostname. Give the documentation its own build
output, asset URL prefix and service so its release can roll independently.

## Consequences

Each public target has a standalone build and production process. The public
ingress routes documentation requests and their assets to the docs service.
Public site releases are independent of the platform's Go binaries and console.
Site and docs builds can use the same checkout and lockfile for consistent
dependencies. The site imports the docs navigation for its sitemap.
