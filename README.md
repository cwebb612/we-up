# we-up

Self-hosted uptime monitor with a web UI and a key-authenticated REST API.
It works like a much smaller [Uptime Kuma](https://github.com/louislam/uptime-kuma):
one Go binary, one SQLite file, about 13 MB of RAM when idle.

Status: milestone 2 (API and auth) done. The web UI for monitors comes in milestone 4. See [PLAN.md](PLAN.md) for the full design and milestones.

## Run with Docker

```sh
docker compose up -d --build
```

Open http://localhost:3001. Data is in the `we-up-data` volume.

## Build from source

Needs Go 1.27+ and Node 22+ (Node is only used to build the UI).

```sh
make build          # builds ui/dist, then bin/we-up
./bin/we-up         # serves on :3001, data in ./data
make build-arm64    # Linux arm64 binary for a Raspberry Pi or similar
make help           # all tasks
```

## API

Every feature is in the REST API. See [API.md](API.md) for the full reference.

```sh
# First run: create the admin account (or use the web UI)
curl -c cookies -H "Content-Type: application/json" \
  -d '{"username": "admin", "password": "a long password"}' http://localhost:3001/api/v1/auth/setup

# Create a read-only API key for scripts
curl -b cookies -H "Content-Type: application/json" \
  -d '{"name": "my script"}' http://localhost:3001/api/v1/api-keys

# Read data with the key
curl -H "Authorization: Bearer wu_..." http://localhost:3001/api/v1/monitors
```

## Configuration

| Variable | Default | Description |
|---|---|---|
| `WEUP_PORT` | `3001` | Listen port |
| `WEUP_DATA_DIR` | `./data` (`/data` in Docker) | Folder for `we-up.db` |
| `WEUP_RETENTION_DAYS` | `90` | Days of check history to keep |
| `WEUP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

## Development

Run the Go server (`make build-go && ./bin/we-up`) and, in another terminal,
`cd ui && npm run dev`. Vite proxies `/api` and `/healthz` to port 3001.

`make check` runs gofmt, `go vet`, the UI type-check, and all Go tests.

## License

Contains code and design adapted from Uptime Kuma (MIT). See [NOTICE](NOTICE).
