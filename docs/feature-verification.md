# Advertised feature verification

Initial audit: 2026-10-25; implementation and local verification follow-up:
2026-10-27. Candidate coverage reviewed 2026-12-12 from `b2d3f4b`.
This ledger covers the capability claims in the
[README](../README.md), the console, and the
[MVP acceptance contract](mvp-acceptance.md). It is a coverage map, not a
declaration that every feature has passed an installed end-to-end drill.
Deployment identity, hosted CI, and current host health require separate
commit-bound evidence.

## What each kind of check proves

- **Unit and contract:** handlers, state transitions, request validation,
  authorization, or provider interactions against doubles. A passing double
  does not establish an external provider or a running workload.
- **Browser with fixtures:** Chromium exercises the rendered UI while
  `page.route` supplies controlled responses. This covers navigation,
  accessibility, error presentation, and interaction contracts.
- **Browser with a real local API:**
  `web-next/e2e/real-control-plane.e2e.ts` makes actual HTTP requests through
  Vite to a Playwright-owned Go memory server, without request interception.
  Projects/services survive a browser reload, not an API-process restart.
  Its image journey requires the memory API's typed unavailable response for
  durable deployment intake; it does not prove a queued deployment, image
  pull, container health, traffic, or rollout completion. It skips against an
  external URL so test mutations cannot touch an operator installation.
- **Browser with PostgreSQL and human sessions:**
  `web-next/playwright.postgres.config.ts` owns a real API, disposable database,
  Vite, and Chromium. `e2e-postgres/human-control-plane.e2e.ts` exercises
  first-administrator enrollment with TOTP, human-session authentication,
  project/service creation, encrypted variable and runtime changeset review
  and apply, stale-version rejection, variable replacement, logout revocation,
  and password/TOTP login. It does not intercept requests. Applying desired
  state without deploying must leave the deployment list empty.
- **Durable integration:** `-tags=integration` enables disposable PostgreSQL
  and Docker tests. Read their pass/skip events; Go may exit successfully
  when a live dependency is missing and the relevant test skips.
- **Real local BuildKit/registry and Traefik:**
  `scripts/ci/live-runtime-gate.sh` starts disposable Linux fixtures and
  requires actual pass events for a BuildKit image build/push and the Traefik
  `LiveHTTP` subtest. Traefik must serve an identifying HTTP body, observe a
  published replacement backend, and reject an unknown Host with 404. The
  built image and the HTTP test backends are separate fixtures; this does not
  prove that Midnight deployed and routed that built image as one workload.
- **Installed/external:** package installation, real provider credentials,
  public DNS/TLS, source builds, worker promotion, restart/rollback, and
  destructive recovery require their own environment and retained evidence.
  Earlier dated reports prove only their recorded commit and assertion.

## Coverage by advertised capability

- **Dashboard, projects, and services.** Default real-API browser journeys
  create a project/starter service through the UI, reload server state,
  navigate desktop/mobile grid, map, inspector, and empty deployments, and
  read actual API documentation. Other UI states remain covered by fixture
  browser tests and component tests. Human identity, invitations, automation
  tokens, and recovery have handler/CLI/PostgreSQL coverage. The separate
  PostgreSQL browser lane covers actual enrollment, durable human sessions,
  sign-in, and sign-out; the default memory browser lane does not.
  The expanded durable browser lane also exercises invitation acceptance and
  new-account onboarding through the public invitation form (without seeding
  those recipients), replay/revocation and existing-password protection, plus
  role changes, project-scoped automation credential creation/replacement/
  revocation, and administrator recovery with session revocation. Additional
  ordinary identities are explicit disposable database fixtures; this is not
  proof of a general account-registration product flow. Accepted deployment
  intake is checked as queued durable work, without claiming worker execution.
