# FloatLab UI

The live Vue dashboard and component gallery live in the core pnpm workspace.

Run `pnpm install` from the repository root, then `pnpm --dir ui dev`.
Sign in with the backend administrator credentials. If two-factor authentication
is enabled, enter the six-digit authenticator code or select **Use a recovery
code** to enter a single-use code. The browser saves the bearer
token and expiry in session storage so a refresh keeps you signed in. Sign-out
and expiry clear the saved session. Vite proxies /api to http://localhost:8080.
Set VITE_API_PROXY_TARGET in ui/.env.local for another backend. Production hosting
must proxy /api to the control plane, including same-origin WebSocket upgrades.
Forward Origin and Sec-WebSocket-Protocol for interactive terminals. Keep
Sec-WebSocket-Protocol out of logs because it carries the browser session token
during the handshake. Optional startup arguments travel in the URL, so keep
secrets out of them.

## Local development

From the repository root, install the locked dependencies:

```sh
pnpm install --frozen-lockfile
```

Run either server in its own terminal; both reload when you edit the source:

```sh
# Live web interface: http://127.0.0.1:5173
pnpm --dir ui dev --host 127.0.0.1 --port 5173 --strictPort

# Fixture dashboard and component gallery: http://127.0.0.1:6006
pnpm --dir ui storybook
```

