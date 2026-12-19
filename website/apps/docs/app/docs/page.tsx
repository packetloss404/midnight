import { CodeBlock } from "./CodeBlock";
import { Callout, DocsHero, DocsSection } from "./DocsContent";
import { DocsShell } from "./DocsShell";
import { docsMetadata } from "./metadata";

export const metadata = docsMetadata(
  "/docs",
  "Documentation",
  "Learn how to install Midnight, deploy applications, and operate services on infrastructure you control.",
);

const guideCards = [
  {
    marker: "01",
    eyebrow: "Start here",
    title: "Install Midnight",
    copy: "Prepare one trusted Linux server, install the control plane, and verify the host before enabling services.",
    href: "/docs/installation",
  },
  {
    marker: "02",
    eyebrow: "First deploy",
    title: "Ship an application",
    copy: "Link a service, submit your source, and follow the operation through build, release, health, and routing.",
    href: "/docs/getting-started",
  },
  {
    marker: "03",
    eyebrow: "Mental model",
    title: "Explore core concepts",
    copy: "Learn how workspaces, projects, environments, services, deployments, and operations fit together.",
    href: "/docs/concepts",
  },
];

export default function DocsHome() {
  return (
    <DocsShell
      current="/docs"
      toc={[
        { href: "#overview", label: "Overview" },
        { href: "#choose-a-path", label: "Choose a path" },
        { href: "#quickstart", label: "CLI quickstart" },
        { href: "#surfaces", label: "Product surfaces" },
        { href: "#scope", label: "Current scope" },
      ]}
    >
      <DocsHero
        eyebrow="MIDNIGHT DOCUMENTATION"
        title="Build on your server with the lights on."
        description="Midnight is a self-hosted application platform for creating, deploying, and operating services on infrastructure you control. These guides take you from a clean host to a visible deployment you can inspect, change, and recover."
        badges={["Alpha preview", "Single trusted VM", "Apache-2.0"]}
      />

      <section className="docs-card-grid" id="choose-a-path" aria-label="Recommended guides">
        {guideCards.map((guide) => (
          <a className="docs-guide-card" href={guide.href} key={guide.marker}>
            <span className="docs-card-marker">{guide.marker}</span>
            <span className="docs-card-eyebrow">{guide.eyebrow}</span>
            <strong>{guide.title}</strong>
            <p>{guide.copy}</p>
            <span className="docs-card-arrow" aria-hidden="true">→</span>
          </a>
        ))}
      </section>

      <DocsSection id="quickstart" eyebrow="CLI QUICKSTART" title="One deploy, one trackable operation.">
        <p>
          Once an operator has installed Midnight and created your account,
          authenticate the CLI, link the current directory to a service, and
          submit the source tree. <code>midnight up</code> follows the operation
          unless you pass <code>--detach</code>.
        </p>
        <CodeBlock
          label="Terminal"
          code={`midnight login
midnight link
midnight up
midnight logs -f --build`}
        />
        <Callout title="Success is evidence, not a queue receipt" tone="proof">
          <p>
            A queued deployment is not a completed release. Follow its operation
            until the build, release, health, and route stages report their final state.
          </p>
        </Callout>
      </DocsSection>

      <DocsSection id="surfaces" eyebrow="ONE CONTROL PLANE" title="Use the surface that fits the moment.">
        <p>
          The web console is best for exploring state and history. The CLI keeps
          deploys close to a repository. The versioned HTTP API supports automation.
          All three work with the same projects, environments, services,
          deployments, and operations.
        </p>
        <div className="docs-link-grid">
          <a href="/docs/getting-started"><strong>Console workflow</strong><span>Create and inspect your first service →</span></a>
          <a href="/docs/cli"><strong>CLI reference</strong><span>Commands, output modes, and automation →</span></a>
          <a href="/docs/api"><strong>API reference</strong><span>Auth, concurrency, errors, and events →</span></a>
        </div>
      </DocsSection>

      <DocsSection id="scope" eyebrow="READ THIS FIRST" title="Know the current boundary.">
        <p>
          Midnight is an alpha preview built for one trusted Ubuntu 24.04 or Debian 12
          server. It is Railway-inspired, but it is not Railway API-compatible. Multi-host
          scheduling and managed high availability are not part of the supported path yet.
        </p>
        <Callout title="Release trust is not established yet" tone="alpha">
          <p>
            The repository can build a Debian package, but a trusted public package feed
            and published signing fingerprint are not available. Operators should build
            from the reviewed source commit and verify the resulting artifact themselves.
          </p>
        </Callout>
      </DocsSection>
    </DocsShell>
  );
}
