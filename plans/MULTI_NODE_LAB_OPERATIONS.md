# Multi-node lab operations

Implementation companion to [the multi-node plan](MULTI_NODE_LAB_PLAN.md).
Use a private LAN or an existing VPN between the appliances. Each appliance
keeps its existing unique persistent node identity; copying an appliance's
identity or workload disk does not create a new node.

## Enable peer transport

On each appliance, set these literal environment values for `floatlab-control`
in `/floatlab/system/docker-compose.yml`, using that appliance's reachable
private IP:

```yaml
environment:
  FLOATLAB_PEER_URL: https://192.168.50.11:9443
  FLOATLAB_RQLITE_RAFT_ADDRESS: 192.168.50.11:4002
  FLOATLAB_RQLITE_ADDRESS: 192.168.50.11:4001
```

Published release Compose files have resolved interpolation already: changing
only `.env` will not change a literal value in that file. Keep the existing
identity, bootstrap and credential environment settings. Recreate only the
management controller after changing its environment:

```sh
docker compose -p floatlab-system -f /floatlab/system/docker-compose.yml up -d --no-deps floatlab-control
```

Initialization configures the pinned rqlite sidecar's TLS and advertised
addresses. Allow peer TCP 9443, 4001, 4002 and restricted SSH TCP 22 over the
private network. Consensus ingress permits enrolled node addresses; the peer API
requires lab certificates except for invitation-authenticated enrollment.
The SSH replication identity has a forced receiver command and cannot open a shell
or forward connections. Do not expose these ports through public NAT.

## WireGuard host mesh

New labs initialized by the 0.6.0 pair create a direct mesh as part of the
normal enrollment below. Each host needs its own stable, reachable unicast
IP in the HTTPS peer URL. Use a literal IPv4 or bracketed IPv6 address. Allow
UDP 51820–52075 between the advertised host addresses on the private network.
Hostd admits the specific peer address and port pairs for current links. Ports
can change when membership changes. No public UDP forwarding is required.

Each lab persists a random ULA `/56`. The first `/64` contains host identities.
Hostd assigns the node's stable `/128` to `flwg0`, a local dummy device.
Each active remote host gets one WireGuard interface and an explicit route
for its management `/128` and each ready stack `/80`. The same addresses form
the peer’s WireGuard AllowedIPs. Each route selects the local host address
as its source. Links use MTU 1280 and a 25-second keepalive. The port
allocator has 256 slots, including the local slot. This is an allocation
limit, not a tested lab size.

Find the lab prefix, public key and address in **Lab membership → Members**
or the `mesh_prefix`, `wireguard_public_key` and `mesh_address` fields in
`GET /api/v1/lab/members`. Membership records describe the assigned identities.
To verify actual connectivity, use a root shell on the appliance and set
`PEER` to another active host's `mesh_address`.

```sh
ip -6 address show dev flwg0
ip -6 route get "$PEER"
ping -6 -c 3 "$PEER"
wg show all latest-handshakes
wg show all transfer
```

The route should use the peer's `flwg…` interface and the local mesh address.
If the ping fails, check the physical network, UDP access in both directions,
membership status and trust revisions. Inspect the management service log for
failed reconciliation and `nft list table inet floatlab_hostmesh` for the applied
policy. A successful trust refresh repairs link drift roughly every 30 seconds.
An unavailable membership store leaves installed links in place. Removal
withdraws the peer's link and routes on surviving nodes as trust converges.
Continue to fence an isolated or removed appliance before recovery.

Keep `/floatlab/system/etc/hostmesh/wireguard.key` private, mode 0600. Preserve
it with the same appliance identity during recovery. A replacement key cannot
take over an enrolled identity. Normal lab certificate rotation leaves this
key unchanged. Existing labs without mesh metadata keep their existing
transport. Joining one of those labs does not enable the mesh.

### Private stack routing

