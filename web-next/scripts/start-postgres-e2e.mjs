import { spawn, execFile } from "node:child_process";
import { randomBytes, randomUUID } from "node:crypto";
import { mkdir, writeFile, chmod, rm } from "node:fs/promises";
import { dirname, relative, resolve, isAbsolute } from "node:path";
import { fileURLToPath } from "node:url";
import { promisify } from "node:util";
import { once } from "node:events";
import { createServer } from "node:net";
import { startBrowserProvider } from "./browser-provider-fixture.mjs";

const exec = promisify(execFile);
const root = resolve(dirname(fileURLToPath(import.meta.url)), "../..");
const runsRoot = resolve(root, ".midnight/browser-e2e");
const statePath = resolve(process.env.MIDNIGHT_PG_E2E_STATE_PATH || "");
const stateRelative = relative(runsRoot, statePath);
const runDirectory = dirname(statePath);
if (!stateRelative || stateRelative.startsWith("..") || isAbsolute(stateRelative) ||
    dirname(runDirectory) !== runsRoot || resolve(runDirectory, "state.json") !== statePath) {
  throw new Error("Browser state must be inside .midnight/browser-e2e");
}
if (process.platform === "win32") {
  throw new Error("Postgres browser acceptance needs Linux/macOS production KEK file modes; run this lane in Linux CI or a Linux shell.");
}

let ownedContainer;
let ownsRunDirectory = false;
let server;
let worker;
let provider;
let stopping = false;
// MIDNIGHT_PG_E2E_RUNTIME=1 adds a disposable registry, one seeded image and
// a real deploy worker, so browser journeys can drive deployments end to end.
const runtimeEnabled = process.env.MIDNIGHT_PG_E2E_RUNTIME === "1";
const runtimeHostId = `browser-e2e-${randomUUID()}`;
let registryContainer;
// Workload networks carry project/environment labels but no run id, so the
// run records which provisioner networks existed before its worker started
// and removes only those created since. Docker refuses to remove a network
// that is still in use, which protects any other stack on a shared engine.
const provisionerNetworks = "label=midnight.managed_by=midnight-network-provisioner";
let preexistingNetworks;
async function listProvisionerNetworks() {
  const { stdout } = await exec("docker", ["network", "ls", "-q", "--no-trunc", "--filter", provisionerNetworks], { timeout: 8_000 });
  return stdout.split(/\s+/).filter(Boolean);
}
async function stopProcess(child) {
  if (!child?.pid || child.exitCode !== null || child.signalCode !== null) return;
  const exited = once(child, "exit").catch(() => {});
  child.kill("SIGTERM");
  let timeout;
  await Promise.race([exited, new Promise((done) => { timeout = setTimeout(done, 5_000); })]);
  clearTimeout(timeout);
  if (child.exitCode === null && child.signalCode === null) {
    child.kill("SIGKILL");
    await exited;
  }
}
// Remove only what this run created: workloads carry this run's host id.
async function removeRuntimeResources() {
  const filter = `label=midnight.host_id=${runtimeHostId}`;
  const ids = await exec("docker", ["ps", "-aq", "--filter", filter], { timeout: 8_000 })
    .then(({ stdout }) => stdout.split(/\s+/).filter(Boolean), () => []);
  if (ids.length) await exec("docker", ["rm", "-f", ...ids], { timeout: 30_000 }).catch(() => {});
  if (preexistingNetworks) {
    const created = (await listProvisionerNetworks().catch(() => [])).filter((id) => !preexistingNetworks.has(id));
    for (const id of created) {
      await exec("docker", ["network", "rm", id], { timeout: 15_000 }).catch(() => {});
    }
  }
  if (registryContainer) await exec("docker", ["rm", "-f", registryContainer], { timeout: 8_000 }).catch(() => {});
}
async function stop(code = 0) {
  if (stopping) return;
  stopping = true;
  await stopProcess(worker);
  await stopProcess(server);
  if (runtimeEnabled) await removeRuntimeResources();
  if (ownedContainer) {
    await exec("docker", ["rm", "-f", ownedContainer], { timeout: 8_000 }).catch(() => {});
  }
  provider?.close();
  if (ownsRunDirectory) await rm(runDirectory, { recursive: true, force: true });
  process.exit(code);
}
process.on("SIGTERM", () => void stop());
process.on("SIGINT", () => void stop());

async function build(pkg, output, environment) {
  const child = spawn("go", ["build", "-p", "2", "-o", output, pkg], { cwd: root, env: environment, stdio: "inherit" });
  await new Promise((done, reject) => {
    child.once("error", reject);
    child.once("exit", (code) => code === 0 ? done() : reject(new Error(`Browser build of ${pkg} failed with exit code ${code}`)));
  });
}