- **Image deployment and actions.** The real browser submits a digest-pinned
  image through `/graphql/v2`, requires a typed unavailable result in memory
  mode, and checks that canonical REST state has no invented deployment.
  Backend intake/actions/cancellation and
  transition tests cover authorization and state behavior. Real image pull,
  healthy promotion, restart, stop/remove, rollback, and public traffic still
  require the worker and installed `real-app`/recovery drills.
  Restart regression coverage specifically targets Docker Stop/Start changing
  a container address while a published backend still points at the old one.
  `TestRuntimeActionRestartAgainstDockerRestoresHTTPAfterAddressChange` uses
  a real Docker adapter and HTTP reverse proxy with action-store doubles;
  success must follow application readiness, fresh observation, and restored
  HTTP traffic. The separate PostgreSQL
  `TestActiveDeploymentRouteRefreshConvergesAddressesAndFencesPreparedPublication`
  checks service-scoped backend refresh, explicit canonical repair, and
  protection of a prepared successor's route while the prior active pointer
  remains.
  Their current candidate's non-skipped results are required before treating
  these regressions as passing evidence. They do not replace an installed
  server/worker restart and rollback drill or public HTTPS verification.
  Stop/remove regression coverage also follows the API's lifecycle boundary:
  removing an active running deployment is refused; an active stopped one can
  be removed. Completion supersedes that target, marks its runtime removed,
  and conditionally clears only its own active pointer, preserving a newly
  promoted successor. Stopped intent must remain durable across interrupted
  stop/retry so startup repair cannot republish a stopped workload. These
  lifecycle assertions still require their current candidate's executed
  regression and CI results.
- **Stop, restart and remove for cron services and volumes.** PostgreSQL tests
  in `internal/deploy/runtime_actions_integration_test.go` run the action
  executor, the cron executor and the stores against a fake container host.
  They cover a stopped schedule, a restart without missed runs, a run in
  progress, a canceled retry, the hold on a volume, and deleting a service with
  a volume. Each includes a container that could not be stopped or removed.
  `TestStopOneOffAgainstDocker` stops a real cron container. None of this has
  been checked on an installed host.
- **Volumes of stopped services.** The same PostgreSQL tests run the volume
  check of a worker start and restarts of deployments that lost their volume.
  `TestVolumeLeasesAcrossWorkerStartsLive` runs that check against a real Docker
  engine: a running container next to a replaced one, a stopped active one, and
  one that is gone. A worker restart has not been checked on an installed host.
- **Container cleanup.** `TestFinishedContainersFollowsDurableState` checks
  against PostgreSQL which deployments, one-off runs and deleted resources
  qualify. `TestContainerCleanupLive` uses a real Docker engine, log collector
  and database: it removes the containers of a superseded deployment, a deleted
  service and recorded cron runs, keeps the running and the active stopped one
  and that of a cron run waiting for a retry, finds the final log lines in the
  database, starts the active container again and has a rollback to the
  cleaned-up deployment accepted. The cron runs go through the real executor,
  which must not repeat a recorded run whose container is gone. It moves the
  clock instead of waiting 7 days, does not run the accepted rollback, and does
  not cover an installed worker.
- **Names of deleted environments and volumes.**
  `TestDeletedVolumeNameIsReusableWithoutItsData` creates, deletes and creates a
  volume again against PostgreSQL and a real Docker engine: each new volume is
  empty, and the first one still holds its data. Other PostgreSQL tests cover
  volume names and environment slugs over the API, a changeset, a reopened
  preview whose slug was taken, and reversing migration 0074 with duplicate
  names. The upgrade has not been checked on an installed host.
- **Per-service CPU and memory limits.** Unit and PostgreSQL tests cover
  bounds, compare-and-swap writes, deployment snapshots, environment and
  preview copies, cron runs, and snapshots created before the fields existed.
  `TestResourceLimitsAgainstDocker` reads both caps from inside the container's
  cgroup, starts a container whose CPU limit exceeds the host, and requires an
  out-of-memory kill past the memory cap. The PostgreSQL browser lane saves
  limits through the console; its worker-backed rollout requires the running
  container to hold them. That rollout needs a Linux Docker host, because the
  worker probes container addresses directly. On 2026-12-29 an installed host
  upgraded to schema 73 held a service to both limits (`MID-122`); pre-deploy
  and cron limits have not been checked on an installed host.
