# Try Midnight locally

Run the control plane on a trusted development machine, create the first
administrator and deploy a private Redis service. The dashboard is enough
for the first deployment. The CLI and source-build steps are optional.

## Prerequisites

Use Bash, Git, Make, curl, Node.js 22 (as in CI) and npm 10 or newer.
Use Docker Engine with the Compose plugin or Docker Desktop running Linux
containers. On Windows run these commands inside WSL. To build the CLI,
install Go 1.26.12, the version used by Compose. Have a TOTP authenticator
ready.

Reserve loopback ports 8080, 15432, 15000, 11234, 8081, 8443, 8082 and
20000-20099. The deploy worker controls the host Docker socket. Keep this
stack isolated from production and leave the development credentials and
listeners local. See [stack configuration](dev-local-stack.md) for overrides.

## 1. Build the dashboard

From the repository root run the following commands.

```sh
docker compose version
make web-build
make dev-doctor
```

The API serves `web-next/dist` through a bind mount. If the root page returns
503, check that `web-next/dist/index.html` exists and is readable by the
container. Run `make web-build` again after console edits.

## 2. Start the stack

```sh
make dev-up
docker compose -f docker-compose.local.yml ps -a
make dev-doctor ARGS=--live
curl -fsS http://127.0.0.1:8080/api/v1alpha/compat
```

The first build can take several minutes. The initialization and migration
containers should exit with code zero. Check `make dev-logs` and retry the
live checks if the Go services are still compiling. The doctor checks ports,
networks and the applied migration count. The compatibility request checks
that the API actually responds.

## 3. Log in

Open <http://127.0.0.1:8080/>. If the installation already has a user, sign
in with the existing account. State survives `make dev-down`.

### Create the first human user

On a fresh installation choose **one** of the following paths. Both consume
the same one-time administrator claim. The local operator recovery token
defaults to `dev-secret`. Substitute your configured `MIDNIGHT_API_BEARER_TOKEN`
if you changed it. Keep recovery access separate from ordinary workspace login.

**From the console**, expand **Emergency recovery**, enter the recovery token
and select **Verify and enter recovery mode**. On **Create your administrator
account**, enter your details, a workspace and a password of at least 12
characters. Save the TOTP secret in your authenticator and enter the current
six-digit code. The console signs you in.

**From the CLI**, use a private terminal for enrollment.

```sh
go build -o ./midnight ./cmd/midnight
MIDNIGHT_API_BASE=http://127.0.0.1:8080 MIDNIGHT_TOKEN=dev-secret \
  ./midnight admin create-user --email you@example.com --display-name "You" \
  --workspace-slug demo --workspace-name "Demo"
```

Enter and confirm your password when prompted. Save the enrollment URL or
Base32 secret immediately in your authenticator. Avoid logging or sharing
the output. Sign in to the console with that email, password and a TOTP code.

## 4. Create a project and deploy Redis from the dashboard

1. Choose **New project**, then **Empty project**. Select the workspace
   you just created, name the project `demo` and choose **Create project**.
   Select the `production` environment.
2. On the project canvas click **+ Add resource** and choose **Container
   image**.
3. Name the service `redis` and paste this image reference:

   ```text
   redis:7.2.5@sha256:3aaec283e6e593bde528077d60280ac1589887067a39273348860837c9346d7e
   ```

   The local deploy worker trusts specific MongoDB, MySQL, PostgreSQL
   and Redis digests plus the configured registry. The API can resolve
   admitted tags, but an arbitrary image may fail worker trust checks.
   Leave **Generate a public URL** unchecked.
4. Choose **Create and deploy**. Open **Deployments** to follow the timeline
   and logs. `docker ps` on your host shows the Redis
   container once the deploy worker has started it. The container port is read
   from the image's single `EXPOSE` when you have not configured one.

## 5. Optional CLI deployment

Use a fresh shell in the repository root. Explicit tokens take precedence
over stored sessions, so clear any development overrides in this shell.
Replace the email below with your administrator email.

Login prompts for a password and TOTP. The CLI uses the OS keyring. On a
headless machine choose an owner-only directory outside the repository for
`MIDNIGHT_CONFIG_HOME` **before** login if you explicitly want file-backed
credentials. See [CLI credential storage](../cmd/midnight/README.md).

```sh
go build -o ./midnight ./cmd/midnight
unset MIDNIGHT_TOKEN MIDNIGHT_API_TOKEN
export MIDNIGHT_API_BASE=http://127.0.0.1:8080
./midnight login --email you@example.com
./midnight project list
```

Use the project ID for `demo` from the list. Run each step in order, entering
the IDs printed by the previous commands. Create a separate service so the
dashboard deployment remains available.

```bash
read -r -p "Project ID: " project_id
./midnight environment list --project-id "$project_id"
read -r -p "Production environment ID: " env_id
./midnight service create --project-id "$project_id" --name redis-cli redis-cli
read -r -p "New service ID: " service_id
./midnight deploy image --service-id "$service_id" --environment-id "$env_id" \
  --image redis:7.2.5@sha256:3aaec283e6e593bde528077d60280ac1589887067a39273348860837c9346d7e
read -r -p "Operation ID: " operation_id
./midnight deploy status --operation-id "$operation_id"
./midnight deploy logs --operation-id "$operation_id"
```

Check status again until the operation finishes. Compare the result with
the deployment in the dashboard. A queued operation alone proves only intake.

## 6. Optional source deployment

Use the CLI session from step 5. The example uploads a local directory, so
it needs no GitHub App. BuildKit must be able to pull the Railpack frontend
from GHCR. Check [registry naming](dev-local-stack.md#known-limitations)
before deploying. The Docker daemon must also reach the registry used by
the build worker.

In the fresh project, reserve `web` for the example. The command below
reuses an existing service with that slug, so choose another unused name
if needed. It writes a directory link before uploading the sample.

```sh
(
  cd examples/build-proof/repo || exit 1
  ../../../midnight init --project-id "$project_id" --environment-id "$env_id" --service-name web &&
    ../../../midnight up
)
```

Inspect the operation as in step 5. Remove the example's local project link
with `(cd examples/build-proof/repo && ../../../midnight unlink)` when done.

## 7. Tear down

Stop and remove the demonstration workloads through Midnight while the
worker is running. If you signed in through the CLI, run `./midnight logout`
in the same shell before stopping the API.

```sh
make dev-down
```

Check `docker ps` for leftover app containers. Compose does not manage those
containers. Named volumes retain the database, keys, registry and build
cache. Only for a disposable stack, `docker compose -f docker-compose.local.yml
down -v` deletes those volumes, including the keys required to read saved data.

## What you can't do yet locally

- **Public HTTPS.** Traefik runs on `localhost:8081`/`8443` and routes are
  published to it, but there is no public DNS, no firewall/NAT, and no ACME
  issuance in the local stack. Generated hostnames end in `apps.localhost`.
- **GitHub source without a human session.** The recovery token cannot link a
  GitHub repository to a service. Create a human user (step 3), configure a
  GitHub App, and sign in as that user for push-to-deploy.
- **Images outside the trusted list.** Any image not in
  `MIDNIGHT_WORKER_TRUSTED_IMAGES` and not pushed to the local registry is
  refused. Override the variable before `make dev-up` if you need others.
- **Multi-host.** The local stack is the single-host profile only.

## Next steps for VM installation

The first public prerelease is pending. For a package you have built and verified, follow
[`docs/install/operator-install-path.md`](install/operator-install-path.md),
then the [live deploy check](runtime/live-deploy-proof.md). The current
end-to-end verdict is in [`docs/deployment-readiness.md`](deployment-readiness.md).
