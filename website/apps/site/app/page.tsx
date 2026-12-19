/* eslint-disable @next/next/no-img-element -- The product captures are served as static media. */

import { ProductCapture, ProductTour } from "./ProductTour";

const repositoryUrl = "https://github.com/packetloss404/midnight";
const managedInterestUrl =
  "https://github.com/packetloss404/midnight/issues/new?title=Managed%20Midnight%20interest";

const capabilities = [
  {
    index: "01",
    label: "Create and deploy",
    title: "Start from source, an image, GitHub, or a template",
    copy: "Create services, attach storage, deploy digest-pinned images, package local source, connect an approved repository, or launch an official database template from one project workspace.",
  },
  {
    index: "02",
    label: "Topology workspace",
    title: "See each environment as a saved system map",
    copy: "Switch between grid and topology views, arrange real services and explicit attachments, and keep the layout versioned without confusing presentation with runtime health.",
  },
  {
    index: "03",
    label: "Review before apply",
    title: "Stage environment changes without pretending they deployed",
    copy: "Keep a durable, encrypted draft of variable changes, review redacted intent, validate it, and apply it atomically. Deployment and restart remain separate, explicit actions.",
  },
  {
    index: "04",
    label: "Operate with evidence",
    title: "Deployments, logs, metrics, routes, and recovery stay attached",
    copy: "Follow the Operations Tray, inspect canonical deployment history, stream build evidence, manage domains, restart safely, and roll back without losing the release trail.",
  },
  {
    index: "05",
    label: "Project administration",
    title: "People and automation use explicit authority",
    copy: "Manage workspace and project members, invitations, project-scoped automation tokens, GitHub links, variables, and webhook evidence without silently falling back to recovery access.",
  },
  {
    index: "06",
    label: "One documented control plane",
    title: "Dashboard, CLI, API, and usage evidence stay in step",
    copy: "Use the interface that fits the moment, backed by the same scoped resources. In-app guides cover agent setup, the API contract, and the CLI; usage stays labeled by source and completeness.",
  },
];

const facts = [
  ["License", "Apache-2.0"],
  ["Starting point", "One Linux VM"],
  ["Current release", "Alpha preview"],
  ["Self-hosted software", "$0"],
];

const capabilityComparison = [
  {
    capability: "Projects, environments, and services",
    midnight: "Available",
    tone: "available",
    detail: "Create and operate resources from the console, CLI, or API.",
    railway: "Hosted workspace",
  },
  {
    capability: "Source and immutable image deploys",
    midnight: "Available",
    tone: "available",
    detail: "Local source, digest-pinned images, release history, and rollback.",
    railway: "Hosted builders",
  },
  {
    capability: "Logs, metrics, health, and audit",
    midnight: "Available",
    tone: "available",
    detail: "Service-scoped evidence with explicit degraded and unavailable states.",
    railway: "Managed observability",
  },
  {
    capability: "GitHub source integration",
    midnight: "Operator configured",
    tone: "configured",
    detail: "Requires a Midnight GitHub App and repository grants.",
    railway: "Managed integration",
  },
  {
    capability: "Custom domains and public HTTPS",
    midnight: "Operator configured",
    tone: "configured",
    detail: "Requires reachable ingress, DNS, and certificate automation.",
    railway: "Managed edge",
  },
  {
    capability: "Off-host backup and recovery",
    midnight: "Operator configured",
    tone: "configured",
    detail: "Requires an S3-compatible destination and a tested restore path.",
    railway: "Managed service options",
  },
  {
    capability: "Automatic preview environments",
    midnight: "Operator configured",
    tone: "configured",
    detail: "The workflow is implemented; installed private-GitHub evidence remains open.",
    railway: "Available",
  },
  {
    capability: "Multi-region, autoscaling, and HA",
    midnight: "Planned",
    tone: "planned",
    detail: "Today Midnight deliberately targets one trusted Linux VM.",
    railway: "Hosted infrastructure",
  },
] as const;

