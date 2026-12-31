import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/deployments",
  "Deployments",
  "Deploy source, immutable images, connected GitHub repositories, and review community template drafts with Midnight.",
);

export default function DeploymentsPage() {
  return (
    <DocsShell
      current="/docs/deployments"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#source", label: "Local source" },
        { href: "#images", label: "Container images" },
        { href: "#github", label: "GitHub source" },
        { href: "#templates", label: "Templates" },
        { href: "#lifecycle", label: "Deployment lifecycle" },
      ]}
    >
      <DocsHero
        eyebrow="DEPLOY APPLICATIONS"
        title="Choose the input. Keep the release immutable."
        description="Midnight accepts local source builds, digest-pinned container images, verified GitHub source links, and official database templates. Community templates have a separate immutable discovery and local-review boundary."
        badges={["Source", "OCI image", "GitHub App", "Templates"]}
      />

      <DocsSection id="source" eyebrow="LOCAL SOURCE" title="Deploy the current directory with midnight up.">
        <CodeBlock label="Linked repository" code={`midnight status
midnight up

# Queue and return without following events
midnight up --detach`} />
        <DefinitionGrid items={[
          { term: "Package rules", detail: "Built-in exclusions, then .gitignore, then .midnightignore. Negations are supported, except .git and .midnight can never be included." },
          { term: "Upload limit", detail: "50 MiB compressed for a human-session source upload. Workspace retention and concurrent-upload quotas also apply." },
          { term: "Intake", detail: "The API records artifact ownership, deployment, operation, event, audit, and idempotent response before the worker builds it." },
          { term: "Follow mode", detail: "By default the CLI follows the operation event stream. --detach reports the queued identifiers immediately." },
        ]} />
      </DocsSection>

      <DocsSection id="images" eyebrow="OCI" title="Pin production inputs by digest.">
        <p>Image deployment rejects mutable tags such as <code>:latest</code>. Pass a complete lower-case SHA-256 digest reference so a retry or redeploy cannot silently select different bytes.</p>
        <CodeBlock label="Immutable image" code={`midnight deploy image \
  --service-id svc_example \
  --environment-id env_example \
  --image registry.example/app@sha256:0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef`} />
        <Callout title="Image trust is an operator policy" tone="safety">
          <p>The worker must be configured with signature verification or an explicit trusted-image allowlist. A digest makes bytes immutable; it does not tell you who published them.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="github" eyebrow="CONNECTED SOURCE" title="Link only repositories granted to the workspace.">
        <Steps items={[
          { title: "Install the Midnight GitHub App", detail: <p>The installation operator registers the app and completes its callback configuration.</p> },
          { title: "Grant repositories", detail: <p>The workspace can see only repositories explicitly included in its GitHub App installation grant.</p> },
          { title: "Select a branch", detail: <p>Link the exact repository ID and branch to a service. Repository names are display data, not authority.</p> },
          { title: "Deploy deliberately", detail: <p>Creating the link does not deploy. Start the first deployment from the console or CLI and inspect the returned operation.</p> },
        ]} />
        <CodeBlock label="GitHub discovery" code={`midnight service github repositories
midnight service github branches --repository-id 123456
midnight service github link \
  --installation-id 1234 \
  --repository-id 123456 \
  --branch main`} />
      </DocsSection>

      <DocsSection id="templates" eyebrow="TEMPLATES" title="Keep official provisioning and community review distinct.">
        <DefinitionGrid items={[
          { term: "official", code: true, detail: "Built-in PostgreSQL, Redis, MySQL, and MongoDB templates use Midnight's verified, atomic database provisioning saga." },
          { term: "community", code: true, detail: "An upstream public GitHub template inspected at one exact commit with server-generated manifest, README, and SBOM provenance." },
          { term: "local", code: true, detail: "A project-owned editable fork that retains immutable upstream evidence and validation findings." },
        ]} />
        <Steps items={[
          { title: "Pin the source", detail: <p>In New project → Template, enter a public GitHub repository and a full 40-character commit SHA. Branches, tags, redirects, credentials, and arbitrary hosts are rejected.</p> },
          { title: "Review provenance", detail: <p>Inspect maintainer, SPDX license, security status, risk class, services, README, SBOM digest, and validation findings before forking.</p> },
          { title: "Fork and edit", detail: <p>Create a project-owned local draft. Saves use a strong ETag so stale editors cannot overwrite newer work.</p> },
          { title: "Respect the apply boundary", detail: <p>Community drafts do not create or deploy resources yet. Valid drafts will enter the staged atomic changeset path when that capability ships.</p> },
        ]} />
        <Callout title="A digest proves bytes, not trust" tone="safety">
          <p>Midnight prevents source drift and trust-label impersonation, but you still own the decision to run third-party images. Review publishers, licenses, SBOMs, and image signatures.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="lifecycle" eyebrow="RELEASE STATE" title="Operate through new, auditable work.">
        <DefinitionGrid items={[
          { term: "redeploy", code: true, detail: "Replay the selected deployment: the same immutable image and the configuration it was created with. Changed settings need a new deployment." },
          { term: "rollback --previous", code: true, detail: "Create a new release from the preceding known deployment without erasing history." },
          { term: "restart", code: true, detail: "Queue a runtime restart for the linked service and environment." },
          { term: "stop", code: true, detail: "Queue the supported stop action while retaining deployment history." },
          { term: "cancel", code: true, detail: "Request cancellation for the latest queued or running linked deployment operation." },
          { term: "remove --deployment", code: true, detail: "Remove the selected runtime deployment through an explicit operation." },
        ]} />
        <Callout title="Retry the same intent with the same key" tone="operator">
          <p>If a mutation response is lost, retry the exact route and body with the same idempotency key. If the intended change differs, use a new key.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/getting-started", title: "Deploy your first service" }} next={{ href: "/docs/configuration", title: "Configuration & variables" }} />
    </DocsShell>
  );
}
