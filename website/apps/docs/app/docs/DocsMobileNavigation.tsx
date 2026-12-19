"use client";

import { useRef } from "react";
import { docsNavigation } from "./navigation";

export function DocsMobileNavigation({ current }: { current: string }) {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);

  function openNavigation() {
    dialogRef.current?.showModal();
  }

  function closeNavigation() {
    dialogRef.current?.close();
  }

  return (
    <div className="docs-mobile-navigation">
      <button
        className="docs-mobile-navigation-trigger"
        type="button"
        onClick={openNavigation}
        ref={triggerRef}
        aria-label="Open documentation navigation"
      >
        <span aria-hidden="true">☰</span>
      </button>
      <dialog
        className="docs-mobile-navigation-dialog"
        ref={dialogRef}
        aria-label="Documentation navigation"
        onClose={() => triggerRef.current?.focus()}
      >
        <header>
          <strong>Documentation</strong>
          <button type="button" onClick={closeNavigation} aria-label="Close documentation navigation">
            Close
          </button>
        </header>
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
                  onClick={closeNavigation}
                >
                  <span>{item.title}</span>
                  {item.status ? <small>{item.status}</small> : null}
                </a>
              ))}
            </div>
          ))}
        </nav>
      </dialog>
    </div>
  );
}
