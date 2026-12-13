# FloatLab release readiness

Reviewed 13 December 2026 against the full project at `b959a3c` plus the local release changes.

**Hold production publication.** The next feature release pairs host and management 0.6.0 for a fresh installation. The checked-in [ISO lock](../releases/iso.lock.json) still identifies the published 0.5.0 pair. Do not use it to label a new installer as containing the new components.

## Compatibility and rollout

The [host notes](../CHANGELOG-host.md#060) and [management notes](../CHANGELOG-manage.md#060) describe the 0.6.0 changes. The release tooling can extract both entries. No tags or releases were created during this review.

Management needs the new `compose.stop` host command for stopping and removing stacks. The [management range](../pkg/release/compatibility.json) excludes older hosts. Host 0.5.0 lacks that command, and management 0.5.0 excludes host 0.6.0. Neither component can go first in a direct in-place transition. A supported upgrade for existing installations needs a separately tested bridge or migration plan. Keep the [host transition list](../releases/host-compatibility.json) empty until forward and reverse testing passes.

| Priority | Owner | Exit criteria |
| --- | --- | --- |
| Before a fresh-install release | Appliance QA | Run the [full appliance suite](../README.md#appliance-integration-suite) twice consecutively on the final revision. Retain each run's JUnit, Ginkgo, endpoint, coverage and guest reports. Investigate skipped scenarios and require complete endpoint evidence. |
| Before a fresh-install release | Networking owner | On the matched 0.6.0 pair, verify two- and three-node enrollment, peer IPv6 reachability in both directions, key and address retention on reboot, convergence after partitions, route withdrawal and lost-quorum quarantine. Verify installed firewall rules and confirm legacy labs keep their original transport. |
| Before a fresh-install release | Storage and workload owners | Verify stop, restart, terminate, re-provision and purge on real ZFS. Check mounted data after re-provisioning, retained backup history after purge, interrupted replication and restore, stale destination generations, and fenced failover with two and three nodes. See [RFD 0002](../rfd/rfd-0002.md#release-validation) and [RFD 0004](../rfd/rfd-0004.md). |
| Before claiming appliance recovery | Storage and management owners | Restore an off-node backup to a replacement appliance with the original source unavailable. Verify workload data, Compose files, configuration databases, identity and credential keys. Verify disk and ZFS metrics arrive under the replacement node's identity. |
| Before publishing an installer | Release engineering | Verify the intended versions, Git revisions and changelogs. Publish approved host and management artifacts first, then regenerate the lock from both manifests. Verify the final ISO and boot it offline. Check all four service images and the installed versions. Follow [tagged releases](../floatlab-appliance-image/README.md#tagged-releases). |
| Before advertising management updates | Management owner | Qualify standalone rqlite 8.26.0 against the exact source and candidate images. Capture sandbox isolation, memory peaks, rollback to the old database snapshot, restart suppression, power loss and cleanup evidence under [RFD 0011](../rfd/rfd-0011.md#validation-and-limits). |
| Before enabling host activation | Host owner | Exercise installed UEFI staging, trial, commitment and fallback against the same persistent Docker data root. Record engine versions and storage configuration for each source and target. Test every EFI system partition and qualify watchdog recovery on supported hardware under [RFD 0013](../rfd/rfd-0013.md#acceptance-criteria-and-implementation-dependencies). |

Ordinary CI compiles the appliance tests. It does not boot the guests. A green build alone cannot close these items. Instrumented development images exercise the harness but cannot establish a supported published transition.

## Local verification

| Area | Evidence from this review |
| --- | --- |
| Backend and CI | Go vet and race tests passed for the core packages, commands, OpenAPI and integration harness. Release tooling, installer checks, tag validation and workflow lint passed. The three Linux appliance test binaries compiled with CGO disabled. |
| Web and CLI | 576 UI, 68 client and 22 CLI tests passed. Type checks, lint, Storybook, generated contracts and all five shell adapters passed. The command coverage report maps 139 of 139 API operations. This measures command availability, separate from exercising the endpoints on an appliance. |
| Host mesh | Tests in isolated Linux network namespaces passed real WireGuard handshakes, bidirectional IPv6 ping over both IPv4 and IPv6 underlays, link repair, recovery quarantine and peer revocation. Enrollment and restart tests passed with local TLS and SQLite. The installer boot configuration check and the mesh test ISO manifest verification passed. |
| Three-host mesh | A focused run on three newly installed UEFI guests passed in 951.98 seconds including the instrumented image build. All six directions passed key, address, route and IPv6 connectivity checks, including after reboot and a healed partition. Both survivors withdrew the removed host's route and the excluded host could no longer ping the first survivor. This was a development image on an IPv4 LAN. |
| Lab scenarios | All five scenarios selected by `-ginkgo.label-filter=Lab` passed in 1,099.80 seconds on a second set of guests using the same verified development ISO. This covered enrollment, certificate rotation, local workloads during isolation, two- and three-node reconnection, reboot, removal and fenced lost-quorum recovery. The other 26 scenarios were filtered out. The additional negative ping checks for every survivor were added to the suite after this run started. Repeat them on the release pair. |
| Management | The local 0.6.0 image served the expected API version, homepage, JavaScript and CSS with pinned rqlite. All four Linux and macOS CLI targets built. The Linux x64 executable reported 0.6.0 and its Bash completion matched the checked-in file. |
| Host and installer | The local 0.6.0 host archive and EFI checksums matched the generated manifest. The local build reports an unknown Git revision. Five Nix checks passed for the live OS, ZFSBootMenu EFI, installer answers, ZFS memory and power settings. The earlier development ISO passed all eight payload checksums, external manifest comparison, image identity and Compose checks. |
| Installed UEFI guests | Four of four selected scenarios passed in 716.79 seconds on two disposable 3.5 GiB appliances. The other 27 scenarios were filtered out. The instrumented ISO predates the final host changes and 0.6.0 metadata. |

The focused run used the Ginkgo filter `docker || container-management || stack-archives || persistence-recovery-rollback`. Both Docker guest checks passed. The runner now requires the full number of selected guest checks. The single-node guest verified stop and restart, the purge tombstone, three archive formats, snapshot data and Compose recovery, failed workload upgrade rollback, service restarts, ZFS usage, stopped dataset rollback and retained data after termination and re-provisioning. This run did not exercise host OS or management self-updates.

### Integration coverage for the four priority areas

On 13 December 2026, all five new scenarios passed together in 471 seconds on two disposable UEFI guests. The [appliance suite](../README.md#appliance-integration-suite) now checks an 80% statement coverage floor per file. The baseline includes the original run at `905de92` and its follow-up runs. The new column uses only the single filtered run with the local test changes.

| File | Baseline statements hit | New statements hit | Coverage |
| --- | ---: | ---: | ---: |
| `internal/worker/compose_apply.go` | 0 / 246 | 203 / 246 | 82.5% |
| `pkg/compose/catalog.go` | 0 / 201 | 195 / 201 | 97.0% |
| `internal/installer/service.go` | 0 / 440 | 375 / 440 | 85.2% |
| `internal/failover/detector.go` | 0 / 44 | 38 / 44 | 86.4% |
| `internal/failover/sequence.go` | 1 / 118 | 97 / 118 | 82.2% |

The installed API exercised a locally published catalog and live Compose edits, including rollback. Worker recovery used hostd and ZFS. The installer used temporary storage and substitutes for disk and service commands. Failover used SQLite and Unix sockets with simulated host actions. Real disk installation and multi-host fencing still need independent release evidence.

A separate filtered run passed `cli-caddy`, `documented-management` and `management-update`, including rollback. Neither filtered run counts toward the two full release runs.

## Standards

| Finding | Disposition |
| --- | --- |
| [Login](../ui/src/components/LoginForm.vue) lacked the [second factor](../api/openapi/auth.yaml) needed for enrolled users. | Fixed. Operators can use an authenticator or a single-use recovery code. Regression tests and Storybook examples cover login. |
| Polling could redirect an open [update confirmation](../ui/src/components/dashboard/ApplianceUpdates.vue) to another transaction. | Fixed. A change in operation, state or release now cancels the confirmation. Tests cover changes while a confirmation is open. |
| Host rollback wording omitted consequences and the UI lacks some [host status details](../rfd/rfd-0013.md#interfaces-and-operator-workflow). | Partly fixed. The UI distinguishes clearing staged boot selection from rebooting a trial. Host and UI owners still need to expose installed, staged, running and committed versions and individual health checks. |
| [Dashboard placement](../ui/src/dashboard/live.ts) repeats the primary versus backup selection. | Maintenance suggestion. Derive the active and standby host IDs once, retaining the existing failover mapping tests. |

## Spec

| RFD | Review result and remaining work |
| --- | --- |
| [0001](../rfd/rfd-0001.md) | Use the RFD process for architectural changes. Draft proposals remain separate from release commitments. |
| [0002](../rfd/rfd-0002.md), [0008](../rfd/rfd-0008.md) | The backup path uses compact snapshot names. Manual replication now validates destinations and queues snapshots and transfers in one transaction. An unknown dataset no longer triggers a whole-stack backup. The storage changes guard resume state, target generations, clone origins and restore tree membership. Complete historical Compose, project asset and image capture remains in the [protection plan](STACK_PROTECTION_PLAN.md). Keep replication suspended while running on a failover node until source ownership transfer is defined. |
| [0003](../rfd/rfd-0003.md), [0004](../rfd/rfd-0004.md) | Compose projects remain host-pinned with operator-confirmed failover. The appliance checks now distinguish create-only `Idle`, explicit `Stopped`, retained `Terminated` and the `Purged` tombstone. |
| [0006](../rfd/rfd-0006.md), [0007](../rfd/rfd-0007.md) | Measure steady-state and burst RSS against the metrics and logging budgets. Installed Compose keeps 90 days of metrics versus the 30-day sizing model. Hostd forwards journald directly to VictoriaLogs. Verify the collector under interruption and review the retention difference before changing existing data retention. |
| [0009](../rfd/rfd-0009.md) | Replication history now uses the worker's first start time and original source. Per-attempt progress, confirmed recovery-point evidence, missed schedules, SMART and detailed vdev health remain incomplete. See [collector gaps](../internal/control/ALERT_RULES.md#input-gaps-and-implementation-reach). |
| [0010](../rfd/rfd-0010.md), [0012](../rfd/rfd-0012.md) | Draft and prediscussion respectively. The [direct WireGuard host mesh](MULTI_NODE_LAB_OPERATIONS.md#wireguard-host-mesh) is implemented for new labs. Existing labs keep their transport. Stack /80s, route movement, service migration, OIDC ingress, Headscale and relays remain outside this release. |
| [0011](../rfd/rfd-0011.md), [0013](../rfd/rfd-0013.md) | The management smoke test checks the pinned database and running version. The ISO lock rejects mismatched service images. Exact-release rollback evidence and enforcement of appliance acceptance in the publication workflow remain open. |

Four standards findings included a risk of confirming the wrong update. Of seven RFD groups reviewed, five raised implementation or qualification findings, with recovery and rollback evidence the largest outstanding risk.
