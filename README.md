# we-up

Self-hosted uptime monitor for a home lab, with a web UI and a key-authenticated REST API.
One Go binary, one SQLite file, about 13 MB of RAM when idle, a 14 MB Docker image.
Inspired by [Uptime Kuma](https://github.com/louislam/uptime-kuma).

It checks HTTP(S), TCP ports, and ping, and keeps 90 days of history. It alerts
a webhook when a monitor goes down or comes back up, and 14, 7, and 1 days
before an HTTPS certificate expires. [DESIGN.md](DESIGN.md) has the full design.

## Run it with Docker

The image is [`chartester/we-up`](https://hub.docker.com/r/chartester/we-up)
on Docker Hub, for amd64 and arm64. On the machine that will run it (Docker with Compose v2):

```sh
mkdir we-up && cd we-up
curl -fsSLO https://raw.githubusercontent.com/cwebb612/we-up/main/docker-compose.yml
docker compose up -d
```

Open `http://<host>:3001` and create the admin account. Data is in the
`we-up-data` volume, and the container starts again by itself after a reboot.

To use one version, not the newest, change `latest` in `docker-compose.yml`
to a version such as `0.1.0`. To build the image yourself from a clone, run
`make docker` (it stamps the git commit as the version); `docker compose up -d` then uses that local image.

### Smoke test

Do this once after you install it (about 5 minutes):

1. Add a TCP monitor for a port you can stop, for example `nas.lan:22`. Set interval 10 s, timeout 5 s, and retries 0.
2. Confirm that the heartbeat bar shows green beats.
3. In Settings, add a webhook with a URL that you can watch (an ntfy topic,
   a Home Assistant webhook, or a request bin), and click "Test".
4. Stop the service on that port. Confirm that the monitor goes red within
   about 20 s and the webhook gets a `monitor.down` alert.
5. Start the service again. Confirm a `monitor.up` alert.

### Ping inside Docker

`docker-compose.yml` sets `net.ipv4.ping_group_range`, so the non-root process
can send ping packets. Keep that line if you change the file.

### Behind a reverse proxy

Point the proxy at port 3001, for example with Caddy:

```
uptime.home.example {
    reverse_proxy localhost:3001
}
```

The proxy must send `X-Forwarded-Proto: https`, so the login cookie is marked
Secure. Caddy and Traefik do this. In nginx, add
`proxy_set_header X-Forwarded-Proto $scheme;`. The login limit (5 failures a
minute) counts by client IP, and behind a proxy every client has the proxy's IP.

### Back up and restore

Stop first, because a running database can have recent writes in `we-up.db-wal`.

```sh
# Back up
docker compose stop
docker compose cp we-up:/data/we-up.db ./we-up-backup.db
docker compose start

# Restore (replaces all current data)
docker compose stop
docker run --rm --volumes-from we-up -v "$PWD":/backup alpine sh -c \
  'cp /backup/we-up-backup.db /data/we-up.db && rm -f /data/we-up.db-wal /data/we-up.db-shm && chown 65532:65532 /data/we-up.db'
docker compose start
```

### Upgrade

Take a backup first. Database changes apply by themselves at start-up.

```sh
docker compose pull
docker compose up -d
```

The [releases page](https://github.com/cwebb612/we-up/releases) lists what
changed in each version.

## Configuration

Set these in the `environment` part of `docker-compose.yml`.

| Variable | Default | Description |
|---|---|---|
| `WEUP_PORT` | `3001` | Listen port (change `ports` in the compose file too) |
| `WEUP_DATA_DIR` | `./data` (`/data` in Docker) | Folder for `we-up.db` |
| `WEUP_RETENTION_DAYS` | `90` | Days of check history to keep |
| `WEUP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, `error` |

Logs go to standard error: `docker compose logs -f we-up`.

## Webhooks

Every alert goes to every active webhook as one JSON `POST`. With a secret,
the request has an `X-WeUp-Signature` header, so the receiver can check that
We Up sent it. [API.md](API.md), "What We Up sends", has the payload and the
signature rule.

## API

Every feature is in the REST API. See [API.md](API.md) for the full reference.

```sh
# Create a read-only API key in Settings, then:
curl -H "Authorization: Bearer wu_..." http://localhost:3001/api/v1/summary
curl -H "Authorization: Bearer wu_..." http://localhost:3001/api/v1/monitors
```

## Build from source

Needs Go 1.27+ and Node 22+ (Node only builds the UI).

```sh
make build          # builds ui/dist, then bin/we-up
./bin/we-up         # serves on :3001, data in ./data
make build-arm64    # Linux arm64 binary for a Raspberry Pi or similar
make help           # all tasks
```

Outside Docker on Linux, ping needs
`sudo sysctl -w net.ipv4.ping_group_range="0 2147483647"`.
The binary has two other commands: `we-up version` and `we-up healthcheck`.

## Development

Run the Go server (`make build-go && ./bin/we-up`) and, in another terminal,
`cd ui && npm run dev`. Vite proxies `/api` and `/healthz` to port 3001.

`make check` runs gofmt, `go vet`, the UI type-check, and all Go tests.
The [Check workflow](.github/workflows/check.yml) runs it on every pull request.
Read [CLAUDE.md](CLAUDE.md) before you change code: it has the conventions.

### Releases

The version is the git tag (`v0.1.0`). To release, put one label on the pull
request before you merge it: `bump:patch` for a fix, `bump:minor` for a
feature, or `bump:major` for a breaking change. On merge, the
[Release workflow](.github/workflows/release.yml) creates the next tag and a
GitHub release, then pushes `chartester/we-up:<version>` and `:latest` to
Docker Hub. A pull request with no `bump:` label releases nothing.

To publish an existing tag again, run the "Publish to Docker Hub" workflow by
hand with that tag. Publishing needs the repository variable `DOCKER_USERNAME`
and the secret `DOCKER_TOKEN`.

## License

MIT. See [LICENSE](LICENSE).
