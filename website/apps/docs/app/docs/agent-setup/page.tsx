import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/agent-setup",
  "Agent setup",
  "Connect Midnight's runtime agent to one trusted Docker host with a scoped credential.",
);

export default function AgentSetupPage() {
  return (
    <DocsShell
      current="/docs/agent-setup"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#security", label: "Security boundary" },
        { href: "#credentials", label: "Credentials" },
        { href: "#configure", label: "Configuration" },
        { href: "#verify", label: "Start and verify" },
        { href: "#rotate", label: "Rotate credentials" },
      ]}
    >
      <DocsHero
        eyebrow="RUNTIME AGENT"
        title="Connect the trusted host without sharing authority."
        description="The packaged single-host path runs one root-level agent beside Docker. It receives desired state, reconciles owned containers, and signs observations with a credential bound to its exact agent ID."
        badges={["Per-agent credential", "Docker", "cgroup v2", "systemd"]}
      />

      <DocsSection id="security" eyebrow="HOST AUTHORITY" title="Treat agent access as root access.">
        <Callout title="Docker control is host control" tone="safety">
          <p>The packaged agent runs as root and can reach the Docker API. Install it only on a trusted host. Its credential is not a human session, project automation token, or installation recovery bearer.</p>
        </Callout>
        <DefinitionGrid items={[
          { term: "One identity per host", detail: "Use a stable, unique agent ID. A credential listed for one ID cannot authenticate requests for another." },
          { term: "Encrypted transport", detail: "Use an HTTPS control-plane URL for any non-loopback connection and a CA bundle when the installation uses a private CA." },
          { term: "Owner-only secret", detail: "The agent credential file must not be group- or world-readable. Mode 0400 is the recommended baseline." },
          { term: "Fail closed", detail: "Production Postgres startup rejects absent, empty, unreadable, or weak agent keyrings." },
        ]} />
      </DocsSection>

      <DocsSection id="credentials" eyebrow="PROVISION" title="Verify the package-created credential pair.">
        <p>On the supported single-host path, Debian post-install generates both files when they are absent. The server reads <code>/etc/midnight/agent-credentials.json</code> through <code>MIDNIGHT_AGENT_CREDENTIALS_FILE</code>; the local agent reads only <code>/etc/midnight/agent.credential</code> through <code>MIDNIGHT_AGENT_CREDENTIAL_FILE</code>.</p>
        <CodeBlock label="Server keyring shape" language="json" code={`{
  "version": 1,
  "agents": {
    "local-agent": ["<at-least-32-random-bytes>"]
  }
}`} />
        <CodeBlock label="Verify without printing secret values" code={`sudo test -s /etc/midnight/agent-credentials.json
sudo test -s /etc/midnight/agent.credential
sudo stat -c '%a %U:%G %n' \
  /etc/midnight/agent-credentials.json \
  /etc/midnight/agent.credential
sudo jq -e \
  '.version == 1 and (.agents["local-agent"] | length > 0)' \
  /etc/midnight/agent-credentials.json >/dev/null
sudo grep -E \
  '^MIDNIGHT_AGENT_CREDENTIALS_FILE=/etc/midnight/agent-credentials.json$|^MIDNIGHT_AGENT_CREDENTIAL_FILE=/etc/midnight/agent.credential$' \
  /etc/midnight/midnight.env`} />
        <p>The expected permissions are <code>0440 root:midnight</code> for the server keyring and <code>0400 root:root</code> for the local agent file. If either already exists but the pair is incomplete, stop and rotate or restore it—never truncate one side.</p>
        <Callout title="Additional hosts are an advanced manual path" tone="operator">
          <p>Create a unique ID and at least 32 random bytes, add that value to the server keyring, install only the same value in the remote host&apos;s owner-only credential file, then reload the server before starting the agent. The packaged alpha remains supported on one trusted host.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="configure" eyebrow="ENVIRONMENT" title="Bind the ID, server, secret, and runtime root.">
        <DefinitionGrid items={[
          { term: "MIDNIGHT_AGENT_ID", code: true, detail: "Stable ID that exactly matches the server keyring entry." },
          { term: "MIDNIGHT_SERVER_URL", code: true, detail: "Control-plane origin. Use HTTPS outside loopback development." },
          { term: "MIDNIGHT_AGENT_CREDENTIAL_FILE", code: true, detail: "Preferred path to the agent-local credential." },
          { term: "MIDNIGHT_RUNTIME_ROOT", code: true, detail: "Agent-owned state root; the Debian package uses /var/lib/midnight/agent." },
          { term: "--ca-bundle", code: true, detail: "Optional PEM CA bundle for a private control-plane certificate authority." },
          { term: "--client-cert / --client-key", code: true, detail: "Optional mTLS identity; configure the certificate and key together." },
        ]} />
      </DocsSection>

      <DocsSection id="verify" eyebrow="CONTROL LOOP" title="Start, observe, and prove registration.">
        <Steps items={[
          { title: "Validate host prerequisites", detail: <p>Run <code>midnight-doctor --json --live</code>; cgroup v2, Docker reachability, permissions, and clock synchronization must pass.</p> },
          { title: "Restart the server", detail: <p>Load the updated server keyring before allowing the new agent to authenticate.</p> },
          { title: "Start the agent", detail: <p>The agent recovers previously owned state, registers, heartbeats, polls desired state, reconciles, and reports signed observations.</p> },
          { title: "Inspect both sides", detail: <p>Check the systemd journal and the console host inventory. Verify the intended ID, fresh heartbeat, Docker facts, and healthy status.</p> },
        ]} />
        <CodeBlock label="Start and inspect" code={`sudo systemctl restart midnight-server
sudo systemctl enable --now midnight-agent
sudo systemctl --no-pager --full status midnight-agent
sudo journalctl -u midnight-agent --since "10 minutes ago" --no-pager`} />
      </DocsSection>

      <DocsSection id="rotate" eyebrow="ZERO-DOWNTIME ROTATION" title="Overlap, switch, then revoke.">
        <Steps items={[
          { title: "Add the new value", detail: <p>Temporarily list the old and new credential values for the same agent ID in the server keyring.</p> },
          { title: "Reload the server", detail: <p>Restart or reload the server so both values are accepted.</p> },
          { title: "Update the host", detail: <p>Replace the owner-only credential file and restart the agent. Confirm a new heartbeat.</p> },
          { title: "Remove the old value", detail: <p>Delete the retired value from the server keyring and reload once more.</p> },
        ]} />
        <Callout title="Development compatibility is not production auth" tone="alpha">
          <p><code>MIDNIGHT_AGENT_AUTH_DEVELOPMENT=1</code> and the shared <code>MIDNIGHT_AGENT_HMAC_SECRET</code> exist only for controlled local development. Production agents require per-ID credentials.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/troubleshooting", title: "Troubleshooting" }} next={{ href: "/docs/cli", title: "CLI reference" }} />
    </DocsShell>
  );
}
