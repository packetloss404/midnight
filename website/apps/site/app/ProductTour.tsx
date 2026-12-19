"use client";

import { useState, type KeyboardEvent } from "react";

const views = [
  {
    id: "workspace",
    label: "Workspace",
    eyebrow: "Environment resources",
    title: "production",
    description:
      "See services, storage, and observed runtime state in the same environment view.",
  },
  {
    id: "deployments",
    label: "Deployments",
    eyebrow: "Release history",
    title: "api / production",
    description:
      "Follow an immutable release from accepted source through build, health, and route evidence.",
  },
  {
    id: "observe",
    label: "Observe",
    eyebrow: "Logs & metrics",
    title: "api / live evidence",
    description:
      "Keep runtime output and resource trends scoped to the service you are operating.",
  },
] as const;

type ViewId = (typeof views)[number]["id"];

export function ProductCapture() {
  return (
    <figure className="product-capture">
      <video
        controls
        muted
        playsInline
        poster="/product-tour/01-resource-grid.png"
        preload="metadata"
      >
        <source
          src="/product-tour/midnight-console-tour.webm"
          type="video/webm"
        />
        Your browser does not support embedded video. The still image shows the
        same Midnight console journey.
      </video>
      <figcaption>
        Real Midnight console UI captured from commit <code>f0c132c</code> with
        deterministic <code>.test</code> data. It contains no customer data and
        is not presented as live-backend proof.
      </figcaption>
    </figure>
  );
}

export function ProductTour({ compact = false }: { compact?: boolean }) {
  const [activeView, setActiveView] = useState<ViewId>("workspace");
  const active = views.find((view) => view.id === activeView) ?? views[0];
  const moveTab = (event: KeyboardEvent<HTMLButtonElement>, id: ViewId) => {
    const current = views.findIndex((view) => view.id === id);
    let next = current;
    if (event.key === "ArrowRight") next = (current + 1) % views.length;
    if (event.key === "ArrowLeft") next = (current - 1 + views.length) % views.length;
    if (event.key === "Home") next = 0;
    if (event.key === "End") next = views.length - 1;
    if (next === current) return;
    event.preventDefault();
    setActiveView(views[next].id);
    event.currentTarget.parentElement
      ?.querySelectorAll<HTMLButtonElement>("[role='tab']")
      .item(next)
      .focus();
  };

  return (
    <div className={compact ? "product-tour product-tour-compact" : "product-tour"}>
      <div className="tour-frame-top">
        <div className="tour-window-dots" aria-hidden="true">
          <i />
          <i />
          <i />
        </div>
        <span>Midnight console</span>
        <span className="tour-representative">representative data</span>
      </div>
      <div className="tour-app">
        <aside className="tour-sidebar" aria-hidden="true">
          <span className="tour-brand" aria-hidden="true">M</span>
          <span className="tour-side-active">P</span>
          <span>D</span>
          <span>U</span>
        </aside>
        <div className="tour-main">
          <div className="tour-context">
            <span>acme / storefront</span>
            <strong>production</strong>
            <span className="tour-health"><i /> healthy</span>
          </div>
          <div className="tour-tabs" role="tablist" aria-label="Console tour views">
            {views.map((view) => (
              <button
                aria-controls={`tour-panel-${view.id}`}
                aria-selected={activeView === view.id}
                id={`tour-tab-${view.id}`}
                key={view.id}
                onClick={() => setActiveView(view.id)}
                onKeyDown={(event) => moveTab(event, view.id)}
                role="tab"
                tabIndex={activeView === view.id ? 0 : -1}
                type="button"
              >
                {view.label}
              </button>
            ))}
          </div>
          <div
            aria-labelledby={`tour-tab-${active.id}`}
            className="tour-panel"
            id={`tour-panel-${active.id}`}
            role="tabpanel"
          >
            <div className="tour-panel-heading">
              <div>
                <span>{active.eyebrow}</span>
                <h3>{active.title}</h3>
              </div>
              <p>{active.description}</p>
            </div>
            {active.id === "workspace" ? <WorkspaceView /> : null}
            {active.id === "deployments" ? <DeploymentsView /> : null}
            {active.id === "observe" ? <ObserveView /> : null}
          </div>
        </div>
      </div>
      <p className="tour-caption">
        Guided rendering of the current product interface. Names and values are
        representative; no production customer data is shown.
      </p>
    </div>
  );
}

function WorkspaceView() {
  return (
    <div className="tour-resource-grid">
      <article className="tour-resource-card">
        <div><i className="tour-resource-icon">A</i><span><strong>api</strong><small>Web service</small></span></div>
        <span className="tour-state"><i /> Healthy</span>
        <dl><div><dt>Release</dt><dd>9c4e2ab</dd></div><div><dt>CPU</dt><dd>12%</dd></div></dl>
        <div aria-hidden="true" className="tour-card-actions"><span>Logs</span><span>Deployments</span><span>Configure</span></div>
      </article>
      <article className="tour-resource-card">
        <div><i className="tour-resource-icon database">DB</i><span><strong>postgres</strong><small>Database template</small></span></div>
        <span className="tour-state"><i /> Healthy</span>
        <dl><div><dt>Storage</dt><dd>2.4 GB</dd></div><div><dt>CPU</dt><dd>4%</dd></div></dl>
        <div aria-hidden="true" className="tour-card-actions"><span>Metrics</span><span>Backups</span><span>Configure</span></div>
      </article>
      <div className="tour-change-banner">
        <span><strong>2 staged changes</strong><small>Review desired state before apply</small></span>
        <b>Review changes</b>
      </div>
    </div>
  );
}

function DeploymentsView() {
  return (
    <div className="tour-deployment-view">
      <ol className="tour-stepper" aria-label="Deployment phases">
        <li className="complete"><i />Source accepted</li>
        <li className="complete"><i />Image built</li>
        <li className="complete"><i />Replica healthy</li>
        <li className="complete"><i />Route published</li>
      </ol>
      <div className="tour-release-row">
        <span className="tour-state"><i /> Succeeded</span>
        <strong>9c4e2ab</strong>
        <span>main</span>
        <time>2m 14s</time>
      </div>
      <pre className="tour-console"><code><span>18:42:11</span> source archive accepted{"\n"}<span>18:42:15</span> image digest pinned{"\n"}<span>18:42:19</span> readiness probe passed{"\n"}<span>18:42:20</span> canonical route promoted</code></pre>
    </div>
  );
}

function ObserveView() {
  return (
    <div className="tour-observe-view">
      <div className="tour-chart-card">
        <span>CPU · last 30 minutes</span>
        <strong>12%</strong>
        <svg aria-label="Representative CPU trend" role="img" viewBox="0 0 320 86">
          <path className="tour-chart-area" d="M0 75 L20 68 L40 71 L60 53 L80 60 L100 48 L120 52 L140 33 L160 41 L180 38 L200 48 L220 29 L240 35 L260 20 L280 27 L300 17 L320 23 L320 86 L0 86 Z" />
          <path className="tour-chart-line" d="M0 75 L20 68 L40 71 L60 53 L80 60 L100 48 L120 52 L140 33 L160 41 L180 38 L200 48 L220 29 L240 35 L260 20 L280 27 L300 17 L320 23" />
        </svg>
      </div>
      <pre className="tour-console tour-live-logs"><code><span>18:44:02</span> GET /health 200 4ms{"\n"}<span>18:44:07</span> GET /api/products 200 31ms{"\n"}<span>18:44:12</span> checkout worker ready{"\n"}<span>18:44:17</span> GET /health 200 3ms</code></pre>
    </div>
  );
}
