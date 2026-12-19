import { CodeBlock } from "../CodeBlock";
import { Callout, DefinitionGrid, DocsHero, DocsSection, Pager } from "../DocsContent";
import { DocsShell } from "../DocsShell";
import { docsMetadata } from "../metadata";

export const metadata = docsMetadata(
  "/docs/cli",
  "CLI reference",
  "Install and use the Midnight CLI for interactive deploys and project-scoped automation.",
);

const commandFamilies = [
  { term: "login · logout · whoami", detail: "Create, revoke, and inspect a durable human session." },
  { term: "link · unlink · status · open", detail: "Manage the current directory's project, environment, and service context." },
  { term: "up · logs · redeploy · rollback", detail: "Upload source, follow logs, or create a release from an immutable deployment." },
  { term: "restart · stop · remove · cancel", detail: "Control deployment work in the linked context." },
  { term: "project · service · environment", detail: "Create and discover tenant resources; service also owns config and GitHub source commands." },
  { term: "variable · domain · tcp-proxy", detail: "Manage exact service variables, HTTP domains, and TCP endpoints." },
  { term: "deploy · observability", detail: "Deploy an immutable image and inspect operation events, logs, and metrics." },
  { term: "usage", detail: "Inspect workspace usage, policy limits, evidence coverage, and source freshness." },
  { term: "volume · template", detail: "Manage persistent volumes and deploy official data-service templates." },
  { term: "token · invitation", detail: "Manage project automation credentials and workspace invitations." },
  { term: "monitor · cron", detail: "Manage checks, channels, deliveries, and scheduled occurrences." },
  { term: "config", detail: "Validate, diff, apply, or synchronize an ID-bound environment configuration document." },
  { term: "changeset", detail: "Review, revalidate, atomically apply, or discard a durable environment draft." },
  { term: "audit · admin", detail: "Verify evidence or perform explicitly installation-scoped recovery and maintenance." },
];

export default function CLIPage() {
  return (
    <DocsShell
      current="/docs/cli"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#install", label: "Install" },
        { href: "#workflow", label: "Core workflow" },
        { href: "#auth", label: "Authentication" },
        { href: "#commands", label: "Command families" },
        { href: "#output", label: "Output and CI" },
      ]}
    >
      <DocsHero
        eyebrow="COMMAND REFERENCE"
        title="Midnight CLI"
        description="Deploy and operate applications from a terminal with the same tenant boundaries as the console. Interactive work uses a human session; unattended deploys use a credential bound to one project."
        badges={["midnight", "Human sessions", "Project links", "CI tokens"]}
      />

      <DocsSection id="install" eyebrow="INSTALL" title="Use a reviewed binary on your PATH.">
        <p>Protected tag archives contain the binary, checksum manifest and Sigstore bundle, license, CLI documentation, and shell completions. Verify the bundle against the release workflow identity before trusting the checksum. Workflow-dispatch smoke artifacts are unsigned.</p>
        <CodeBlock label="Build the CLI from a reviewed checkout" code={`MIDNIGHT_COMMIT=replace-with-reviewed-commit-sha
git clone https://github.com/packetloss404/midnight.git
cd midnight
git checkout --detach "$MIDNIGHT_COMMIT"
go build -o "$HOME/.local/bin/midnight" ./cmd/midnight
midnight version`} />
        <Callout title="Package channels remain operator-gated" tone="alpha">
          <p>Homebrew, Scoop, and npm metadata is generated and tested, but those public namespaces are not enabled until their owners and trusted publishers are configured. Do not rely on similarly named third-party packages.</p>
        </Callout>
      </DocsSection>

      <DocsSection id="workflow" eyebrow="DEVELOPER LOOP" title="Login, link, deploy, inspect.">
        <CodeBlock label="First deploy" code={`midnight login --api-base https://your-midnight.example --email you@example.com
midnight whoami

cd path/to/your/application
midnight link
midnight status
midnight up
midnight logs -f --build`} />
        <DefinitionGrid items={[
          { term: "login", code: true, detail: "Reads the password without terminal echo and requests TOTP only when the server returns MFA_REQUIRED. Remote endpoints must use HTTPS." },
          { term: "link", code: true, detail: "Selects a project, environment, and service, then atomically writes .midnight/project.json." },
          { term: "up", code: true, detail: "Packages the current directory, uploads it, queues the build/deploy operation, and follows events unless --detach is set." },
          { term: "logs", code: true, detail: "Follows runtime logs by default. Use -f --build for tenant-safe build operation events." },
        ]} />
      </DocsSection>

      <DocsSection id="auth" eyebrow="CREDENTIAL RESOLUTION" title="Keep interactive and automation authority separate.">
        <DefinitionGrid items={[
          { term: "Human session", detail: "Created by midnight login and stored per API server. Use it for console/CLI tenant work." },
          { term: "Project automation", detail: "A midn_sa_ credential shown once by midnight token create. It can deploy and inspect only its bound project." },
          { term: "Runtime agent", detail: "A per-agent credential used only for registration, heartbeat, desired state, and signed status routes." },
          { term: "Recovery", detail: "Installation-wide break-glass compatibility under explicit admin flows. Developer commands never silently fall back to it." },
        ]} />
        <CodeBlock label="Project-scoped CI deploy" code={`midnight token create --name ci-deploy

MIDNIGHT_API_BASE=https://your-midnight.example \
MIDNIGHT_TOKEN=midn_sa_... \
midnight up --detach`} />
      </DocsSection>

      <DocsSection id="commands" eyebrow="DISCOVERY" title="Command families in the current binary.">
        <DefinitionGrid items={commandFamilies} />
        <Callout title="Check the installed version" tone="note">
          <p>Run <code>midnight --help</code> for top-level discovery. Some legacy leaf commands use a separate flag parser, so generated leaf <code>--help</code> can omit supported flags; the tested command examples in these guides show the current accepted syntax.</p>
        </Callout>
        <CodeBlock label="Usage evidence" code={`midnight usage --workspace-id wrk_01H...
midnight usage --workspace-id wrk_01H... \
  --since 2026-08-01T00:00:00Z --until 2026-09-01T00:00:00Z --json`} />
      </DocsSection>

      <DocsSection id="output" eyebrow="AUTOMATION" title="Make output and prompting explicit.">
        <DefinitionGrid items={[
          { term: "--output, -o", code: true, detail: "Choose table (default), json, jsonl, or name." },
          { term: "--quiet, -q", code: true, detail: "Print only the primary result." },
          { term: "--no-input", code: true, detail: "Never prompt. Pair it with complete flags in CI." },
          { term: "--yes, -y", code: true, detail: "Approve confirmation prompts explicitly." },
          { term: "--timeout", code: true, detail: "Set the maximum command duration; zero uses the command default." },
          { term: "--debug", code: true, detail: "Enable diagnostic output. Review it for sensitive context before sharing." },
          { term: "--no-color", code: true, detail: "Remove terminal color sequences for logs and CI artifacts." },
          { term: "completion", code: true, detail: "Generate Bash, Zsh, Fish, or PowerShell completion scripts." },
        ]} />
        <Callout title="Secret input and retries" tone="safety">
          <p>Prefer <code>--stdin</code> for variable values. Reuse an idempotency key only when the concrete route and body are unchanged, and refresh a resource version after any compare-and-swap failure.</p>
        </Callout>
      </DocsSection>

      <Pager previous={{ href: "/docs/agent-setup", title: "Agent setup" }} next={{ href: "/docs/api", title: "API reference" }} />
    </DocsShell>
  );
}
