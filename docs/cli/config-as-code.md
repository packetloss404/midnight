# Config as code

Midnight has two explicit config-as-code documents. The topology document
creates missing projects and services. The environment sync document stages
reviewable desired-state changes; it never deploys or applies them implicitly.

## Topology document

```json
{
  "api_version": "midnight/v1alpha",
  "projects": [{"slug": "alpha", "display_name": "Alpha"}],
  "services": [{"project_slug": "alpha", "slug": "web"}]
}
```

`midnight config validate --file midnight.json` validates the document locally.

`midnight config diff --file midnight.json` renders an offline create-only plan against an empty state. Add `--endpoint http://127.0.0.1:8080` to call `POST /api/v1alpha/config/diff` against a running server.

`midnight config apply --file midnight.json --endpoint http://127.0.0.1:8080 --idempotency-key apply-alpha` calls `POST /api/v1alpha/config/apply`. This first slice creates missing projects and services only; existing resources with differing `display_name` values are reported as updates by diff and rejected by apply.

## Environment sync document

Use canonical IDs and the current changeset revision. A revision of `0` means
the environment has no active draft. This small example stages one variable:

```json
{
  "api_version": "midnight/v1alpha",
  "environment_id": "env_01H...",
  "expected_revision": 0,
  "note": "Production API configuration",
  "changes": [
    {
      "kind": "variable",
      "operation": "add",
      "service_id": "svc_01H...",
      "name": "LOG_LEVEL",
      "scope": "plain",
      "value": "info"
    }
  ]
}
```

Use a human login and one Bash session. Set the endpoint explicitly because
config sync and changeset commands can choose different defaults. Replace
the example ID with the document's environment ID and use a fresh sync key.

```bash
export MIDNIGHT_API_BASE=https://midnight.example.com
env_id=env_01H...
midnight config sync --api-base "$MIDNIGHT_API_BASE" \
  --file production-sync.json --idempotency-key sync-production-20260830
```

Sync validates the envelope locally, sends it to
`POST /api/v1alpha/config/sync`, and prints the redacted durable draft.
Review the returned changes and enter the matching `.changeset.revision`.
Revision numbers continue across drafts.

```bash
midnight changeset get --environment-id "$env_id"
read -r -p "Reviewed revision: " revision
midnight changeset validate --environment-id "$env_id" --revision "$revision"
```

Stop on any error or unless `.validation.valid` is true. A successful
validation command only confirms the check ran. Review `.validation.errors`
and correct any issues before proceeding. Choose **one** transition.

To apply desired state without queuing deployments, run

```sh
midnight changeset apply --environment-id "$env_id" --revision "$revision" \
  --idempotency-key "apply-$env_id-r$revision"
```

To apply and queue affected deployments, run

```sh
group_id=$(midnight changeset apply-and-deploy \
  --environment-id "$env_id" --revision "$revision" \
  --idempotency-key "deploy-$env_id-r$revision" --output name) &&
  midnight operation-group get --environment-id "$env_id" --group-id "$group_id"
```

Inspect the operation group and each service before declaring deployment
success. A `partial` result can mean some deployments failed to queue after
the revision was applied. Retry an uncertain transition with the identical
revision and key. Review any changed draft again and use a new key.

Use `midnight changeset discard` with the same revision and a new idempotency
key to abandon the draft. Runtime, generated networking, and volume changes
use the schemas in the installation's `/api/v1alpha/openapi.yaml`. Edit and
remove operations require `target_id` plus the resource's current
`expected_version`. Variable values are write-only and encrypted before the
draft is persisted. Dashboard editors can continue collecting one tab-local
mixed-resource review, but Operations will not replace an active durable
draft; apply or discard that revision before saving another one.
