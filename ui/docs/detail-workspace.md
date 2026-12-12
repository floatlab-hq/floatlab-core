# Detail workspace

Reference: [Figma detail frame 1700:20873](https://www.figma.com/design/yJzrnkHhurVIrwIpq5UINP/FloatLab?node-id=1700-20873).

## Structure and responsiveness

`SplitView` is a content-agnostic Layout. `DetailPanel` is the shared Pattern for
a titled screen with identity, close button, initial keyboard focus and Escape to
close. `DashboardWorkspace` composes the existing dashboard and host detail, add
host, add app and alert settings examples. Close returns focus to the opening
control. The global command palette also opens creation/settings panels.

At the 1440px reference width, the inner columns are approximately 421px / 916px
with an 18px gap. The sidebar's directories respond to their container width,
keeping identity, state, host and action controls visible while hiding secondary
columns. At 900px and below, the detail view takes the available width; closing
returns to the dashboard. The dashboard remains mounted while detail is open.

Panel entry and exit use a 280ms ease-out slide and 200ms opacity transition.
Column sizing transitions alongside it. Reduced-motion preferences remove these
transitions. The frame's two overlapping host-form examples and duplicate Storage
tabs are normalized to one form and one Storage tab.

## App storage

Open an app and select **Storage** to compare the primary and recorded backup
locations. Each row counts the app dataset and its descendants once. **Current
data** uses ZFS `usedbydataset`. **Snapshots** uses `usedbysnapshots`, including
space shared by multiple snapshots. The sum excludes reservations. Each snapshot
in the expanded inventory shows only its unique space.

Removed schedules can leave retained backups. These count towards the total
when the destination reports usage. Missing measurements produce a subtotal.
Use **Refresh usage** to retry. Each host needs the updated controller and host
daemon to report the breakdown.

Expand the primary to create, restore or delete snapshots. Expand a backup to
choose a managed recovery point and restore it as a new app. Review the writable
mounts, destination and new name before starting it. Backup retention controls
which recovery points are removed. The **Snapshots** tab remains a shortcut to
the primary inventory.

## Shared controls and tokens

- Input: existing `UiInput` gains a `field` variant, 36px tall with raised surface.
- Switch: explicit On/Off labels, 36×20px square-corner track, 14px thumb;
  accent for on, recessed surface for off. Native button keyboard behavior.
- Select: native single or multiple selection, 36px minimum height, keyboard
  support and theme colors. The multiple example is an accessible list rather
  than a custom popup matching the mockup's collapsed summary.
- Tabs: 40px tall; accent background and canvas text when active; arrow keys,
  Home/End, roving tab focus, disabled states and linked tab panel.
- Form rows: 60px minimum height, 16px gap, labels and controls stack on narrow
  screens. Host addresses use typed rows and alert annotations use name and
  value inputs. Compose has a dedicated editor.
- Detail sections use a shared 15px / 21px subheading token. Panel and primary
  headings use 20px / 28px. All use IBM Plex Mono 500 and the shared 2px radius.
- `--surface-recessed` maps directly to Omarchy `dark_background`: Everforest
  #21272C. Canvas, raised controls, text and accent keep the existing roles.

## Core API mapping

See the [live management API map](api-coverage.md) for endpoint coverage.
The forms below also support the local workspace previews.

`pnpm --dir ui forms:sync` generates checked-in `src/forms/core-forms.json`. The default
source is the local `api/openapi` directory in the core repository; pass an
absolute OpenAPI directory to the script for another checkout. No API connection
is needed to run Storybook. Regenerate after changing the core contract.

| Screen | Schema | API operation |
| --- | --- | --- |
| Host settings | NodeUpdate | PUT /nodes/{id} |
| Add host | NodeCreate | POST /nodes |
| Alert settings example | AlertRuleCreate | POST /alert-rules |
| Add app | StackCreate | POST /stacks |

Labels derive from field names. Required fields, local references, descriptions,
enum options and defaults derive from the schema. Deprecated properties are
excluded: new apps use `name` and `compose_file`, with placement defined through
Compose x-fl-* extensions. No placement fields are invented in this UI.

`ApiForm` emits only declared fields. Explicitly empty address lists clear
existing addresses. Annotation names must be unique. Native form validation
checks required inputs. The live alert rule editor also handles built-in rules,
resource selectors and rule-specific validation.

The fixture workspace keeps design-only actions separate from the live dashboard.
Host preferences in the preview never enter a node update payload. The live host
panel reads logs from the selected node, and the app upgrade window belongs to
System settings. Host pause, restart and shutdown remain design examples because
the management API does not provide these operations.