- **Embedded Claude and OpenAI-compatible agent.** `internal/agent/claude`,
  `openai`, `tools`, and API tests cover provider framing, tool-use loops,
  mutation gates, tenant authority, streams, and accounting with test
  providers. Real PostgreSQL browser journeys exercise tenant chat/tool access,
  and AgentDock component tests cover scope changes and in-flight navigation.
  No successful
  paid provider call or autonomous production mutation is established by the
  local browser lane.
- **MCP server.** `internal/agent/mcp/server_test.go` covers JSON-RPC,
  discovery, authentication, rate limits, and mutation admission. A real
  external MCP client's authenticated tool round trip is a separate check.
- **Autonomous diagnosis.** `internal/agent/diagnosis` and API tests cover
  observer/result persistence and event attachment. A mandatory real-PostgreSQL
  canary exercises installed worker registration through a local HTTP provider
  adapter, canonical tenant context, redaction, persisted report/event linking,
  and replay refusal. A real worker failure followed by a real paid-provider
  diagnosis is not implied by those tests. Tenant conversations now enforce
  creator ownership within canonical project/service/environment scope, SQL
  pagination visibility and live session/membership checks. Authorized log
  readers can read canonical system reports, which remain immutable. The
  PostgreSQL browser lane displays late-attached reports using the real API
  and diagnosis producer with a controlled upstream model.
- **ACME and HTTPS.** `internal/acme` tests cover durable order, budgets,
  diagnostics, provider contracts, and fail-closed route behavior. Live
  `TestLegoIssuerStagingIntegration` explicitly requires
  `MIDNIGHT_LE_STAGING=1`, a disposable domain, and DNS credentials. It may
  skip in ordinary integration runs. Edge-terminated HTTPS is distinct from
  Midnight issuing/managing a certificate; retain DNS, ingress, route, TLS,
  and public-probe evidence separately.
- **Provider-neutral DNS.** `internal/dns` HTTP doubles and PostgreSQL tests
  cover ownership, pagination, conflict handling, retry, audit, and restart.
  Applying a disposable real zone and reading it back externally is not
  covered by memory-mode browser tests. Dry-run plans are not DNS mutation.
- **Instance domain setup.** API/console tests cover administrative authority,
  conditional settings updates, derived hostnames, landing, and existing
  hostname lineage. A current public console/app namespace requires external
  DNS and ingress proof; the September host observations are historical.
- **BuildKit and source builds.** Build/worker tests cover source archives,
  path confinement, secret handling, queue handoff, artifact generation,
  registry publication contracts, and durable source intake. The live runtime
  gate requires a real minimal Dockerfile build and registry push twice,
  comparing image digests and the generated SBOM/provenance bytes. It does
  not execute that image. The dedicated Railpack toolchain job uses the
  production build-worker image and pinned frontend against Node, Python, Go,
  secret-mount, and Dockerfile fixtures. It must build, push, pull, and execute
  their identifying HTTP responses; retained artifacts must not contain the
  secret plaintext. A helper remains opt-in through `MIDNIGHT_LIVE_*`, but a
  skipped helper cannot satisfy the dedicated runner's image/HTTP assertions.
  A queued build or a mocked build runner does not prove a real Railpack or
  Dockerfile build, registry push, runtime activation, or BuildKit survival
  across a server restart (`MID-111`).
- **GitHub source binding, setup, webhooks, statuses, and PR previews.** API,
  integration-store, webhook, and status-worker tests cover grant/link
  authority, replay, revocation, durable delivery, exact-SHA fencing, and
  cleanup. A real App/private repository must still prove push receipt,
  scoped checkout, build/deploy, pending/terminal status publication, preview
  lifecycle, and process-fault recovery (`MID-002`).
- **Lease queue and canonical deployment FSM.** Queue contracts, worker
  tests, migration checks, and PostgreSQL integration tests cover locking,
  leases, attempts, durable operations, legal transitions, and fencing. The
  browser's unavailable-intake assertion does not prove dequeue or promotion.
