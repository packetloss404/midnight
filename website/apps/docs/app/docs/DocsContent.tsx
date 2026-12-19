import type { ReactNode } from "react";

export function DocsHero({
  eyebrow,
  title,
  description,
  badges = [],
}: {
  eyebrow: string;
  title: string;
  description: string;
  badges?: string[];
}) {
  return (
    <header className="docs-article-hero" id="overview">
      <p className="docs-eyebrow">{eyebrow}</p>
      <h1>{title}</h1>
      <p className="docs-lede">{description}</p>
      {badges.length ? (
        <div className="docs-badges" aria-label="Page details">
          {badges.map((badge) => <span key={badge}>{badge}</span>)}
        </div>
      ) : null}
    </header>
  );
}

export function DocsSection({
  id,
  eyebrow,
  title,
  children,
}: {
  id: string;
  eyebrow?: string;
  title: string;
  children: ReactNode;
}) {
  return (
    <section className="docs-section docs-prose" id={id}>
      <header className="docs-section-heading">
        {eyebrow ? <p>{eyebrow}</p> : null}
        <h2>{title}</h2>
      </header>
      {children}
    </section>
  );
}

export function Callout({
  title,
  tone = "note",
  children,
}: {
  title: string;
  tone?: "note" | "alpha" | "safety" | "proof" | "operator";
  children: ReactNode;
}) {
  const marks = {
    note: "i",
    alpha: "α",
    safety: "!",
    proof: "✓",
    operator: "◆",
  };
  return (
    <aside className={`docs-callout docs-callout-${tone}`}>
      <span aria-hidden="true">{marks[tone]}</span>
      <div>
        <strong>{title}</strong>
        {children}
      </div>
    </aside>
  );
}

export function DefinitionGrid({
  items,
}: {
  items: Array<{ term: string; detail: ReactNode; code?: boolean }>;
}) {
  return (
    <dl className="docs-definition-grid">
      {items.map((item) => (
        <div key={item.term}>
          <dt className={item.code ? "is-code" : undefined}>{item.term}</dt>
          <dd>{item.detail}</dd>
        </div>
      ))}
    </dl>
  );
}

export function Steps({
  items,
}: {
  items: Array<{ title: string; detail: ReactNode }>;
}) {
  return (
    <ol className="docs-steps">
      {items.map((item, index) => (
        <li key={item.title}>
          <span>{index + 1}</span>
          <div>
            <h3>{item.title}</h3>
            <div>{item.detail}</div>
          </div>
        </li>
      ))}
    </ol>
  );
}

export function Pager({
  previous,
  next,
}: {
  previous?: { href: string; title: string };
  next?: { href: string; title: string };
}) {
  return (
    <nav className="docs-pager" aria-label="Documentation pagination">
      {previous ? (
        <a href={previous.href}>
          <small>Previous</small>
          <strong>← {previous.title}</strong>
        </a>
      ) : <span />}
      {next ? (
        <a href={next.href}>
          <small>Next</small>
          <strong>{next.title} →</strong>
        </a>
      ) : null}
    </nav>
  );
}
