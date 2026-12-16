FloatLab Core
===

FloatLab Core is the brain behind running your FloatLab. It contains several core components that are used
to orchestrate your workloads.

## CLI

Download the matching `lab` binary from a `manage-vX.Y.Z` release, mark it executable, and put it on your `PATH`:

```bash
chmod +x lab-linux-x64
mv lab-linux-x64 ~/.local/bin/lab
```

Build a standalone binary from source with `pnpm build:cli` (Bun required); the output is `dist/lab` and needs no runtime installed.

Set `FLOATLAB_URL` and `FLOATLAB_TOKEN` for scripts. Otherwise run `lab` in a terminal; it asks for the URL and credentials, then stores only the URL, token, and expiry in `~/.config/floatlab/config.json` (or `$XDG_CONFIG_HOME/floatlab/config.json`). Direct commands do not ask for lifecycle confirmation; interactive commands do.

```bash
lab list
lab logs plex --limit 100
lab                 # interactive prompt
```

Direct API commands accept `--body` for inline JSON or text and `--body-file` for raw file contents. Use files for large or binary requests, for example `lab api stacks startStack --path-id STACK_ID --content-type application/x-tar --body-file stack.tar`. JSON files work with `--body-file` too. The two body options are mutually exclusive.

The web interface exposes the same commands through the command palette: press <kbd>Alt</kbd>+<kbd>/</kbd>.

## Standalone ZFS backups

[flzfs](cmd/flzfs/README.md) manages local snapshots and replicates dataset trees in either direction over SSH. Build it with `go build -o flzfs ./cmd/flzfs`. No FloatLab cluster is required.

## Import and export stacks

See the [stack and container lifecycle](pkg/run/README.md) for state transitions and the behavior of Stop, Terminate, Re-provision, and Purge.

Stop a stack before exporting, then download its project and persistent data from
the dashboard's Export action or the CLI:

```bash
lab export my-app --file my-app.tar.gz
lab export my-app --file my-app.tar.bz2 --compression bzip2
lab export my-app --file my-app.tar.zst --compression zstd
lab import --file my-app.tar.zst --name restored-app --network-pool destination-pool
```

The archive's first file is `docker-compose.yml` at the root, followed by
`floatlab-meta.toml`. Metadata version 1 records `format_version`, `exported_at`,
`stack_id`, `stack_name`, `source_node`, `source_dataset`, and available
`network_pool` and `network_addresses`. The remaining files contain the project,
including dotfiles, file-backed secrets/configs, and managed volume data. Images
and registry credentials are not bundled. **Archives contain application secrets
and data; store and transfer them privately.**

Import targets the node serving the selected API URL. It detects gzip, bzip2 or
Zstandard compression, reserves a new stack name, and queues a durable operation.
The worker creates an operation-owned ZFS project dataset, copies the staged
project, and hands it to the normal provisioner to create local volume datasets.
All persistent mounts, including read-only mounts, become project-local binds.
Source node/backup assignments and fixed network addresses are discarded; the
destination pool supplies fresh networking. Import leaves the stack **Idle** so
its configuration can be reviewed before starting. Poll the returned operation
until it succeeds before starting or exporting the imported stack.

Existing names, paths and datasets are never overwritten. Ownership is recorded
atomically in ZFS so an interrupted creation can resume safely; import requires
an updated target host daemon that confirms this ownership. Transient failures
retry through the task queue. Terminal failures discard private staging and leave
the identifiable failed stack/data for explicit removal with purge before a new
import. Repeating a request with the same idempotency key returns the same import.

Compressed uploads and expanded archives are bounded to 1 TiB, with at most
1,000,000 entries and 4 MiB per Compose/metadata file. Symlinks, hard links, special
files, duplicate/traversing paths and FloatLab private state are rejected.
Exports reject read-only host mounts outside the project, external secrets,
configs and networks; move those assets into the project first. Imports reject
interpolated mount paths, `volumes_from`, and external project file references.
Quiesce external writers as well as stopping the stack before export.

The authenticated API is `GET /api/v1/stacks/{id}/export?compression=gzip|bzip2|zstd`
and `POST /api/v1/stacks/import?name=...&network_pool=...`, with a binary request
body and `Idempotency-Key` on import. The appliance suite's `stack-archives` stage
round-trips all three codecs and checks mounted ZFS data, collision safety, and
request replay.

## External notifications

Configure HTTP webhooks, Google Chat, Home Assistant, browser Web Push, Discord,
ntfy, Telegram, Slack, Pushover, Matrix, or Apprise from notification settings.
See [notification delivery](pkg/notify/DELIVERY.md) for provider configuration,
secret handling, testing, durable retries, and browser Push requirements.

## Workload image upgrades

Choose an automatic upgrade policy for each service in the workload's **Upgrade images** tab. Use `x-fl-auto-upgrade: disabled`, `patch`, `minor`, or `major` under a service in Compose. Patch is the default. Disabled services report available updates without applying them.

