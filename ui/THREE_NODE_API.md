# Three-node lab API requests

The 28–30 November 2026 lab run exercised **36 FloatLab management operations**.
Sign in on the appliance you want to contact. Open **Command Palette → Lab API**
to run the other 35 operations. Choose the method and path, fill in the fields
and submit. Review and confirm writes. The form uses the current browser
session and sends requests to `/api/v1` on the connected appliance.

The tables show the inputs used in the run. Braces in paths mark values to
enter. Bodies use JSON unless specified. Enter arrays and objects as JSON,
paste Compose as multiline text, and enter dataset paths with ordinary slashes.
The client encodes query parameters and supplies the bearer token.

The test harness added `Idempotency-Key` to every write. The web client
generates it for writes that require it, or accepts an explicit key in the
form. Reuse a key only to retry the same request. Sign-in, invitation creation,
join and network confirmation do not require this header.

## Sign-in, enrollment and health

| Method and path | Inputs beyond the path |
| --- | --- |
| `POST /auth/token` | Sign-in form sends `username`, `password` |
| `GET /health` | None |
| `GET /health/ready` | None |
| `GET /lab/members` | None |
| `GET /lab/status` | None |
| `POST /lab/invitations` | Empty object `{}` |
| `POST /lab/join` | `invitation`, `peer_url`, `raft_address`, `rqlite_address` |
| `GET /nodes` | None |
| `GET /nodes/{id}/health` | None |

Create a fresh invitation on the existing lab and paste the entire returned
object into the join form on the empty host. It contains `lab_id`,
`bootstrap_url`, `token`, `fingerprint` and `expires_at`. Keep it private.
The run used the joining host's HTTPS peer URL on port 9443, Raft address
on 4002 and rqlite address on 4001. Sign in again after joining and verify
membership and quorum.

## Networks

| Method and path | Inputs beyond the path |
| --- | --- |
| `GET /network/pools` | None. Lists IPv6 prefix pools |
| `GET /settings/network-pools` | None. Lists managed IPv4 pools |
| `POST /settings/network-pools` | `name`, `cidr`, `start_ip`, `end_ip`, `node_ids` (array) |
| `GET /nodes/{id}/settings/network` | None |
| `PUT /nodes/{id}/settings/network` | `revision`, `config` (object) |
| `GET /nodes/{id}/settings/network/changes/{change}` | None |
| `POST /nodes/{id}/settings/network/changes/{change}/confirm` | No body |

Read the latest revision and full configuration before changing a host's
default pool. The recorded `config` contained `version`, `excluded_macs`, `bonds`,
`ipv4` (`mode`, `address`, `netmask`, `gateway`), `dns_servers` and
`default_pool_id`. Use the returned change ID to check the state and deadline.
Verify connectivity before confirming the change.

## Apps and operations

| Method and path | Inputs beyond the path |
| --- | --- |
| `GET /app-catalog` | None |
| `GET /app-catalog/{app}/{id}/network` | App and destination node IDs for a preview of eligible pools |
| `POST /app-catalog/{app}/{id}/start` | `name` and optional `external_ip` and `network_pool`. Set `external_ip` to false for internal access and omit the pool. The path takes the catalogue app ID and destination node ID |
| `GET /stacks` | None |
| `POST /stacks` | `name`, `compose_file` |
| `POST /stacks/{id}/start` | New stack name with raw `application/yaml` Compose, or existing stack ID with no body |
| `GET /stacks/{id}` | None |
| `GET /stacks/{id}/status` | None |
| `GET /stacks/{id}/containers` | None |
| `POST /stacks/{id}/move` | `destination_node_id`, `network_pool` |
| `DELETE /stacks/{id}` | Query `purge=false` to retain data |
| `GET /operations/{operationId}` | None. Use the returned `operation_id` |

The initial 0.4.0 fixtures used `x-fl-stack.primary_node` and `secondary_node`.
Convert these to [named entries in `x-fl-stack.nodes`](../README.md#floatlab-compose)
before submitting to a current server. Catalogue requests came from a later
development build. Both the receiving and forwarding servers need catalogue
support for remote installation. After separate creation, wait for `Idle`
before starting. Check asynchronous operations through completion.

## Replication, restore and failover

| Method and path | Inputs beyond the path |
| --- | --- |
| `GET /storage/replication/{stack_id}/targets` | None |
| `PUT /storage/replication/{stack_id}/targets` | `dataset`, `node_id`, `schedule` (for example `m/240 h/24 d/28`) |
| `POST /storage/replication/{stack_id}/trigger` | Query `dataset`, `dest_node_id` and empty body object `{}` |
| `GET /storage/replication` | Query `stack_id`. Match the returned job to the trigger's `task_id` |
| `GET /storage/backups/config` | Query `stack_id`. Response uses `application/yaml` |
| `GET /storage/backups` | Query `node_id`, `source_node_id`, `dataset` |
| `POST /storage/backups/restore` | `name`, `source_node_id`, `backup_node_id`, `destination_node_id`, `compose_file`, `snapshots` (array of objects with `dataset` and `snapshot`) |
| `GET /failover/{stack_id}/preview` | Query `destination_node_id` |
| `POST /failover/{stack_id}/trigger` | `destination_node_id`, `network_pool`, `recovery_point`, `primary_fenced=true` |

The run read the backup configuration on the backup node, changed
`x-fl-network-pool` to an eligible destination pool and submitted the restore
on the destination. For takeover, verify quorum and the preview's snapshot.
Use the preview's `recovery_point` and confirm fencing only after independently
ensuring the former primary cannot run the workload.

## Audit scope

The command log contains 302 outgoing `lab_http.py` request records covering
34 distinct method and path combinations, including retries and polling.
Direct curl probes add health and readiness. The enrollment, WebDAV,
replication, move, restore and failover scripts and the saved network change
provide body and format details. Source listings, mocked test endpoints and
reprinted log lines are excluded. WebDAV and Silo probes, registry checks,
rqlite status, SSH, ZFS and hypervisor operations run outside the FloatLab
management API.

The [browser tests](src/components/CommandConsole.lab.spec.ts) check outgoing
requests with sanitised fixtures, including both stack start variants. The
original guests were decommissioned on 30 November.
