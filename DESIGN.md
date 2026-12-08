# We Up — Design

We Up is a small, self-hosted uptime monitor for one person's home lab / mini rack.
It checks things, shows up/down history, alerts on change, and has a clean
REST API. It is small and opinionated on purpose.

It runs as one Go binary with the web UI inside it. All data is in one SQLite file.

This document says what We Up does, what it will not do, and why. When
behavior changes, change this document in the same pull request.

---

## 1. Scope

### In

| Area | What we build |
|---|---|
| Monitor types | **HTTP(s)**, **TCP port**, **Ping** — three types only |
| HTTP extras | Expected status 200–399, optional keyword match, optional "ignore TLS errors" |
| Certificate expiry | HTTPS monitors record the cert expiry date and alert before it expires |
| Alerts | **Webhook only.** One fixed JSON payload. Every alert goes to every enabled webhook |
| Data | Raw check results (heartbeats), uptime %, average latency, outage list |
| API | REST at `/api/v1`, API-key auth, read-only or full-access keys |
| Web UI | Login, monitor list with heartbeat bars, monitor detail with latency chart, add/edit monitor, webhooks, API keys |
| Users | One admin account, created on first run |

### Out (and staying out unless we decide otherwise later)

Status pages, maintenance windows, tags, groups, badges, Prometheus metrics,
2FA, multiple users, proxies, notification providers other than webhook,
other monitor types (DNS, push, Docker, databases, etc.), i18n, themes,
built-in backup/restore, live push (SSE/WebSocket).

Each of these is easy to add later because the code keeps clear seams:
a new monitor type is one file that implements `Checker`, and a new alert
channel is one more delivery path in `internal/alert`, next to the webhook one.

### Size target

Built for **up to ~200 monitors**. The design picks simplicity over scale
everywhere that limit allows.

---

## 2. Tech stack

| Layer | Choice | Why |
|---|---|---|
| Backend | **Go** (stdlib-first) | One static binary, ~15 MB idle RAM, easy cross-compile for the rack (arm64/amd64) |
| HTTP routing | `net/http` `ServeMux` (Go 1.22+ path patterns) | No router dependency |
| SQLite | `modernc.org/sqlite` | Pure Go, no CGO |
| SQL | Hand-written queries with `database/sql` | Few tables; no codegen or ORM needed |
| Migrations | Numbered `.sql` files embedded with `go:embed`, applied in order on start-up, tracked by `PRAGMA user_version` | ~40 lines, no dependency |
| Ping | `prometheus-community/pro-bing` | Unprivileged ICMP |
| Passwords | `golang.org/x/crypto/bcrypt` | Standard, slow password hash |
| Logging | `log/slog` | Stdlib |
| Frontend | **Vue 3 + Vite + TypeScript**, plain CSS | Small |
| Chart | Plain SVG, no library | One line chart is all we need; the server sends at most 144 points |
| UI routing | `vue-router` | Seven screens |
| Live updates | UI polls the API every 10 s | No event bus, no SSE, no WebSocket |
| Packaging | One Dockerfile + `docker-compose.yml` | That is how it runs in the rack |

Go dependencies in total: `modernc.org/sqlite`, `pro-bing`, `x/crypto`. Nothing else.

---

## 3. How it works (the opinions)

### Checks

1. Every active monitor has one goroutine with a ticker at its `interval`
   (default **60 s**, minimum 10 s).
2. Each check has a `timeout` (default **10 s**). The API rejects a `timeout`
   that is not shorter than `interval`.
3. Check rules:
   - **HTTP(s):** `GET` the URL with `User-Agent: we-up/<version>`. Follow up to 5 redirects. UP if the status is 200–399
     and, when a keyword is set, the body (first 1 MB) contains it.
   - **TCP:** UP if a TCP connection to `host:port` opens.
   - **Ping:** UP if 1 of 3 ICMP echo packets returns within ~2.6 s. Latency = average RTT.
4. **Retries** (default **2**): after a failure, the
   monitor is PENDING for up to `retries` more failed checks. The next failure
   makes it DOWN. With the default, a monitor is DOWN after 3 failures in a row
   (about 2 minutes at 60 s). This stops one dropped packet from sending an alert.
5. Statuses: `up`, `down`, `pending`. A paused monitor has `active = false` and
   records nothing.
