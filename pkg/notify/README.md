# pkg/notify

Persistent notification history, SSE hints, and node-local external delivery.
The workload database is node-owned SQLite through the shared rqlite-compatible
client. Producers can use `Create`, or insert a notification in their own guarded
transaction (as monitoring does).

- [`store.go`](store.go) defines `Notification` and persistence helpers.
- [`broker.go`](broker.go) fans typed events out to independent buffered
  subscribers. Publishing is non-blocking; a full subscriber buffer can miss
  hints, so clients should fetch durable notification history when reconnecting.
- [`destinations.go`](destinations.go) stores write-only encrypted provider
  configuration and persistent VAPID credentials.
- [`delivery.go`](delivery.go) reconciles persisted notifications into a durable,
  leased outbox. Retries survive restart and respect notification silence periods.
- [`providers.go`](providers.go) sends bounded HTTP requests and standards-based
  encrypted Web Push. Provider errors do not retain secret URLs or response bodies.

The `/api/v1/events` SSE multiplexer publishes:

```text
event: notification.new
data: <notification JSON>
```

Notification state (`unread`, `read`, `silenced`, `resolved`) belongs to local
history. Reading a notification does not acknowledge external delivery. Silence
defers external delivery until its deadline; resolving an incident is distinct
from marking its notifications read.

See [notification delivery](DELIVERY.md) for Google Chat, Home Assistant, browser
push, Discord, ntfy, Telegram, Slack, Pushover, Matrix, Apprise and generic HTTP
webhook configuration, API routes, retry semantics and recovery requirements.

External delivery is at least once. A receiver can accept a request immediately
before FloatLab stops without recording the receipt; generic webhook consumers
should deduplicate its stable notification ID / `Idempotency-Key`.
