# Management API in the Vue dashboard

Use this map to find the screen for an operation in [the management contract](../../api/openapi/openapi.yaml). Routes are relative to `/api/v1`. The UI calls nodes **hosts** and stacks **apps**. Each row names the component where the user starts the workflow or sees its result. Parent components and the shared client may perform the HTTP request.

The last section covers server callbacks, compatibility routes and their constraints. The [host daemon](../../api/openapi/daemon.yaml) and its [ZFS operations](../../api/openapi/zfs.yaml) run on a local Unix socket. They are outside the browser API.

When adding a management operation, update the relevant workflow, its interaction tests and this map. [The inventory test](../src/api/coverage.spec.ts) checks for missing, duplicate or stale operations and component names. It does not exercise requests.

## Sign-in, dashboard and lab membership

| Screen or action | Vue component | Operation | Route |
| --- | --- | --- | --- |
| Sign in | `LoginForm` | `createAuthToken` | `POST /auth/token` |
| Host directory | `LiveDashboard` | `listNodes` | `GET /nodes` |
| App directory | `LiveDashboard` | `listStacks` | `GET /stacks` |
| Host storage metrics | `LiveDashboard` | `getStorageStats` | `GET /stats/storage/{node_id}` |
| Lab status | `LabMembership` | `getLabStatus` | `GET /lab/status` |
| Raft diagnostics | `LabMembership` | `getClusterDiagnostics` | `GET /lab/diagnostics` |
| Member list | `LabMembership` | `listLabMembers` | `GET /lab/members` |
| Create invitation | `LabMembership` | `createLabInvitation` | `POST /lab/invitations` |
| Join a lab | `LabMembership` | `joinLab` | `POST /lab/join` |
| Preview removal | `LabMembership` | `previewLabMemberRemoval` | `GET /lab/members/{id}/removal` |
| Remove a member | `LabMembership` | `removeLabMember` | `POST /lab/members/{id}/remove` |
| Release a peer address | `LabMembership` | `releaseLabMemberPeerAddress` | `POST /lab/members/{id}/release-peer-address` |
| Rotate identity | `LabMembership` | `rotateLabIdentity` | `POST /lab/identity/rotate` |
| Check DNS status | `LabDNSSettings` | `getLabDNS` | `GET /lab/dns` |
| Configure provider and hostname | `LabDNSSettings` | `configureLabDNS` | `PUT /lab/dns` |

## Host details and settings

| Screen or action | Vue component | Operation | Route |
| --- | --- | --- | --- |
| Register a host | `HostRegistration` | `registerNode` | `POST /nodes` |
| Load host settings | `HostRegistration` | `getNode` | `GET /nodes/{id}` |
| Save host settings | `HostRegistration` | `updateNode` | `PUT /nodes/{id}` |
| Deregister a host | `HostRegistration` | `deleteNode` | `DELETE /nodes/{id}` |
| Check host health | `LiveHostDetail` | `getNodeHealth` | `GET /nodes/{id}/health` |
| Check services and network | `LiveHostDetail` | `getServiceDiagnostics` | `GET /nodes/{id}/diagnostics` |
| Check app assignments | `LiveHostDetail` | `getNodeStacks` | `GET /nodes/{id}/stacks` |
| Logs | `LiveHostDetail` | `getNodeLogs` | `GET /logs/nodes/{node_id}` |
| Metrics | `LiveHostDetail` | `getNodeStats` | `GET /stats/nodes/{node_id}` |
| Storage pool details | `LiveHostDetail` | `getPool` | `GET /storage/pools/{node_id}/{pool}` |
| Dataset inventory | `LiveHostDetail` | `listDatasets` | `GET /storage/datasets` |
| Network configuration and live adapters | `HostNetworkSettings` | `getHostNetwork` | `GET /nodes/{id}/settings/network` |
| Review and apply a trial configuration | `HostNetworkSettings` | `applyHostNetwork` | `PUT /nodes/{id}/settings/network` |
| Check trial status | `HostNetworkSettings` | `getHostNetworkChange` | `GET /nodes/{id}/settings/network/changes/{change}` |
| Confirm before automatic rollback | `HostNetworkSettings` | `confirmHostNetworkChange` | `POST /nodes/{id}/settings/network/changes/{change}/confirm` |
| Roll back a trial | `HostNetworkSettings` | `rollbackHostNetworkChange` | `POST /nodes/{id}/settings/network/changes/{change}/rollback` |
| Choose a release | `ApplianceUpdates` | `listUpdateReleases` | `GET /nodes/{id}/updates/{component}/releases` |
| Check the update transaction | `ApplianceUpdates` | `getUpdateStatus` | `GET /nodes/{id}/updates/{component}/status` |
| Run an update step | `ApplianceUpdates` | `runUpdateAction` | `POST /nodes/{id}/updates/{component}/{action}` |