6. State machine (one result per check):

   | Current | Check passes | Check fails |
   |---|---|---|
   | (none, new monitor) | UP | PENDING (or DOWN if `retries = 0`) |
   | UP | UP | PENDING (or DOWN if `retries = 0`) |
   | PENDING | UP | PENDING, or DOWN when retries are used up |
   | DOWN | UP | DOWN |

7. On start-up, each monitor loads its last heartbeat status and its failure
   count from the database. A restart does not reset or hide an outage.
8. The scheduler keeps the **last 100 heartbeats of each monitor in memory**
   (a ring buffer, ~1 MB for 200 monitors). The dashboard heartbeat bars read
   from this buffer, not from SQLite.
9. Each heartbeat is one `INSERT`. 200 monitors at 60 s is ~3 writes/s,
   so no batching is needed.

### Alerts

1. An alert fires only when a monitor **enters DOWN** (`monitor.down`) or
   **leaves DOWN for UP** (`monitor.up`). PENDING → UP sends nothing, because
   no `monitor.down` was sent.
2. No repeat alerts while a monitor stays down.
3. A sender queue with 2 workers posts alerts, so a slow webhook never delays checks.
4. Each POST retries 3 times (after 5 s, 30 s, 2 min), then the failure goes to the log.
5. The queue is in memory. Alerts that are still queued at shutdown are lost.
   This is acceptable for a home lab.

### Certificate expiry

1. Every HTTPS check reads the leaf certificate's `NotAfter` date from the TLS
   connection of the final response (after redirects). This costs nothing extra.
2. The monitor stores `cert_expires_at`.
3. Thresholds are **14, 7, and 1 days**. When days left drops below a threshold,
   one `cert.expiring` alert fires. If several thresholds are crossed at once
   (for example a new monitor with 5 days left), only the smallest one alerts.
4. The monitor stores the last threshold it alerted for (`cert_alert_threshold`),
   so restarts do not re-send.
5. A renewed cert (a later `NotAfter`) clears `cert_alert_threshold`.
6. An expired or invalid cert makes the check DOWN unless "ignore TLS errors" is on.

### Data retention

- Heartbeats are kept **90 days** (`WEUP_RETENTION_DAYS`), then deleted by a
  job that runs at start-up and then every 24 h (in batches, one monitor at a time),
  followed by `PRAGMA incremental_vacuum`.
- Uptime and latency numbers are computed from raw heartbeats with an index on
  `(monitor_id, time)`. At 200 monitors × 60 s × 90 days ≈ 26 M rows. No aggregate tables.
- **Uptime % = UP beats ÷ (UP + DOWN beats).** PENDING beats are not counted,
  because they are not confirmed outages. Paused time has no beats, so it is
  not counted either.
- Stats results are cached in memory for 60 s per monitor and window. The
  dashboard polls every 10 s but SQLite does the heavy query at most once a minute.
- A window longer than the retention period (for example `90d` with 30-day
  retention) covers only the data that exists.
- An **outage** is a run of DOWN beats. It starts at the first DOWN beat and ends
  at the next UP beat.

---

## 4. Data model

PRAGMAs on open: `journal_mode=WAL`, `synchronous=NORMAL`, `foreign_keys=ON`,
`busy_timeout=5000`. `auto_vacuum=INCREMENTAL` is set when the DB is created.
One pool of up to 4 connections. `BEGIN IMMEDIATE` plus `busy_timeout` makes the
rare overlapping write wait instead of fail. All pending migrations run in one
transaction.