const evidence = [
  {
    status: "Retained report",
    title: "Fresh install and source-to-HTTP deploy",
    copy: "The dated readiness record names the exact install and DocVault checks that passed, and names the public HTTPS and recovery checks they do not prove.",
    href: "https://github.com/packetloss404/midnight/blob/main/docs/deployment-readiness.md",
    cta: "Read the readiness record",
  },
  {
    status: "Deployment runbook",
    title: "Marketing site HTTPS and deployment path",
    copy: "The checked-in runbook documents the systemd service, Caddy ingress, canonical redirect, and the probes an operator must run after deployment.",
    href: "https://github.com/packetloss404/midnight/blob/main/website/deploy/README.md",
    cta: "Inspect the site runbook",
  },
  {
    status: "Verification contract",
    title: "Package install and doctor checks",
    copy: "The operator path defines the package artifacts, service checks, doctor report, first-admin claim, and handoff evidence required on a host.",
    href: "https://github.com/packetloss404/midnight/blob/main/docs/install/operator-install-path.md",
    cta: "Inspect the install gate",
  },
  {
    status: "Open evidence gap",
    title: "Public app HTTPS, off-host restore, and private GitHub",
    copy: "These workflows are implemented or operator-configurable, but their complete installed acceptance evidence is still open. Midnight does not present them here as universal proof.",
    href: "https://github.com/packetloss404/midnight/blob/main/docs/deployment-readiness.md#evidence-still-required",
    cta: "See the required next run",
  },
] as const;

