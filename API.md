# We Up REST API

Base URL: `http://<host>:3001/api/v1`. Every endpoint below is relative to it.

## Conventions

- Request and response bodies are JSON. Requests with a body must send
  `Content-Type: application/json` (otherwise `415`).
- Unknown fields in a request body are an error (`400`), so typos do not pass silently.
- Field names are `snake_case`. Times are RFC 3339 in UTC: `2026-12-07T16:00:00Z`.
- A success response is `{"data": ...}`. An error is `{"error": "monitor 42 not found"}`.
- `DELETE` and `POST /auth/logout` answer `204 No Content` with no body.
- List parameters, where supported: `?since=` and `?until=` (RFC 3339, inclusive),
  `?limit=` (1–1000, default 100).

| Status | Meaning |
|---|---|
| 200 / 201 / 204 | OK / created / done, no body |
| 400 | Invalid input; the message names the field |
| 401 | No valid session or API key |
| 403 | Valid credentials, but not allowed (for example a read-only key that writes) |
| 404 | No such monitor, webhook, or key |
| 409 | Setup is already done |
| 415 | The body is not JSON |
| 429 | Too many failed logins from this IP (5 per minute) |

## Authentication

Scripts send an API key:

```sh
curl -H "Authorization: Bearer wu_1a2b3c4d_..." http://nas.lan:3001/api/v1/summary
```

Create keys in the web UI (the **API keys** page) or with `POST /api-keys` while
logged in. The full key is shown once. Keys are **read-only** unless created
with `"read_only": false`.

| Access | Who | Endpoints |
|---|---|---|
| public | anyone | `/auth/*`, `/healthz` |
| read | session, any key | `GET` summary, monitors, heartbeats, stats, outages |
| write | session, full-access key | monitor changes, all `/webhooks` (URLs often hold tokens) |
| session only | web UI login | `/api-keys` |

The web UI uses a session cookie (`weup_session`, `HttpOnly`, `SameSite=Strict`, 30 days).

## Monitors

### Monitor object

```json
{
  "id": 3,
  "name": "NAS",
  "type": "http",
  "target": "https://nas.lan",
  "interval_s": 60,
  "timeout_s": 10,
  "retries": 2,
  "keyword": "",
  "ignore_tls": false,
  "active": true,
  "cert_expires_at": "2027-02-14T00:00:00Z",
  "created_at": "2026-12-01T09:00:00Z",
  "updated_at": "2026-12-01T09:00:00Z",
  "status": "up",
  "last_check_at": "2026-12-07T16:00:00Z",
  "latency_ms": 12,
  "message": "200 OK",
  "uptime_24h": 0.9993
}
```

- `status` is `up`, `down`, `pending` (failing but retries left, or not checked yet), or `paused`.
- `last_check_at`, `latency_ms`, and `message` come from the newest check; `null` before the first one.
- `uptime_24h` is `null` when there is no data. It can be up to one minute old.

### Fields for create and update

| Field | Type | Default | Rules |
|---|---|---|---|
| `name` | string | required | 1–100 characters |
| `type` | string | required | `http`, `tcp`, or `ping` |
| `target` | string | required | `http`: an `http://` or `https://` URL · `tcp`: `host:port` · `ping`: host name or IP |
| `interval_s` | int | 60 | 10–86400 |
| `timeout_s` | int | 10 | at least 1, less than `interval_s` |
| `retries` | int | 2 | 0–10. Failures in a row before DOWN = retries + 1 |
| `keyword` | string | `""` | `http` only: the page must contain it (case-sensitive) |
| `ignore_tls` | bool | false | `http` only: accept invalid certificates |
| `active` | bool | true | `false` pauses checks |

`keyword` and `ignore_tls` are cleared for `tcp` and `ping` monitors.

### Endpoints

| Method | Path | Access | Description |
|---|---|---|---|
| GET | `/monitors` | read | All monitors, sorted by name |
| POST | `/monitors` | write | Create. Answers `201` with the monitor |
| GET | `/monitors/{id}` | read | One monitor |
| PATCH | `/monitors/{id}` | write | Change only the fields you send. Pause: `{"active": false}` |
| DELETE | `/monitors/{id}` | write | Delete the monitor and all its heartbeats |
| GET | `/monitors/{id}/heartbeats` | read | Stored check results, oldest first: the newest `?limit=` in `?since=`…`?until=` |
| GET | `/monitors/{id}/stats` | read | Uptime and average latency for 24 h, 7 d, 30 d, 90 d |
| GET | `/monitors/{id}/latency` | read | Average latency of UP checks over `?window=` (`24h` default, `7d`, `30d`, `90d`) in up to 144 equal buckets, oldest first: `[{"time": "...", "latency_ms": 12}]`. Empty buckets are left out |
| GET | `/monitors/{id}/outages` | read | DOWN periods, newest first: those that started at or after `?since=`. `?limit=` |
| GET | `/heartbeats/recent` | read | The last 100 results of every monitor, from memory. `?since=` returns only newer ones |
| GET | `/summary` | read | Monitor counts by status |

