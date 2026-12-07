# We Up: notes for agents

We Up is a small, self-hosted uptime monitor for one
person's home lab. `PLAN.md` is the source of truth for scope and behavior.
Read sections 1 and 3 before you change behavior.

## Principles

- **Simple over clever.** This is an uptime checker, not a platform. Pick the
  plain, obvious solution. Three clear lines beat one clever abstraction.
- **Stay in scope.** PLAN.md section 1 lists what is out. Do not add a feature,
  option, or setting that the plan does not ask for.
- **Standard library first.** Go dependencies today: `modernc.org/sqlite`,
  `pro-bing`, `x/crypto` (bcrypt). Add a new one only when the standard library cannot do the job.
- **Delete before you add.** If net/http, database/sql, or SQLite already does
  something, do not wrap or repeat it (for example: net/http already recovers
  handler panics).
- **Keep the docs true.** When behavior changes, update PLAN.md in the same
  commit. When an endpoint or field changes, update API.md too.

## Layout

| Path | What it holds |
|---|---|
| `main.go` | Commands, start-up, and shutdown order (HTTP → checks → alerts → database) |
| `internal/config` | `WEUP_*` environment variables |
| `internal/db` | Open + migrations + every SQL query, one file per table. Models (`Monitor`, `Heartbeat`, `Status`, ...) live here. `query.go` holds the shared helpers |
| `internal/db/migrations` | Numbered SQL files. Never edit one that has shipped; add `000N_name.sql` |
| `internal/check` | Checkers (one file per monitor type), retry state machine, certificate thresholds, scheduler |
| `internal/alert` | Webhook payload, queue with 2 workers and retries, HMAC signature. `main.go` passes `Sender.Notify` to the scheduler as `OnEvent` |
| `internal/api` | HTTP handlers. `server.go` holds the route table with each route's access level; `auth.go` access checks; `session.go` login; `respond.go` shared request and response helpers; one file per resource |
| `ui/` | Vue 3 + TypeScript app, embedded into the binary by `ui/embed.go` |

## Conventions

- **SQL lives only in `internal/db`.** Other packages call methods on `*db.DB`.
  Each table has a `xColumns` constant and a `scanX(scanner)` function; queries
  go through `queryRow` / `queryRows` / `insert` / `execOne` (`query.go`), and a
  missing row is `db.ErrNotFound`.
- **Times** are `time.Time` in Go and unix seconds (UTC) in SQLite.
- **Errors** are wrapped once with context: `fmt.Errorf("create monitor: %w", err)`.
  Log an error or return it, not both.
- **Logging** uses `log/slog` key-value pairs: `log.Warn("monitor down", "monitor", m.Name)`.
- **Comments** explain why, not what. Every exported name has a doc comment.
- **Tests** sit next to the code, are table-driven where there are several cases,
  and use a real SQLite file in `t.TempDir()` instead of mocks. Fake only the
  network edge (a `Checker`, an `httptest.Server`).
- **API handlers** decode with `readJSON`, answer with `writeData` / `writeError`,
  and send unexpected errors to `s.serverError` (logs it, answers 500) or
  database errors to `s.dbError` (404 for `db.ErrNotFound`, else 500). API
  structs (`monitorJSON`, ...) live in `internal/api`; `internal/db` models have
  no JSON tags. Validation messages start with the field name: `"interval_s: ..."`.
- **New endpoint:** add one `route(...)` line in `server.go` with its access
  level, a handler, a test through `newTestAPI`, and a row in API.md.
- **New monitor type:** one file in `internal/check` that implements `Checker`,
  one entry in `defaultCheckers`, one migration that widens the `type` CHECK.

## Commands

```sh
make check   # gofmt, go vet, UI type-check, all Go tests with -race (run before every commit)
make build   # UI + bin/we-up
make help    # everything else
```

## Workflow

- One milestone or one fix per branch and pull request. Do not mix them.
- Do not start dev servers or browser tests; the owner does manual testing.
