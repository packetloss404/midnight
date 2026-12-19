import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/troubleshooting",
  "Troubleshooting",
  "Diagnose Midnight login, build, runtime, routing, and host failures without losing evidence.",
);

export default function TroubleshootingPage() {
  return (
    <DocsShell
      current="/docs/troubleshooting"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#first-checks", label: "First checks" },
        { href: "#login", label: "Login and MFA" },
        { href: "#deploy", label: "Build and deploy" },
        { href: "#routing", label: "Domains and TLS" },
        { href: "#host", label: "Host services" },
      ]}
    >
      <DocsHero
        eyebrow="TROUBLESHOOTING"
        title="Find the first broken boundary."
        description="Work from request identity to durable operation, worker, runtime, router, and external probe. Preserve IDs and typed reason codes; redact values rather than deleting the evidence that explains the failure."
        badges={["Request ID", "Reason code", "Operation events"]}
      />

      <DocsSection id="first-checks" eyebrow="TRIAGE" title="Collect facts before retrying.">
        <CodeBlock label="Client and control plane" code={`midnight version
midnight whoami
midnight status
curl --fail-with-body https://your-midnight.example/api/v1alpha/compat`} />
        <DefinitionGrid items={[
          { term: "401", code: true, detail: "The credential is missing, expired, revoked, or the wrong class for the route. Log in again or supply the intended project token." },
          { term: "403", code: true, detail: "The authenticated principal lacks the exact capability or resource grant. Changing token shape will not widen authority." },
          { term: "409", code: true, detail: "The requested state conflicts with current state or an existing singleton. Refresh before deciding whether to retry." },
          { term: "412", code: true, detail: "Your If-Match or expected resource version is stale. Read the current representation and reapply your intent." },
          { term: "429", code: true, detail: "The request hit an admission or upload budget. Honor Retry-After and reduce concurrent work." },
          { term: "5xx", code: true, detail: "Keep the request ID. Before repeating a mutation, check whether its operation exists and reuse the same idempotency key only for unchanged intent." },
        ]} />
      </DocsSection>

      <DocsSection id="login" eyebrow="IDENTITY" title="The MFA field is conditional.">
        <Steps items={[
          { title: "Confirm the endpoint", detail: <p>Use the same HTTPS installation URL in the browser and CLI. Remote plain HTTP login is rejected.</p> },
          { title: "Submit primary credentials", detail: <p>The first login exchange uses email and password. The CLI or console displays the TOTP field only after the server returns <code>MFA_REQUIRED</code>.</p> },
          { title: "Check the clock", detail: <p>If a current TOTP fails, synchronize both the device and server clock before resetting MFA.</p> },
          { title: "Revoke stale sessions", detail: <p>Use logout or the console&apos;s session controls. Do not copy the installation recovery credential into normal developer configuration.</p> },
        ]} />
        <Callout title="Password managers do not change Midnight" tone="note">
          <p>Saving a password in a browser or password manager does not modify the server-side credential. If autofill fails, verify the selected item, username, and installation URL before resetting the account.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="deploy" eyebrow="BUILD AND RELEASE" title="Separate intake, build, and runtime failures.">
        <DefinitionGrid items={[
          { term: "Upload rejected", detail: "Check the 50 MiB compressed human limit, .midnightignore, workspace retention quota, and concurrent upload backpressure." },
          { term: "Build failed", detail: "Read backed build events with midnight logs -f --build. Confirm the build definition and that required non-secret files were included." },
          { term: "Image rejected", detail: "Use a complete lower-case @sha256 digest and confirm the operator image-trust policy admits it." },
          { term: "Release unhealthy", detail: "Inspect runtime logs, configured port and health check, variable metadata, volume mount, and agent observation." },
          { term: "Operation appears stuck", detail: "Check worker service health and events before cancelling. Restarting the CLI does not advance server-side work." },
        ]} />
      </DocsSection>

      <DocsSection id="routing" eyebrow="INGRESS" title="Test from the backend outward.">
        <CodeBlock label="Route triage" code={`SERVER_IP=203.0.113.10
sudo systemctl status traefik midnight-worker midnight-agent
sudo -u midnight test -w /etc/midnight/traefik/dynamic
dig +short app.example.com
curl --resolve "app.example.com:443:$SERVER_IP" https://app.example.com/
curl --fail-with-body https://app.example.com/`} />
        <p>If <code>--resolve</code> succeeds but normal curl fails, investigate public DNS. If both fail, inspect route apply state, Traefik logs, certificate state, host firewall, and backend health in that order.</p>
      </DocsSection>

      <DocsSection id="host" eyebrow="SYSTEMD" title="Verify the single-host dependency chain.">
        <CodeBlock label="Host evidence" code={`sudo midnight-doctor --json --live
sudo systemctl --no-pager --full status \
  midnight-server midnight-worker midnight-agent midnight-buildkit \
  midnight-buildkit-worker midnight-registry docker traefik
sudo journalctl -u midnight-server -u midnight-worker -u midnight-agent \
  --since "20 minutes ago" --no-pager`} />
        <Callout title="Review before sharing" tone="safety">
          <p>Redact bearer tokens, Postgres DSNs, variable values, provider credentials, certificate private keys, and agent credentials. Keep timestamps, request IDs, operation IDs, reason codes, service names, and state transitions intact.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/operations", title: "Operations & recovery" }} next={{ href: "/docs/agent-setup", title: "Agent setup" }} />
    </DocsShell>
  );
}
