# Notification delivery

Notification destinations belong to the selected appliance. They do not require
lab quorum and do not automatically forward other members' notification history.
Configure the destinations on each node whose notifications should be delivered.
Existing local history and SSE continue to work without external destinations.

The dashboard notification settings and `lab api notify` commands use these
administrator-only routes:

- `GET/POST /api/v1/notification-destinations`
- `PUT/DELETE /api/v1/notification-destinations/{id}`
- `POST /api/v1/notification-destinations/{id}/test`
- `GET /api/v1/notification-deliveries` (100 most recent delivery records)
- `GET /api/v1/notification-push/key`
- `POST/DELETE /api/v1/notification-push/subscriptions`

Mutations require `Idempotency-Key`. Test sends target only the chosen destination
and do not send to other destinations. Destination reads and mutation responses
never return credentials or URLs. Omit `config` on update to keep the existing
credentials; supplying it replaces the entire configuration.

```json
{
  "name": "Operations",
  "provider": "ntfy",
  "enabled": true,
  "config": {
    "url": "https://ntfy.example",
    "topic": "floatlab",
    "token": "YOUR_ACCESS_TOKEN"
  }
}
```

| Provider | Configuration |
| --- | --- |
| `webhook` | `url`: full HTTP endpoint. Optional `token` supplies Bearer auth, or `user`/`password` supplies Basic auth. Receives the notification JSON, including its stable `id`, title/body, severity, kind and source identifiers. |
| `google_chat` | `url`: complete incoming-webhook URL including its key/token query. Sends a text message. |
| `home_assistant` | `url`: complete service URL, e.g. `http://ha:8123/api/services/notify/notify`; `token`: long-lived access token. Sends title and message. |
| `discord` | `url`: complete Discord incoming-webhook URL. Mentions are disabled so notification text cannot unexpectedly ping users. |
| `ntfy` | `url`: server root; `topic`; optional `token`. Publishes JSON with title, message, and severity-derived priority. |
| `telegram` | `token`: bot token; `chat_id`: destination ID or channel username. Uses Telegram's official Bot API. |
| `slack` | `url`: complete Slack incoming-webhook URL. Sends a text message to its configured channel. |
| `pushover` | `token`: application token; `user`: user/group key. Uses Pushover's official messages API. |
| `matrix` | `url`: homeserver root; `token`: access token; `room_id`: a room the account may send to. Sends `m.text` with a stable transaction ID. Encrypted Matrix rooms require an external E2EE-capable bridge, such as Apprise; this adapter does not implement an E2EE client. |
| `apprise` | `url`: complete Apprise API `/notify/` or `/notify/{KEY}` endpoint; optional `urls` for stateless notification URLs, `tag`, and Bearer `token`. Uses the configured Apprise server and its plugins. |
| `web_push` | Register through the browser subscription route rather than the destination-create route. Browser credentials and VAPID private keys remain encrypted. |

The provider adapters follow the official [Google Chat webhook](https://developers.google.com/workspace/chat/quickstart/webhooks),
[Home Assistant REST](https://developers.home-assistant.io/docs/api/rest/),
[Discord webhook](https://github.com/discord/discord-api-docs/blob/main/developers/resources/webhook.mdx),
[ntfy publishing](https://docs.ntfy.sh/publish/),
[Telegram Bot API](https://core.telegram.org/bots/api#sendmessage),
[Slack incoming webhook](https://docs.slack.dev/messaging/sending-messages-using-incoming-webhooks/),
[Pushover messages](https://pushover.net/api),
[Matrix send-event](https://spec.matrix.org/latest/client-server-api/#put_matrixclientv3roomsroomidsendeventtypetxnid),
and [Apprise API](https://github.com/caronc/apprise-api) contracts.

## Browser push

Browser push requires a secure browser context (HTTPS, or localhost for local
preview), notification permission, a service worker, and a reachable browser push
service. Register the subscription returned by `PushManager.subscribe()`:

```json
{
  "name": "Laptop",
  "subscription": {
    "endpoint": "https://PUSH_SERVICE/PRIVATE_SUBSCRIPTION",
    "expirationTime": null,
    "keys": {"p256dh": "BASE64URL_PUBLIC_KEY", "auth": "BASE64URL_AUTH_SECRET"}
  }
}
```

The public application-server key is returned by `GET /notification-push/key`.
Subscriptions are saved as individually named destinations, can be disabled or
deleted, and are refreshed idempotently by endpoint. To unsubscribe, send
`DELETE /notification-push/subscriptions` with `{"endpoint":"..."}` before
calling the browser's unsubscribe method. Standard Web Push encryption and VAPID
are provided by [webpush-go](https://github.com/SherClockHolmes/webpush-go).
Expired subscription responses (404/410) disable their destination automatically.
Browser push endpoints must be public HTTPS URLs; DNS and dial validation reject
private/link-local addresses, and redirects are not followed.

## Durability, errors and recovery

The outbox scans persisted notification rows, including monitoring's transactional
inserts; no producer must remember to call a delivery hook. New destinations start
with notifications created after their creation. Active mute/silence periods defer
external delivery. Reading a notification does not acknowledge external delivery.
A single node-owned worker leases attempts durably and processes bounded batches.

A successful delivery is recorded; restarts do not replay completed deliveries.
Delivery is **at least once**: a process can stop after a provider accepts a request
but before the receipt commits. Generic webhook receivers should deduplicate the
`Idempotency-Key` header / notification `id`. Matrix uses that ID as its transaction
ID. Other providers may show a duplicate after that failure window.

Network errors, 408, 429 and server errors retry up to eight total attempts with
exponential delay, respecting `Retry-After` up to 24 hours. Other client failures
stop retrying. Requests time out after 15 seconds and do not follow redirects;
error records contain status codes, never response bodies or secret URLs. Messages
are shortened to fit provider limits while full content remains in local history.

Configured generic/provider destinations may intentionally reach private HTTP
services such as Home Assistant, ntfy or Apprise. Only trusted administrators
should configure destinations; HTTPS is recommended when credentials leave a
trusted network. Destination config is encrypted at rest using the node-private
`/floatlab/system/workloads/notification.key`; back up that file with the local
workload database. This key remains node-local when joining a lab. Neither it nor
the destination configuration should be copied into stack exports.

This worker cannot send while its appliance is offline. Independent availability
monitoring remains necessary for whole-node failure detection.