Each new stack reserves a /80 from the lab prefix. The service address ends
in `::1`. Test a declared port from an enrolled host with
`curl -g "http://[$STACK_IPV6]:8080/"`. Check `ip -6 route get "$STACK_IPV6"`
and `nft list table inet floatlab_overlay` on the owner. An offline appliance
can consume cached reservations until they run out. Restore quorum to refill.
See [private IPv6 access](../README.md#floatlab-net---networking-management)
for the Compose declarations and caller policy.

Existing API, consensus, SSH and replication endpoints retain their current
addresses and authentication. [RFD-0012](../rfd/rfd-0012.md) describes the
remaining proposals for NAT traversal, relays and public ingress.

## Join an empty appliance

Sign in to the source lab's CLI or browser command palette and run `lab invite`.
The returned token expires in 15 minutes and is bound to one enrolling identity.
Keep it private. On the empty appliance, use its current standalone administrator
login and run:

```text
lab join '{"invitation":{...invitation response...},"peer_url":"https://192.168.50.12:9443","raft_address":"192.168.50.12:4002","rqlite_address":"192.168.50.12:4001"}'
```

The joining appliance must have no workloads, retained recovery points, orphaned
workload datasets or protection material. Joining replaces its standalone lab
configuration after a verified backup. It retains its node identity and becomes
a non-voter before promotion to a voter. Retry an interrupted join with the same
invitation and endpoints. After joining, sign in with the source lab's credentials.
Use `lab status` and `lab members` to inspect membership, quorum, trust revisions
and workload replica revisions.

Assign a separate non-overlapping published service address range to each node
through `/api/v1/settings/network-pools` while quorum is healthy. A pool must
belong exclusively to the node submitting it. Unassigned or exhausted ranges fail
allocation. The system does not borrow an unreachable node's addresses.
The legacy manual IPv6 prefix-allocation endpoint is rejected in peer mode:
those prefixes have no node ownership. Node-assigned published service pools
use the existing IPv4 allocation path. IPv6 node-scoped ranges require a separate
extension before that legacy endpoint can safely operate across nodes.

## Partitions and remote stacks

Connect directly to each reachable appliance's normal API, CLI or browser.
Local create, edit, start, stop and delete use its local SQLite database. Shared
configuration writes require rqlite quorum: both voters in a two-node lab, or two
of three voters in a three-node lab. Locally cached users and security policy may
be stale during a partition; token and certificate expiry still apply.
Offline starts reuse cached images. Missing images, explicit `pull_policy: always`
and fresh-image upgrade requests still require registry connectivity; builds need
their base images and build inputs available locally.

The stack list includes read-only peer views with `replica`, `stale`,
`observed_generation`, `observed_revision` and `observed_at`. A cached view does
not prove that its owner is reachable. Mutations are forwarded to the owner over
authenticated peer transport; an unreachable owner returns
`workload_owner_unavailable`. The receiver never executes jobs from a peer copy.
When display names collide, select `node-name/stack-name` in the CLI or command
palette. Database replication catches up after reconnecting without polling
workload revisions. Database replication does not copy application data or images.

## Remove or recover a member

With quorum, run `lab preview NODE` to inspect cached workloads, recovery points,
reserved ranges and warnings, then `lab remove NODE OPERATION-ID`. Reuse the
operation ID for retries. Removal preserves workload data and peer copies and
revokes peer/SSH access; it does not stop an unreachable workload or release its
addresses. The old node identity cannot enroll again.

Without quorum, ordinary removal fails. Fence every excluded node's lab consensus
service independently, then run the explicit root host command on the survivor:

```sh
floatlab-installer-hostd lab-recover --operation-id recovery-001 --survivor NODE-ID --exclude EXCLUDED-ID --confirm-fenced
```

For multiple excluded nodes, pass a comma-separated list. A failed ping is not
fencing. The command keeps checksum-verified backups and a recovery journal,
rebuilds only rqlite membership, and retains tombstones and address reservations.
Repeat the same command to resume. Inspect recovered configuration before
resuming shared changes; the survivor may not have the last committed change.
Workload takeover is a separate fenced recovery operation under the protection
plan and is not authorized by lab recovery.

Reset a removed appliance to an empty installation with a new node identity
before enrolling again. If its peer management IP must be reused, explicitly run
`lab release-peer-address OLD-NODE OPERATION-ID --confirm-fenced --confirm-reset`.
This releases only the management peer IP quarantine; workload ranges stay reserved.

`lab rotate OPERATION-ID` rotates the local leaf certificate and database publisher
key. Retry the same operation until all active nodes acknowledge the new trust
revision. Rotation does not silently discard disconnected nodes or rotate the lab
CA or host SSH key.

## Automated verification

For a quick Linux check, install `ip`, `ping`, `wg`, `nft` and `unshare`.
Build the test binaries before entering the isolated namespaces. Run from
the repository root on a kernel with WireGuard and unprivileged user
namespace support.

```sh
testdir=$(mktemp -d)
go test -c -o "$testdir/mesh" ./internal/hostmesh
go test -c -o "$testdir/hostd" ./internal/hostd
unshare -Urn "$testdir/mesh" -test.run '^TestMeshNamespace$' -test.v
unshare -Urn "$testdir/hostd" -test.run '^TestMeshAcrossNamespaces$' -test.v
```

Check that both tests passed. Missing tools or network namespace support can
cause skips. The first test covers kernel link reconciliation. The second
uses a pair of network namespaces to verify encrypted reachability over IPv4
and IPv6, quarantine and revocation.

The Go integration suite builds appliances, creates owned libvirt fixtures,
partitions guest interfaces, runs local API requests through the guest agent,
checks actual published HTTP service access and compares local/replica SQLite
state after healing. It includes joining a populated source, two- and three-node
partitions, controller restart, normal removal and fenced lost-quorum recovery.
It cleans up its VMs, private network and storage pool automatically.

Use `-ginkgo.label-filter=Lab` for the membership and mesh scenarios alone.
For all multi-node workflows, run inside the development shell on a host
with KVM and libvirt access.

```sh
FLOATLAB_INTEGRATION=1 go test -count=1 -timeout 12h -v ./integration \
  -args -ginkgo.label-filter=multi-node
```

Each appliance uses 3584 MiB RAM. Reports are written to a unique
`/tmp/floatlab-reports-*` directory; `FLOATLAB_REPORT_DIR` changes the parent
directory. Omit the label filter to include single-node workflows, package
integration and host upgrades. Existing appliances are not supported. Run the
full suite twice when qualifying repeatability.