Saving Compose resolves `latest` and partial version tags to the most specific equivalent version available and pins the image digest. Named tags such as `stable` keep their channel and can follow digest changes. Services running on these tags show a warning. Digests entered explicitly remain fixed.

FloatLab starts automatic upgrades from 2:30 to 3:30 AM in the primary appliance's local timezone. To change the window across the lab, run `lab api stacks setWorkloadUpgradeSettings --body '{"window":"03:00-04:00"}'`.

Each automatic upgrade uses one pre-upgrade ZFS snapshot per stack. If deployment fails, FloatLab alerts and rolls back. Rollback restores the data as of the snapshot. A failed candidate stays blocked for automatic upgrades until a new version is available.

## Installer development

See the [installer developer guide](floatlab-appliance-image/DEVELOPMENT.md) for
running the TUI in mock mode with Go, choosing test scenarios, and running checks.

## Iterating on an installed appliance

Appliances built with the development-mode support can switch the management
container and native host daemon without rebuilding the OS. Earlier appliances
need one image update to install the systemd launcher, watcher and mode command.
The mode switch is a root host command; it persists across reboots.

Build from the repository root, then load the image on the appliance:

```bash
docker build -f docker/floatlab-dev.Dockerfile -t floatlab-dev:local .
docker save floatlab-dev:local | ssh root@FLOATLAB_HOST docker load
ssh root@FLOATLAB_HOST floatlab-mode dev
```

Alternatively, build directly on the host or pull a published dev image and tag
it `floatlab-dev:local`. The build includes the current source tree, Go, Node,
pnpm, Air, Git, GitHub CLI, code-server (headless VS Code), Codex and Claude Code.
It fetches upstream Git history so commits made on the appliance can become PRs.
`SOURCE_REPOSITORY` and `SOURCE_REF` build arguments select a fork or base branch.
The image contains any uncommitted source changes present at build time; review
the build context before sharing it. Tool versions can be selected with
`CODEX_VERSION`, `CLAUDE_VERSION` and `CODE_SERVER_VERSION` build arguments.

The management UI stays on port 8080, now served by Vite with hot module reload;
Go runs behind it on container loopback port 8081 and Air rebuilds/restarts it
when Go source changes. API authentication still uses the appliance credentials.
The dashboard displays **Development mode** from the backend's reported mode.
The installed identity, encryption key, database and Raft data remain in use.

Source is seeded once into `/floatlab/system/dev/workspace`. The whole tool home
is mounted from `/floatlab/system/dev/home` with mode 0700, retaining GitHub,
Codex, Claude and editor credentials/configuration across container replacement
and reboot. Rebuilding the image does not overwrite an existing workspace;
use Git in that workspace to update its source. Failed Go builds are logged and
leave the last successful control-plane process running.

Open the editor through an SSH tunnel:

```bash
ssh -N -L 9090:127.0.0.1:9090 root@FLOATLAB_HOST
# Open http://localhost:9090 in your browser.
# On the appliance, retrieve the generated editor password:
cat /floatlab/system/dev/home/.config/code-server/config.yaml
```

Use the editor terminal, or enter the dev container from the appliance:

```bash
docker compose -f /floatlab/system/docker-compose.yml exec floatlab-control bash
gh auth login --hostname github.com --git-protocol https --web
gh auth setup-git
git config --global user.name 'Your Name'
git config --global user.email 'YOUR_GITHUB_EMAIL'
codex login --device-auth
claude auth login
```