export default function Home() {
  const softwareSchema = {
    "@context": "https://schema.org",
    "@type": "SoftwareApplication",
    name: "Midnight",
    applicationCategory: "DeveloperApplication",
    operatingSystem: "Linux",
    url: "https://deployatmidnight.com/",
    downloadUrl: repositoryUrl,
    license: "https://www.apache.org/licenses/LICENSE-2.0",
    description:
      "An open-source, self-hosted application platform for deploying and operating apps on infrastructure you control.",
    offers: {
      "@type": "Offer",
      price: "0",
      priceCurrency: "USD",
      category: "Self-hosted software",
    },
  };

  return (
    <div className="site-shell">
      <a className="skip-link" href="#main">
        Skip to content
      </a>

      <header className="site-header">
        <a className="wordmark" href="/" aria-label="Midnight home">
          <span className="brand-orbit" aria-hidden="true">
            <span />
          </span>
          <span>Midnight</span>
        </a>
        <nav className="desktop-nav" aria-label="Primary navigation">
          <a href="#platform">Platform</a>
          <a href="#tour">Tour</a>
          <a href="#comparison">Compare</a>
          <a href="#evidence">Evidence</a>
          <a href="/docs">Docs</a>
        </nav>
        <div className="header-actions">
          <a className="text-link header-source" href={repositoryUrl}>
            GitHub
          </a>
          <a className="button button-small" href={repositoryUrl}>
            Self-host
          </a>
        </div>
      </header>

      <main id="main">
        <section className="hero" aria-labelledby="hero-title">
          <div className="hero-copy">
            <p className="eyebrow">
              <span className="live-dot" aria-hidden="true" />
              Open-source PaaS · self-hosted first
            </p>
            <h1 id="hero-title">
              Deploy to your own server—
              <span>without building your own platform.</span>
            </h1>
            <p className="hero-lede">
              Midnight brings builds, releases, routes, logs, health, and
              rollback to a Linux VM you control. Shape environments in a
              topology workspace, review changes before applying them, and keep
              your compute and data on your terms across the dashboard, CLI,
              and API.
            </p>
            <div className="hero-actions">
              <a className="button" href={repositoryUrl}>
                Self-host Midnight <span aria-hidden="true">↗</span>
              </a>
              <a className="button button-quiet" href="#tour">
                See how it works <span aria-hidden="true">↓</span>
              </a>
            </div>
            <p className="managed-note">
              Prefer a managed option?{" "}
              <a href={managedInterestUrl}>Tell us what you would need</a> from
              Midnight Cloud.
            </p>
            <dl className="fact-row" aria-label="Midnight project facts">
              {facts.map(([term, description]) => (
                <div key={term}>
                  <dt>{term}</dt>
                  <dd>{description}</dd>
                </div>
              ))}
            </dl>
          </div>

          <div className="hero-product-tour">
            <ProductCapture />
          </div>
        </section>

        <section className="trust-strip" aria-label="Product principles">
          <span>YOUR INFRASTRUCTURE</span>
          <span>TOPOLOGY + STAGED CHANGES</span>
          <span>DURABLE RELEASE HISTORY</span>
          <span>API · CLI · IN-APP DOCS</span>
        </section>

        <section id="platform" className="section capability-section" aria-labelledby="platform-title">
          <div className="section-intro">
            <p className="section-kicker">The platform</p>
            <h2 id="platform-title">A project workspace for the whole deployment lifecycle.</h2>
            <p>
              Hosted platforms trade infrastructure control for convenience.
              Midnight brings resource creation, environment topology,
              configuration review, deployment evidence, and administration to
              your server—then keeps the important state understandable when
              something fails.
            </p>
          </div>
          <div className="capability-grid">
            {capabilities.map((capability) => (
              <article className="capability-card" key={capability.index}>
                <div className="capability-meta">
                  <span>{capability.index}</span>
                  <span>{capability.label}</span>
                </div>
                <h3>{capability.title}</h3>
                <p>{capability.copy}</p>
              </article>
            ))}
          </div>
        </section>

        <section id="tour" className="section tour-section" aria-labelledby="tour-title">
          <div className="section-intro tour-intro">
            <p className="section-kicker">Product tour</p>
            <h2 id="tour-title">Inspect the workflow before you install it.</h2>
            <p>
              Use the tabs for a guided walkthrough, then inspect full console
              captures from the same deterministic journey. The capture uses real
              Midnight routes and components with synthetic <code>.test</code> data.
            </p>
          </div>
          <ProductTour />
          <div className="capture-gallery" aria-label="Midnight console captures">
            <figure>
              <img
                alt="Midnight changes review showing staged configuration and the Apply and Deploy action"
                height="900"
                loading="lazy"
                src="/product-tour/03-changes-apply-deploy.png"
                width="1440"
              />
              <figcaption>Review staged intent before Apply &amp; Deploy.</figcaption>
            </figure>
            <figure>
              <img
                alt="Midnight topology map showing connected application and database services"
                height="900"
                loading="lazy"
                src="/product-tour/02-topology-map.png"
                width="1440"
              />
              <figcaption>See service topology without treating layout as health.</figcaption>
            </figure>
            <figure>
              <img
                alt="Midnight live logs view for a selected service"
                height="900"
                loading="lazy"
                src="/product-tour/07-logs.png"
                width="1440"
              />
              <figcaption>Keep runtime evidence scoped to the service.</figcaption>
            </figure>
          </div>
          <p className="capture-provenance">
            Captured September 21, 2026 from commit <code>f0c132c</code>. These
            assets prove the console workflow and rendering; installed-host
            claims remain in the evidence record below.
          </p>
        </section>

        <section id="comparison" className="section comparison-section" aria-labelledby="comparison-title">
          <div className="section-intro comparison-intro">
            <p className="section-kicker">Candid comparison</p>
            <h2 id="comparison-title">A Railway-like workflow with a different operating model.</h2>
            <p>
              Midnight brings the core application workflow to infrastructure
              you run. Hosted infrastructure remains Railway&apos;s advantage;
              control and inspectable evidence are Midnight&apos;s focus.
            </p>
          </div>
          <p className="comparison-scroll-hint" id="comparison-scroll-hint">
            On a narrow screen, scroll the table horizontally to compare every column.
          </p>
          <div
            aria-describedby="comparison-scroll-hint"
            aria-label="Midnight and Railway capability comparison"
            className="comparison-table-wrap"
            role="region"
            // Keyboard access is required because this region scrolls horizontally.
            // eslint-disable-next-line jsx-a11y/no-noninteractive-tabindex
            tabIndex={0}
          >
            <table className="comparison-table">
              <caption className="sr-only">Midnight capability status compared with Railway&apos;s hosted model</caption>
              <thead>
                <tr><th scope="col">Capability</th><th scope="col">Midnight today</th><th scope="col">What that means</th><th scope="col">Railway model</th></tr>
              </thead>
              <tbody>
                {capabilityComparison.map((row) => (
                  <tr key={row.capability}>
                    <th scope="row">{row.capability}</th>
                    <td><span className={`capability-status ${row.tone}`}>{row.midnight}</span></td>
                    <td>{row.detail}</td>
                    <td>{row.railway}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <p className="comparison-note">Status describes the current self-hosted alpha. Operator configured means the feature needs infrastructure or credentials that Midnight cannot truthfully assume.</p>
        </section>

        <section id="workflow" className="section workflow-section" aria-labelledby="workflow-title">
          <div className="workflow-copy">
            <p className="section-kicker">Developer workflow</p>
            <h2 id="workflow-title">Three commands. One visible deployment.</h2>
            <p>
              Link a directory to a service, ship it, and follow the same
              operation from the terminal or the dashboard. No parallel system
              of mystery scripts.
            </p>
            <ul className="check-list">
              <li>Local source packaging honors your ignore rules.</li>
              <li>Every trigger creates a trackable operation.</li>
              <li>Release and runtime state stay attached to the service.</li>
            </ul>
          </div>
          <figure className="terminal-card">
            <figcaption>
              <span className="terminal-dots" aria-hidden="true">
                <i />
                <i />
                <i />
              </span>
              midnight / your-app
            </figcaption>
            <pre>
              <code>
                <span className="prompt">$</span> midnight login{`\n`}
                <span className="output">session saved for operator@example.com</span>{`\n\n`}
                <span className="prompt">$</span> midnight link{`\n`}
                <span className="output">linked production / api</span>{`\n\n`}
                <span className="prompt">$</span> midnight up{`\n`}
                <span className="output">source accepted · operation queued</span>
              </code>
            </pre>
          </figure>
        </section>

        <section className="section host-section" aria-labelledby="host-title">
          <div className="host-diagram">
            <div className="host-titlebar">
              <span>midnight-01</span>
              <span className="status-pill">
                <span className="live-dot" aria-hidden="true" /> online
              </span>
            </div>
            <div className="host-grid">
              <span>control plane</span>
              <span>worker</span>
              <span>buildkit</span>
              <span>registry</span>
              <span>traefik</span>
              <span>your services</span>
            </div>
            <div className="resource-bar">
              <span>one trusted Linux VM</span>
              <i />
              <small>scale out when the product is ready for it</small>
            </div>
          </div>
          <div className="host-copy">
            <p className="section-kicker">Single VM first</p>
            <h2 id="host-title">Start with the server you already know.</h2>
            <p>
              Midnight is designed around one trusted Linux VM today. The
              control plane, build path, registry, ingress, and workloads stay
              explicit—without asking you to become a Kubernetes operator.
            </p>
            <p className="fine-print">
              Alpha software: evaluate it on infrastructure you can recover.
              Production hardening and multi-host runtime work are ongoing.
            </p>
          </div>
        </section>

        <section id="evidence" className="section evidence-section" aria-labelledby="evidence-title">
          <div className="section-intro evidence-intro">
            <p className="section-kicker">Proof, with boundaries</p>
            <h2 id="evidence-title">Follow the evidence behind the claims.</h2>
            <p>
              Product status should be inspectable. These links point to
              retained reports and the exact verification paths in the public
              repositories—including the work that still needs a complete run.
            </p>
          </div>
          <div className="evidence-grid">
            {evidence.map((item) => (
              <article className="evidence-card" key={item.title}>
                <span className="evidence-status">{item.status}</span>
                <h3>{item.title}</h3>
                <p>{item.copy}</p>
                <a href={item.href}>{item.cta} <span aria-hidden="true">↗</span></a>
              </article>
            ))}
          </div>
        </section>

        <section id="editions" className="section editions-section" aria-labelledby="editions-title">
          <div className="section-intro editions-intro">
            <p className="section-kicker">Choose your operating model</p>
            <h2 id="editions-title">Control when you want it. Convenience when you need it.</h2>
            <p>
              Self-hosting is available now. A managed service is something we
              are exploring with operators who want the workflow without
              running the control plane themselves.
            </p>
          </div>
          <div className="edition-grid">
            <article className="edition-card edition-primary">
              <div className="edition-label">AVAILABLE NOW · ALPHA</div>
              <h3>Midnight Self-Hosted</h3>
              <p>
                Apache-2.0 software for your VM. You control compute, data,
                networking, upgrades, and recovery.
              </p>
              <ul>
                <li>Open source and forkable</li>
                <li>No per-seat software fee</li>
                <li>Dashboard, CLI, API, and in-app guides</li>
              </ul>
              <a className="button" href={repositoryUrl}>
                Self-host Midnight <span aria-hidden="true">↗</span>
              </a>
            </article>
            <article className="edition-card">
              <div className="edition-label">EXPLORING</div>
              <h3>Managed Midnight</h3>
              <p>
                The same product workflow, operated for teams that would rather
                spend their time on applications than platform maintenance.
              </p>
              <ul>
                <li>No launch date or pricing claim yet</li>
                <li>Shaped with real operator feedback</li>
                <li>Self-hosted remains a first-class path</li>
              </ul>
              <a className="button button-quiet" href={managedInterestUrl}>
                Tell us what you need <span aria-hidden="true">↗</span>
              </a>
            </article>
          </div>
        </section>

        <section id="questions" className="section faq-section" aria-labelledby="faq-title">
          <div className="faq-heading">
            <p className="section-kicker">Questions</p>
            <h2 id="faq-title">Know what Midnight is—and what it is not.</h2>
          </div>
          <div className="faq-list">
            <details open>
              <summary>Is Midnight production-ready?</summary>
              <p>
                Not yet. Midnight is an alpha preview for evaluation on a
                trusted Linux VM. The project is actively hardening deployment,
                recovery, domains, and certificate evidence.
              </p>
            </details>
            <details>
              <summary>Does Midnight include hosting?</summary>
              <p>
                The available edition is self-hosted software: you bring the
                server and network. A managed edition is being explored, but it
                is not a product commitment today.
              </p>
            </details>
            <details>
              <summary>Does it configure HTTPS automatically?</summary>
              <p>
                Midnight models routes, domains, DNS ownership, and certificate
                readiness. Public HTTPS still depends on a reachable origin and
                correctly configured DNS and certificate automation.
              </p>
            </details>
            <details>
              <summary>Why one VM?</summary>
              <p>
                One clear host is easier to install, understand, back up, and
                recover. Midnight is building multi-host foundations without
                pretending that runtime is finished today.
              </p>
            </details>
            <details>
              <summary>Which Railway-like features are available today?</summary>
              <p>
                Projects, environments, services, saved topology layouts,
                staged variable changes, image and source deploys, approved
                GitHub sources, official templates, volumes, domains,
                deployment history, logs, metrics, members, invitations,
                automation tokens, usage evidence, and in-app API and CLI
                documentation are available in the current control plane.
                Automatic preview environments are implemented and require an
                operator-configured GitHub App; complete installed private-repo
                evidence remains open. Functions, buckets, project deletion,
                and enforced host volume quotas remain explicitly unavailable.
              </p>
            </details>
          </div>
        </section>

        <section className="final-cta" aria-labelledby="final-title">
          <p className="section-kicker">Deploy at Midnight</p>
          <h2 id="final-title">Your server. Your applications. One calmer control plane.</h2>
          <p>
            Start with the open-source alpha today—or help shape the managed
            path you would actually pay for.
          </p>
          <div className="hero-actions final-actions">
            <a className="button button-light" href={repositoryUrl}>
              Explore the source <span aria-hidden="true">↗</span>
            </a>
            <a className="button button-outline-light" href={managedInterestUrl}>
              Managed interest <span aria-hidden="true">↗</span>
            </a>
          </div>
        </section>
      </main>

      <footer className="site-footer">
        <a className="wordmark" href="/" aria-label="Midnight home">
          <span className="brand-orbit" aria-hidden="true">
            <span />
          </span>
          <span>Midnight</span>
        </a>
        <p>Open-source application infrastructure · Apache-2.0 · Alpha preview</p>
        <nav aria-label="Footer navigation">
          <a href="/docs">Docs</a>
          <a href={repositoryUrl}>GitHub</a>
          <a href={managedInterestUrl}>Managed interest</a>
          <a href="#main">Back to top</a>
        </nav>
      </footer>

      <script
        type="application/ld+json"
        dangerouslySetInnerHTML={{ __html: JSON.stringify(softwareSchema) }}
      />
    </div>
  );
}