- **Audit ledger.** Hash-chain/CLI tests and PostgreSQL integration tests
  cover canonical rows, serialization, verification, export, and scoped
  pagination. `surface-agreement` checks real API projections using local
  test mutations. An installed export must be verified independently; an
  `empty` projection is not proof of a populated tamper-evident chain.
  The worker's checkpoint scheduler, durable signing key, concurrent/restart
  behavior, and consistent export have implementation and regression
  coverage. Signature trust is configured independently of exports; unsigned
  rows and untrusted keys remain visible in verification results. See
  [signed checkpoints](security/audit-checkpoints.md). This source change does not
  claim that an operator has pinned a key or produced an installed checkpoint.
- **Secrets and variable lifecycle.** Vault/API/integration tests cover
  envelope encryption, AAD, versioning, sealed scopes, KEK rotation,
  redaction, and atomic mutation. The PostgreSQL browser lane covers a secret
  variable's desired-state create/replace, metadata-only reads, stale-version
  rejection, and changeset apply. Build/runtime injection and decrypt-audit
  evidence require actual workers. Saving desired state does not restart or
  deploy a workload.
- **Atomic environment changesets.** API/PostgreSQL tests cover capability
  revalidation, exact revisions, all-resource atomicity, usage reservation,
  and Apply & Deploy intake. Fixture UI tests cover review interactions;
  the PostgreSQL browser lane exercises real two-kind variable/runtime draft
  persistence, review, apply-only, and configuration compare-and-swap.
  A completed apply does not mean the subsequent rollout succeeded; read
  aggregate/per-service operation progress. [CLI tests](../cmd/midnight/operation_group_test.go)
  exercise human-session requests, conditional writes, idempotency, partial
  results, output, response identity and timeouts against an HTTP double.
  [PostgreSQL tests](../internal/api/environment_apply_deploy_integration_test.go)
  cover stale draft revisions across transitions. A real browser observing
  a worker-backed combined rollout remains separate work.
- **Usage and limits.** Metering/admission tests and PostgreSQL integrations
  cover replay-safe evidence, coverage gaps, reservations, and denial.
  The real browser verifies the human-session requirement in developer mode;
  it does not prove live resource/build/runtime/public-traffic measurements.
  Payment processing and commerce are outside the claim.
- **REST, GraphQL, OAuth compatibility, and SSE.** Generated-client,
  OpenAPI/stateful contract, CLI, GraphQL, and stream tests cover the public
  shapes and admission boundaries; the real browser specifically covers
  image intake through GraphQL and REST reads. OAuth is the operator
  compatibility surface; human login uses sessions. GraphQL subscriptions
  remain later work (`MID-203`).
- **Live Doctor probes.** The CLI and optional live canary use the same bounded
  cgroup/Docker command source. The live-runtime CI gate requires both actual
  read probes to pass; skips fail that gate. This proves probe execution, not
  full installed-host health. Other checks need installed files, captured
  listener data or verified operator hints. Complete fixture bundles suppress
  ambient host-path fallbacks and live commands.
- **Node agent and observability.** Agent protocol/runtime/supervisor and
  telemetry tests cover desired state, probes, drift, redaction, and explicit
  coverage gaps. The live Traefik lane proves local routing and observed
  backend replacement; it does not launch Midnight's node agent. Registering
  a test agent and submitting route observations
  in `surface-agreement` does not run a host agent or collect Docker/Traefik
  logs. Installed host degradation and real application-log streaming remain
  separate acceptance assertions.
- **Official database templates.** The canonical route is
  `POST /templates/{slug}/instances`. PostgreSQL, durable Redis, MySQL, and
  single-node MongoDB have API/worker/Docker persistence tests. The
  `package-template` runner now polls the canonical PostgreSQL status until
  success and requires connectivity, replacement persistence, and probe
  cleanup. Queued/planned state cannot pass. The legacy
  `/dashboard/template-deploy` route is unavailable and is not acceptance.
  Managed HA, automatic engine upgrades, off-host backup, and destructive
  restore are not implied by template persistence.
- **Community templates.** HTTP-double and PostgreSQL tests cover pinned
  discovery, SSRF controls, forks, provenance, drafts, and reviewed changeset
  materialization. Browsing/forking a template is not proof that an arbitrary
  upstream workload deploys successfully.
