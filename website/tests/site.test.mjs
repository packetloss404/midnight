import assert from "node:assert/strict";
import test, { after, before } from "node:test";
import { productionOrigin } from "./production-origin.mjs";
import { stat } from "node:fs/promises";

let production;
before(async () => { production = await productionOrigin("site"); });
after(async () => { await production?.close(); });

const fetchSite = (...args) => production.fetchPage(...args);

test("server-renders the Midnight marketing page", async () => {
  const response = await fetchSite();
  assert.equal(response.status, 200);
  assert.match(response.headers.get("content-type") ?? "", /^text\/html\b/i);

  const html = await response.text();
  assert.match(html, /<title>Midnight — Open-source PaaS for your own server<\/title>/i);
  assert.match(html, /Deploy to your own server/);
  assert.match(html, /Midnight Self-Hosted/);
  assert.match(html, /Managed Midnight/);
  assert.match(html, /midnight login/);
  assert.match(html, /midnight link/);
  assert.match(html, /midnight up/);
  assert.match(html, /Topology \+ staged changes/i);
  assert.match(html, /Review before apply/);
  assert.match(html, /Project administration/);
  assert.match(html, /API · CLI · in-app docs/i);
  assert.match(html, /href="\/docs"/);
  assert.match(html, /<footer class="site-footer">[\s\S]*href="\/docs">Docs<\/a>/i);
  assert.match(html, /Automatic preview environments/);
  assert.match(html, /installed private-GitHub evidence remains open/i);
  assert.doesNotMatch(html, /Foundations exist; the product workflow is not available yet/i);
  assert.match(html, /<video[^>]*poster="\/product-tour\/01-resource-grid\.png"/i);
  assert.match(html, /src="\/product-tour\/midnight-console-tour\.webm"/i);
  assert.match(html, /Real Midnight console UI captured from commit/i);
  assert.match(html, /not presented as live-backend proof/i);
  assert.match(html, /src="\/product-tour\/03-changes-apply-deploy\.png"/i);
  assert.match(html, /src="\/product-tour\/02-topology-map\.png"/i);
  assert.match(html, /src="\/product-tour\/07-logs\.png"/i);
  assert.match(html, /Guided rendering of the current product interface/);
  assert.match(html, /representative data/i);
  assert.match(html, /role="tablist" aria-label="Console tour views"/);
  assert.match(html, /aria-selected="true"[^>]*role="tab"/);
  assert.match(html, /Candid comparison/);
  assert.match(html, /Operator configured/);
  assert.match(html, /Proof, with boundaries/);
  assert.match(html, /Open evidence gap/);
  assert.match(html, /Deployment runbook/);
  assert.match(html, /deployment-readiness\.md#evidence-still-required/);
  assert.doesNotMatch(html, /deployment-readiness\.md#next-required-run/);
  assert.match(html, /role="region" tabindex="0"/);
  assert.match(html, /scroll the table horizontally/i);
  assert.match(html, /docs\/deployment-readiness\.md/);
  assert.match(html, /midnight\/blob\/main\/website\/deploy\/README\.md/);
  assert.match(html, /docs\/install\/operator-install-path\.md/);
  assert.match(html, /https:\/\/deployatmidnight\.com\//);
  assert.match(html, /application\/ld\+json/);
  assert.doesNotMatch(html, /codex-preview|react-loading-skeleton|Your site is taking shape/);
  assert.doesNotMatch(html, /midnight install --vm|midnight deploy \.\/my-app|HTTPS by default/);
  assert.doesNotMatch(html, /9\/10|production-ready today|automatic HTTPS/i);
});

for (const [asset, minimumBytes] of [
  ["01-resource-grid.png", 20_000],
  ["02-topology-map.png", 20_000],
  ["03-changes-apply-deploy.png", 20_000],
  ["07-logs.png", 20_000],
  ["midnight-console-tour.webm", 100_000],
]) {
  test(`ships non-empty console proof asset ${asset}`, async () => {
    const assetUrl = new URL(`../apps/site/public/product-tour/${asset}`, import.meta.url);
    const details = await stat(assetUrl);
    assert.ok(details.size >= minimumBytes, `${asset} is unexpectedly small`);
  });
}

test("sets baseline public-site security headers", async () => {
  const response = await fetchSite();
  assert.match(response.headers.get("content-security-policy") ?? "", /frame-ancestors 'none'/);
  assert.equal(response.headers.get("x-content-type-options"), "nosniff");
  assert.equal(response.headers.get("x-frame-options"), "DENY");
  assert.equal(response.headers.get("referrer-policy"), "strict-origin-when-cross-origin");
  assert.match(response.headers.get("strict-transport-security") ?? "", /max-age=31536000/);
});

test("redirects the www hostname to the canonical HTTPS apex", async () => {
  const response = await production.redirectFor("/workflow?source=www", "www.deployatmidnight.com");
  assert.equal(response.status, 308);
  assert.equal(
    response.location,
    "https://deployatmidnight.com/workflow?source=www",
  );
});


test("the product origin delegates docs routes to the docs origin", async () => {
  const response = await fetchSite("/docs");
  assert.equal(response.status, 404);
});

test("production serves the site assets and canonical sitemap", async () => {
  const { origin } = production;
  const response = await fetch(origin);
  assert.equal(response.status, 200);
  const html = await response.text();
  const asset = html.match(/(?:href|src)="(\/_next\/static\/[^"]+)"/)?.[1];
  assert.ok(asset, "Missing the compiled marketing asset");
  assert.equal((await fetch(origin + asset)).status, 200);
  assert.equal((await fetch(origin + "/product-tour/01-resource-grid.png")).status, 200);

  const sitemap = await fetch(origin + "/sitemap.xml");
  assert.equal(sitemap.status, 200);
  assert.match(await sitemap.text(), /https:\/\/deployatmidnight\.com\/docs\/api/);
  const robots = await fetch(origin + "/robots.txt");
  assert.equal(robots.status, 200);
  assert.match(await robots.text(), /Sitemap: https:\/\/deployatmidnight\.com\/sitemap\.xml/);
});
