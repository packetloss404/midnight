# Midnight public website

The public product site and documentation are two applications in this workspace. They share a lockfile and visual components. Both run independently of the Midnight server, CLI, console and database.

| Application | Public routes | Build | Start | Test |
| --- | --- | --- | --- | --- |
| Product site | `/`, product media, `/robots.txt`, `/sitemap.xml` | `npm run build:site` | `npm run start:site -- --port 4316` | `npm run test:site` |
| Documentation | `/docs` and `/docs/*` | `npm run build:docs` | `npm run start:docs -- --port 4317` | `npm run test:docs` |

From a fresh checkout, run `npm ci` in `website/` using Node 22.19 or newer.
Each build produces its own `apps/<target>/dist`. Run `npm run dev:site` or
`npm run dev:docs` for hot reload. Open `/docs` to preview the docs app.
Run `npm run lint` and `npm test` to verify both applications.

The product site maintains the canonical sitemap. When adding a page, update
the [docs navigation](apps/docs/app/docs/navigation.ts). Review public API and
CLI examples against the [OpenAPI contract](../api/openapi/v1alpha/midnight.yaml),
[CLI source](../cmd/midnight) and [product docs](../docs/README.md).

See the [deployment guide](deploy/README.md) for independent releases and
rollback. The imported public application source came from the predecessor
`midnight-marketing` repository at commit `c2964eb56e37248ff8fd7950089e58ed19f4b08e`.