## Lab network settings

| Screen or action | Vue component | Operation | Route |
| --- | --- | --- | --- |
| IPv4 pools | `NetworkSettings` | `listNetworkPools` | `GET /settings/network-pools` |
| Add an IPv4 pool | `NetworkSettings` | `createNetworkPool` | `POST /settings/network-pools` |
| Edit range and host membership | `NetworkSettings` | `updateNetworkPool` | `PUT /settings/network-pools/{id}` |
| Delete an unused IPv4 pool | `NetworkSettings` | `deleteNetworkPool` | `DELETE /settings/network-pools/{id}` |
| IPv6 pools | `NetworkSettings` | `listPrefixPools` | `GET /network/pools` |
| Add a prefix pool | `NetworkSettings` | `createPrefixPool` | `POST /network/pools` |
| Delete an empty prefix pool | `NetworkSettings` | `deletePrefixPool` | `DELETE /network/pools/{id}` |
| Allocations by app | `NetworkSettings` | `listAllocations` | `GET /network/allocations` |
| Reserve a legacy IPv6 address | `NetworkSettings` | `createAllocation` | `POST /network/allocations` |
| Release a legacy reservation | `NetworkSettings` | `deleteAllocation` | `DELETE /network/allocations/{id}` |
| Logical networks | `NetworkSettings` | `listNetworks` | `GET /networks` |
| Network details | `NetworkSettings` | `getNetwork` | `GET /networks/{id}` |
| Add a network | `NetworkSettings` | `createNetwork` | `POST /networks` |
| Delete a network | `NetworkSettings` | `deleteNetwork` | `DELETE /networks/{id}` |

Independent allocation requires a range assigned exclusively to the local host. Peer-managed installations reject manual legacy IPv6 reservations. Managed IPv4 allocations are released through app deletion.

## System settings and diagnostics

| Screen or action | Vue component | Operation | Route |
| --- | --- | --- | --- |
| Liveness | `SystemSettings` | `getHealth` | `GET /health` |
| Readiness | `SystemSettings` | `getReadiness` | `GET /health/ready` |
| Raft health | `SystemSettings` | `getRaftHealth` | `GET /health/raft` |
| Load automatic upgrade window | `SystemSettings` | `getWorkloadUpgradeSettings` | `GET /settings/workload-upgrades` |
| Save automatic upgrade window | `SystemSettings` | `setWorkloadUpgradeSettings` | `PUT /settings/workload-upgrades` |
| Look up an operation | `SystemSettings` | `getOperation` | `GET /operations/{operationId}` |
| Lab failover status | `SystemSettings` | `listFailoverStatus` | `GET /failover/status` |
| Storage pool inventory | `SystemSettings` | `listPools` | `GET /storage/pools` |
| Storage faults | `SystemSettings` | `listFaults` | `GET /storage/faults` |

## App installation, lifecycle and containers

