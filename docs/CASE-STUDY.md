# Which deployment is serving traffic?

A developer saved a configuration change, clicked deploy and lost the
connection. The immediate questions are whether the change took effect,
whether retrying it will start another deployment, and whether the previous
release still handles requests. Midnight gives each question a separate
answer.

## Constraints and design

Midnight targets teams running one trusted Linux VM. Removing a separate
queue service simplifies installation, but makes PostgreSQL critical to both
configuration and execution. A serializable transaction can save the desired
state, snapshot the work and enqueue it together. A worker can still fail
after the transaction commits. Leases, retries and observed runtime state
matter even when intake is atomic.

```mermaid
flowchart LR
  UI[Console or CLI] --> API[Go API]
  API --> DB[(PostgreSQL)]
  DB --> W[Leased worker]
  W --> B[BuildKit and registry]
  B --> R[Docker]
  W --> R
  R --> T[Traefik]
  W --> DB
  DB --> S[Operation group and events]
  S --> UI
```

This is the source-build path. Redeploying an immutable image can skip the
build. Applying configuration alone queues no deployment. A group can also
record a partial result. The active release stays visible separately in the
[service inspector](../web-next/src/components/ServiceDetailDrawer.tsx).

## Making retries safe

The [changeset CLI](../cmd/midnight/changeset.go) now carries the reviewed
revision in the request and its HTTP precondition. A human session supplies
the permission context. A caller chooses an idempotency key and reuses it
only for an identical retry. A timeout is ambiguous, so the client offers
an explicit replay path instead of inventing a new key. The
[group reader](../cmd/midnight/operation_group.go) returns the individual
service results. The CLI can exit successfully when the group is still running.

An independent review found a gap in the original server contract. After
discarding a draft, another user could create a replacement with the same
revision. A delayed request with an unused key could then pass the old
precondition. [Draft allocation](../internal/api/environment_changesets_pg.go)
now considers the environment's retained history. The first read of a legacy
draft with a reused number also projects a safe revision. The next write
persists the increment. This preserves existing idempotent responses and
avoids a bulk rewrite. It adds a history lookup, which should be profiled on
long-lived environments.

## When loading a page changes the database

Opening the packaged console against a disposable PostgreSQL 16 instance
exposed a race. Each authenticated HTTP request refreshed the same session
row. Under repeatable read, a newer refresh could invalidate the transaction
before it locked the session. Eleven of twelve simultaneous changeset and
GitHub link reads returned HTTP 503 in one reproduction. PostgreSQL logged
serialization failures.

The [snapshot helper](../internal/api/tenant_mutation_pg.go) repeats the
database read with its original isolation level, including the session and
permission checks. It stops after five attempts or cancellation. External
provider calls stay outside the retry. The
[durable browser test](../web-next/e2e-postgres/human-control-plane.e2e.ts)
checks simultaneous reads against a real session, including the expected
404 for a new service with no GitHub link.

## Two different performance problems

| Question | Baseline | Candidate | How to interpret it |
| --- | --- | --- | --- |
| How many event batches are requested for 130 deploys? | 130 per-operation reads | 3 batches of 64, 64 and 2 | Counts at the store boundary. Other inventory queries are excluded. |
| How much initial JavaScript does the console reference? | 292.35 kB gzip | 161.82 kB gzip | Sum of the entry, Radix and TanStack output sizes. About 44.65% less on this build. |

The [inventory reader](../internal/api/dashboard.go) previously asked for
events one operation at a time. The [PostgreSQL path](../internal/api/operation_store_pg.go)
now fetches only the fields it uses, groups events by operation and retains
sequence order. Replaying the original operation order keeps the newest
service metadata. The [batch test](../internal/api/inventory_events_test.go)
checks every ID, including exclusion of backup operations. The
[database test](../internal/api/operation_pagination_integration_test.go)
checks ordering and selection. An unreadable history now yields a generic
error instead of a misleading, incomplete dashboard.

For the console, we compared production builds before and after the
[route split](../web-next/src/routes/routes.tsx) with Vite 6.4.6 and the same
dependency updates. Run `npm --prefix web-next run build` and compare the
gzip sizes of JavaScript referenced by `web-next/dist/index.html`. The
paired result isolates the route change. After follow-up fixes the initial
total was about 162 kB gzip. The project canvas and other
deferred pages still cost bytes on first visit.
Neither experiment measures wall-clock latency.

## What a passing check means

- A clickable button can still obscure its neighbor. [Chromium tests](../web-next/e2e/product-tour.e2e.ts)
  open the draft menu at narrow widths and check that the actions fit on screen.
  The [inspector tests](../web-next/e2e/service-inspector.e2e.ts) cover focus,
  deep links and desktop shortcut wrapping. Delaying the service canvas
  also reproduced a lost chat draft. A late mount selected the inspector
  over a newly opened chat. The routing shell now selects the inspector
  before interaction, leaving later panel choices to the user.
- A file with a signature-like name can be empty. The [Debian verifier](../tools/release-verify/debian.go)
  checks a GPG signature against a reviewed fingerprint and matches the
  package bytes against authenticated checksums. The
  [OCI verifier](../tools/release-verify/oci.go) follows image and attestation
  descriptors to the original SPDX and provenance statements.
- A workflow simulation can exercise the build without any publishing
  authority. [Release verification](release-verify.md) still requires
  independent trust material and live signature checks for distribution.

## Remaining proof

The public baseline for this work is [b2d3f4b](https://github.com/packetloss404/midnight/commit/b2d3f4b20059f2b4b4af882c9dcf6af2f9568d1d).
The candidate targets `0.1.0-alpha.1`. A fresh VM install, an installed
private-repository deployment, external provider checks, and a destructive
restore from an off-host backup require separate evidence. The
[acceptance contract](mvp-acceptance.md) and [backlog](../BACKLOG.md)
track those boundaries. The practical lesson is to test the handoff between
each stage, especially when a successful response only acknowledges work.
