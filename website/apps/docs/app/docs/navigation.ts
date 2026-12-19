export type DocsNavItem = {
  href: string;
  title: string;
  description: string;
  keywords: string[];
  status?: "Alpha" | "v1alpha";
};

export type DocsNavGroup = {
  title: string;
  items: DocsNavItem[];
};

export const docsNavigation: DocsNavGroup[] = [
  {
    title: "Get started",
    items: [
      {
        href: "/docs",
        title: "Overview",
        description: "Choose a path through the Midnight documentation.",
        keywords: ["home", "introduction", "start", "guide"],
        status: "Alpha",
      },
      {
        href: "/docs/concepts",
        title: "Core concepts",
        description: "Projects, environments, services, deployments, and operations.",
        keywords: ["model", "resource", "workspace", "release", "desired state"],
      },
      {
        href: "/docs/installation",
        title: "Install Midnight",
        description: "Prepare and verify the supported single-host installation.",
        keywords: ["linux", "server", "debian", "systemd", "docker", "postgres"],
      },
      {
        href: "/docs/getting-started",
        title: "Deploy your first service",
        description: "Create the resource hierarchy and ship one application.",
        keywords: ["quickstart", "first deploy", "project", "environment", "service"],
      },
    ],
  },
  {
    title: "Deploy applications",
    items: [
      {
        href: "/docs/deployments",
        title: "Deployments",
        description: "Deploy source, images, GitHub repositories, and templates.",
        keywords: ["up", "image", "github", "build", "release", "template"],
      },
      {
        href: "/docs/configuration",
        title: "Configuration & variables",
        description: "Manage service settings, encrypted variables, and volumes.",
        keywords: ["secret", "environment variable", "volume", "storage", "config"],
      },
      {
        href: "/docs/domains",
        title: "Domains & networking",
        description: "Publish generated or custom domains and TCP endpoints.",
        keywords: ["dns", "tls", "https", "traefik", "route", "tcp proxy"],
      },
    ],
  },
  {
    title: "Operate services",
    items: [
      {
        href: "/docs/operations",
        title: "Operations & recovery",
        description: "Follow logs and metrics, restart, redeploy, roll back, and restore.",
        keywords: ["logs", "metrics", "health", "rollback", "backup", "restore"],
      },
      {
        href: "/docs/troubleshooting",
        title: "Troubleshooting",
        description: "Diagnose the host, control plane, build path, agent, and routes.",
        keywords: ["doctor", "error", "failure", "debug", "support", "incident"],
      },
    ],
  },
  {
    title: "Runtime agent",
    items: [
      {
        href: "/docs/agent-setup",
        title: "Agent setup",
        description: "Connect the trusted Docker host with a scoped agent identity.",
        keywords: ["runtime", "host", "credential", "heartbeat", "docker"],
      },
    ],
  },
  {
    title: "Reference",
    items: [
      {
        href: "/docs/cli",
        title: "CLI reference",
        description: "Install, authenticate, link, deploy, and manage resources.",
        keywords: ["midnight command", "terminal", "flags", "completion", "token"],
      },
      {
        href: "/docs/api",
        title: "API reference",
        description: "Authenticate and call the v1alpha HTTP control plane safely.",
        keywords: ["rest", "openapi", "curl", "bearer", "idempotency", "etag", "sse"],
        status: "v1alpha",
      },
    ],
  },
];