async function waitForServer(url) {
  for (let attempt = 0; attempt < 240; attempt++) {
    if (stopping) throw new Error("Stopped while waiting for the API");
    const ready = await fetch(url).then((response) => response.ok, () => false);
    if (ready) return;
    await new Promise((done) => setTimeout(done, 500));
  }
  throw new Error("Browser API did not become ready for the deploy worker");
}

// A disposable registry seeded with one small long-running HTTP image,
// referenced by digest the way the deploy worker requires. The registry joins
// the engine's host network so the daemon can push to and pull from
// 127.0.0.1 on Linux and on Docker Desktop alike (Desktop's daemon runs in a
// VM and cannot reach ports published on the Mac's loopback).
async function freePort() {
  const listener = createServer();
  await new Promise((done) => listener.listen(0, "127.0.0.1", done));
  const { port } = listener.address();
  await new Promise((done) => listener.close(done));
  return port;
}

async function startRuntime() {
  registryContainer = `midnight-browser-registry-${randomUUID()}`;
  const registry = `127.0.0.1:${await freePort()}`;
  await exec("docker", ["run", "--rm", "--detach", "--name", registryContainer,
    "--label", "midnight.browser-e2e=true", "--network", "host",
    "--env", `REGISTRY_HTTP_ADDR=${registry}`, "registry:3.0.0"], { timeout: 120_000 });
  const source = "traefik/whoami:v1.10.3";
  const repository = `${registry}/browser-e2e/whoami`;
  await exec("docker", ["pull", source], { timeout: 180_000 });
  await exec("docker", ["tag", source, `${repository}:seed`]);
  // The digest must be the manifest the registry received. With the
  // containerd image store, a multi-platform source pushes one platform and
  // reports "sha256:<index> -> sha256:<pushed>"; the classic store reports
  // "digest: sha256:<pushed>". The local index digest is not in the registry.
  let output;
  for (let attempt = 0; attempt < 30 && output === undefined; attempt++) {
    output = await exec("docker", ["push", `${repository}:seed`], { timeout: 180_000 })
      .then(({ stdout, stderr }) => `${stdout}\n${stderr}`, () => undefined);
    if (output === undefined) await new Promise((done) => setTimeout(done, 1_000));
  }
  if (output === undefined) throw new Error("Could not push the seed image to the disposable registry");
  const digest = [...output.matchAll(/(?:digest: |-> )(sha256:[0-9a-f]{64})/g)].at(-1)?.[1];
  if (!digest) throw new Error("Registry push did not report the pushed digest");
  await exec("docker", ["rmi", `${repository}:seed`]).catch(() => {});
  return { registry, image: `${repository}@${digest}` };
}