- **Volumes, backups, and recovery.** Volume/Docker/recovery tests cover
  write/read persistence, encrypted objects, staging, journaled apply, and
  error handling. The integration gate requires real S3 round-trip and sealed
  credential tests against MinIO, built from the exact upstream source commit
  `7aac2a2c5b7c882e68c1ce017d8256be2feea27f`; the old public binary images
  are no longer available. Those tests prove the storage/credential boundary,
  not off-host application recovery. Real execution uses service-volume workflows and
  `midnight-recovery`; see the [runbook](runbooks/backup-restore.md). The
  experimental `/backup/runs` API writes metadata containing caller-supplied
  byte counts. `scripts/mvp-acceptance.sh backup` checks those manifests and
  restore plans only. It cannot replace the off-host
  copy/destruction/restore/application-readback drill (`MID-004`).
  The dedicated offline recovery CLI job destroys a disposable PostgreSQL
  database and temporary filesystem fixture, restores both through the real
  recovery command, and reads their bytes back. It also checks wrong
  passphrase/confirmation refusal, plaintext tamper refusal before mutation,
  and completed-apply replay. The runner accepts a credential-free S3 URI via
  `MIDNIGHT_PARITY_BACKUP_DESTINATION`; its default file destination does not
  establish off-host storage or whole-host-loss survival.

## Reproduce the checks

```sh
go test ./... -count=1
go test ./... -race -count=1
npm --prefix web-next ci
npm --prefix web-next run test:e2e:install
npm --prefix web-next run test:gate0
npm --prefix web-next run test:e2e:postgres
bash scripts/mvp-acceptance_test.sh
bash scripts/ci/integration-gate.sh
bash scripts/ci/live-runtime-gate.sh
bash scripts/parity-toolchain-acceptance.sh
bash scripts/parity-restore-acceptance.sh
```

The default browser command owns its local API and Vite processes. It needs
Go, Node/npm, and Playwright Chromium. `MIDNIGHT_E2E_BASE_URL` selects an
external browser target and disables the throwaway mutation suite.
`e2e/live-api.e2e.ts` is a separate seeded external-resource journey and
skips unless its resource IDs are supplied. Login fixture tests do not
become live identity-provider tests when served by a production asset server.

The PostgreSQL browser lane is separate from `test:gate0`. It needs Linux or
macOS file permissions, Docker unless a disposable loopback PostgreSQL DSN is
supplied, and free ports 4182/4183. Its startup script creates fresh temporary
key material and accepts an external DSN only for a loopback database named
`midnight_browser_e2e`. It removes its own database container and excluded
`.midnight/browser-e2e` state when stopping. An existing production database
is not a test target. The lane's assertions concern API/browser/database
behavior; no deploy worker or third-party identity provider is involved.

The integration gate requires a working Docker daemon and records JSON test
events plus skipped-test names under `artifacts/ci-integration/`. Required
durable canaries must actually pass. Provider opt-ins and unavailable runtime
fixtures may still skip; inspect that ledger before making feature claims.
The separate live runtime gate requires Linux Docker with privileged BuildKit
and host networking. Its JSON events and fixture logs are written under
`artifacts/ci-live-runtime/`. CI uploads both runtime and integration evidence;
the PostgreSQL browser job retains failure diagnostics. These are coverage
mechanisms; the current commit's retained job results determine pass status.

For installed acceptance, run the specific modes in
[MVP acceptance](mvp-acceptance.md) and the real recovery runbook. Keep raw
host-specific evidence in excluded local reports, not tracked documentation
or public CI artifacts. Check hosted CI for the pushed commit before deploying
that commit; a local gate cannot impersonate a hosted check.

The credential-ready [remaining acceptance lanes](remaining-e2e-acceptance.md)
provide private configuration, preflight, explicit execution, scoped cleanup,
and failure receipts for product AI/diagnosis, GitHub, and native ACME staging.
Missing credentials or preflight-only execution cannot produce a passing live
receipt. The existence of a runner does not establish a successful external run.
