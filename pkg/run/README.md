# Stack and container lifecycle

A FloatLab stack is a Docker Compose project. Its lifecycle tracks the project, including ZFS storage, placement, and networking. Each container also has its own Docker status and health. The dashboard displays both primary and standby execution as **Running**.

## Stop, terminate, and purge

```mermaid
stateDiagram-v2
    RunningPrimary --> Stopping
    RunningBackup --> Stopping
    Stopping --> Stopped
    Stopped --> Starting: Start
    Stopped --> Terminating: Terminate
    Terminating --> Terminated
    Terminated --> Provisioning: Re-provision and start
    Provisioning --> Starting
    Starting --> RunningPrimary
    Terminated --> Purging: Purge
    Purging --> Purged
    Purged --> [*]: Tombstone expires
```

- **Stop** stops the containers. The Docker project, attached volumes, ZFS datasets, and published address remain available for the next start.
- **Terminate** stops the stack if needed, removes its containers, Compose networks, and Docker volumes, and releases its published IP and virtual interface. Its project files, configuration, and ZFS data remain. Starting the same stack ID re-provisions its storage and configured replication, then creates fresh Docker resources and allocates an address for any published ports.
- **Purge** finishes termination first, then deletes the stack’s project datasets, snapshots, and operation-owned recovery trees on its recorded execution and primary hosts. Shared Docker resources, independent received backups, and datasets owned by other stacks are outside this operation. The catalog entry is removed after storage removal succeeds. The owner keeps a `Purged` tombstone, available from `GET /api/v1/stacks/{id}/state`. Daily cleanup removes tombstones older than 45 days.

`lab stop <stack>` stops the stack. `lab delete <stack>` terminates it. `lab start <stack>` can re-provision a terminated stack. `lab delete <stack> --purge` permanently removes its owned ZFS data. The delete API returns an operation ID. The operation checkpoint identifies whether it is stopping, terminating, or purging.

The removal worker retries incomplete work from the persisted state. When cleanup exhausts its retries, the operation reports failure and the stack stays at the unfinished phase. A new termination request can retry teardown. A stack already in `Purging` requires a new purge request.

## Stack transitions

The table lists the persisted transitions and their events. An API request also has to meet the operation’s placement, ownership, and concurrency requirements. The controller commits each transition before dispatching its side effects.

| Current state | Possible next states and events |
| --- | --- |
| New stack | `Adding` via `AddStack` for catalog installs and create-and-start. `Provisioning` via `CreateStack` for separate creation or archive import. `Restoring` via `BackupRestoreStart` for a backup restore. |
| `Adding` | `Provisioning` via `AddDone` after writing the project. `Failed` via `FailStack`. |
| `Provisioning` | `Idle` via `ProvisionDone` for create-only and recovery workflows. `Starting` via `ProvisionAndStart` when start is part of the same operation. `Failed` via `FailStack`. |
| `Idle` | `Starting` via `StartStack`. `Stopped` via `StopStack`. `Moving` via `MoveStarted` when admitting a moved stack on the destination. |
| `Starting` | `RunningPrimary` via `StartDone`. `Exited` via `ContainerExited`. `Failing` via `HealthFailed`. `Failed` via `StartFailed` for an infrastructure or configuration error. |
| `RunningPrimary` | `Stopping` via `StopStack`. `Exited` via `ContainerExited`. `Failing` via `HealthFailed`. `FailingOver` via `FailoverStart`. `Updating` via `UpdateStack`. `Moving` via `MoveStarted`. `Failed` via `FailStack`. |
| `RunningBackup` | `Stopping` via `StopStack`. `Exited` via `ContainerExited`. `Failing` via `HealthFailed`. `Restoring` via `RestoreStart`. |
| `Exited` | `Starting` via `StartStack`. `Stopping` via `StopStack`. `RunningPrimary` or `RunningBackup` when Docker restarts the containers and the active host confirms readiness via `PrimaryHealthy` or `BackupHealthy`. An exited stack on a standby host must be stopped there before an explicit start on the primary. |
| `Failing` | `RunningPrimary` or `RunningBackup` via `PrimaryHealthy` or `BackupHealthy`. `Exited` via `ContainerExited`. `Stopping` via `StopStack`. |
| `Stopping` | `Stopped` via `StopDone`. `Failed` via `StopFailed` for a standalone Stop. A termination operation retries a failed stop from this phase. |
| `Stopped` | `Starting` via `StartStack`. `Terminating` via `TerminateStack`. A repeated `StopStack` leaves it `Stopped`. |
| `Terminating` | `Terminated` via `TerminateDone` after Docker and network cleanup succeed. |
| `Terminated` | `Provisioning` via `ReprovisionStack`. `Purging` via `PurgeStack`. A repeated termination completes with the same state. |
| `Purging` | `Purged` via `PurgeDone` after storage removal succeeds. |
| `Purged` | Terminal. Retention cleanup removes the tombstone. |
| `FailingOver` | `RunningBackup` via `FailoverDone`. `Failed` via `FailoverFailed`. |
| `Restoring` | `RunningPrimary` via `RestoreDone`. `Provisioning` via `BackupRestorePrepared` after a backup restore prepares the destination. `Failed` via `RestoreFailed`. |
| `Moving` | `RunningPrimary` on the destination via `MoveCompleted`. Canceled moves remove the destination staging record. |
| `Updating` | `RunningPrimary` via `UpdateDone`. `RollingBack` via `UpdateFailed`. `Failed` via `FailStack`. |
| `RollingBack` | `RunningPrimary` via `RollbackDone`. `Failed` via `RollbackFailed`. |
| `Failed` | `Starting` via `StartStack`. `Adding` via `AddStack` when retrying failed project setup. `Stopping` via `StopStack`. |

## Individual containers

Docker creates containers during Compose startup and removes their objects during termination. A re-provisioned stack creates new container objects.

| Docker status | How a container reaches it | FloatLab container status |
| --- | --- | --- |
| `created` | Compose creates the container before starting its process. | `stopped` |
| `running` | A created or exited container starts, a restart succeeds, or Docker unpauses a container. | `running` |
| `restarting` | Docker restarts a container under its restart policy. When the restart succeeds, the process is running again. | `starting` |
| `paused` | Docker suspends a running container. Unpausing resumes the process. | `paused` |
| `exited` | The running process exits or Docker stops the container. The container can start again while its object exists. | `stopped` |
| `removing` | Docker is removing the container object. A successful removal makes it disappear from the container list. | `stopped` |
| `dead` | Docker reports a defunct container. Removing it allows the project to create a replacement. | `stopped` |

The API also passes through `starting` and `error` when reported directly and maps unrecognized status values to `error`. Health is tracked separately as `starting`, `healthy`, `unhealthy`, `none`, or `unknown`.

An unexpected exit can move the whole stack to `Exited`. A confirmed unhealthy running container can move the stack to `Failing`. A successful one-shot container exit is expected and does not mark the stack `Exited`. The individual container start and stop endpoints act on existing containers while the stack is running. Use the stack Stop command to record an intentional stop of the whole project.