try {
  await mkdir(runsRoot, { recursive: true, mode: 0o700 });
  await mkdir(runDirectory, { mode: 0o700 });
  ownsRunDirectory = true;
  let dsn = process.env.MIDNIGHT_PG_E2E_DSN?.trim();
  if (dsn) {
    const parsed = new URL(dsn);
    if (!["postgres:", "postgresql:"].includes(parsed.protocol) ||
        !["127.0.0.1", "localhost", "[::1]"].includes(parsed.hostname) ||
        parsed.pathname !== "/midnight_browser_e2e") {
      throw new Error("MIDNIGHT_PG_E2E_DSN must target a disposable loopback database named midnight_browser_e2e");
    }
    for (const [name, value] of parsed.searchParams) {
      if (parsed.searchParams.getAll(name).length !== 1 ||
          !["sslmode", "connect_timeout"].includes(name) ||
          (name === "sslmode" && value !== "disable") ||
          (name === "connect_timeout" && !/^(?:[1-9]|[1-5][0-9]|60)$/.test(value))) {
        throw new Error("Browser DSN query permits only sslmode=disable and connect_timeout=1..60; connection overrides are forbidden");
      }
    }
  } else {
    ownedContainer = `midnight-browser-${randomUUID()}`;
    const password = randomBytes(24).toString("hex");
    await exec("docker", ["run", "--rm", "--detach", "--name", ownedContainer,
      "--label", "midnight.browser-e2e=true", "--publish", "127.0.0.1::5432",
      "--env", "POSTGRES_DB=midnight_browser_e2e", "--env", "POSTGRES_USER=midnight_e2e",
      "--env", `POSTGRES_PASSWORD=${password}`, "postgres:16-alpine"], { timeout: 120_000 });
    const { stdout } = await exec("docker", ["port", ownedContainer, "5432/tcp"]);
    const port = stdout.trim().split(":").at(-1);
    dsn = `postgres://midnight_e2e:${password}@127.0.0.1:${port}/midnight_browser_e2e?sslmode=disable`;
    let ready = false;
    for (let attempt = 0; attempt < 60; attempt++) {
      ready = await exec("docker", ["exec", ownedContainer, "pg_isready", "-h", "127.0.0.1", "-U", "midnight_e2e", "-d", "midnight_browser_e2e"])
        .then(() => true, () => false);
      if (ready) break;
      await new Promise((done) => setTimeout(done, 500));
    }
    if (!ready) throw new Error("Disposable Postgres did not become ready");
  }
  const environment = { ...process.env };
  for (const name of Object.keys(environment)) {
    if (/^(MIDNIGHT_|PG|ANTHROPIC_|OPENAI_|MINIMAX_)/.test(name)) delete environment[name];
  }
  for (const [variable, filename, raw] of [
    ["MIDNIGHT_CURSOR_KEY_PATH", "cursor.key", false],
    ["MIDNIGHT_AUTOMATION_TOKEN_KEY_PATH", "automation.key", false],
    ["MIDNIGHT_INVITATION_KEY_PATH", "invitation.key", false],
    ["MIDNIGHT_VARIABLE_INTENT_KEY_PATH", "variable-intent.key", false],
    ["MIDNIGHT_KEK_PATH", "kek", true],
  ]) {
    const path = resolve(runDirectory, filename);
    const material = randomBytes(32);
    await writeFile(path, raw ? material : material.toString("hex"), { mode: 0o400 });
    await chmod(path, 0o400);
    environment[variable] = path;
  }
  const operatorToken = randomBytes(32).toString("base64url");
  provider = await startBrowserProvider();
  let runtime;
  if (runtimeEnabled) runtime = await startRuntime();
  // The fixture helper consumes only this already-validated disposable DSN.
  await writeFile(statePath, JSON.stringify({
    operatorToken, fixtureDsn: dsn,
    ...(runtime ? { runtime: { image: runtime.image, hostId: runtimeHostId, cli: resolve(runDirectory, "midnight") } } : {}),
  }), { mode: 0o600 });
  Object.assign(environment, {
    MIDNIGHT_DB_DSN: dsn,
    MIDNIGHT_API_BEARER_TOKEN: operatorToken,
    MIDNIGHT_AGENT_AUTH_DEVELOPMENT: "1",
    MIDNIGHT_AGENT_HMAC_SECRET: randomBytes(32).toString("hex"),
    MIDNIGHT_APPS_DOMAIN: "apps.browser.test",
    MIDNIGHT_AGENT_PROVIDER: "anthropic",
    ANTHROPIC_API_KEY: "browser-fixture-key",
    ANTHROPIC_BASE_URL: provider.url,
  });
  const executable = resolve(runDirectory, "midnight-server");
  await build("./cmd/midnight-server", executable, environment);
  const workerExecutable = resolve(runDirectory, "midnight-worker");
  if (runtime) {
    await build("./cmd/midnight-worker", workerExecutable, environment);
    // Journeys compare console state with the real CLI.
    await build("./cmd/midnight", resolve(runDirectory, "midnight"), environment);
  }
  server = spawn(executable, ["serve", "--storage=postgres", "--listen", "127.0.0.1:4182"], {
    cwd: root, env: environment, stdio: "inherit",
  });
  server.on("error", (error) => { console.error(error); void stop(1); });
  server.on("exit", (code) => { if (!stopping) void stop(code || 1); });
  if (runtime) {
    // The worker shares the server's database and KEK. It starts once the
    // server has applied migrations and answers.
    await waitForServer("http://127.0.0.1:4182/api/v1alpha/compat");
    const workerEnvironment = { ...environment };
    for (const name of ["MIDNIGHT_API_BEARER_TOKEN", "MIDNIGHT_AGENT_HMAC_SECRET", "ANTHROPIC_API_KEY", "ANTHROPIC_BASE_URL"]) {
      delete workerEnvironment[name];
    }
    Object.assign(workerEnvironment, {
      MIDNIGHT_WORKER_ID: runtimeHostId,
      MIDNIGHT_WORKER_HOST_ID: runtimeHostId,
      MIDNIGHT_WORKER_RUNTIME_BACKEND: "docker",
      // Developer engines (Docker Desktop, CI runners) do not carry the
      // production daemon.json baseline; report it instead of refusing.
      MIDNIGHT_WORKER_DOCKER_BASELINE: "warn",
      MIDNIGHT_WORKER_TRUST_LOCAL_REGISTRY: "true",
      MIDNIGHT_WORKER_POLL_INTERVAL: "500ms",
      MIDNIGHT_AUDIT_CHECKPOINT_ENABLED: "false",
      // Only the worker trusts the disposable registry. The API keeps its
      // digest-required admission without reading the registry, which a
      // Docker Desktop host cannot reach (see startRuntime).
      MIDNIGHT_REGISTRY_ENDPOINT: runtime.registry,
    });
    preexistingNetworks = new Set(await listProvisionerNetworks());
    worker = spawn(workerExecutable, ["serve"], { cwd: root, env: workerEnvironment, stdio: "inherit" });
    worker.on("error", (error) => { console.error(error); void stop(1); });
    worker.on("exit", (code) => { if (!stopping) void stop(code || 1); });
  }
} catch (error) {
  console.error(error instanceof Error ? error.message : error);
  await stop(1);
}
