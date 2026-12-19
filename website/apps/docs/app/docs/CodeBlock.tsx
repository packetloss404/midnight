"use client";

import { useState } from "react";

export function CodeBlock({
  label,
  language = "bash",
  code,
}: {
  label: string;
  language?: string;
  code: string;
}) {
  const [copyState, setCopyState] = useState<"idle" | "copied" | "failed">("idle");

  async function copyCode() {
    try {
      await navigator.clipboard.writeText(code);
      setCopyState("copied");
    } catch {
      setCopyState("failed");
    }
    window.setTimeout(() => setCopyState("idle"), 1600);
  }

  return (
    <figure className="docs-code-block">
      <figcaption>
        <span>{label}</span>
        <span className="docs-code-actions">
          <span>{language}</span>
          <button type="button" onClick={copyCode}>
            {copyState === "copied" ? "Copied" : copyState === "failed" ? "Copy failed" : "Copy"}
          </button>
        </span>
      </figcaption>
      <pre>
        <code>{code}</code>
      </pre>
      <span className="sr-only" aria-live="polite">
        {copyState === "copied" ? `${label} copied to clipboard` : copyState === "failed" ? `${label} could not be copied` : ""}
      </span>
    </figure>
  );
}
