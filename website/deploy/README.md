# Deploy the public site and docs

Each target has its own release tree, process and rollback under
`/opt/midnight-public/<target>/`. The ingress keeps the canonical hostname and
routes `/docs`, `/docs/*` and `/docs-assets/*` to the documentation process.
The site process serves other apex paths, including the sitemap and the
product-tour media. The docs asset prefix lets each process serve its own
hashed JavaScript and CSS across independent releases.

## Prepare one release

Use a committed checkout, then copy the contents of `website/` into a fresh
directory at `/opt/midnight-public/<target>/releases/<git-sha>/`. Include both
source trees when packaging because the site sitemap reads the docs navigation.
Choose `site` or `docs` and run the following inside that release directory.

```sh
npm ci
npm run test:site  # for the site release
npm run test:docs  # for the docs release
```

The target's test command builds its production output. Use
`npm run start:site -- --port 4316` or
`npm run start:docs -- --port 4317` for a standalone smoke run.

## Run and route the release

1. Install [midnight-public@.service](systemd/midnight-public@.service). Create a
   `midnight-public` service account with read access to the release directories.
2. Create `/etc/midnight-public/site.env` and `/etc/midnight-public/docs.env`.
   Set `PORT=4316` for the site and `PORT=4317` for docs. Set `HOST=127.0.0.1` for
   same-host ingress or bind to a private interface reachable by your ingress.
3. Point the chosen target's `current` symlink at its prepared release. Enable and
   start `midnight-public@site.service` or `midnight-public@docs.service`.
4. Apply the routing shown in [midnight.caddy](caddy/midnight.caddy) through the
   ingress configuration's source of truth. Validate both origins before
   switching traffic to them.

## Verify and roll back

Check the changed service and both public entry points after each cutover.

```sh
curl -fsS https://deployatmidnight.com/ >/dev/null
curl -fsS https://deployatmidnight.com/docs >/dev/null
curl -fsS https://deployatmidnight.com/docs/api >/dev/null
curl -fsS https://deployatmidnight.com/sitemap.xml >/dev/null
curl -fsSI 'https://www.deployatmidnight.com/docs/api?source=www'
```

Open the product tour and docs search in a browser and confirm the page assets
load. The last command should preserve the path and query in a 308 redirect to
the apex. To roll back one target, restore its previous `current` symlink and
restart that instance.
