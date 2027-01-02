# Stopping and restarting cron services

Status: implemented in the worker, Docker runtime only (2026-12-29)

A cron service has no application container. Its active deployment has a
schedule, and every run gets a container of its own. The `stop`, `restart` and
`remove` deployment actions therefore act on the schedule and on the run that
is open at that moment. A service has at most one open run. Runs of different
services do not wait for each other.

| Action | Schedule | Run in progress | Run waiting for a retry |
| --- | --- | --- | --- |
| `stop` | Nothing new starts | Stopped first | Canceled |
| `restart` | Continues from now | Stopped first | Canceled |
| `remove` | Nothing new starts, and it cannot be restarted | Stopped first | Canceled |

A new deployment of the service also starts its schedule again.

## Missed times are skipped

Times that pass while the service is stopped are not made up for. After a
restart, the next run starts at the next time in the schedule.

Times that pass while the previous run of the same service is still open are
skipped too.

## Failed runs

A run that fails is tried again after the retry delay of the service, until its
attempts are used up. The worker looks for due runs once a minute, so a retry
can start up to a minute later than the delay says.

## Changing a service to cron

A service that ran containers of its own can become a cron service. The
deployment that changes it first activates the schedule and then stops the
containers of the deployment that it replaces.

## The run in progress

The worker sends the container the normal stop signal and waits up to 30
seconds before Docker ends it. The action succeeds only after Docker reports
that the container no longer runs. Until then the deployment stays `running`.

The run is then recorded as `failed` with the code `CRON_RUN_STOPPED`, and it
is not tried again. A run that ended by itself just before the stop keeps its
own result.

Nothing new starts while an action is being applied. If the worker is
interrupted during a stop, the next attempt still records the run as stopped. A
second worker that follows the same run leaves its result to the stop.

## When the container cannot be stopped

The action fails and changes nothing. After a failed stop or restart, the
deployment and the run stay `running`, the worker keeps following the run, and
the schedule continues. Request the action again once the Docker host responds.

## What decides whether a run may start

A run starts only when its deployment is active, its `runtime_desired_state` is
`running`, no action is being applied to the service, and neither the service,
its environment nor its project is deleted. The worker checks
this in the same transaction that creates or claims the run.
`cron_schedule_cursors.enabled` only marks the newest schedule of a service.

A cron service that was stopped before this rule existed stops running its
schedule with the first worker start after the upgrade.

Containers of stopped runs stay on the host until the
[container cleanup](container-cleanup.md) removes them.