```sql
CREATE TABLE user (
  id            INTEGER PRIMARY KEY,
  username      TEXT NOT NULL UNIQUE,
  password_hash TEXT NOT NULL,
  created_at    INTEGER NOT NULL               -- unix seconds
);

CREATE TABLE session (
  token_hash  TEXT PRIMARY KEY,                -- sha256 of cookie value
  user_id     INTEGER NOT NULL REFERENCES user(id) ON DELETE CASCADE,
  expires_at  INTEGER NOT NULL
);

CREATE TABLE api_key (
  id           INTEGER PRIMARY KEY,
  name         TEXT NOT NULL,
  prefix       TEXT NOT NULL UNIQUE,           -- shown in UI to identify the key
  key_hash     TEXT NOT NULL,                  -- sha256 of full key
  read_only    INTEGER NOT NULL DEFAULT 1,
  created_at   INTEGER NOT NULL,
  last_used_at INTEGER
);

CREATE TABLE monitor (
  id               INTEGER PRIMARY KEY,
  name             TEXT NOT NULL,
  type             TEXT NOT NULL CHECK (type IN ('http','tcp','ping')),
  target           TEXT NOT NULL,              -- URL | host:port | host
  interval_s       INTEGER NOT NULL DEFAULT 60,
  timeout_s        INTEGER NOT NULL DEFAULT 10,
  retries          INTEGER NOT NULL DEFAULT 2,
  keyword          TEXT,                       -- http only
  ignore_tls       INTEGER NOT NULL DEFAULT 0, -- http only
  active           INTEGER NOT NULL DEFAULT 1,
  cert_expires_at  INTEGER,                    -- https only
  cert_alert_threshold INTEGER,                -- last threshold alerted (14/7/1)
  created_at       INTEGER NOT NULL,
  updated_at       INTEGER NOT NULL
);

CREATE TABLE heartbeat (
  monitor_id  INTEGER NOT NULL REFERENCES monitor(id) ON DELETE CASCADE,
  time        INTEGER NOT NULL,                -- unix seconds
  status      INTEGER NOT NULL,                -- 0 down, 1 up, 2 pending
  fail_count  INTEGER NOT NULL DEFAULT 0,      -- failures in a row (restores retries on restart)
  latency_ms  INTEGER,
  message     TEXT
);
CREATE INDEX heartbeat_monitor_time ON heartbeat(monitor_id, time);

CREATE TABLE webhook (
  id         INTEGER PRIMARY KEY,
  name       TEXT NOT NULL,
  url        TEXT NOT NULL,
  secret     TEXT,                             -- optional HMAC secret
  active     INTEGER NOT NULL DEFAULT 1,
  created_at INTEGER NOT NULL
);
```

Six tables. Status changes (outages) are found from heartbeats, not stored separately.

---

## 5. REST API

### Conventions

- Base path `/api/v1`. JSON in and out. `snake_case` fields.
- Times are RFC 3339 UTC strings (`2026-12-07T16:00:00Z`).
- Success: `{"data": ...}`. Error: `{"error": "monitor 42 not found"}` with the matching HTTP status.
  `DELETE` and logout answer `204` with no body.
- Bodies must be `Content-Type: application/json`; unknown fields are rejected.
- List limits: `?limit=` (default 100, max 1000) plus `?since=` / `?until=` for time ranges.

### Auth

| Client | How |
|---|---|
| Web UI | Session cookie (`HttpOnly`, `SameSite=Strict`), 30-day expiry |
| Scripts | `Authorization: Bearer wu_<8-char prefix>_<32-byte secret>` |

- The server stores only the SHA-256 hash of a key. The full key is shown once.
- `read_only` keys (the default) can call the `GET` endpoints for monitoring data only.
- `last_used_at` is written at most once a minute per key.
- API keys are created and deleted from the UI (session only).
- Login is rate limited: 5 failed tries per IP per minute.
- `/auth/setup` works only while no user exists. Run setup right after the first start.
- `we-up reset-password` sets a random password, prints it once, and deletes
  every session. It is a command, not an endpoint, so only someone with access
  to the host can use it.

### Endpoints

The full reference, with every field and response shape, is in [API.md](API.md).

