import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/configuration",
  "Configuration and variables",
  "Configure services, write encrypted variables, and attach persistent volumes safely.",
);

export default function ConfigurationPage() {
  return (
    <DocsShell
      current="/docs/configuration"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#config", label: "Service configuration" },
        { href: "#variables", label: "Variables" },
        { href: "#versions", label: "Safe updates" },
        { href: "#volumes", label: "Persistent volumes" },
      ]}
    >
      <DocsHero
        eyebrow="DESIRED STATE"
        title="Configure deliberately. Deploy explicitly."
        description="Service settings, variables, and storage live at an exact project, environment, and service boundary. Midnight stores the intended state, redacts sensitive reads, and requires a separate deployment to apply runtime changes."
        badges={["Write-only secrets", "CAS updates", "Encrypted storage"]}
      />

      <DocsSection id="config" eyebrow="SERVICE SETTINGS" title="Keep environment-specific runtime intent together.">
        <p>Use the console for focused edits. For a reviewable CLI change, read the exact service/environment configuration, turn its version and editable fields into a PUT request document, edit that file, and submit it with compare-and-swap protection.</p>
        <CodeBlock label="Export an editable request" code={`midnight service config get \
  --environment-id env_example \
  --json svc_example |
jq '{
  expected_version: .version,
  root_directory, builder, dockerfile_path, build_command,
  start_command, predeploy_command, target_port,
  health_kind, health_path, health_port,
  health_timeout_seconds, health_interval_seconds,
  restart_policy, restart_retries, replicas,
  overlap_enabled, drain_grace_seconds,
  cpu_limit_millicores, memory_limit_mib, runtime_kind,
  cron_schedule, cron_timeout_seconds,
  cron_max_attempts, cron_retry_delay_seconds
}' > service-config.json

$EDITOR service-config.json
midnight service config put \
  --environment-id env_example \
  --file service-config.json \
  --idempotency-key service-config-v2 \
  svc_example`} />
        <Callout title="An accepted edit does not restart a service" tone="operator">
          <p>After a configuration or variable change, start a new deployment to create an auditable release that consumes it. <code>midnight redeploy</code> does not: it replays an existing deployment with the settings it was created with.</p>
        </Callout>
        <Callout title="CPU and memory limits apply to each instance" tone="operator">
          <p>Set <code>cpu_limit_millicores</code> (1000 is one core) and <code>memory_limit_mib</code> to stop one service from starving the others on the host. Zero, the default, means no limit. An instance that passes its memory limit is killed, and pre-deploy and cron runs get the same limits. A new limit takes effect on the next new deployment, not on a restart or redeploy.</p>
        </Callout>
        <Callout title="Topology documents are intentionally narrower" tone="alpha">
          <p><code>midnight config validate/diff/apply</code> currently covers project and service topology only. Apply can create missing resources but cannot update existing ones, and full <code>config sync</code> is unavailable.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="variables" eyebrow="SENSITIVE VALUES" title="Choose the scope and keep the value out of argv.">
        <DefinitionGrid items={[
          { term: "plain", code: true, detail: "Non-sensitive configuration. The value is still stored as application state; do not use it for credentials." },
          { term: "secret", code: true, detail: "A sensitive value encrypted in Postgres and returned only as redaction-safe metadata." },
          { term: "sealed", code: true, detail: "A write-only sensitive value intended for the narrowest handling path." },
        ]} />
        <CodeBlock label="Create a sealed variable" code={`printf %s 'postgres://user:password@db/app' |
  midnight variable set \
    --service-id svc_api \
    --environment-id env_prod \
    --scope sealed \
    --stdin \
    DATABASE_URL`} />
        <Callout title="Avoid --value for secrets" tone="safety">
          <p><code>--value</code> can expose a secret in shell history and process listings. <code>--stdin</code> preserves bytes exactly, including a trailing newline, so use <code>printf %s</code> when a newline is not part of the value.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="versions" eyebrow="CONCURRENCY" title="Refresh before replacing a newer value.">
        <p>Variable list and create responses include an opaque variable ID and current version. Update and delete require that version so a stale editor cannot win silently.</p>
        <CodeBlock label="Rotate and delete" code={`midnight variable list --service-id svc_api --environment-id env_prod

printf %s 'new-secret-value' |
  midnight variable update \
    --service-id svc_api \
    --environment-id env_prod \
    --expected-version 1 \
    --stdin \
    sealed_database_url

midnight variable delete \
  --service-id svc_api \
  --environment-id env_prod \
  --expected-version 2 \
  sealed_database_url`} />
      </DocsSection>

      <DocsSection id="volumes" eyebrow="PERSISTENCE" title="Attach storage with an explicit recovery plan.">
        <Steps items={[
          { title: "Create and attach", detail: <p>Create a volume for the exact service and environment, then set the workload mount path.</p> },
          { title: "Set a backup policy", detail: <p>Configure a real off-host destination before describing the workload as recoverable.</p> },
          { title: "Run and inspect backups", detail: <p>Keep backup operation IDs, destination evidence, and failure reason codes.</p> },
          { title: "Plan before restore", detail: <p>A restore stages a replacement volume and then performs an immutable redeploy. Review the plan before applying it.</p> },
        ]} />
        <CodeBlock label="Create, back up, and plan a restore" code={`midnight volume create \
  --project-id prj_example \
  --environment-id env_example \
  --service-id svc_example \
  --name app-data \
  --mount-path /data \
  --size-bytes 10737418240

midnight volume policy create --schedule daily --retention-days 14 vol_example
midnight volume backup create --retention-days 14 vol_example
midnight volume backup list vol_example

# Creating a restore stages a plan; applying it is a separate action.
midnight volume backup restore bak_example
midnight volume restore list vol_example
midnight volume restore apply rst_example`} />
        <Callout title="Volume size is advisory in alpha" tone="alpha">
          <p>The declared <code>size_bytes</code> is not a hard filesystem quota. Monitor real host disk use and reserve headroom for images, builds, logs, and restore staging.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/deployments", title: "Deployments" }} next={{ href: "/docs/domains", title: "Domains & networking" }} />
    </DocsShell>
  );
}
