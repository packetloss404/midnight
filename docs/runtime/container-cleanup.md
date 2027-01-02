# Container cleanup

Status: implemented in the worker, Docker runtime only (2026-12-29)

Every deployment runs in a new container. The worker stops the old one after
the traffic switch, and a service has to be stopped before it can be deleted.
Every cron run gets a container of its own, and so does every retry. Those
stopped containers used to stay on the Docker host forever. The worker now
removes them once nothing in Midnight can use them again.

## What is removed

The worker looks at every container labelled
`midnight.managed_by=midnight-agent` at startup and once a minute. It removes a
container when all of these are true:

- Its deployment is in this installation's database.
- It is not running. Removal is never forced, so Docker itself refuses a
  container that started in the meantime.
- Its deployment is `superseded`, `failed` or `canceled`, or it belongs to a
  cron run, or its service, environment or project is deleted.
- It stopped at least 7 days ago. See [Retention](#retention).
- The log collector has read its logs to the end since it stopped. This does
  not apply after a deletion, because logs of a deleted service are no longer
  stored. A line longer than 64 KiB is stored up to that length. Once a
  container has been stopped for an hour, the collector reads it again only
  every 45 minutes.
- No stop, restart or remove action is queued or running for the deployment.
- For a pre-deploy command, the result is recorded. For a cron run, the run is
  recorded as succeeded or failed. While a retry is still to come, the
  containers of the earlier attempts stay too.

When the container of a replaced deployment still holds a volume, the volume is
released first. If that fails, the container stays and the next pass tries
again. A deploy that applies a volume restore used to leave such a hold behind.

The deployment, its events, its cron run history and its stored logs stay. So do
Docker volumes, images and networks.

## What stays

- **The active deployment's container, even when it is stopped.** Restart
  starts that same container again.
- **Running containers.** The cleanup never stops anything. When a container
  still runs two hours after its deployment or cron run ended, the worker logs
  it once.
- **Containers this installation does not know**, for example those of another
  Midnight installation on the same host.

Rollback and redeploy do not need the old container. They create a new one from
the image digest saved with the deployment.

## Retention

`MIDNIGHT_WORKER_CONTAINER_RETENTION` or `--container-retention` sets how long
a stopped container stays, cron runs included. The default is `168h` (7 days).
A service that runs every 5 minutes, the shortest interval, therefore keeps
about 2,000 containers.

The value is a duration in hours, minutes or seconds. The worker refuses to
start on anything else, such as `30d`, and on zero or a negative value.

The wait exists for people. Files that an application wrote inside its
container, and not to a volume, exist only there. Copy them out before the
container is removed:

```bash
docker cp <container>:/path/in/container ./copy
```

The first pass after an upgrade to a version with this cleanup removes
everything that already qualifies. To keep older containers longer, set the
retention before you start the new worker.

## Why this is not the remove action

The `remove` deployment action also records that the deployment is removed, and
the API then refuses to roll back to it. The cleanup marks only the container's
`deployment_instances` row as removed, so rollback keeps working.