```sh
# Create a TCP monitor
curl -X POST -H "Authorization: Bearer $KEY" -H "Content-Type: application/json" \
  -d '{"name": "NAS SSH", "type": "tcp", "target": "nas.lan:22"}' \
  http://nas.lan:3001/api/v1/monitors
```

### Heartbeat object

```json
{ "time": "2026-12-07T16:00:00Z", "status": "up", "latency_ms": 12, "message": "200 OK" }
```

`latency_ms` is `null` when the check got no answer. `/heartbeats/recent` returns
`{"data": {"3": [heartbeat, ...], "4": [...]}}`, keyed by monitor ID.

### Stats

```json
{
  "data": {
    "monitor_id": 3,
    "status": "up",
    "uptime":     { "24h": 1, "30d": 0.9981, "7d": 0.9993, "90d": 0.999 },
    "latency_ms": { "24h": 12, "30d": 13, "7d": 14, "90d": 13 },
    "cert_expires_at": "2027-02-14T00:00:00Z"
  }
}
```

Uptime = UP checks ÷ (UP + DOWN checks). PENDING checks are not counted. A value
is `null` when the window has no data. Values can be up to one minute old.

### Outages

```json
{ "start": "2026-12-07T15:58:00Z", "end": "2026-12-07T16:01:00Z", "duration_s": 180, "message": "connection refused" }
```

An outage starts at the first DOWN check and ends at the next UP check. `end` is
`null` while it is still going on; `duration_s` then counts up to now.

### Summary

```json
{ "data": { "up": 12, "down": 1, "pending": 0, "paused": 2, "total": 15 } }
```

## Webhooks

| Method | Path | Access | Description |
|---|---|---|---|
| GET | `/webhooks` | write | All webhooks |
| POST | `/webhooks` | write | Create: `name` (1–100 chars), `url` (http/https), optional `secret`, `active` (default true) |
| PATCH | `/webhooks/{id}` | write | Change only the fields you send. `"secret": ""` removes the secret |
| DELETE | `/webhooks/{id}` | write | Delete |
| POST | `/webhooks/{id}/test` | write | Send one `test` alert now (also to an inactive webhook). `204` if the webhook answered 2xx, else `502` with the reason, for example `"webhook answered 404 Not Found"` |

Responses never contain the secret, only `"has_secret": true|false`.

### What We Up sends

One `POST` with `Content-Type: application/json` for each alert, to every
active webhook. Events: `monitor.down`, `monitor.up`, `cert.expiring`, `test`.

```json
{
  "event": "monitor.up",
  "time": "2026-12-07T16:03:00Z",
  "monitor": { "id": 3, "name": "NAS", "type": "http", "target": "https://nas.lan" },
  "status": "up",
  "message": "200 OK",
  "latency_ms": 12,
  "cert_expires_at": "2027-02-14T00:00:00Z",
  "days_left": 68,
  "down_since": "2026-12-07T16:00:00Z",
  "down_duration_s": 180
}
```

| Field | Set on |
|---|---|
| `monitor`, `status` | every event except `test` (`null` there) |
| `cert_expires_at`, `days_left` | every event of an HTTPS monitor |
| `down_since` | `monitor.down`, `monitor.up` |
| `down_duration_s` | `monitor.up` |

If the webhook has a secret, the request has
`X-WeUp-Signature: sha256=<hex HMAC-SHA256 of the body, keyed with the secret>`.
Check it like this: `printf '%s' "$BODY" | openssl dgst -sha256 -hmac "$SECRET"`.

A failed POST (no answer, or not 2xx) is retried after 5 s, 30 s, and 2 min,
then logged. Alerts still waiting at shutdown are lost.

## API keys (web UI session only)

| Method | Path | Description |
|---|---|---|
| GET | `/api-keys` | All keys: `id`, `name`, `prefix`, `read_only`, `created_at`, `last_used_at` |
| POST | `/api-keys` | Create: `{"name": "grafana", "read_only": true}`. The response has `"key"`, shown only this once |
| DELETE | `/api-keys/{id}` | Revoke |

## Auth (public)

| Method | Path | Description |
|---|---|---|
| GET | `/auth/status` | `{"setup_required": bool, "logged_in": bool, "username": "..."}` |
| POST | `/auth/setup` | `{"username", "password"}` (password 8–72 bytes). Creates the only account and logs in. `409` after the first time |
| POST | `/auth/login` | `{"username", "password"}`. Sets the session cookie |
| POST | `/auth/logout` | Ends the session. `204` |

`GET /healthz` (outside `/api/v1`) answers `200 ok` when the database responds.