GitHub's browser/device flow and [Codex device authentication](https://developers.openai.com/codex/auth)
work from a remote terminal. [code-server](https://coder.com/docs/code-server/guide)
is password protected and its published port binds only to host loopback. The
Vite server accepts IP access and the appliance's configured node name; for
another DNS alias, set `__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS` in the container.
The dev environment has root Docker/host access, so only trusted developers
should access it. Credentials are persistent local files, not encrypted storage.

After editing hostd, run this **inside the dev container**:

```bash
floatlab-dev-hostd
```

It builds a static Linux binary for the container's architecture, then atomically
replaces `/floatlab/system/dev/bin/floatlab-hostd`. The host's systemd path unit
restarts hostd with the host's normal ZFS/Docker/network tools and environment.
A failed build preserves the running binary. Use a native-architecture dev image;
cross-building through an emulated container does not target the host automatically.
Hostd startup networking commands still use the packaged binary; changes to boot
network initialization, systemd units, kernel or host tools require an OS image.

Review and commit selected files before opening a PR:

```bash
git diff
git add PATHS_YOU_REVIEWED
git commit -m 'Describe the change'
floatlab-dev-pr 'Describe the change'
```

The PR helper offers GitHub login if needed, pushes the current branch without
force, and opens a draft PR. It requires a clean working tree and push access to
`origin`; use a fork as origin if needed. It never stages or commits files.

Return to production on the appliance, including recovery from a broken dev build:

```bash
floatlab-mode production
floatlab-mode status
```

This restores packaged hostd and the production Compose image. It retains the
workspace, secrets and dev binary for the next dev session. It does not roll back
database migrations or workload/storage changes made by development code; take
a backup before testing changes to persistent data. A failed mode switch reports
an error and leaves the requested mode selected; rerun it or select production.

Validation: `go test ./scripts/dev-workflow` checks isolated mode/deployment
and PR behavior plus Compose merging. After building the image,
`bash scripts/dev-container-smoke.sh` tests the frontend, API, editor, tools, Go
reload and restart persistence using disposable containers and volumes, with no
appliance mounts or published ports.

## Alert commands

The interactive CLI and web command palette share these commands:

```text
alerts list active
alerts list silenced
alerts list all
alerts show ALERT_ID
alerts mute ALERT_ID 1h
alert-rules list
alert-rules show RULE_ID
alert-rules disable RULE_ID
alert-rules enable RULE_ID
alert-rules edit RULE_ID '{"condition":"cpu_usage_percent > 95","for_duration":"5m"}'
```

Alert and rule IDs support unique prefixes; rules can also be selected by their
quoted name. Tab completes actions, states, IDs, and example mute durations.
Rule listings include enabled status and per-resource evaluation states;
`alert-rules show` includes labels, observations, freshness, and evaluation errors.
Use `alerts list all` to see active, muted, and resolved incidents with their rule IDs.

Muting accepts positive whole minutes, hours, or days (`30m`, `1h`, `1d`). It
silences the current incident's notifications until that deadline while evaluation
and recovery continue. New notifications for the same incident inherit the mute.
After expiry, an unresolved incident appears active again. A new incident after
recovery has its own identity and is not muted. Disabling a rule stops its
evaluation and resolves its incidents on the next evaluator tick. JSON edits are
partial updates; omitted settings are preserved and the server validates changes.

## Appliance updates

See [release readiness](plans/RELEASE_READINESS.md) for the proposed component pairing, upgrade limits and outstanding appliance checks.

Management and host updates are coordinated by the local host daemon. From the
CLI or web command palette, select a node and an immutable release:

```text
update management releases my-node
update management start my-node manage-v1.2.3
update management status my-node
update host releases my-node
update host prepare my-node host-v1.2.3
update host status my-node
update host activate my-node OPERATION_ID
update host commit my-node OPERATION_ID
```

Add `--upstream owner/repo` to `releases`, management `start`, or host `prepare`
to use another GitHub repository for that command. Management images come from
the selected release manifest; host artifacts come from the selected release.
The default remains `floatlab-hq/floatlab-core`. For example:

```text
update management releases my-node --upstream my-org/floatlab-core
update management start my-node manage-v1.2.3 --upstream my-org/floatlab-core --skip-dry-run
update host prepare my-node host-v1.2.3 --upstream my-org/floatlab-core --skip-dry-run
```

`--skip-dry-run` bypasses the isolated preflight trial for that transaction.
It still validates manifests and compatibility, takes rollback snapshots, and
checks production health. Only use an upstream whose artifacts you trust.
The root `floatlab-hostd update` commands accept the same flags.

Management updates first test an isolated clone, then stop production, take a
fresh rollback snapshot, and upgrade its existing datasets. Failure restores
the snapshot and previous services. Preflight requires 2 GiB of
available memory: four services capped at 384 MiB each, plus 512 MiB of host
headroom. Test containers cannot swap beyond those caps; a candidate that exceeds
its budget fails preflight while production remains running. The default ZFS ARC
budget reserves memory for management and updates at boot; explicitly configured
ARC limits are preserved and still need to leave sufficient available memory.
The API can disconnect during maintenance;
hostd continues the transaction. Host activation reboots the appliance. An OS
trial requires explicit commitment; rebooting an uncommitted trial returns to
the previous OS and restores its management checkpoint.

Use `update management|host rollback my-node OPERATION_ID` for recovery and
`update management|host cleanup my-node OPERATION_ID` for supported cleanup.
Rollback discards post-checkpoint management state and telemetry; it does not
undo changes already made to workloads. A root host recovery command is also
available through `floatlab-hostd update --help` when the API is unavailable.

These paths require an update-capable baseline. Host activation additionally
requires a qualified source/target Docker transition in its release metadata;
unqualified transitions are rejected. Real appliance boot, isolation, and
rollback acceptance remains required before enabling a release for production.
See the [RFD-0011: Management Stack Self-Updates](rfd/rfd-0011.md) and
[RFD-0013: Host and OS Self-Updates](rfd/rfd-0013.md) for recovery rules and acceptance
tests.

## Development VM

VMs use the release installer ISO, private TOML answers with bcrypt password hashes,
and a blank UEFI disk. Host libvirt must be running and accessible to your user.
Export an answers file with Ctrl+E on the installer's Review screen, then run:

```bash
nix develop -c env LIBVIRT_URI=qemu:///system scripts/create-floatlab-vm.sh /path/to/floatlab-answers.toml
```

Review the exact disk IDs in the answers before reuse. The VM disk is
`/dev/disk/by-id/virtio-floatlab-zfs`. Existing domains and volumes are never replaced.
The installer verifies the installation, reboots into the installed OS, and starts
management services. Find its address using the guest agent:

```bash
nix develop -c virsh --connect qemu:///system domifaddr floatlab-dev --source agent
```

The API is at `http://<VM-IP>:8080`; sign in with the credentials used to generate
the answers. To create disposable hosts and run real workload acceptance:

```bash
nix develop "path:$PWD?dir=floatlab-appliance-image" -c env FLOATLAB_INTEGRATION=1 go test -count=1 -timeout 12h -v ./integration
```

The suite generates private answers for each VM, installs through the normal installer,
and requires a completed installation booted from disk before running workloads.
It removes its owned domains, disks, and answers media after the run. It requires KVM;
ordinary CI Go tests skip these appliance scenarios unless explicitly enabled.
See the [unattended installation guide](floatlab-appliance-image/README.md#unattended-installation).

Use the failover labels to run the two- and three-node appliance scenarios.

```bash
nix develop "path:$PWD?dir=floatlab-appliance-image" -c env FLOATLAB_INTEGRATION=1 go test -count=1 -timeout 2h -v ./integration -args '-ginkgo.label-filter=FailoverTwoNodes || FailoverThreeNodes'
```

### FloatLab Raft - Distributed Consensus Algorithm

The raft algorithm is used to achieve distributed locking, to ensure that only one application instance
can be running ona single note at one time.

### FloatLab Scheduler - Task Scheduler

This scheduler is used for many core tasks:
- Managing container data replication and backups via ZFS Replication (zfs send/recv)
- Starting and stopping containers on a repeating schedule (like a built-in cron)
- Monitoring the health of containers, restarting if required, and updating scheduler

### FloatLab Control - Management API for Web UI 

This is the main API that is by the Web UI SPA to manage your FloatLab.

### FloatLab Compose

FloatLab reads each published stack's desired configuration from its project
dataset at `/floatlab/<stack>/docker-compose.yml`. The API writes that file, and
start uses it for the next deployment. Use the stack move operation for placement
changes. The stack's `.floatlab/state.sqlite` tracks managed file publication.

On migration, a project file that differs from the previously authoritative
database copy is preserved in `.floatlab/compose-before-cutover-*.yml`. After
publication clears the old copy, management binaries that predate file authority
reject the updated workload schema. Lab peers continue to receive compatible
read-only copies for offline recovery.

Use `x-fl-stack.nodes` to declare placement and snapshot retention by registered
node name. A stack policy has exactly one primary, at most one secondary, and
any number of backup nodes.

```yaml
x-fl-stack:
  nodes:
    alpha:
      type: primary
      snapshots: "h/8"
    server2:
      type: secondary
      snapshots: "h/48"
    archive:
      type: backup
      snapshots: "h/48 d/60 2w/26"

services:
  app:
    image: nginx:alpine
    volumes:
      - type: bind
        source: ./data
        target: /data
        x-fl-snapshot:
          alpha: "h/24"
          archive: "d/90"
```

Writable managed mounts inherit each node's schedule. The primary keeps local
snapshots, and the secondary and backup nodes receive replicas on their own
schedules. Omit a node's `snapshots` field to leave it unscheduled. A mount's
`x-fl-snapshot` replaces the primary schedule when given a string, or replaces
only the listed nodes' schedules when given a mapping. An empty string clears
an inherited schedule.

Schedules are space-separated `<interval>/<keep>` tiers with time units
`m`, `h`, `d`, `w`, `mo`, and `y`. For example, `h/8` keeps an
eight-hour window of hourly snapshot buckets. Scheduling uses UTC.

`x-fl-stack` also supports `failover.mode` (`manual` or `auto`),
`failover.auto_trigger_after` (default `120s`), and `storage.pool`
(default `floatlab` when creating a stack through the management API). Other top-level extensions are `x-fl-network-pool`,
`x-fl-health-timeout`, and `x-fl-alert-rules`. Services support
`x-fl-auto-upgrade` and `x-fl-one-shot`, and writable long-syntax mounts can
set `x-fl-recordsize`, `x-fl-compression`, and `x-fl-quota`.

This pre-release change requires updating old Compose files to the new schema.
If a registered node is renamed, update its name in the affected Compose files.

#### Installing catalog apps

In **Container Apps**, choose **Add app** → **Install app**, select an app from the
[FloatLab catalog](https://github.com/floatlab-hq/floatlab-apps), and choose
the target node. FloatLab provisions and starts the app as a regular workload.
**Private IPv6** is always enabled. Leave **External IP** unchecked to keep
the app’s ports private to lab hosts and authorized callers. To publish
ports, check **External IP** and select a pool on the target node. An eligible
host default is preselected. FloatLab saves the pool name in Compose and
allocates an IPv4 address when provisioning the app.
Search the catalog by app name, description, or category.

#### Importing catalog templates

Call `compose.SanitizeCatalogTemplate` from Go or build the standalone importer
with `go build ./cmd/floatlab-catalog-sanitize`.

```sh
floatlab-catalog-sanitize example-app < upstream-compose.yml
```

The command writes the sanitized Compose to stdout. Exit status `2` means the
catalog entry was skipped, with the reason on stderr. Exit status `1` indicates
a usage or I/O error.

The sanitizer accepts image-based Compose on the default project network and
converts declared mounts to project-relative directory binds such as
`./hugo-project:/project`. These directories start empty, including those
converted from named volumes. Published templates preserve `x-casaos` metadata. When
installing, FloatLab drops the catalog metadata and supplies the workload name,
placement, and storage settings.
Templates that mount the Docker socket are skipped.

Direct references such as `TZ=$TZ` are supported for `TZ`, `PGID`, and `PUID` in
service environments. The installer resolves them from the management service
environment on the selected node. An unset variable resolves to an empty string.

To regenerate the catalog from upstream Git checkouts, pass the official source
first. The first compatible template for each app ID is published. The output
directory must be new and contains the templates, index, skip report, and
upstream licenses.

```sh
floatlab-catalog-sanitize --catalog generated-catalog /path/to/CasaOS-AppStore /path/to/zimaos-apps
```

### FloatLab Net - Networking Management

FloatLab manages host interfaces and IP reservations. New 0.6.0 labs also
create a [direct WireGuard host mesh](plans/MULTI_NODE_LAB_OPERATIONS.md#wireguard-host-mesh)
with a persistent IPv6 address for each enrolled host.

Every new stack receives a private IPv6 /80. Upgrades leave existing stacks
unchanged. Find a new stack's stable service address
in **Containers → Private IPv6**, or run
`lab api stacks getStackStatus --path-id STACK_UUID`. The status includes
`private_ipv6`, `private_prefix`, `private_ports` and `private_network_status`.
A stopped stack retains its allocation. After a move, reconnect using the same
address once the new owner reports `ready`.

For private-only services, declare `expose` and omit `ports`. No IPv4 pool is
required. For example, this destination accepts connections from enrolled hosts
and the selected caller app on TCP 80.

```yaml
x-fl-stack:
  nodes:
    alpha: {type: primary}
  network:
    allow_from: ["8e3e1425-c55e-46fc-b120-a9c23797d099"]
services:
  web:
    image: nginx:alpine
    expose: ["80"]
```

Use **Edit Compose → Private network access** to select caller stacks and
**Save & Apply** to update the policy. An empty list allows only lab hosts.
Use square brackets around a literal IPv6 address in URLs, for example
`http://[fd12:3456:789a:7c02:1::1]/`. A mapping such as `ports: ["8080:80"]`
also publishes on private port 8080. Its existing IPv4 listener stays public
and requires an eligible IPv4 pool. Private access rules do not restrict it.

Hostd uses the existing mesh links. Inspect `overlay.peers` in the node network
settings for handshake timestamps and stack status for unhealthy backends or
port conflicts. Standalone hosts and labs without WireGuard metadata support
local access only. See [RFD 0012](rfd/rfd-0012.md) for allocation and routing.

### FloatLab Watch - Monitoring and Alerting

See the [management alert rule catalogue](internal/control/ALERT_RULES.md) for
proposed rules, evaluator behaviours, telemetry gaps and acceptance scenarios.

FloatLab Watch is a component that monitors the health of your nodes, containers, and allows for streaming and 
searching container logs.
Alerts need to cover the following scenarios:
- Disk space thresholds
- zfs pool space thresholds
- zpool status - scrub result
- zpool disk faults
- RAM utilization thresholds
- CPU utilization thresholds
- container replication lag
- container backup lag

### FloatLab Auth - Authentication and Authorization

- Issue JWT Tokens via OIDC/OAuth2
- Role-based access control scopes
- User Management

### FloatLab Config 

All the configuration that needs to be stored and distributed to all nodes in the FloatLab 

The data here will be stored using rqlite or dqlite. See more in the [FloatLab Config](./pkg/config/README.md) package.

### FloatLab Connect

FLoatLab connect provides a stable and secure way for all of your FloatLab nodes to communicate with each other, including
operating the raft protocol, replicating the configuration database, and potentially tunneling container traffic between nodes

### CLI workflow and Caddy end-to-end test

```bash
floatlab create web --file compose.yaml --start
floatlab list
floatlab list web
floatlab config web
floatlab stats web --range 1h
floatlab logs web caddy --limit 100
floatlab exec web caddy -- caddy version
floatlab exec web caddy -- sh -c 'printf hello; printf error >&2; exit 7'
```

File creation uses node assignments in the Compose file; omit `--primary` and `--secondary`. Editor-based creation and editing remain available. Interactive validation failures display the error and ask **“Edit and try again?”**; declining cancels without saving. Direct commands never prompt for a validation retry. Lifecycle requests are asynchronous; check `list` or `info` for completion.

`exec` accepts a container service name, container name, or ID. It runs argv directly, separates stdout and stderr, and returns the command's exit status. Capture is bounded to 60 seconds and 1 MiB combined output. Docker does not provide an exec-kill endpoint: a command can continue inside the container after capture times out or disconnects. Interactive shell attachment and stdin are outside this command's scope.

Install workspace dependencies with `pnpm install --frozen-lockfile`. The CLI workflow is included in the Go integration suite described below; select it with `-args -ginkgo.label-filter=cli-caddy`.

Hostd forwards metrics and logs for FloatLab containers every five seconds to the local VictoriaMetrics and VictoriaLogs endpoints. Set `FLOATLAB_NODE_ID`, `FLOATLAB_VMETRICS_URL`, and `FLOATLAB_VLOGS_URL` in its environment for another deployment. The core Compose files expose these endpoints only on loopback. Log polling currently captures at most 1000 lines and 1 MiB per container per pass; higher-volume workloads need continuous log forwarding.

### Appliance integration suite

All integration appliances run with **3584 MiB RAM (3.5 GiB)**, including instrumented management and host-upgrade candidates. This is the standard test configuration; there is no separate low-memory variant. Existing sandbox memory limits and OOM checks remain enforced.

Install workspace dependencies, ensure the host has KVM and a running libvirt system daemon, then run outside any sandbox that hides `/dev/kvm`:

```bash
nix develop "path:$PWD?dir=floatlab-appliance-image" -c env FLOATLAB_INTEGRATION=1 \
  go test -count=1 -timeout 12h -v ./integration
```

The Ginkgo suite creates disposable UEFI appliances through the pure-Go libvirt RPC client over `/var/run/libvirt/libvirt-sock`. It requires Go, Nix, Docker, Bun, pnpm, xorriso, and image-pull access; neither `virsh`, `virt-install`, libvirt headers, nor C bindings are required by the runner. Docker/rqlite package checks execute inside appliances too. Ordinary `go test` leaves appliance execution disabled.

The `catalog-gui` stage uses Playwright to install MariaDB with and without **External IP**. It verifies that the private app has no external IPv4 allocation. For the published app, it checks the database greeting on the assigned IP before and after changing the port from 3306 to 3307 in **Edit Compose**. Install Chromium with `pnpm exec playwright install chromium` or set `FLOATLAB_CHROMIUM` to a compatible Chrome or Chromium executable.

Select scenarios with `-args -ginkgo.label-filter=multi-node` (or `Lab`, `Replication`, `BackupRestore`, `single-node`, `cli-caddy`, `catalog-gui`, `management-update`, `host-update`, `docker`, `rqlite`). The multi-node table gives each entry fresh appliances and ordered narrative stages. Single-node stages retain their shared appliance. Independent scenarios run serially, and a failed stage skips its dependent stages without retrying it.

Run these five scenarios together to check the four coverage targets on disposable appliances.

```bash
nix develop "path:$PWD?dir=floatlab-appliance-image" -c env FLOATLAB_INTEGRATION=1 \
  go test -count=1 -timeout 2h -v ./integration -args \
  '-ginkgo.label-filter=component-integration || app-catalog || compose-apply'
```

The [coverage check](integration/path_coverage_test.go) requires at least 80% statement coverage in **each** of five files. It measures the installer service, catalog sanitizer, Compose apply worker, failover detector and failover sequence separately. The check uses the merged profile and only evaluates files whose contributing scenarios passed. For the Compose apply worker, both `worker` and `compose-apply` must pass in the same run. Missing counters fail the check.

The installer test stages a generated image in temporary directories with disk and service commands isolated. The failover test runs SQLite and local IPC peers with simulated host actions. The worker test uses a private durable queue, hostd and a temporary ZFS dataset. The installed API tests exercise live Compose changes, rollback and catalog installation. The catalog scenario requires Git on the runner. It publishes a local fixture with the instrumented catalog CLI and stages it under `/run/floatlab/integration-catalog` for the instrumented control service. Release builds retain the upstream catalog.

The runner builds and reuses instrumented artifacts. Set `FLOATLAB_APPLIANCE_ISO` to reuse an instrumented ISO; ordinary production ISOs fail the coverage preflight. Host-upgrade artifact reuse requires both `FLOATLAB_HOST_TEST_ISO` and `FLOATLAB_HOST_TEST_CANDIDATE`. External `API_URL`, `VM_NAME`, and `VM_SSH` targets are no longer supported.

Reports are written to a unique `floatlab-reports-*` directory under `/tmp`, or under `FLOATLAB_REPORT_DIR`. They include Ginkgo JSON, JUnit XML, guest diagnostics, resource identifiers, endpoint evidence, raw Go coverage, a merged `coverage.out`, and `coverage.html`. Coverage is collected before teardown and checkpointed before planned power interruption. Failed runs retain any coverage that could be collected. Set `FLOATLAB_KEEP_VM=1` to retain owned infrastructure for debugging. SIGKILL or host failure can leave resources behind; use the recorded identifiers for recovery and cleanup.

Ordinary workload setup, payload access, and cleanup use FloatLab's API or CLI. Upgrade persistence proofs use managed stacks; host activation/commit/cleanup and management rollback/cleanup use authenticated update endpoints. Empty IPv6 prefix pools can be deleted with `DELETE /api/v1/network/pools/{id}`; resolved alerts and their linked notifications can be deleted with `DELETE /api/v1/alerts/{id}`. Active alerts and allocated prefix pools reject deletion. Both methods are included in the generated CLI commands and API types. Alert reads expose `kind` and the exact current monitoring `resource`; that resource is nullable and is not a historical resource record after resolution.

Privileged test controls remain outside the product API: VM creation and teardown, network/power/process failures, corrupt EFI and interrupted streams, retention-history and stopped-parent-dataset rollback fixtures, and independent storage/database/kernel observations. Local unpublished upgrade artifacts still require guest staging/start fixtures because production release-distribution and qualification checks remain enforced; the suite does not replace the installed hostd binary. Multi-node API calls use guest-local HTTP through the guest agent so deliberate NIC partitions do not disconnect the test controller. Intentionally retained workload data stays on its disposable VM until teardown; a general retained-dataset purge API requires durable ownership tracking before it can safely support reused dataset names.

Endpoint evidence distinguishes successful execution from safety rejections and outstanding multi-node requirements. Filtered runs do not claim complete endpoint coverage. Statement coverage combines the instrumented FloatLab control and hostd processes, guest package tests and catalog publisher. It excludes third-party services. Release builds remain uninstrumented.

The suite preserves workload networking, persistence, snapshot and Compose recovery, upgrade rollback, independent SSE subscribers, alert ingestion, service restarts, lab enrollment and partition recovery, replication resume, backup restore, and installed UEFI upgrade checks. Run the full command twice consecutively when qualifying repeatability. Passing local upgrade fixtures does not qualify other published Docker/rqlite transitions or physical watchdog behavior.

Snapshot recovery is now `POST /api/v1/stacks/{id}/snapshots/{snapshotId}/restore`. `POST /api/v1/stacks/{id}/restore` performs failback to the primary. Clients of the old snapshot recovery path must migrate. Management requests require an administrator token, except login, public health routes, and the internal metrics webhook; deployments must restrict webhook ingress to trusted alert producers.

## Initial lab setup

The dashboard shows informational **Lab setup** alerts after a lab is created. Invite a second host to use as a destination for app backups. Invite a third voting host so the lab can keep quorum if one host is unavailable. Pending and removed members do not count toward either alert.

Open **DNS settings** on the host that should serve the management hostname. Choose Cloudflare or DigitalOcean, enter the public DNS zone and a hostname in that zone, and supply an API token with permission to read the zone and manage its DNS records. Set an A or AAAA record for the hostname, or resolve it to the host's address through LAN DNS.

FloatLab rotates `_floatlab.<domain>` daily in UTC with a TTL of 3600 seconds and verifies the TXT value through `1.1.1.1` and `8.8.8.8`. The DNS alert clears once both resolver checks and the Let's Encrypt DNS-01 certificate are ready. Management HTTPS uses TCP 8443 and the existing local HTTP recovery address remains on TCP 8080. On older appliance installations, expose TCP 8443 in the installed Compose definition and allow it through the host firewall before using the HTTPS address.

## Adding nodes to a lab

Enrollment is part of the main `lab` CLI and [management API specification](api/openapi/openapi.yaml), with its endpoints defined in [lab.yaml](api/openapi/lab.yaml). The first appliance initializes a single-node lab. Add another empty appliance through an invitation:

1. Against an existing member, run `lab lab invite` (`POST /api/v1/lab/invitations`). The returned invitation is single-use and expires after 15 minutes.
2. Against the joining appliance, run `lab lab join '<request-json>'` (`POST /api/v1/lab/join`). Supply the complete invitation object plus the joining appliance's reachable addresses:

   ```json
   {
     "invitation": {
       "lab_id": "<from invitation>",
       "bootstrap_url": "<from invitation>",
       "token": "<from invitation>",
       "fingerprint": "<from invitation>",
       "expires_at": "<from invitation>"
     },
     "peer_url": "https://192.0.2.20:9443",
     "raft_address": "192.0.2.20:4002",
     "rqlite_address": "192.0.2.20:4001"
   }
   ```

3. Check `lab lab members` and `lab lab status` (`GET /api/v1/lab/members` and `GET /api/v1/lab/status`).

On a new 0.6.0 lab, active members automatically get a WireGuard link to each
other. Check **Lab membership → Members** for their IPv6 addresses. The
[mesh operations guide](plans/MULTI_NODE_LAB_OPERATIONS.md#wireguard-host-mesh)
covers UDP access, verification and stack routing.

Select the target appliance with `FLOATLAB_URL` and authenticate with that appliance's administrator session or `FLOATLAB_TOKEN`. The first `lab` in these shell commands is the executable; in its interactive prompt or the web command palette, enter `lab invite`, `lab join …`, `lab members`, or `lab status`. The dashboard's Add host action opens `lab invite` in the same palette.

The joining appliance must have no workloads or retained recovery material; existing labs cannot be merged. Enrollment installs lab credentials, joins the configuration database as a non-voter, waits for local catch-up, then promotes the node to a voter and marks it active. Joining adopts the destination lab's administrator accounts. `POST /nodes` creates an inventory record only; use the enrollment endpoints to add a lab member.

The same operations are available through the CLI's generated API commands, including `lab api lab createLabInvitation` and `lab api lab joinLab --body-file join.json`. No separate enrollment utility is required.

### Manual failover after a primary failure

Nominate a secondary and configure replication of every writable mount to it before a failure. Same-stack takeover requires the primary to have published startup protection support from an updated appliance OS. From a reachable appliance, choose **Fail over** on the stack or use the CLI.

```sh
lab failover preview my-app
lab failover trigger my-app --primary-fenced --recovery-point RECOVERY_POINT
```

The preview reports the newest verified recovery point common to all writable mounts and the time that has elapsed since it was taken. Writes made after that point may be lost. Power off the primary or otherwise prevent it from running the workload before confirming `--primary-fenced`.

- In a lab of three or more active members, the nominated secondary commits ownership through the lab quorum before it starts the original stack. A published service takes a new address from the destination's pool. Keep the former primary fenced until it can reach a member with the new ownership record. Its old registration and datasets are retained. Reconcile them before moving the stack back, or nominate a clean secondary and replicate to it.
- In a two-node lab, pass `--name my-app-recovery` to start an independently named clone. A published service uses a new IP from the destination's pool and the destination host's MAC. The original remains assigned to its primary.

Use `--network-pool POOL` to select an eligible destination pool for published ports. Use a FloatLab-managed published address for failover. Compose projects with external networks or fixed MAC addresses require a separate recovery procedure. To check progress, run `lab api stacks getOperation --path-operation-id OPERATION_ID` with the returned operation ID.

At appliance boot, FloatLab gives other lab members 10 seconds to come online. It checks recorded ownership and peer container status and probes known LAN addresses for responding MACs. If it finds no remote copy or owner and the addresses are quiet, the appliance can resume its existing workload according to its Docker service restart policies, even with every other member unreachable. It stops a local copy if it later learns that ownership changed. Keep a former primary fenced if it is isolated from the ownership record or has rolled back to a release without startup protection.

## CLI shell completion

The CLI and live command palette share modular definitions in [`api/opencli/`](api/opencli/README.md). Autocomplete scripts are bundled in the `lab` binary; no separate download is needed.

```sh
lab install-autocomplete bash
lab install-autocomplete fish
lab install-autocomplete ps1
lab install-autocomplete nu
```

Omit the shell to use `$SHELL` (or PowerShell when `PSModulePath` is set). Restart your shell after installing. The command works offline without a FloatLab session and can be run again after upgrading `lab`.

Bash uses `~/.bashrc`; Fish uses `$XDG_CONFIG_HOME/fish/completions/lab.fish` (default `~/.config/fish/completions/lab.fish`). PowerShell queries `pwsh` for its current-user, all-hosts profile, and Nushell queries `nu` for `config.nu`, so those shells must be on PATH. Installation updates only the marked FloatLab block and preserves the rest of each file. Nushell chains the previous external completer for other tools; external completion must be enabled.

`lab completion <bash|zsh|fish|powershell|nushell>` still prints a script for manual setup. Zsh users can run `source <(lab completion zsh)` after `compinit` in `~/.zshrc`.

Static commands, options, and choices work offline. Live stack/node/container suggestions use `FLOATLAB_URL`/`FLOATLAB_TOKEN` or the saved session. Completion never prompts for credentials or changes state; missing/expired credentials, authorization failures, and requests taking over one second simply produce no live suggestions. PowerShell completion works with the existing Linux/macOS binaries; no Windows binary is supplied.

The scripts call `lab completion resolve --shell <shell> --index <n> -- <words...>`. Words exclude the executable and include the current partial or empty word; the index is zero-based. Output is shell-specific, intended for the shipped adapter. No shell evaluates suggestion text as code. FloatLab completion ends at `exec … --`.

Maintainers: run `pnpm commands:generate` after changing modules, `pnpm commands:check` to validate them, and `pnpm commands:coverage` for the report-only OpenAPI mapping report in `dist/command-coverage/`. See the contract README for metadata and mapping rules.
