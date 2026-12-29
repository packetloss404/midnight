import { expect, test } from "@playwright/test";
import { execFile } from "node:child_process";
import { randomUUID } from "node:crypto";
import { mkdtemp, readFile, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { promisify } from "node:util";
import { browserRequest, login, type Human } from "./support";

const exec = promisify(execFile);

type RolloutContext = {
  administrator: () => Human & { token: string; projectId: string; serviceId: string; environmentId: string };
};

type Runtime = { image: string; hostId: string; cli: string };

type GroupItem = {
  service_id: string;
  deployment_action: string;
  intake_state: string;
  requires_deploy: boolean;
  deployment_id?: string;
  operation_id?: string;
  operation_state?: string;
  deployment_state?: string;
  failure_code?: string;
  failure_reason?: string;
};
type Group = { id: string; environment_id: string; state: string; items: GroupItem[] };

const TERMINAL_GROUP_STATES = ["succeeded", "failed", "partial"];

async function runtimeState(): Promise<Runtime | undefined> {
  const state = JSON.parse(await readFile(process.env.MIDNIGHT_PG_E2E_STATE_PATH!, "utf8")) as { runtime?: Runtime };
  return state.runtime;
}

// The browser, API, PostgreSQL, deploy worker, Docker engine and registry are
// real. MIDNIGHT_PG_E2E_RUNTIME=1 starts the worker and registry; without it
// this journey is skipped rather than faked.
export function registerRolloutTests(context: RolloutContext) {
  test("Apply & Deploy survives a reload, reports partial intake and per-service outcomes, and agrees with the CLI and the running container", async ({ page }) => {
    const runtime = await runtimeState();
    test.skip(!runtime, "Set MIDNIGHT_PG_E2E_RUNTIME=1 to start the disposable deploy worker and registry");
    test.setTimeout(300_000);
    const { image, hostId, cli } = runtime!;
    const admin = context.administrator();
    const token = await login(page, admin);

    // A fresh project keeps this rollout apart from the other journeys.
    const access = await browserRequest(page, token, `/api/v1alpha/projects/${admin.projectId}/access`);
    expect(access.status).toBe(200);
    const project = await browserRequest(page, token, "/api/v1alpha/projects", "POST", {
      workspace_id: access.body.workspace_id, slug: `rollout-${randomUUID().slice(0, 8)}`, display_name: "Rollout project",
    });
    expect(project.status).toBe(201);
    const projectId: string = project.body.id;
    const environments = await browserRequest(page, token, `/api/v1alpha/environments?project_id=${projectId}`);
    expect(environments.status).toBe(200);
    const environmentList = Array.isArray(environments.body) ? environments.body : environments.body.items;
    const environmentId: string = environmentList[0].id;
    const createService = async (slug: string, display: string) => {
      const created = await browserRequest(page, token, "/api/v1alpha/services", "POST", { project_id: projectId, slug, display_name: display });
      expect(created.status).toBe(201);
      return created.body.id as string;
    };
    const webId = await createService("web", "Rollout web");
    const idleId = await createService("idle", "Rollout idle");

    // The web service listens on 80 and runs the seeded image; the idle
    // service is never deployed, so a redeploy has nothing to start from.
    const configPath = `/api/v1alpha/services/${webId}/environments/${environmentId}/config`;
    const config = await browserRequest(page, token, configPath);
    expect(config.status).toBe(200);
    expect((await browserRequest(page, token, configPath, "PUT", { expected_version: config.body.version, target_port: 80, cpu_limit_millicores: 500, memory_limit_mib: 128 }, `"${config.body.version}"`)).status).toBe(200);
    const first = await browserRequest(page, token, `/api/v1alpha/services/${webId}/deployments`, "POST", { environment_id: environmentId, image });
    expect(first.status, first.text).toBe(202);
    const operationState = async (id: string) =>
      (await browserRequest(page, token, `/api/v1alpha/operations/${id}`)).body?.state as string | undefined;
    await expect.poll(() => operationState(first.body.id), { timeout: 150_000, intervals: [1_000] }).toBe("SUCCEEDED");

    // Stage one change per service through the same changeset API the
    // console uses, then apply it from the console.
    const changesetPath = `/api/v1alpha/environments/${environmentId}/changeset`;
    const current = await browserRequest(page, token, changesetPath);
    const revision = current.body?.changeset?.revision ?? 0;
    const staged = await browserRequest(page, token, changesetPath, "PUT", {
      expected_revision: revision,
      changes: [webId, idleId].map((serviceId) => ({
        kind: "variable", operation: "add", service_id: serviceId, name: "ROLLOUT_MARK", scope: "plain", value: "1",
      })),
    }, `"${revision}"`);
    expect(staged.status, staged.text).toBe(200);

    await page.goto(`/projects/${projectId}?env=${environmentId}`);
    const changes = page.getByRole("region", { name: "Changes", exact: true });
    const applyResponse = page.waitForResponse((response) =>
      new URL(response.url()).pathname === `${changesetPath}/apply-and-deploy` && response.request().method() === "POST");
    await changes.getByRole("button", { name: "Apply & deploy", exact: true }).click();
    const applied = await applyResponse;
    expect(applied.ok()).toBe(true);
    const groupId: string = (await applied.json()).operation_group_id;
    const activity = page.getByRole("region", { name: "Activity", exact: true });
    await expect(activity).toBeVisible();

    // A reload mid-rollout keeps the group: the console re-reads it.
    await page.reload();
    await expect(activity).toBeVisible();
    await activity.getByRole("button", { name: /Activity/ }).click();

    const groupPath = `/api/v1alpha/environments/${environmentId}/operation-groups/${groupId}`;
    let group: Group | undefined;
    await expect.poll(async () => {
      group = (await browserRequest(page, token, groupPath)).body as Group;
      return TERMINAL_GROUP_STATES.includes(group.state) &&
        group.items.every((item) => item.intake_state === "failed" || ["active", "failed"].includes(item.deployment_state ?? ""));
    }, { timeout: 150_000, intervals: [1_000] }).toBe(true);
    const web = group!.items.find((item) => item.service_id === webId)!;
    const idle = group!.items.find((item) => item.service_id === idleId)!;
    expect(group!.state).toBe("partial");
    expect(web).toMatchObject({ requires_deploy: true, deployment_state: "active" });
    expect(web.deployment_id).toBeTruthy();
    expect(idle.intake_state).toBe("failed");
    expect(idle.failure_reason || idle.failure_code).toBeTruthy();

    // The console shows the same per-service outcomes after the reload.
    await expect(activity).toContainText("partial");
    await expect(activity.getByRole("listitem").filter({ hasText: "Rollout web" })).toContainText("active");
    await expect(activity.getByRole("listitem").filter({ hasText: "Rollout idle" }))
      .toContainText((idle.failure_reason || idle.failure_code)!);

    // The CLI reports the same group. The session travels in the environment.
    const home = await mkdtemp(join(tmpdir(), "midnight-rollout-cli-"));
    try {
      const { stdout } = await exec(cli, [
        "operation-group", "get", "--environment-id", environmentId, "--group-id", groupId, "-o", "json",
      ], {
        cwd: home,
        env: { PATH: process.env.PATH, HOME: home, MIDNIGHT_CONFIG_HOME: home, MIDNIGHT_API_BASE: "http://127.0.0.1:4182", MIDNIGHT_TOKEN: token },
      });
      const fromCLI = JSON.parse(stdout) as Group;
      expect(fromCLI.state).toBe(group!.state);
      const summary = (items: GroupItem[]) => items
        .map((item) => [item.service_id, item.intake_state, item.deployment_id ?? "", item.deployment_state ?? ""].join(" "))
        .sort();
      expect(summary(fromCLI.items)).toEqual(summary(group!.items));
    } finally {
      await rm(home, { recursive: true, force: true });
    }

    // The container actually serving web is the group's deployment, running
    // the seeded image; the idle service has no container at all.
    const containers = async (serviceId: string) => {
      const { stdout } = await exec("docker", ["ps", "--format", "{{.ID}}",
        "--filter", `label=midnight.host_id=${hostId}`, "--filter", `label=midnight.service_id=${serviceId}`]);
      return stdout.split(/\s+/).filter(Boolean);
    };
    const running = await containers(webId);
    expect(running).toHaveLength(1);
    // One field per call: label values may contain spaces.
    const inspect = async (format: string) =>
      (await exec("docker", ["inspect", "--format", format, running[0]])).stdout.trim();
    const labels = JSON.parse(await inspect("{{json .Config.Labels}}")) as Record<string, string>;
    expect(await inspect("{{.State.Running}}")).toBe("true");
    expect(labels["midnight.deployment_id"]).toBe(web.deployment_id);
    // The adapter creates the container from the deployment's own pinned
    // reference, so Config.Image is the seeded repository@digest exactly.
    expect(await inspect("{{.Config.Image}}")).toBe(image);
    // Docker holds the saved limits, and swap cannot extend the memory one.
    expect(await inspect("{{.HostConfig.CpuQuota}}/{{.HostConfig.CpuPeriod}}")).toBe("50000/100000");
    expect(await inspect("{{.HostConfig.Memory}}/{{.HostConfig.MemorySwap}}")).toBe("134217728/134217728");
    expect(await containers(idleId)).toHaveLength(0);
  });
}
