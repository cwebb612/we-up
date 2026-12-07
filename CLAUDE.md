# We Up: notes for agents

We Up is a small, self-hosted uptime monitor (a simplified Uptime Kuma) for one
person's home lab. `PLAN.md` is the source of truth for scope and behavior.
Read sections 1 and 3 before you change behavior.

## Principles

- **Simple over clever.** This is an uptime checker, not a platform. Pick the
  plain, obvious solution. Three clear lines beat one clever abstraction.
- **Stay in scope.** PLAN.md section 1 lists what is out. Do not add a feature,
  option, or setting that the plan does not ask for.
- **Standard library first.** Go dependencies today: `modernc.org/sqlite`,
  `pro-bing`. Add a new one only when the standard library cannot do the job.
- **Delete before you add.** If net/http, database/sql, or SQLite already does
  something, do not wrap or repeat it (for example: net/http already recovers
  handler panics).
- **Keep PLAN.md true.** When behavior changes, update the plan in the same commit.

## Layout

| Path | What it holds |
|---|---|
| `main.go` | Commands, start-up, and shutdown order (HTTP → checks → database) |
| `internal/config` | `WEUP_*` environment variables |
| `internal/db` | Open + migrations + every SQL query. Models (`Monitor`, `Heartbeat`, `Status`) live here |
| `internal/db/migrations` | Numbered SQL files. Never edit one that has shipped; add `000N_name.sql` |
| `internal/check` | Checkers (one file per monitor type), retry state machine, scheduler |
| `internal/api` | HTTP handlers, web UI file serving |
| `ui/` | Vue 3 + TypeScript app, embedded into the binary by `ui/embed.go` |

## Conventions

- **SQL lives only in `internal/db`.** Other packages call methods on `*db.DB`.
- **Times** are `time.Time` in Go and unix seconds (UTC) in SQLite.
- **Errors** are wrapped once with context: `fmt.Errorf("create monitor: %w", err)`.
  Log an error or return it, not both.
- **Logging** uses `log/slog` key-value pairs: `log.Warn("monitor down", "monitor", m.Name)`.
- **Comments** explain why, not what. Every exported name has a doc comment.
- **Tests** sit next to the code, are table-driven where there are several cases,
  and use a real SQLite file in `t.TempDir()` instead of mocks. Fake only the
  network edge (a `Checker`, an `httptest.Server`).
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
