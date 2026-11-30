# FloatLab UI

The live Vue dashboard and component gallery live in the core pnpm workspace.

Run `pnpm install` from the repository root, then `pnpm --dir ui dev`.
Sign in with the backend administrator credentials. The browser saves the bearer
token and expiry in session storage so a refresh keeps you signed in. Sign-out
and expiry clear the saved session. Vite proxies /api to http://localhost:8080.
Set VITE_API_PROXY_TARGET in ui/.env.local for another backend. Production hosting
must proxy /api to the control plane.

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

The live dashboard renders the same Lab Dashboard component as Storybook, with
the Everfloat palette, a three-event preview, and host/app directories. Full event
history and the node key open in the detail panel. Refresh and sign-out actions
sit in the legend footer; backup management sits with workload details.
App state and Tools open the workload panel for start/stop, logs, metrics,
Compose, inspection, snapshots, image upgrades, and deletion. Containers expose
start/stop, logs, inspection, and command execution. Cached peer entries expose
read operations only. Restart, app links,
network editing, column selection and filters are not exposed without a wired
implementation.

**Add app** opens Monaco for pasting a `compose.yaml` file. The name field at the
top stays in sync with `name:`. Select and reorder the primary, secondaries, and
backups in the node sidebar. New secondaries default to `h/24` and new backups
to `h/24 d/60`. FloatLab validates the file before creation and starts the app
after provisioning if you select **Start after creation**.

**Edit Compose** uses the same editor and shows the app's saved placement. The
browser-based language server provides live diagnostics and autocomplete for
Compose and FloatLab settings. Inline actions edit environment variables, ports,
and managed volume settings directly in the YAML. **Save & Apply** runs server
validation before updating the app. A stopped app stays stopped. If applying
fails, FloatLab attempts to restore the previous configuration and running state
and keeps the draft open for retry. The browser command console also uses Monaco
for `create` and `edit`.

**Host** prepares `lab invite` in the command palette. **Settings** offers alert
rules, notification destinations, the node key, and sign-out.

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


## Contracts and checks

`pnpm --filter @floatlab/client generate:api` generates TypeScript from the root
OpenAPI contract. `pnpm --dir ui forms:sync` generates form metadata from the same
local specifications. Commit both outputs; CI rejects drift.

Run `pnpm --dir ui test`, `pnpm --dir ui typecheck`, `pnpm --dir ui lint`
and `pnpm --dir ui build`. Tests run once by default.

## Component gallery

`pnpm --dir ui storybook` starts Storybook; `storybook:build` writes
storybook-static/.
The gallery uses fixtures and never require live infrastructure credentials.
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