const docsSectionSearchEntries: Array<DocsNavItem & { group: string }> = [
  { href: "/docs/concepts#state", title: "Desired and observed state", description: "Understand why saving intent is different from proving runtime state.", keywords: ["reconciliation", "resource version", "audit", "redeploy"], group: "Core concepts" },
  { href: "/docs/installation#requirements", title: "Host requirements", description: "Ubuntu, Debian, Docker, cgroup v2, Postgres, BuildKit, registry, and Traefik prerequisites.", keywords: ["api 1.43", "ports 80 443", "systemd", "firewall"], group: "Install Midnight" },
  { href: "/docs/installation#configure", title: "Configure the installed host", description: "Set the Postgres DSN, environment file, Traefik directory, and package-managed paths.", keywords: ["midnight.env", "db.dsn", "doctor-postinst", "/etc/midnight"], group: "Install Midnight" },
  { href: "/docs/installation#enable", title: "Enable and verify systemd services", description: "Run doctor, enable the six units, and probe the compatibility endpoint.", keywords: ["midnight-doctor", "systemctl", "compat", "journalctl"], group: "Install Midnight" },
  { href: "/docs/getting-started#login", title: "Login and MFA", description: "Authenticate over HTTPS, respond to MFA_REQUIRED, and link the current repository.", keywords: ["password", "totp", "midnight login", "midnight link", "whoami"], group: "First deploy" },
  { href: "/docs/getting-started#deploy", title: "Deploy local source", description: "Package the repository, apply ignore rules, upload source, and follow build events.", keywords: ["midnight up", ".gitignore", ".midnightignore", "50 mib", "detach"], group: "First deploy" },
  { href: "/docs/deployments#images", title: "Deploy an immutable image", description: "Queue an OCI image deployment pinned to a lower-case SHA-256 digest.", keywords: ["deploy image", "sha256", "latest", "trusted image", "signature"], group: "Deployments" },
  { href: "/docs/deployments#github", title: "Connect GitHub source", description: "Discover workspace-granted repositories and link an exact branch to a service.", keywords: ["github app", "repository id", "installation id", "branch"], group: "Deployments" },
  { href: "/docs/deployments#templates", title: "Review community templates", description: "Inspect an exact GitHub commit, preserve provenance, and edit a project-owned local fork.", keywords: ["template.yaml", "community", "local fork", "sbom", "provenance", "commit sha"], group: "Deployments" },
  { href: "/docs/configuration#config", title: "Config as code", description: "Validate, diff, and apply a Midnight configuration document.", keywords: ["config validate", "config diff", "config apply", "--file"], group: "Configuration" },
  { href: "/docs/configuration#variables", title: "Variables and secrets", description: "Create plain, secret, or sealed variables without exposing values in argv.", keywords: ["database_url", "--stdin", "printf", "encryption", "write only"], group: "Configuration" },
  { href: "/docs/configuration#versions", title: "Rotate a variable", description: "Use the opaque variable ID and expected version for safe compare-and-swap updates.", keywords: ["variable update", "variable delete", "expected-version", "cas"], group: "Configuration" },
  { href: "/docs/configuration#volumes", title: "Volumes, backups, and restore plans", description: "Attach persistent storage and plan recoverability with a real off-host destination.", keywords: ["size_bytes", "advisory quota", "mount", "backup policy"], group: "Configuration" },
  { href: "/docs/domains#generated", title: "Generated domain", description: "Create and inspect the linked service's managed hostname.", keywords: ["domain add", "domain get", "route", "hostname"], group: "Domains" },
  { href: "/docs/domains#custom", title: "Custom domain verification", description: "Publish the TXT challenge, point application DNS, and verify TLS.", keywords: ["txt", "dns", "acme", "certificate", "custom domain"], group: "Domains" },
  { href: "/docs/domains#private", title: "Private service networking", description: "Use the project and environment Docker bridge for service-to-service traffic.", keywords: ["private network", "docker bridge", "internal api", "database"], group: "Domains" },
  { href: "/docs/operations#observe", title: "Logs, metrics, monitors, and audit", description: "Inspect operation events, build/runtime logs, metrics, monitor delivery, and audit evidence.", keywords: ["observability", "logs -f", "monitor", "audit verify"], group: "Operations" },
  { href: "/docs/operations#rollback", title: "Roll back a deployment", description: "Create a new release from the previous immutable deployment and verify it.", keywords: ["rollback --previous", "redeploy", "restart", "recovery"], group: "Operations" },
  { href: "/docs/operations#recovery", title: "Restore persistent data", description: "Prove the backup, create a restore plan, apply once, and verify data.", keywords: ["volume restore", "backup", "off-host", "replacement volume"], group: "Operations" },
  { href: "/docs/troubleshooting#first-checks", title: "HTTP errors and safe retries", description: "Interpret 401, 403, 409, 412, 429, and 5xx responses without duplicating work.", keywords: ["precondition_failed", "request id", "retry-after", "idempotency"], group: "Troubleshooting" },
  { href: "/docs/troubleshooting#routing", title: "Troubleshoot DNS and TLS", description: "Test the backend, Traefik route, resolved host, certificate, and public request in order.", keywords: ["curl --resolve", "dig", "certificate", "firewall"], group: "Troubleshooting" },
  { href: "/docs/agent-setup#credentials", title: "Provision an agent credential", description: "Create a per-ID keyring entry and an owner-only host credential file.", keywords: ["agent-credentials.json", "agent.credential", "0400", "32 random bytes"], group: "Runtime agent" },
  { href: "/docs/agent-setup#rotate", title: "Rotate an agent credential", description: "Overlap the old and new values, switch the host, then revoke the old value.", keywords: ["credential rotation", "heartbeat", "keyring"], group: "Runtime agent" },
  { href: "/docs/cli#auth", title: "Project automation token", description: "Create a midn_sa_ credential for an unattended same-project deploy.", keywords: ["token create", "midnight_token", "ci", "detach"], group: "CLI" },
  { href: "/docs/cli#output", title: "CLI output and global flags", description: "Choose JSON or JSONL, disable prompts and colors, and set timeouts for CI.", keywords: ["--output", "--no-input", "--yes", "--debug", "completion"], group: "CLI" },
  { href: "/docs/api#contract", title: "OpenAPI contract", description: "Download the v1alpha OpenAPI 3.1 document from the installation you call.", keywords: ["openapi.yaml", "/api/v1alpha", "client generation"], group: "API" },
  { href: "/docs/api#reliability", title: "Idempotency and ETag", description: "Use stable request keys and If-Match to make mutations retry-safe and concurrency-safe.", keywords: ["idempotency-key", "etag", "if-match", "202 accepted", "412"], group: "API" },
  { href: "/docs/api#operations", title: "Operation events and SSE", description: "Poll operation state or resume the server-sent event stream with an event cursor.", keywords: ["operations", "stream=sse", "after", "event sequence", "/api/v1alpha/operations/{id}", "/api/v1alpha/operations/{id}/events", "/api/v1alpha/operations/{id}/logs"], group: "API" },
  { href: "/docs/api#errors", title: "RFC 9457 problem details", description: "Branch on stable error code and preserve the request ID.", keywords: ["application/problem+json", "precondition_failed", "next_cursor", "opaque cursor"], group: "API" },
];

export const docsSearchEntries = [
  ...docsNavigation.flatMap((group) =>
    group.items.map((item) => ({ ...item, group: group.title })),
  ),
  ...docsSectionSearchEntries,
];
