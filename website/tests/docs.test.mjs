import assert from "node:assert/strict";
import test, { after, before } from "node:test";
import { productionOrigin } from "./production-origin.mjs";

let production;
before(async () => { production = await productionOrigin("docs"); });
after(async () => { await production?.close(); });

const fetchDocs = (...args) => production.fetchPage(...args);

test("server-renders the public documentation home", async () => {
  const response = await fetchDocs("/docs");
  assert.equal(response.status, 200);
  assert.match(response.headers.get("content-type") ?? "", /^text\/html\b/i);

  const html = await response.text();
  assert.match(html, /<title>Documentation \| Midnight Docs<\/title>/i);
  assert.match(html, /Build on your server with the lights on/i);
  assert.match(html, /Search documentation/i);
  assert.match(html, /Deploy your first service/i);
  assert.match(html, /href="\/docs\/api"/);
  assert.ok(html.includes('<link rel="canonical" href="https://deployatmidnight.com/docs"/>'));
  assert.match(html, /<meta property="og:image" content="https:\/\/deployatmidnight\.com\/og\.png"/);
  assert.doesNotMatch(html, /Project-Access-Token|midnight support-bundle|brew install midnight/i);
});

const documentationRoutes = [
  ["/docs/concepts", "Core concepts | Midnight Docs", "Desired state is not runtime proof"],
  ["/docs/installation", "Install Midnight | Midnight Docs", "Start only after doctor passes"],
  ["/docs/getting-started", "Deploy your first service | Midnight Docs", "MFA appears only when required"],
  ["/docs/deployments", "Deployments | Midnight Docs", "Pin production inputs by digest"],
  ["/docs/configuration", "Configuration and variables | Midnight Docs", "Choose the scope and keep the value out of argv"],
  ["/docs/domains", "Domains and networking | Midnight Docs", "Read every layer of route state"],
  ["/docs/operations", "Operations and recovery | Midnight Docs", "Diagnose from evidence"],
  ["/docs/troubleshooting", "Troubleshooting | Midnight Docs", "The MFA field is conditional"],
  ["/docs/agent-setup", "Agent setup | Midnight Docs", "Docker control is host control"],
  ["/docs/cli", "CLI reference | Midnight Docs", "Command families in the current binary"],
  ["/docs/api", "API reference | Midnight Docs", "Generate from the installation"],
];

for (const [path, title, marker] of documentationRoutes) {
  test(`server-renders ${path}`, async () => {
    const response = await fetchDocs(path);
    assert.equal(response.status, 200);
    const html = await response.text();
    assert.ok(html.includes(`<title>${title}</title>`));
    assert.match(html, new RegExp(marker, "i"));
    assert.ok(html.includes(`<link rel="canonical" href="https://deployatmidnight.com${path}"/>`));
    assert.match(html, /<meta property="og:image" content="https:\/\/deployatmidnight\.com\/og\.png"/);
    assert.doesNotMatch(html, /Project-Access-Token|midnight support-bundle|midnight feature enable/i);
  });
}

test("sets baseline public-site security headers", async () => {
  const response = await fetchDocs("/docs");
  assert.match(response.headers.get("content-security-policy") ?? "", /frame-ancestors 'none'/);
  assert.equal(response.headers.get("x-content-type-options"), "nosniff");
  assert.equal(response.headers.get("x-frame-options"), "DENY");
  assert.equal(response.headers.get("referrer-policy"), "strict-origin-when-cross-origin");
  assert.match(response.headers.get("strict-transport-security") ?? "", /max-age=31536000/);
});

test("preserves a documentation path while canonicalizing the hostname", async () => {
  const response = await production.redirectFor("/docs/api?source=www", "www.deployatmidnight.com");
  assert.equal(response.status, 308);
  assert.equal(
    response.location,
    "https://deployatmidnight.com/docs/api?source=www",
  );
});

test("the docs origin uses distinct assets and delegates the homepage", async () => {
  const docs = await fetchDocs("/docs");
  const html = await docs.text();
  assert.match(html, /\/docs-assets\/_next\/static\//);
  assert.equal((await fetchDocs("/")).status, 404);
});

test("production serves the docs assets through their dedicated prefix", async () => {
  const { origin } = production;
  const response = await fetch(origin + "/docs/api");
  assert.equal(response.status, 200);
  const html = await response.text();
  const asset = html.match(/(?:href|src)="(\/docs-assets\/_next\/static\/[^"]+)"/)?.[1];
  assert.ok(asset, "Missing the compiled documentation asset");
  assert.equal((await fetch(origin + asset)).status, 200);
  assert.equal((await fetch(origin)).status, 404);
});
