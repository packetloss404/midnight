import { CodeBlock } from "../CodeBlock";
import { Callout, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/getting-started",
  "Deploy your first service",
  "Create a Midnight project, link a repository, deploy source, and verify the release.",
);

export default function GettingStartedPage() {
  return (
    <DocsShell
      current="/docs/getting-started"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#prepare", label: "Prepare the service" },
        { href: "#login", label: "Log in and link" },
        { href: "#deploy", label: "Deploy source" },
        { href: "#verify", label: "Verify the release" },
      ]}
    >
      <DocsHero
        eyebrow="QUICKSTART"
        title="Deploy a real service, then prove it is running."
        description="Use the console to create the resource hierarchy, then use the CLI from the application repository. Midnight records the build and release as one operation you can inspect end to end."
        badges={["Console + CLI", "Source deploy", "Operation evidence"]}
      />

      <DocsSection id="prepare" eyebrow="1 · CONSOLE" title="Create the place your service will live.">
        <Steps items={[
          { title: "Create a project", detail: <p>In the Midnight console, create or select a workspace, then create one project for the application.</p> },
          { title: "Create an environment", detail: <p>Add a <code>development</code> or <code>staging</code> environment for the first deploy. Use <code>production</code> only when the host and recovery path are ready.</p> },
          { title: "Create a service", detail: <p>Add a service within the project. Record the service and environment you will select during linking.</p> },
          { title: "Set runtime needs", detail: <p>Add variables, a volume, or a domain only when the application needs them. Saving this desired state does not start a deployment.</p> },
        ]} />
      </DocsSection>

      <DocsSection id="login" eyebrow="2 · TERMINAL" title="Authenticate and link the repository.">
        <CodeBlock label="Application repository" code={`cd path/to/your/application
midnight login --api-base https://your-midnight.example --email you@example.com
midnight whoami
midnight link
midnight status`} />
        <p><code>midnight link</code> asks you to select the exact project, environment, and service, then writes <code>.midnight/project.json</code> in the current directory. It contains resource context, not your bearer credential.</p>
        <Callout title="MFA appears only when required" tone="note">
          <p>The CLI first submits your primary credentials. If the server returns <code>MFA_REQUIRED</code>, it then prompts for the TOTP code. Remote login requires HTTPS; plain HTTP is allowed only for loopback development.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="deploy" eyebrow="3 · BUILD" title="Upload the source and follow the operation.">
        <CodeBlock label="Deploy" code={`midnight up

# In another terminal, if you want the persisted build-event stream:
midnight logs -f --build`} />
        <p>The source packager permanently excludes <code>.git</code> and <code>.midnight</code>, honors the repository root <code>.gitignore</code>, then applies <code>.midnightignore</code>. The human source upload is limited to 50 MiB compressed.</p>
        <Callout title="Large repository?" tone="operator">
          <p>Add caches, generated assets, local data, and other non-build inputs to <code>.midnightignore</code>. For unattended automation, create a project-scoped token and run <code>midnight up --detach</code> with <code>MIDNIGHT_TOKEN</code> and <code>MIDNIGHT_API_BASE</code>.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="verify" eyebrow="4 · EVIDENCE" title="Check more than the final status label.">
        <Steps items={[
          { title: "Operation", detail: <p>Confirm the operation reaches <code>SUCCEEDED</code>. On failure, keep the request ID, reason code, and final events.</p> },
          { title: "Deployment", detail: <p>Verify the deployment points to the intended service, environment, source digest, and resulting immutable image.</p> },
          { title: "Health", detail: <p>Confirm the runtime observation is healthy and the expected container is present on the trusted host.</p> },
          { title: "Route", detail: <p>If a domain is configured, check Midnight&apos;s route state and probe the public hostname separately. Internal route agreement does not prove public DNS.</p> },
          { title: "Logs", detail: <p>Review build and runtime logs for startup errors without copying secrets into an issue.</p> },
        ]} />
        <CodeBlock label="Final checks" code={`midnight status
midnight logs -f
midnight open`} />
      </DocsSection>

      <Pager previous={{ href: "/docs/installation", title: "Install Midnight" }} next={{ href: "/docs/deployments", title: "Deployments" }} />
    </DocsShell>
  );
}