| Screen or action | Vue component | Operation | Route |
| --- | --- | --- | --- |
| Browse the catalog | `AppCatalog` | `listCatalogApps` | `GET /app-catalog` |
| Check available external IP pools | `AppCatalog` | `previewCatalogNetwork` | `GET /app-catalog/{app}/{id}/network` |
| Install and start an app | `AppCatalog` | `installCatalogApp` | `POST /app-catalog/{app}/{id}/start` |
| Restore an archive | `StackArchive` | `importStackArchive` | `POST /stacks/import` |
| Export an archive | `StackArchive` | `exportStackArchive` | `GET /stacks/{id}/export` |
| Validate Compose | `CreateApp` | `validateStackCompose` | `POST /stacks/validate` |
| Create an app | `CreateApp` | `createStack` | `POST /stacks` |
| Start or re-provision | `AppPlateActions` | `startStack` | `POST /stacks/{id}/start` |
| Inspect failed deployment | `DeploymentRecovery` | `inspectDeploymentRecovery` | `GET /stacks/{id}/recovery` |
| Snapshot and retry | `DeploymentRecovery` | `recoverDeployment` | `POST /stacks/{id}/recovery` |
| Stop | `AppPlateActions` | `stopStack` | `POST /stacks/{id}/stop` |
| Restart | `AppPlateActions` | `restartStack` | `POST /stacks/{id}/restart` |
| Move to another host | `LiveDashboard` | `moveStack` | `POST /stacks/{id}/move` |
| Preview a recovery point | `LiveDashboard` | `previewStackFailover` | `GET /failover/{stack_id}/preview` |
| Confirm fencing and recover | `LiveDashboard` | `triggerStackFailover` | `POST /failover/{stack_id}/trigger` |
| Inspect app | `WorkloadDetail` | `getStack` | `GET /stacks/{id}` |
| Terminate or purge | `WorkloadDetail` | `deleteStack` | `DELETE /stacks/{id}` |
| View Compose | `WorkloadDetail` | `getStackConfig` | `GET /stacks/{id}/config` |
| Save Compose | `WorkloadDetail` | `updateStackCompose` | `PUT /stacks/{id}/compose` |
| Save and apply Compose | `WorkloadDetail` | `applyStackCompose` | `POST /stacks/{id}/compose/apply` |
| Check legacy placement | `WorkloadDetail` | `previewComposeMigration` | `GET /stacks/{id}/compose/migration` |
| Back up and convert placement | `WorkloadDetail` | `applyComposeMigration` | `POST /stacks/{id}/compose/migration` |
| Upgrade images | `WorkloadDetail` | `upgradeStack` | `POST /stacks/{id}/upgrade` |
| Containers | `WorkloadDetail` | `getStackContainers` | `GET /stacks/{id}/containers` |
| Start container | `WorkloadDetail` | `startStackContainer` | `POST /stacks/{id}/containers/{containerId}/start` |
| Stop container | `WorkloadDetail` | `stopStackContainer` | `POST /stacks/{id}/containers/{containerId}/stop` |
| App logs | `WorkloadDetail` | `getStackLogs` | `GET /logs/stacks/{stack_id}` |
| Container logs | `WorkloadDetail` | `getContainerLogs` | `GET /logs/containers/{container_id}` |
| App metrics | `WorkloadDetail` | `getStackStats` | `GET /stats/stacks/{stack_id}` |
| Run an executable with arguments | `ContainerConsole` | `execStackContainer` | `POST /stacks/{id}/containers/{containerId}/exec` |
| Open an interactive terminal | `ContainerConsole` | `openStackTerminal` | `GET /stacks/{id}/containers/{containerId}/terminal` |
| Lifecycle state | `StackActivity` | `getStackState` | `GET /stacks/{id}/state` |
| Runtime status | `StackActivity` | `getStackStatus` | `GET /stacks/{id}/status` |
| App alerts | `StackActivity` | `listStackAlerts` | `GET /stacks/{id}/alerts` |
| Lifecycle events | `StackActivity` | `listStackEvents` | `GET /stacks/{id}/events` |
| Failover history | `StackActivity` | `getFailoverLog` | `GET /failover/{stack_id}/log` |
| Abort a cancellable failover | `StackActivity` | `abortFailover` | `POST /failover/{stack_id}/abort` |

## Snapshots, replication and recovery

Open **System settings → Storage** to recover a removed app using its original host ID and Compose file. Existing apps expose the same restore form under **Backups and recovery**.

| Screen or action | Vue component | Operation | Route |
| --- | --- | --- | --- |
| App storage by location | `StackStorage` | `getStackStorageUsage` | `GET /storage/datasets/{stack_id}/usage` |
| Whole app snapshots | `StackSnapshots` | `listStackSnapshots` | `GET /stacks/{id}/snapshots` |
| Create an app snapshot | `StackSnapshots` | `createStackSnapshot` | `POST /stacks/{id}/snapshots` |
| Delete an app snapshot | `StackSnapshots` | `deleteStackSnapshot` | `DELETE /stacks/{id}/snapshots/{snapshotId}` |
| Restore an app snapshot | `StackSnapshots` | `restoreStackSnapshot` | `POST /stacks/{id}/snapshots/{snapshotId}/restore` |
| Root dataset details | `StackSnapshots` | `getStackDataset` | `GET /storage/datasets/{stack_id}` |
| Dataset snapshots | `StackSnapshots` | `listSnapshots` | `GET /storage/datasets/{stack_id}/snapshots` |
| Create a dataset snapshot | `StackSnapshots` | `createSnapshot` | `POST /storage/datasets/{stack_id}/snapshots` |
| Delete a dataset snapshot | `StackSnapshots` | `deleteSnapshot` | `DELETE /storage/datasets/{stack_id}/snapshots/{name}` |
| Restore a stopped app’s root dataset | `StackSnapshots` | `restoreSnapshot` | `POST /storage/datasets/{stack_id}/snapshots/{name}/restore` |
| Backup targets | `BackupTargets` | `listBackupTargets` | `GET /storage/replication/{stack_id}/targets` |
| Verify replica | `BackupTargets` | `verifyReplication` | `GET /storage/replication/{stack_id}/verification` |
| Save a target | `BackupTargets` | `putBackupTarget` | `PUT /storage/replication/{stack_id}/targets` |
| Remove a target | `BackupTargets` | `deleteBackupTarget` | `DELETE /storage/replication/{stack_id}/targets` |
| Replicate now | `BackupTargets` | `triggerReplication` | `POST /storage/replication/{stack_id}/trigger` |
| Replication jobs | `BackupTargets` | `listReplicationJobs` | `GET /storage/replication` |
| Load backup Compose | `StandaloneRestore` | `getBackupConfig` | `GET /storage/backups/config` |
| Find recovery points | `StandaloneRestore` | `listBackupSnapshots` | `GET /storage/backups` |
| Restore an app from backup | `StandaloneRestore` | `restoreBackup` | `POST /storage/backups/restore` |

