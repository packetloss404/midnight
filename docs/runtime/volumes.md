# Runtime Volumes

Volume support starts as pure agent planning. `cmd/midnight-agent/internal/runtime` can validate `VolumeMount` entries on a container spec and emit `attach_volume` or `detach_volume` reconcile steps only when `RuntimeObservations.Capabilities.Volumes` is true.

The planner does not create volumes, call Docker, mount filesystems, or mutate storage. Runtime adapters that support volumes are responsible for reporting capability and executing the ordered steps idempotently.

Volume planning order:

- Attach requested volumes after image availability checks and before container creation.
- Detach volumes after the old container is removed.
- Skip all volume steps when the backend does not report volume support.

Volume mounts require a non-empty volume ID, an absolute target path, and unique target paths within one container spec.

## Which deployment holds a volume

The sections above describe the agent planner. The worker records who may write
to a volume in `volume_attachments`. A volume has one writer at a time: while an
attachment is `pending` or `active`, no other deployment can take the volume.

| Event | Attachment |
| --- | --- |
| Deploy | The new deployment takes the volume after the old container has stopped |
| `stop` | Kept, because `restart` starts the same container with the same volume |
| `restart` | Kept. If the deployment lost its attachment, it takes the volume again before anything is stopped or started |
| `remove` | Released once every container of the deployment is removed |
| Service delete | Released. A stopped service can be [deleted](../control-plane/service-deletion.md) without `remove` |
| [Container cleanup](container-cleanup.md) | Released with the container, if a deploy left it behind |
| Worker start | Compared with the containers on the host, see below |

A failed action releases nothing. When a container could not be stopped or
removed, it may still write to the volume.

A stopped deployment keeps its volume, so the volume cannot be deleted on its
own until that deployment is removed.

### Worker start

The worker corrects the attachments every time it starts:

- A running container holds its volumes. If two deployments run with the same
  volume, or a running container does not match the recorded volume, the worker
  does not start.
- A stopped container keeps the attachment it has while its deployment is still
  active, because `restart` can start it again. It never prevents the worker
  from starting.
- Every other attachment is released. That covers containers that no longer
  exist and stopped containers of replaced, removed or deleted deployments.

### When a restart is refused

A deployment can lose its attachment when a deploy that was to replace it fails.
Older versions of the worker also released the volume of a stopped service every
time they started. The volume can then be deleted or taken by another
deployment.

`restart` therefore checks every volume that the container mounts. The check
runs first, so a refused restart leaves the containers as they were:

- `VOLUME_ATTACHED`: another deployment holds a volume. Remove that deployment
  and restart again. A new deployment is refused for the same reason, because it
  takes over a volume only from the active deployment.
- `RESOURCE_VALIDATION_FAILED`: a volume is deleted, or a restore replaced it.
  Deploy the service again to start it with its current volumes.

The second case comes up when the deploy that follows a restore fails. The old
volume is kept, but it is no longer backed up, and the next deploy that succeeds
mounts the restored one. Anything written to the old volume until then would be
missing. If the service does not run with the restored data, restore another
backup.

The check runs a second time right before the containers start. Restarts and
deploys of the same service also take turns, so neither starts a container
while the other is replacing one.

### After a reboot

Docker applies restart policies itself when the host starts, before the worker
runs. A container that the worker stopped therefore gets a policy that keeps it
stopped, whatever the service is configured with. Otherwise the container of a
replaced deployment would come back and write to a volume that the new one
holds. `restart` gives the container its configured policy again. The label
[`midnight.restart_policy`](labels.md) records it.

Containers that an earlier release stopped get such a policy when the worker
starts, so start the new worker once before you reboot the host.
