import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/domains",
  "Domains and networking",
  "Publish Midnight services with generated domains, custom DNS, TLS, and private networking.",
);

export default function DomainsPage() {
  return (
    <DocsShell
      current="/docs/domains"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#generated", label: "Generated domains" },
        { href: "#custom", label: "Custom domains" },
        { href: "#proof", label: "Route proof" },
        { href: "#private", label: "Private networking" },
      ]}
    >
      <DocsHero
        eyebrow="ROUTING"
        title="Publish only after DNS, TLS, and runtime agree."
        description="Midnight stores route intent and publishes Traefik configuration on the trusted host. Generated and custom domains make setup approachable, while explicit route evidence keeps internal state distinct from Internet reachability."
        badges={["Traefik", "HTTP/S", "DNS challenge", "Private bridge"]}
      />

      <DocsSection id="generated" eyebrow="FAST PATH" title="Create the service-managed hostname.">
        <CodeBlock label="Linked service" code={`midnight domain add
midnight domain list
midnight domain get dom_example`} />
        <p>The generated-domain command uses the project, environment, and service in <code>.midnight/project.json</code>. It converges one service-managed hostname rather than accepting an arbitrary host or path.</p>
        <Callout title="Generated does not mean publicly reachable" tone="operator">
          <p>A generated route can be correct inside Midnight while public DNS still points elsewhere or TLS has not been issued. Test the external hostname from outside the server.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="custom" eyebrow="OWNED HOSTNAME" title="Prove control before activating a custom domain.">
        <Steps items={[
          { title: "Add the hostname", detail: <p>Create the custom-domain intent for the exact service and environment in the console or CLI.</p> },
          { title: "Publish the TXT challenge", detail: <p>Copy the exact DNS TXT name and value Midnight returns into the authoritative zone.</p> },
          { title: "Wait for verification", detail: <p>DNS caches and provider propagation take time. Do not repeatedly delete and recreate the request while it propagates.</p> },
          { title: "Point application DNS", detail: <p>After ownership verification, add the application record required by your installation and confirm it resolves to the ingress host.</p> },
          { title: "Verify TLS and reachability", detail: <p>Confirm the certificate matches the hostname, the route is applied, the backend is healthy, and an external request succeeds.</p> },
        ]} />
        <CodeBlock label="Custom-domain lifecycle" code={`midnight domain custom add --tls app.example.com

# Publish the TXT name/value returned by add, then wait for DNS propagation.
midnight domain custom verify --expected-version 1 dom_example
midnight domain custom list

# Deletion also requires the current desired-state version.
midnight domain custom delete --expected-version 2 dom_example`} />
        <Callout title="ACME starts safely" tone="safety">
          <p>The worker-owned ACME path is opt-in and begins with the staging environment. Production issuance requires an explicit operator acknowledgement and correctly scoped DNS-provider credentials.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="proof" eyebrow="EVIDENCE" title="Read every layer of route state.">
        <DefinitionGrid items={[
          { term: "Desired domain", detail: "The hostname, service/environment target, and public-route intent accepted by the control plane." },
          { term: "Route apply state", detail: "Whether the worker published the route group to the configured Traefik directory." },
          { term: "Backend health", detail: "The runtime and trusted host-header probe agree that the target is available." },
          { term: "Certificate evidence", detail: "The durable certificate reference and issuance state; private key material never belongs in shared evidence." },
          { term: "External probe", detail: "A request from outside the VM proves public DNS, firewall, ingress, TLS, and backend work together." },
        ]} />
        <CodeBlock label="External checks" code={`dig +short app.example.com
curl --fail-with-body --show-error --include https://app.example.com/
openssl s_client -connect app.example.com:443 -servername app.example.com </dev/null`} />
      </DocsSection>

      <DocsSection id="private" eyebrow="SERVICE-TO-SERVICE" title="Use the project/environment bridge for private traffic.">
        <p>Services in the same project and environment share a Docker bridge managed on the single trusted host. Keep databases and internal APIs off public domains when only sibling services need them.</p>
        <Callout title="Current networking boundary" tone="alpha">
          <p>Private networking is local to one Docker host. Multi-host overlays, WireGuard meshes, microVM isolation, and automatic general-purpose DNS mutation are not supported product guarantees.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/configuration", title: "Configuration & variables" }} next={{ href: "/docs/operations", title: "Operations & recovery" }} />
    </DocsShell>
  );
}