## Activity, rules and notification delivery

| Screen or action | Vue component | Operation | Route |
| --- | --- | --- | --- |
| Log search | `ActivityExplorer` | `searchLogs` | `GET /logs/search` |
| Audit log | `ActivityExplorer` | `getAuditLog` | `GET /logs/audit` |
| Metrics query | `ActivityExplorer` | `queryMetrics` | `GET /stats/query` |
| Live event stream | `ActivityExplorer` | `streamEvents` | `GET /events` |
| Lab alerts | `ActivityInbox` | `listAlerts` | `GET /alerts` |
| Alert details | `ActivityInbox` | `getAlert` | `GET /alerts/{id}` |
| Silence an alert | `ActivityInbox` | `silenceAlert` | `POST /alerts/{id}/silence` |
| Delete a resolved alert | `ActivityInbox` | `deleteAlert` | `DELETE /alerts/{id}` |
| Notifications | `ActivityInbox` | `listNotifications` | `GET /notifications` |
| Create a notification | `ActivityInbox` | `createNotification` | `POST /notifications` |
| Notification details | `ActivityInbox` | `getNotification` | `GET /notifications/{id}` |
| Mark as read | `ActivityInbox` | `markNotificationRead` | `POST /notifications/{id}/read` |
| Silence a notification | `ActivityInbox` | `silenceNotification` | `POST /notifications/{id}/silence` |
| Resolve a notification | `ActivityInbox` | `resolveNotification` | `POST /notifications/{id}/resolve` |
| Delete a notification | `ActivityInbox` | `deleteNotification` | `DELETE /notifications/{id}` |
| Alert rules | `AlertRules` | `listAlertRules` | `GET /alert-rules` |
| Rule details | `AlertRules` | `getAlertRule` | `GET /alert-rules/{id}` |
| Create a rule | `AlertRules` | `createAlertRule` | `POST /alert-rules` |
| Edit a rule | `AlertRules` | `updateAlertRule` | `PUT /alert-rules/{id}` |
| Delete a custom rule | `AlertRules` | `deleteAlertRule` | `DELETE /alert-rules/{id}` |
| Reset a built-in rule | `AlertRules` | `resetAlertRule` | `POST /alert-rules/{id}/reset` |
| Delivery destinations | `NotificationDestinations` | `listNotificationDestinations` | `GET /notification-destinations` |
| Add a destination | `NotificationDestinations` | `createNotificationDestination` | `POST /notification-destinations` |
| Edit a destination | `NotificationDestinations` | `updateNotificationDestination` | `PUT /notification-destinations/{id}` |
| Send a test | `NotificationDestinations` | `testNotificationDestination` | `POST /notification-destinations/{id}/test` |
| Delete a destination | `NotificationDestinations` | `deleteNotificationDestination` | `DELETE /notification-destinations/{id}` |
| Recent deliveries | `NotificationDestinations` | `listNotificationDeliveries` | `GET /notification-deliveries` |
| Fetch browser push key | `NotificationDestinations` | `getNotificationPushKey` | `GET /notification-push/key` |
| Enable browser push | `NotificationDestinations` | `createNotificationPushSubscription` | `POST /notification-push/subscriptions` |
| Disable push on this browser | `NotificationDestinations` | `deleteNotificationPushSubscription` | `DELETE /notification-push/subscriptions` |

## Compatibility routes and service callbacks

| Screen or action | Vue component | Operation | Route |
| --- | --- | --- | --- |
| Standalone failover after the controller reports `standalone_failover` | `LiveDashboard` | `triggerFailover` | `POST /stacks/{id}/failover` |
| Restore primary on a backup host, blocked by the controller | `LiveDashboard` | `restoreStack` | `POST /stacks/{id}/restore` |
| Alert intake · app rule transition | `AlertIntake` | `transitionStackAlert` | `POST /internal/alerts/transition` |
| Alert intake · metrics webhook | `AlertIntake` | `receiveMetricsAlerts` | `POST /stats/webhook` |

The [failover controller](../../internal/control/routes_failover.go) routes both trigger paths to the same replica recovery handler. Preview requires an active lab. The legacy restore path returns HTTP 409 and requires coordinated takeover. Use the fenced recovery workflow where available.

Both callbacks accept observations from monitoring services. Under Alert rules, use Alert intake to review a diagnostic observation before submitting it. This writes to lab history and may send notifications. Deployments can restrict webhook ingress to trusted producers.
