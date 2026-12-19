import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager, Steps } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/installation",
  "Install Midnight",
  "Prepare, install, and verify the supported Midnight single-host deployment.",
);

export default function InstallationPage() {
  return (
    <DocsShell
      current="/docs/installation"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#requirements", label: "Requirements" },
        { href: "#package", label: "Build the package" },
        { href: "#configure", label: "Configure the host" },
        { href: "#enable", label: "Enable and verify" },
        { href: "#first-admin", label: "Create the first admin" },
      ]}
    >
      <DocsHero
        eyebrow="OPERATOR GUIDE"
        title="Install one trusted Midnight host."
        description="The supported alpha topology puts the control plane, workers, runtime agent, build system, local registry, Postgres connection, and Traefik integration on one operator-controlled Linux VM."
        badges={["Ubuntu 24.04", "Debian 12", "systemd", "cgroup v2"]}
      />

      <Callout title="Build from a reviewed commit" tone="safety">
        <p>There is no trusted public package feed or published release-signing fingerprint yet. Review the source commit, build the Debian package in a controlled environment, and verify the artifact you transfer to the host.</p>
      </Callout>

      <DocsSection id="requirements" eyebrow="BEFORE INSTALLATION" title="Prepare the host and its dependencies.">
        <DefinitionGrid items={[
          { term: "Operating system", detail: "A clean Ubuntu 24.04 or Debian 12 VM with systemd, journalctl, root or sudo access, and synchronized time." },
          { term: "Containers", detail: "Upstream Docker Engine with API 1.43 or newer and the unified cgroup v2 hierarchy. The distro docker.io package is not supported." },
          { term: "State", detail: "A reachable Postgres database and role dedicated to Midnight." },
          { term: "Build path", detail: "Pinned buildkitd and buildctl binaries plus a local OCI registry binary." },
          { term: "Ingress", detail: "Operator-installed Traefik with ports 80 and 443 available and its file provider pointed at Midnight's dynamic configuration directory." },
          { term: "Host policy", detail: "A reviewed firewall, AppArmor or SELinux posture, resolvable FQDN, and enough disk for images, builds, logs, and volumes." },
          { term: "Build host", detail: "Debhelper 13, Go 1.25, Node.js 20 or newer, npm 10 or newer, make, git, curl, jq, and the Debian packaging toolchain." },
        ]} />
        <CodeBlock label="Preflight facts" code={`docker version --format '{{.Server.APIVersion}}'
stat -fc %T /sys/fs/cgroup
ss -ltn
timedatectl status`} />
        <p>Docker must report API 1.43 or newer, cgroups must report <code>cgroup2fs</code>, and ports 80/443 must not have an unexpected owner.</p>
      </DocsSection>

      <DocsSection id="package" eyebrow="CONTROLLED BUILD" title="Build and install the Debian package.">
        <Steps items={[
          { title: "Clone the reviewed source", detail: <p>Check out the exact commit you intend to operate. Record its commit SHA with your change record.</p> },
          { title: "Run the release checks", detail: <p>Build and test the server, CLI, API contract, and dashboard before packaging.</p> },
          { title: "Build on Debian or Ubuntu", detail: <p>The package target requires the Debian packaging toolchain and writes the artifact beneath <code>build/deb/</code>.</p> },
          { title: "Transfer and install", detail: <p>Copy only the verified package to the target host, then install it with apt.</p> },
        ]} />
        <CodeBlock label="Build host" code={`MIDNIGHT_COMMIT=replace-with-reviewed-commit-sha
git clone https://github.com/packetloss404/midnight.git
cd midnight
git checkout --detach "$MIDNIGHT_COMMIT"
go version
node --version
npm --version
dpkg-checkbuilddeps deploy/debian/control
make bootstrap
make release-check
make package-deb`} />
        <CodeBlock label="Target host" code={`MIDNIGHT_PACKAGE='./midnight_0.1.0~alpha-1_amd64.deb'
test -f "$MIDNIGHT_PACKAGE"
sha256sum "$MIDNIGHT_PACKAGE"
sudo apt-get update
sudo apt-get install "$MIDNIGHT_PACKAGE"`} />
      </DocsSection>

      <DocsSection id="configure" eyebrow="PACKAGE CONTRACT" title="Provide secrets and runtime integration.">
        <p>The package creates the <code>midnight</code> system user, directories, key material, configuration defaults, and six systemd units. It does not enable them automatically.</p>
        <DefinitionGrid items={[
          { term: "/etc/midnight/midnight.env", code: true, detail: "Shared environment file for the server, workers, agent, BuildKit wrapper, and registry wrapper." },
          { term: "/etc/midnight/db.dsn", code: true, detail: "Owner-restricted Postgres DSN. Do not paste it into logs or evidence bundles." },
          { term: "/etc/midnight/traefik/dynamic", code: true, detail: "Absolute, midnight-writable publication root consumed by Traefik's file provider." },
          { term: "/var/lib/midnight/doctor-postinst.json", code: true, detail: "The package-observed preflight report. Review it before starting services." },
        ]} />
        <CodeBlock label="Configure protected files" code={`sudo test -e /etc/midnight/db.dsn || \
  sudo install -o midnight -g midnight -m 0600 /dev/null /etc/midnight/db.dsn
sudoedit /etc/midnight/db.dsn
sudoedit /etc/midnight/midnight.env
sudo install -d -o midnight -g midnight -m 0750 /etc/midnight/traefik/dynamic
sudo systemctl daemon-reload`} />
      </DocsSection>

      <DocsSection id="enable" eyebrow="PROOF OF BOOT" title="Start only after doctor passes.">
        <CodeBlock label="Enable services" code={`sudo midnight-doctor --json --live
sudo systemctl enable --now \
  midnight-server midnight-worker midnight-agent midnight-buildkit \
  midnight-buildkit-worker midnight-registry

sudo systemctl --no-pager --full status \
  midnight-server midnight-worker midnight-agent midnight-buildkit \
  midnight-buildkit-worker midnight-registry
curl -fsS http://127.0.0.1:8080/api/v1alpha/compat`} />
        <Callout title="What success proves" tone="proof">
          <p>The shown checks prove the six units are active and the API answers. Confirm the server journal says Postgres is active, then use host inventory after the first-admin claim to verify a fresh agent heartbeat and Docker observation. A real workload and public HTTPS route still require the first-deploy guide.</p>
        </Callout>
        <p>For every host-evidence flag and the complete handoff checklist, follow the repository&apos;s <a href="https://github.com/packetloss404/midnight/blob/main/docs/install/operator-install-path.md">canonical operator install runbook ↗</a>.</p>
      </DocsSection>

      <DocsSection id="first-admin" eyebrow="ONE-TIME CLAIM" title="Create the first human administrator.">
        <p>The installation claim uses the package-created recovery bearer exactly for this bootstrap boundary. Prepare an owner-only JSON file containing a 16-character-or-longer password, a Base32 TOTP enrollment secret, and the current six-digit code from the authenticator you enrolled with that secret.</p>
        <CodeBlock label="Prepare the claim body" code={`sudo test -e /root/midnight-claim.json || \
  sudo install -o root -g root -m 0600 /dev/null /root/midnight-claim.json
sudoedit /root/midnight-claim.json`} />
        <CodeBlock label="/root/midnight-claim.json" language="json" code={`{
  "email": "operator@example.com",
  "display_name": "Midnight Operator",
  "password": "replace-with-a-unique-long-password",
  "totp_secret": "REPLACEWITHBASE32SECRET",
  "totp_code": "123456",
  "workspace_slug": "midnight",
  "workspace_display_name": "Midnight"
}`} />
        <CodeBlock label="Submit locally without placing the recovery bearer in shell history" code={`sudo sh -eu <<'SH'
. /etc/midnight/midnight.env
printf 'header = "Authorization: Bearer %s"\n' "$MIDNIGHT_API_BEARER_TOKEN" |
  curl --config - --fail-with-body \
    -X POST http://127.0.0.1:8080/api/v1alpha/auth/claim \
    -H 'Content-Type: application/json' \
    -H 'Idempotency-Key: initial-workspace-claim-v1' \
    --data-binary @/root/midnight-claim.json
SH

sudo rm -f /root/midnight-claim.json`} />
        <Callout title="The claim is one-shot" tone="safety">
          <p>A successful claim creates the installation administrator and default workspace, enrolls MFA, and rejects a second claim. Store the TOTP recovery material using your organization&apos;s secret-management process, then use the normal console or <code>midnight login</code> human-session flow.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/concepts", title: "Core concepts" }} next={{ href: "/docs/getting-started", title: "Deploy your first service" }} />
    </DocsShell>
  );
}
