# Midnight

[![Build](https://github.com/packetloss404/midnight/actions/workflows/build.yml/badge.svg?branch=main)](https://github.com/packetloss404/midnight/actions/workflows/build.yml)
[![Test](https://github.com/packetloss404/midnight/actions/workflows/test.yml/badge.svg?branch=main)](https://github.com/packetloss404/midnight/actions/workflows/test.yml)
[![Release checks](https://github.com/packetloss404/midnight/actions/workflows/release-check.yml/badge.svg?branch=main)](https://github.com/packetloss404/midnight/actions/workflows/release-check.yml)
[![License](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

Midnight is a self-hosted application platform for a single Linux VM. Review
configuration, deploy a container, and see which release is actually serving
traffic while a new one starts. The browser console, CLI and API share the
same deployment records, events and permissions.

**Alpha in acceptance.** The planned first public build is `v0.1.0-alpha.1`.
There is no published package or signed download yet. Follow the
[release feed](https://github.com/packetloss404/midnight/releases),
[changelog](CHANGELOG.md) and [acceptance checklist](docs/mvp-acceptance.md).

![The Midnight service inspector showing the active API deployment beside its resources](docs/images/service-overview.png)

*The React console running with demonstration data. The service inspector distinguishes the serving release from work in progress.*

## Quickstart

Use a trusted development machine with Docker Compose v2, Git, Make, Bash,
Go 1.26.12, Node.js 22 and npm 10 or later. The workers can control the
local Docker daemon. Keep the development credentials and ports on loopback.

```sh
git clone https://github.com/packetloss404/midnight.git
cd midnight
make web-build
make dev-up
make dev-doctor ARGS=--live
```

Allow the first build and migrations to finish. Follow startup with
`make dev-logs`. Open <http://localhost:8080/> and follow
[Create the first human user](docs/quickstart.md#create-the-first-human-user)
to claim the empty installation and enroll a second factor. For a first
deployment, use the [local walkthrough](docs/quickstart.md). Stop the
stack with `make dev-down`. Named volumes retain local data.

[Ports, environment variables and the optional Vite profile](docs/dev-local-stack.md)
are separate from the [operator install path](docs/install/operator-install-path.md).
Use a dedicated Debian 12 or Ubuntu 24.04 VM for installation testing. Prepare
PostgreSQL, Docker Engine, the pinned runtime tools and Traefik first. Verify
the [release artifacts](docs/release-verify.md) before installing a published
package, then follow the [live deploy check](docs/runtime/live-deploy-proof.md).

## Review a deployment

Use the [CLI](cmd/midnight/README.md) with a human workspace session. After
saving a draft in the console, substitute its environment and revision below.

```sh
midnight changeset get --environment-id env_prod
midnight changeset validate --environment-id env_prod --revision 7
```

Inspect the changes and confirm `.validation.valid` is true. To commit that
revision and request deployment, choose a new idempotency key for this action.

```sh
group_id=$(midnight changeset apply-and-deploy --environment-id env_prod \
  --revision 7 --idempotency-key deploy-env-prod-r7 --output name) || exit 1
midnight operation-group get --environment-id env_prod --group-id "$group_id"
```

Reuse that key only to retry the identical request. Read the group state and
per-service results, then check health and routing. A successful submission
may still lead to a partial rollout. Use `changeset apply` for configuration
alone.

## How it works

| Stage | Responsibility |
| --- | --- |
| Review | The [console](web-next/), CLI and [generated Go client](pkg/midnightctl/) use the [HTTP API](docs/api/README.md). Workspace membership and project permissions bound each action. |
| Commit | The [Go API](internal/api/) checks the revision and writes configuration, snapshots and queued work together in PostgreSQL. |
| Run | [Workers](internal/queue/) lease jobs. Source builds use BuildKit and a registry. Deployments use Docker and Traefik on the trusted host. |
| Operate | Inspect service state, logs, events and audit records. Investigate failures, roll back a deployment or follow the [recovery guide](docs/runbooks/backup-restore.md). |

GitHub App deployments require an installation with access to the source
repository. Optional provider-backed agent chat and build diagnosis require
separate credentials. The [verification ledger](docs/feature-verification.md)
distinguishes browser fixtures, local services and operator evidence.

## OSS Railway Readiness Checklist

Use [the acceptance runner](scripts/mvp-acceptance.sh) with the prerequisites
and evidence requirements in [MVP acceptance](docs/mvp-acceptance.md).
Start with `bash scripts/mvp-acceptance.sh local-gate`.

- Compare dashboard, API and CLI results with `surface-agreement`.
- Install the packaged PostgreSQL template and test a real deployment
  through HTTPS with `package-template`, `human-domain` and `real-app`.
- Inspect the audit trail with `audit`. The `backup` mode checks plans and
  metadata. Complete the separate [off-host restore drill](docs/runbooks/backup-restore.md).

The target is a fresh VM serving a real application over HTTPS through
restart, failed rollout, rollback and off-host restore. A successful local
build covers only part of that path. Multi-host scheduling is a stub, the
reconciler reports differences, and planning endpoints do not execute their
plans. See [deployment readiness](docs/deployment-readiness.md) and the
[ordered backlog](BACKLOG.md).

## Development

```sh
make lint
make test
make build
npm --prefix web-next ci
npm --prefix web-next run test:e2e:install
npm --prefix web-next run test:gate0
make release-check
```

See [developer setup](docs/contributing/dev-setup.md) for prerequisites.
Run `make web-embed` before `make build-server` to include the console.
The Debian build requires a clean detached Git checkout and a Linux packaging toolchain. See the
[engineering case study](docs/CASE-STUDY.md) for implementation decisions
and measured results.

- [Documentation](docs/README.md) · [website](https://deployatmidnight.com) · [historical plans](docs/archive/README.md)
- [Public site and docs source](website/) · [independent deployments](website/deploy/README.md)
- [Contributing](CONTRIBUTING.md) · [merge policy](docs/governance/merge-policy.md) · [security reporting](SECURITY.md) · [Apache 2.0 license](LICENSE)

## Public Git History

This public repository began on October 23, 2026, with a reviewed snapshot of
Midnight's source, tests, and documentation. Development before that date took
place in a private repository. Its commits and pull requests were not imported
because they included operator-specific deployment details. The current result
of that work is tracked here. The dated [changelog](CHANGELOG.md), design
decisions, and backlog provide the earlier project record. Maintainers retained
the private history for internal provenance. New changes are recorded in this
repository from the initial public commit onward.
