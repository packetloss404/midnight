import { Children, type ReactNode } from "react";
import { DocsSearch } from "./DocsSearch";
import { DocsMobileNavigation } from "./DocsMobileNavigation";
import { docsNavigation } from "./navigation";

const repositoryUrl = "https://github.com/packetloss404/midnight";
const consoleUrl = "https://app.deployatmidnight.com";

export type TocItem = {
  href: string;
  label: string;
};

export function DocsShell({
  current,
  toc,
  children,
}: {
  current: string;
  toc: TocItem[];
  children: ReactNode;
}) {
  const content = Children.toArray(children);

  return (
    <div className="docs-site">
      <a className="skip-link" href="#docs-content">
        Skip to documentation
      </a>
      <header className="docs-header">
        <DocsMobileNavigation current={current} />
        <a className="wordmark" href="/" aria-label="Midnight home">
          <span className="brand-orbit" aria-hidden="true">
            <span />
          </span>
          <span>Midnight</span>
        </a>
        <span className="docs-divider" aria-hidden="true" />
        <a className="docs-label" href="/docs">
          Documentation
        </a>
        <DocsSearch />
        <nav className="docs-header-links" aria-label="Documentation utilities">
          <a href={repositoryUrl}>GitHub</a>
          <a className="docs-console-link" href={consoleUrl}>
            Open console <span aria-hidden="true">↗</span>
          </a>
        </nav>
      </header>

      <div className="docs-frame">
        <aside className="docs-sidebar" aria-label="Documentation navigation">
          <DocsNavigation current={current} />
          <div className="docs-version">
            <span>Documentation</span>
            <strong>Alpha</strong>
          </div>
        </aside>

        <main id="docs-content" className="docs-main">
          {content[0]}
          <details className="docs-inline-toc">
            <summary>On this page</summary>
            <nav aria-label="On this page">
              {toc.map((item) => (
                <a href={item.href} key={item.href}>{item.label}</a>
              ))}
            </nav>
          </details>
          {content.slice(1)}
          <footer className="docs-page-footer">
            <span>Midnight documentation · alpha preview</span>
            <a href={repositoryUrl}>Report documentation issues on GitHub ↗</a>
          </footer>
        </main>

        <aside className="docs-toc" aria-label="On this page">
          <p>On this page</p>
          {toc.map((item) => (
            <a href={item.href} key={item.href}>
              {item.label}
            </a>
          ))}
        </aside>
      </div>
    </div>
  );
}

function DocsNavigation({ current }: { current: string }) {
  return (
    <nav className="docs-navigation">
      {docsNavigation.map((group) => (
        <div className="docs-nav-group" key={group.title}>
          <p>{group.title}</p>
          {group.items.map((item) => (
            <a
              className={item.href === current ? "is-active" : undefined}
              aria-current={item.href === current ? "page" : undefined}
              href={item.href}
              key={item.href}
            >
              <span>{item.title}</span>
              {item.status ? <small>{item.status}</small> : null}
            </a>
          ))}
        </div>
      ))}
    </nav>
  );
}