Open [Live Dashboard in Storybook](http://127.0.0.1:6006/?path=/story/2-pattern-live-dashboard--default)
to test without a backend or credentials. Its stories cover running, empty,
creation, move, failover, and workload-action states using in-memory fixtures.
The live web interface requires a reachable backend and its administrator login.
Set `VITE_API_PROXY_TARGET=http://YOUR_BACKEND:8080` in `ui/.env.local` and restart
Vite when changing the backend address.

Edit the application in `ui/src`; the shared API client is in
`packages/floatlab-client/src`. Run `pnpm --dir ui exec vitest` for tests in watch
mode, or use the checks below for a complete validation pass. Stop either server
with Ctrl+C in its terminal.

The overview shows hosts, apps, notifications and available resource metrics.
Inspect a host for configuration, associated apps, storage and recent logs.
Refresh runs every 30 seconds while visible. Unavailable data is labelled.
Recent events combine alert notifications with durable workload audit history,
newest first, capped at 50 entries. Command completion also refreshes this feed.
Management workflows remain accessible through the command palette (/, Cmd+K,
Ctrl+Shift+P, or Alt/Ctrl/Cmd+/),
including completion, confirmation, prompts and Compose editing.
The live command input opens in the navigation box, with suggestions and results
directly below it. Escape or clicking outside closes it; prompts and Compose
editing use their own dialogs.

Open **Command Palette → Lab API** for the [three-node lab operations and their inputs](THREE_NODE_API.md).
Select a method and path, fill in the fields, then choose **Send request**.
The form uses the current appliance and session. It asks for confirmation before
writes. Paste Compose directly into the multiline field. For structured values
such as invitations, network configuration and snapshot lists, paste JSON.

On desktop, select a host or app in the sidebar to replace the lab summary with
its details. Close the panel to see resource readings and the three latest events.
At 900px and below, the overview and details share one screen. Use **Back to
overview** or browser Back to return to the list. Search by host or app name
in the command field, or use the arrow keys to move between app rows.

The footer switches between Everfloat (the default) and the other Omarchy
palettes. **Events** opens the full history. The app host control opens runtime
actions. The sync and cloud icons open replication and backup menus. Select
the app itself for containers, network addresses, ports, logs, metrics, Compose,
inspection and image upgrades. Containers expose start/stop, logs, inspection
and command execution. Cached peer entries restrict changes.

Choose **Table view** for grouped hosts, bulk actions and drag-to-move.
Choose **Overview** to return to the sidebar. **App library** and **Import archive**
open the corresponding workflows from **Add app** directly.

## Where to find management features

The [API coverage map](docs/api-coverage.md) lists every management operation
and its Vue workflow.

- **Add host** opens invitations, enrollment, and manual registration. Under
  **Settings → Lab members**, preview retained data before removing a member,
  release a fenced and reset host’s management address, or rotate identity.
- **Select a host** to check health, app assignments, storage, logs and metrics.
  The Settings tab edits the host record. Network manages live adapters, bonds,
  DNS and trial changes. Updates manages appliance releases.
- **Settings → Network settings** manages service pools, legacy IPv6 pools,
  address reservations and logical networks.
- **Settings → System settings** shows readiness and Raft health, automatic app
  upgrade times, storage faults, failover status and operation lookup. Storage
  also supports restoring a backup when the original app is gone.
- **Events → Activity & logs** opens alerts, notifications, log search, audit
  history, metrics and the event stream. Settings also links directly to alert
  rules, notification destinations, the node key and sign-out.
- **Select an app** to inspect containers, logs, metrics, Compose, runtime status,
  history, snapshots and image upgrades. Choose **Run command…** for one-shot
  execution or an interactive terminal. Use the app’s runtime, replication and
  backup menus for lifecycle, recovery and protection actions.

### Diagnose and recover a deployment

- **Settings → Lab members → Raft diagnostics** shows the leader, voter list,
  term and applied and committed indexes reported by each active member.
  Refresh after a host rejoins. A single sample cannot establish quorum.
- **Host → Diagnostics → Check services** shows system services, containers,
  network settings and recent event summaries from the control plane and
  system journal. An unavailable source leaves a gap in the report.
- **App → Compose → Check legacy placement** previews how the primary and
  secondary references map to host names. Review the assignments, then select
  **Back up and convert placement**. The owner saves the original file in
  the project's private state directory and replaces the Compose file without
  restarting containers. If the file changes, preview it again.
- On a failed app, select **Inspect recovery**. Check the retained datasets
  and resolve any blockers. Type the app name and select **Snapshot and retry**
  to take a recursive safety snapshot before retrying the saved deployment.
  The action preserves existing datasets and refuses conflicting mountpoints.
- Under **Backups and recovery**, choose **Verify replica** on an enabled
  target. FloatLab compares the held snapshot GUID with the destination and
  checks its read-only state, mountpoint and recorded source. Verification
  does not read file contents or perform a restore.

**Add app → Create app** opens Monaco for pasting a `compose.yaml` file. The name field at the
top stays in sync with `name:`. Select and reorder the primary, secondaries, and
backups in the node sidebar. New secondaries default to `h/24` and new backups
to `h/24 d/60`. FloatLab validates the file before creation and starts the app
after provisioning if you select **Start after creation**.

In **Add app** → **Install app**, **Private IPv6** is always enabled. Leave
**External IP** unchecked for private access only.
To publish the app’s ports, check **External IP** and choose an **External IP pool**.
Use **Refresh pools** after configuring a new pool.

To repair an older failed install with no pool, open **Edit Compose** on its primary
host and select an **External IP pool**. Stop any remaining active containers before
applying the change. Choose **Start** after the repair completes.

**Edit Compose** uses the same editor and shows the app's saved placement. The
browser-based language server provides live diagnostics and autocomplete for
Compose and FloatLab settings. Inline actions edit environment variables, ports,
and managed volume settings directly in the YAML. **Save & Apply** runs server
validation before updating the app. A stopped app stays stopped. If applying
fails, FloatLab attempts to restore the previous configuration and running state
and keeps the draft open for retry. The browser command console also uses Monaco
for `create` and `edit`.

**Import archive** uploads a `.tar.gz`, `.tar.bz2`, or `.tar.zst` stack archive to
the connected appliance. Choose a new app name and, when needed, a destination
network pool. Imported apps remain stopped while you review Compose and network
assignments. **Export archive…** appears in an owning app's runtime menu after
the app is stopped. It includes project files, secrets, metadata, and workload
data, so treat the file as sensitive. Browsers with the native Save File picker
stream exports to disk; other browsers buffer the download as a Blob.

**Notification destinations** configures node-local HTTP webhook delivery for
Google Chat, Home Assistant, Discord, ntfy, Telegram, Slack, Pushover, Matrix,
and Apprise. Saved connection details remain hidden; editing preserves them
unless **Replace connection details** is selected. **Send test** explicitly sends
a real test notification and reports success or failure immediately. Tests do not
appear in delivery history, which shows normal notification attempts and errors.

**Web Browser Push** requires HTTPS (or localhost), a supported browser, and an
explicit **Enable browser push** action on each device. The browser permission
prompt never opens automatically. Denied permission must be changed in the
browser's site settings. The root `/floatlab-push.js` service worker displays
notifications without caching application/API traffic; notification clicks remain
on the same FloatLab origin. Disabling this browser removes its server
destination before unsubscribing locally. Push destinations can also be renamed,
disabled, or deleted independently through their saved settings.

Storybook's **Live Dashboard** includes interactive empty, stopped, running,
creation, workload-action, and cached-peer views. **Create App** and **Workload
Detail** document their individual states. These use isolated in-memory fixtures;
they do not contact or mutate a real appliance.

## Contracts and checks

`pnpm --filter @floatlab/client generate:api` generates TypeScript from the root
OpenAPI contract. `pnpm --dir ui forms:sync` generates form metadata from the same
local specifications. Commit both outputs; CI rejects drift.

Run `pnpm --dir ui test`, `pnpm --dir ui typecheck`, `pnpm --dir ui lint`
`pnpm --dir ui storybook:build` and `pnpm --dir ui build`. Tests run once by default.

## Component gallery

`pnpm --dir ui storybook` starts Storybook; `storybook:build` writes
storybook-static/.
The gallery uses fixtures and never requires live infrastructure credentials.
Themes, fonts and original component documentation are preserved.

## Publish Storybook locally

Authenticate with `gh auth login`, then run `pnpm --dir ui storybook:publish`.
This builds with the /floatlab-ui/ asset base and publishes generated files to
floatlab-hq/floatlab-ui's gh-pages branch using your GitHub session. It disables the
retired source publishing workflow and configures branch-based Pages hosting.
Your account needs repository write and Pages administration access.
No token is stored in this project and no cross-repository CI secret is required.

Gallery URL: https://floatlab-hq.github.io/floatlab-ui/

See [UPSTREAM.md](UPSTREAM.md) for source provenance and [LICENSE](LICENSE).
