# Developer Setup

Use Linux or WSL with Linux containers for the full development loop.
macOS works for the CLI, console, and many tests. Native Windows supports
the standalone CLI. The installed server profile targets one Linux VM.

- Go 1.26.12 to match `go.mod`, Compose and CI
- Node.js 22 to match CI and npm 10 or newer
- Git, Bash and Make for the commands below
- Docker with the Compose plugin for the [local stack](../dev-local-stack.md)
  and Docker-backed integration tests

From the repository root, check your installed tools and run the source gates.
`make bootstrap` prints versions. It does not install dependencies.

```sh
make bootstrap
node --version
make build
make lint
make test
make api-contract-check
make web-build
npm --prefix web-next run typecheck
npm --prefix web-next test
```

`make web-build` runs a clean npm install and builds the console for Compose.
For a standalone server with the console embedded, run `make web-embed`
then `make build-server`. Keep both generated directories out of Git.

- Follow the [quickstart](../quickstart.md) for local configuration, first
  login, deployment and cleanup. Compose applies the ordered SQL in
  `migrations/manifest.yaml`. Add a new up/down pair for schema changes
  and preserve the checksums of previously applied migrations.
- See [API contracts](../api/README.md) for authentication and conditional
  writes, and [feature verification](../feature-verification.md#reproduce-the-checks)
  for the Chromium, PostgreSQL and worker test environments.
- Before opening a PR, check [contributing](../../CONTRIBUTING.md) and the
  [merge policy](../governance/merge-policy.md). Packaging and release gates
  are documented in [release verification](../release-verify.md).

## DNS provider development

The Cloudflare DNS connector is not required for ordinary local development.
Unit and contract tests
must use an HTTP test double and must not require a Cloudflare account or
credential. The live lane needs a disposable Cloudflare zone, a narrowly
scoped API token, and an externally reachable VM; never commit or paste the
token into source, fixtures, logs, or chat. The design and installed-VM
sequence are in [`docs/networking/cloudflare-dns.md`](../networking/cloudflare-dns.md).
