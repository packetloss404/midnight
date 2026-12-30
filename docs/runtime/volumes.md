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
| `restart` | Kept |
| `remove` | Released once every container of the deployment is removed |
| Service delete | Released. A stopped service can be [deleted](../control-plane/service-deletion.md) without `remove` |
| [Container cleanup](container-cleanup.md) | Released with the container, if a deploy left it behind |

A failed action releases nothing. When a container could not be stopped or
removed, it may still write to the volume.

A stopped deployment keeps its volume, so the volume cannot be deleted on its
own until that deployment is removed.
