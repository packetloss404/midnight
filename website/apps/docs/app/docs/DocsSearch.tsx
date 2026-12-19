"use client";

import { useEffect, useMemo, useRef, useState } from "react";
import { docsSearchEntries } from "./navigation";

export function DocsSearch() {
  const dialogRef = useRef<HTMLDialogElement>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const inputRef = useRef<HTMLInputElement>(null);
  const [query, setQuery] = useState("");

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === "k") {
        event.preventDefault();
        openSearch();
      }
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, []);

  const results = useMemo(() => {
    const normalized = query.trim().toLowerCase();
    if (!normalized) return docsSearchEntries.slice(0, 7);

    const tokens = normalized.split(/\s+/).filter(Boolean);

    return docsSearchEntries
      .map((entry) => {
        const title = entry.title.toLowerCase();
        const description = entry.description.toLowerCase();
        const keywords = entry.keywords.join(" ").toLowerCase();
        const haystack = `${title} ${description} ${keywords}`;
        if (!tokens.every((token) => haystack.includes(token))) {
          return { entry, score: 0 };
        }
        const score = tokens.reduce(
          (total, token) =>
            total +
            (title.includes(token) ? 6 : 0) +
            (description.includes(token) ? 3 : 0) +
            (keywords.includes(token) ? 2 : 0),
          0,
        );
        return { entry, score };
      })
      .filter(({ score }) => score > 0)
      .sort((a, b) => b.score - a.score)
      .map(({ entry }) => entry);
  }, [query]);

  function openSearch() {
    if (!dialogRef.current?.open) {
      dialogRef.current?.showModal();
      window.setTimeout(() => inputRef.current?.focus(), 0);
    }
  }

  function closeSearch() {
    dialogRef.current?.close();
  }

  return (
    <>
      <button
        className="docs-search-trigger"
        type="button"
        onClick={openSearch}
        ref={triggerRef}
        aria-label="Search Midnight documentation"
      >
        <span aria-hidden="true">⌕</span>
        <span>Search documentation</span>
        <kbd>⌘ K</kbd>
      </button>
      <dialog
        className="docs-search-dialog"
        ref={dialogRef}
        aria-label="Search Midnight documentation"
        onClose={() => {
          setQuery("");
          triggerRef.current?.focus();
        }}
      >
        <div className="docs-search-panel">
          <label className="docs-search-input">
            <span aria-hidden="true">⌕</span>
            <span className="sr-only">Search guides and references</span>
            <input
              ref={inputRef}
              type="search"
              placeholder="Search topics, commands, endpoints, and errors"
              value={query}
              onChange={(event) => setQuery(event.target.value)}
            />
            <button type="button" onClick={closeSearch} aria-label="Close search">
              Esc
            </button>
          </label>
          <div className="docs-search-summary" aria-live="polite">
            {query ? `${results.length} result${results.length === 1 ? "" : "s"}` : "Recommended pages"}
          </div>
          <ul id="docs-search-results" className="docs-search-results">
            {results.map((entry) => (
              <li key={entry.href}>
                <a href={entry.href} onClick={closeSearch}>
                  <span>
                    <small>{entry.group}</small>
                    <strong>{entry.title}</strong>
                    <p>{entry.description}</p>
                  </span>
                  {entry.status ? <em>{entry.status}</em> : null}
                </a>
              </li>
            ))}
          </ul>
          {results.length === 0 ? (
            <p className="docs-search-empty">
              No matching page. Try “deploy”, “domain”, “rollback”, or “token”.
            </p>
          ) : null}
        </div>
      </dialog>
    </>
  );
}