| Method | Path | Description |
|---|---|---|
| GET | `/summary` | Count of up / down / pending / paused monitors |
| GET | `/monitors` | All monitors with current status, last latency, 24 h uptime, cert expiry |
| GET | `/heartbeats/recent` | Last 100 beats of every monitor, from memory. `?since=` returns only newer beats (the UI uses this when it polls) |
| POST | `/monitors` | Create |
| GET | `/monitors/{id}` | One monitor |
| PATCH | `/monitors/{id}` | Update (also used to pause: `{"active": false}`) |
| DELETE | `/monitors/{id}` | Delete with its heartbeats |
| GET | `/monitors/{id}/heartbeats` | Raw results. `?since=&until=&limit=` |
| GET | `/monitors/{id}/stats` | Uptime % and avg latency for 24 h, 7 d, 30 d, 90 d |
| GET | `/monitors/{id}/latency` | Average latency in 144 buckets over `?window=24h`, `7d`, `30d`, or `90d` (the UI's chart) |
| GET | `/monitors/{id}/outages` | DOWN periods: start, end (null if ongoing), duration, first error message. `?since=&limit=` |
| GET | `/webhooks` · POST | List · create (write access: webhook URLs often contain tokens) |
| PATCH · DELETE | `/webhooks/{id}` | Update · delete |
| POST | `/webhooks/{id}/test` | Send a `test` event now: `204`, or `502` with the reason |
| GET · POST | `/api-keys` | List · create (session only) |
| DELETE | `/api-keys/{id}` | Revoke (session only) |
| GET | `/auth/status` | Whether setup is needed and who is logged in (the UI's first call) |
| POST | `/auth/setup` | Create the admin user (works only when no user exists) |
| POST | `/auth/login` · `/auth/logout` | Session |
| GET | `/healthz` | `200 ok`, no auth |

### Example

```
GET /api/v1/monitors/3/stats
Authorization: Bearer wu_a1b2c3d4_...

{
  "data": {
    "monitor_id": 3,
    "status": "up",
    "uptime":     { "24h": 1.0,  "7d": 0.9993, "30d": 0.9981, "90d": 0.9990 },
    "latency_ms": { "24h": 12,   "7d": 14,     "30d": 13,     "90d": 13 },
    "cert_expires_at": "2027-02-14T00:00:00Z"
  }
}
```

---

## 6. Webhook payload

One `POST` with `Content-Type: application/json`. Events: `monitor.down`,
`monitor.up`, `cert.expiring`, `test`.

Fields: `event`, `time`, `monitor` (id, name, type, target), `status`,
`message`, `latency_ms`, `cert_expires_at` and `days_left` (HTTPS monitors),
`down_since` (down and up), and `down_duration_s` (up). A field that does not
apply is `null`. If the webhook has a secret, the request has
`X-WeUp-Signature: sha256=<hex HMAC-SHA256 of the body>`. The example and the
exact rules are in [API.md](API.md), "What We Up sends".

The payload works directly with ntfy, Home Assistant, n8n, or a small script.
Discord/Slack need their own format; add a `format` field to `webhook` later if wanted.

---

## 7. Web UI

Full-width pages with a top bar: **Monitors**, **Webhooks**, **API keys**.
The UI says "webhook" for every alert, because that is the only channel. The UI
speaks in situations, not protocols: "website", "service on a port", "device on
the network" instead of HTTP, TCP, and ping.

1. **Setup / Login** — first run creates the admin user; later runs show login.
2. **Monitors (dashboard)** — a headline sentence ("All 12 monitors are up" or
   "1 of 12 monitors is down"), then four overview tiles computed from
   `/monitors` (counts by status; average 24 h uptime and the lowest monitor;
   the down monitors, longest outage first, with a link to it; the next
   certificate expiry), then three groups: **Needs attention** (down,
   or failing with retries left) with the check message and a likely cause,
   **Up** with heartbeat bar (last 100 beats), 24 h uptime, and response time,
   and **Paused**. A filter box shows above 8 monitors. On load it
   calls `/monitors` and `/heartbeats/recent`; every 10 s it calls `/monitors`
   and `/heartbeats/recent?since=<last beat time>`.
3. **Monitor detail** — data first, few words. Boxes for type, interval, and
   target. A status panel with the state ("Up", "Failing", "Down for 5m",
   "Waiting for first check") and figures: failed checks (when failing),
   response time, last check, 24 h uptime. When it is not up: the raw check
   message and a likely cause for common errors (DNS, refused, timeout, TLS,
   ping not allowed). Then the heartbeat bar, tiles for uptime and average
   latency over 24 h/7 d/30 d/90 d plus a certificate tile (days left, expiry
   date), the response-time chart (SVG, from `/latency`), and outages.
   Buttons: pause/resume, edit. While a new monitor waits for its first
   check, the page polls every 2 s.
4. **Add / edit monitor** — first "What do you want to watch?" (three cards),
   then the address with a warning when it does not fit the choice, then an
   optional name (default: the host name). Website options (keyword, accept any
   certificate) and timing (interval, "alert after N failed checks" = retries + 1,
   timeout) are folded away with a one-line summary. Delete is on the edit page.
5. **Webhooks** — add (sends a test at once), edit, test, pause, delete. A
   **Documentation** button opens `/webhooks/reference`: when each event
   is sent, the retry schedule, an example body, what each field holds, and a
   link to the API docs (API.md on GitHub).
6. **API keys** — create (read-only unless "Allow changes"), copy once, revoke.
   An **API docs** button opens API.md on GitHub.

Built size target: under 150 KB gzip.

---

## 8. Configuration

Environment variables only.

| Variable | Default | Description |
|---|---|---|
| `WEUP_PORT` | `3001` | Listen port |
| `WEUP_DATA_DIR` | `./data` (`/data` in Docker) | Folder for `we-up.db` |
| `WEUP_RETENTION_DAYS` | `90` | Heartbeat retention |
| `WEUP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

Everything else (monitors, webhooks, keys) lives in the database and is managed
through the UI or API.

---

## 9. Deployment

- `docker-compose.yml` is for people who run the published image: no `build`, usage notes at the top:

  ```yaml
  services:
    we-up:
      image: chartester/we-up:latest
      restart: unless-stopped
      ports: ["3001:3001"]
      volumes: ["we-up-data:/data"]                # named volume, writable by the non-root user
      sysctls:
        net.ipv4.ping_group_range: "0 2147483647"   # unprivileged ping
  volumes:
    we-up-data:
  ```

  The image runs as uid 65532. To use a host folder instead of the named
  volume, mount `./data:/data` and run `sudo chown 65532:65532 ./data`.

- Dockerfile: Node stage builds the UI, Go stage builds the binary,
  final image `gcr.io/distroless/static`. Target < 20 MB.
- Build for the rack's CPU with `make build-arm64` or `make build-amd64`.
  Outside Docker on Linux, ping needs `sysctl -w net.ipv4.ping_group_range="0 2147483647"`.
- Docker `HEALTHCHECK` runs `/we-up healthcheck`, which calls the local `/healthz`
  (the image has no shell or curl).
- Backup: `docker compose stop && docker compose cp we-up:/data/we-up.db ./we-up-backup.db && docker compose start`.
  Stop first: a running database can have recent writes in `we-up.db-wal`.
  The README has the restore command (it must `chown` the file to uid 65532).
- Upgrade: `docker compose pull && docker compose up -d`. Migrations run at start-up.
- Releases: the version is the git tag. A merged pull request with a `bump:patch`, `bump:minor`, or `bump:major` label pushes the next tag and makes a **draft** GitHub release (`.github/workflows/release.yml`, with the built-in `github.token`; no deploy). No label, no version. When the owner publishes the draft, `.github/workflows/publish.yml` pushes `chartester/we-up:<version without v>` and `:latest` (amd64 + arm64) to Docker Hub. Publishing a release is the only trigger.

### Resource targets

| Metric | Target |
|---|---|
| Idle RAM | < 20 MB |
| RAM with 100 monitors at 60 s | < 40 MB |
| CPU with 100 monitors | < 1 % of one core |
| Docker image | < 20 MB |

---

## 10. Repository layout

```
we-up/
├── main.go                 # commands (serve, healthcheck, reset-password, version), start-up, shutdown
├── internal/
│   ├── config/             # WEUP_* environment variables
│   ├── db/                 # open, pragmas, migrations/*.sql, queries
│   ├── check/              # scheduler.go, state.go, http.go, tcp.go, ping.go
│   ├── alert/              # queue + webhook sender
│   └── api/                # handlers, auth middleware, SPA fallback to index.html
├── ui/                     # Vue 3 + Vite app (see "Web UI code" in CLAUDE.md)
│   └── embed.go            # package ui: go:embed dist (go:embed cannot reach parent folders)
├── .github/workflows/      # release.yml (tag + draft release on merge), publish.yml (Docker Hub on publish)
├── Dockerfile
├── docker-compose.yml
├── Makefile
├── DESIGN.md
├── LICENSE
└── README.md
```

---

## 11. Testing

- **Unit:** state machine (every row of the table in section 3, restart restore),
  cert threshold logic, uptime/outage queries, API key hashing.
- **Checkers:** HTTP and TCP against local `httptest` / TCP listeners.
- **API:** `httptest` against a temp SQLite file, one test per endpoint.
- **Manual smoke test** in the README: setup → add monitor → see beats → stop target → get webhook.

---

## 12. Ideas for later (not built)

DNS monitor · push monitor · Discord/ntfy native formats · simple status page ·
maintenance pause window · Prometheus `/metrics`.
