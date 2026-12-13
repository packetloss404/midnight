import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { AgentSetupDocs } from "./AgentSetupDocs";
import { CLIReferenceDocs } from "./CLIReferenceDocs";

describe("AgentSetupDocs", () => {
  it("separates the production credential path from development compatibility", () => {
    render(<AgentSetupDocs />);

    expect(screen.getByRole("heading", { name: "Set up a Midnight agent" })).toBeInTheDocument();
    expect(screen.getByText("Packaged single-host installation")).toBeInTheDocument();
    expect(screen.getByText("Local development compatibility")).toBeInTheDocument();
    expect(screen.getByText("/etc/midnight/agent.credential", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("/etc/midnight/agent-credentials.json", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("MIDNIGHT_AGENT_AUTH_DEVELOPMENT=1", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("MIDNIGHT_API_BEARER_TOKEN", { exact: false })).toBeInTheDocument();
    expect(screen.getAllByText("Developer only")).toHaveLength(1);
  });

  it("documents real boot checks and commands without overstating dry-run", () => {
    render(<AgentSetupDocs />);

    expect(screen.getByText("midnight-agent --dry-run", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("does not load the credential", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("systemctl enable --now", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("docs/release-verify.md")).toBeInTheDocument();
    expect(screen.getByText(".changes")).toBeInTheDocument();
    expect(screen.getByText(/passing release report/)).toBeInTheDocument();
    expect(screen.queryByText(/gpg --verify|tar -xzf|sudo apt-get install/)).not.toBeInTheDocument();
    expect(screen.getByText("untrusted placeholder", { exact: false })).toBeInTheDocument();
    expect(screen.getAllByText("cgroup v2", { exact: false }).length).toBeGreaterThan(0);
    expect(screen.getByText("heartbeats every five seconds", { exact: false })).toBeInTheDocument();
  });
});

describe("CLIReferenceDocs", () => {
  it("requires an exact signed manifest and a unique archive match before extraction", () => {
    const { container } = render(<CLIReferenceDocs />);
    expect(container).toHaveTextContent("No public release is available yet");
    expect(container).toHaveTextContent("go install ./cmd/midnight");
    expect(container).not.toHaveTextContent(/@latest|--ignore-missing|--certificate-identity-regexp/);
    const code = screen.getByText(/cosign verify-blob/).textContent!;
    expect(code).toContain("set -euo pipefail");
    expect(code).toContain("release.yml@refs/tags/$tag");
    expect(code).toContain('--certificate-identity "$identity"');
    expect(code).toContain("--certificate-oidc-issuer https://token.actions.githubusercontent.com");
    expect(code).toContain('awk -v file="$archive"');
    expect(code).toContain("$2 == file");
    expect(code).toContain("if (n != 1) exit 1");
    expect(code).toMatch(/cosign verify-blob[\s\S]+sha256sum --check --strict -[\s\S]+tar --no-same-owner -xzf "\$archive"/);
  });

  it("separates review from deployment and pins the endpoint and reviewed revision", () => {
    const { container } = render(<CLIReferenceDocs />);
    expect(container).toHaveTextContent("export MIDNIGHT_API_BASE=https://midnight.example.com");
    expect(container).toHaveTextContent('config sync --api-base "$MIDNIGHT_API_BASE"');
    expect(container).toHaveTextContent(".changeset.revision");
    expect(container).toHaveTextContent(".validation.valid");
    expect(container).not.toHaveTextContent("--revision 1");
    const review = screen.getByText(/midnight changeset validate/);
    expect(review).toHaveTextContent('--revision "$revision"');
    expect(review).not.toHaveTextContent("apply-and-deploy");
    const deploy = screen.getByText(/midnight changeset apply-and-deploy/);
    expect(deploy).toHaveTextContent('--revision "$revision"');
    expect(deploy).toHaveTextContent('midnight operation-group get --environment-id "$env_id" --group-id "$group_id"');
  });

  it("presents the durable human workflow and scoped automation path", () => {
    render(<CLIReferenceDocs />);

    expect(screen.getByRole("heading", { name: "Midnight CLI" })).toBeInTheDocument();
    expect(screen.getByText("midnight login --api-base", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("midnight link", { exact: false })).toBeInTheDocument();
    expect(screen.getAllByText("midnight up", { exact: false }).length).toBeGreaterThan(0);
    expect(screen.getByText("MIDNIGHT_TOKEN=midn_sa_...", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("MIDNIGHT_API_BASE=https://api.midnight.example", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("midnight logs -f --build", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("midnight admin authorize-cli", { exact: false })).toBeInTheDocument();
  });

  it("documents exact precedence and current global output formats", () => {
    render(<CLIReferenceDocs />);

    expect(screen.getByText("--token", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("MIDNIGHT_CONFIG_HOME", { exact: false })).toBeInTheDocument();
    expect(screen.getByText("table (default), json, jsonl, or name.")).toBeInTheDocument();
    expect(screen.getByText("version · completion")).toBeInTheDocument();
    expect(screen.getByText("Homebrew, Scoop, and npm publication remain operator-gated.", { exact: false })).toBeInTheDocument();
  });
});
