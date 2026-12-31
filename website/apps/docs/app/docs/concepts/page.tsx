import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/concepts",
  "Core concepts",
  "Understand Midnight's resource hierarchy, desired state, deployments, and operations.",
);

export default function ConceptsPage() {
  return (
    <DocsShell
      current="/docs/concepts"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#hierarchy", label: "Resource hierarchy" },
        { href: "#state", label: "Desired and observed state" },
        { href: "#deployments", label: "Deployments and operations" },
        { href: "#environments", label: "Environment tiers" },
      ]}
    >
      <DocsHero
        eyebrow="CORE CONCEPTS"
        title="A small model for the whole application lifecycle."
        description="Midnight separates what you intend to run from the evidence of what actually happened. Learn these resources first and the console, CLI, and API will read the same way."
        badges={["One control plane", "Evidence-first"]}
      />

      <DocsSection id="hierarchy" eyebrow="RESOURCE MODEL" title="Move from ownership to a running release.">
        <Steps items={[
          { title: "Workspace", detail: <p>The collaboration and access boundary. Users accept invitations into a workspace.</p> },
          { title: "Project", detail: <p>Groups one application or system and owns project-scoped automation credentials.</p> },
          { title: "Environment", detail: <p>Separates production, staging, preview, or development desired state inside a project.</p> },
          { title: "Service", detail: <p>Defines one deployable workload, including its source link, configuration, variables, volumes, and routes.</p> },
          { title: "Deployment", detail: <p>An immutable release attempt for one service and environment.</p> },
        ]} />
        <Callout title="Keep opaque IDs opaque" tone="note">
          <p>Use the IDs returned by Midnight. Do not construct IDs from names or slugs; they are identifiers, not a naming convention.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="state" eyebrow="RECONCILIATION" title="Desired state is not runtime proof.">
        <p>
          Configuration, variables, domains, and deployment requests describe intent. Workers and the runtime agent reconcile that intent, then report observed state back to the control plane.
        </p>
        <DefinitionGrid items={[
          { term: "Desired state", detail: "The accepted configuration and mutation intent stored by the control plane." },
          { term: "Observed state", detail: "What the host, runtime, router, build system, and probes most recently reported." },
          { term: "Resource version", detail: "A monotonic version used to prevent a stale editor from overwriting a newer change." },
          { term: "Audit evidence", detail: "The durable record of who requested a change, what was admitted, and what followed." },
        ]} />
        <Callout title="Saving settings does not deploy" tone="operator">
          <p>After changing service configuration or variables, start a new deployment when you want the runtime to consume that desired state. A redeploy, rollback, or restart keeps the settings of the deployment it acts on.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="deployments" eyebrow="EXECUTION" title="Deployments are releases; operations are work.">
        <p>
          A deployment records the candidate and resulting release. An operation tracks the asynchronous work required to build, publish, start, stop, restart, roll back, or restore it. A <code>202 Accepted</code> response means the request was durably queued—not that the application is healthy.
        </p>
        <DefinitionGrid items={[
          { term: "Deployment", detail: "Immutable input, service/environment target, release state, and runtime evidence." },
          { term: "Operation", detail: "Queued or running work with events, logs, terminal state, and a failure reason when applicable." },
          { term: "Redeploy", detail: "Replay an existing deployment: the same immutable image with the configuration it was created with." },
          { term: "Rollback", detail: "Create a new release from an earlier known deployment; history remains intact." },
        ]} />
      </DocsSection>

      <DocsSection id="environments" eyebrow="ISOLATION" title="Use tiers to express intent.">
        <DefinitionGrid items={[
          { term: "production", code: true, detail: "The live environment. Treat changes and credentials as production operations." },
          { term: "staging", code: true, detail: "A persistent pre-production environment for validation." },
          { term: "preview", code: true, detail: "A short-lived review environment. Automatic pull-request lifecycle remains setup-dependent." },
          { term: "development", code: true, detail: "A lower-risk environment for iterative work." },
        ]} />
        <Callout title="Environment tier is metadata, not magic" tone="alpha">
          <p>A tier communicates purpose and supports policy. It does not by itself create backups, redundancy, or a protected network boundary.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs", title: "Overview" }} next={{ href: "/docs/installation", title: "Install Midnight" }} />
    </DocsShell>
  );
}
