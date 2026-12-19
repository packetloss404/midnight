import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/operations",
  "Operations and recovery",
  "Observe Midnight services, respond to failures, roll back releases, and recover persistent data.",
);

export default function OperationsPage() {
  return (
    <DocsShell
      current="/docs/operations"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#observe", label: "Observe" },
        { href: "#respond", label: "Respond" },
        { href: "#rollback", label: "Roll back" },
        { href: "#recovery", label: "Restore data" },
      ]}
    >
      <DocsHero
        eyebrow="OPERATE SERVICES"
        title="Diagnose from evidence, then make one reversible change."
        description="Midnight brings deployment events, build and runtime logs, metrics, monitors, host observations, and audit history into one control plane. Use the narrowest action that restores service and preserve the operation trail."
        badges={["Logs", "Metrics", "Monitors", "Audit", "Backups"]}
      />

      <DocsSection id="observe" eyebrow="SIGNALS" title="Start with the layer that is actually failing.">
        <DefinitionGrid items={[
          { term: "Operation events", detail: "Authoritative progress and terminal reason codes for builds, deploys, actions, backups, and restores." },
          { term: "Build logs", detail: "Tenant-safe build output associated with a deployment operation." },
          { term: "Runtime logs", detail: "Application output from the selected project, service, environment, and deployment." },
          { term: "Metrics", detail: "Service and host observations for resource use and HTTP behavior when their real origins are configured." },
          { term: "Monitors", detail: "Configured checks, notification channels, and delivery history. A monitor is only useful after its target and channel are verified." },
          { term: "Audit evidence", detail: "Mutation admission and actor history. Export and verify it without including credentials or private key material." },
        ]} />
        <CodeBlock label="Observe a linked service" code={`midnight logs -f --build
midnight logs -f
midnight observability metrics --project-id prj_example --service-id svc_example

midnight monitor create \
  --project-id prj_example \
  --environment-id env_example \
  --service-id svc_example \
  --name high-memory \
  --signal memory_percent \
  --threshold 85
midnight monitor incident list --project-id prj_example
midnight monitor delivery list --project-id prj_example`} />
        <CodeBlock label="Export and verify audit evidence" code={`MIDNIGHT_URL=https://your-midnight.example
AUDIT_PUBLIC_KEY=/path/to/midnight-audit-public.pem

curl --fail-with-body \
  "$MIDNIGHT_URL/api/v1alpha/audit/export" \
  -H "Authorization: Bearer $MIDNIGHT_ADMIN_TOKEN" \
  --output audit-export.jsonl

midnight audit verify \
  --from-jsonl audit-export.jsonl \
  --public-key "$AUDIT_PUBLIC_KEY" \
  --json`} />
        <Callout title="Signed checkpoints require the verifying key" tone="operator">
          <p>Obtain the PEM public key from the installation&apos;s audit-signing key custody process. During rotation, use <code>--public-key-dir</code> with every still-valid public key instead of silently accepting an empty key set.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="respond" eyebrow="INCIDENT LOOP" title="Stabilize before changing configuration.">
        <Steps items={[
          { title: "Name the impact", detail: <p>Record the affected hostname, service, environment, start time, and latest known-good deployment.</p> },
          { title: "Capture current evidence", detail: <p>Save operation IDs, request IDs, reason codes, recent events, host status, and redacted logs before taking action.</p> },
          { title: "Choose the smallest action", detail: <p>Restart for a stuck process, redeploy for drift, roll back for a bad release, and restore only for data loss or corruption.</p> },
          { title: "Verify at every layer", detail: <p>Check operation success, runtime health, route state, and an external request. A green control-plane row is not enough.</p> },
          { title: "Close the loop", detail: <p>Preserve the audit/event trail, explain the cause, and add a monitor or runbook improvement that would shorten the next incident.</p> },
        ]} />
      </DocsSection>

      <DocsSection id="rollback" eyebrow="RELEASE RECOVERY" title="Roll back by creating a new release.">
        <CodeBlock label="Linked service" code={`midnight status
midnight rollback --previous
midnight logs -f --build
midnight logs -f`} />
        <Callout title="Rollback does not erase history" tone="proof">
          <p>Midnight queues a new operation that points to an earlier immutable deployment. Confirm its final state and external route separately, then decide whether the reverted configuration also needs correction.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="recovery" eyebrow="PERSISTENT DATA" title="Plan, stage, apply, verify.">
        <p>A volume restore stages a replacement volume, validates the restore plan, then performs an immutable redeploy to attach the recovered data. It should be treated as a production change, not a retry button.</p>
        <Steps items={[
          { title: "Prove the backup", detail: <p>Confirm its destination, completion state, timestamp, volume identity, and integrity evidence. Off-host storage must be configured.</p> },
          { title: "Create the restore plan", detail: <p>Review the exact source backup, target service/environment, expected resource versions, and replacement volume.</p> },
          { title: "Apply once", detail: <p>Use a stable idempotency key for the exact plan. Do not create competing restore operations.</p> },
          { title: "Verify data and service", detail: <p>Check operation success, runtime health, expected application data, route reachability, and cleanup of superseded staging resources.</p> },
        ]} />
        <Callout title="No off-host destination means no recoverability claim" tone="safety">
          <p>A local volume and a backup record on the same VM do not protect against host loss. Midnight reports missing off-host configuration as a typed degraded state.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/domains", title: "Domains & networking" }} next={{ href: "/docs/troubleshooting", title: "Troubleshooting" }} />
    </DocsShell>
  );
}
