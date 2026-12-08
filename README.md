# we-up

A small, self-hosted uptime monitor for a home lab.
Inspired by [Uptime Kuma](https://github.com/louislam/uptime-kuma).

- Checks websites (HTTP/HTTPS), TCP ports, and ping.
- Shows up/down history, uptime, latency, and outages in a web UI.
- Sends a webhook when a monitor goes down or comes back up, and before an HTTPS certificate expires.
- Has a REST API with API keys.

## Install

You need Docker with Compose. The image is
[`chartester/we-up`](https://hub.docker.com/r/chartester/we-up), for amd64 and arm64.

```sh
mkdir we-up && cd we-up
curl -fsSLO https://raw.githubusercontent.com/cwebb612/we-up/main/docker-compose.yml
docker compose up -d
```

Open `http://<host>:3001` and create your admin account. We Up starts again by
itself after a reboot.

## First steps

1. Click **Add a monitor**, pick what to watch (a website, a service on a
   port, or a device), and enter its address.
2. On the **Webhooks** page, add a webhook. We Up sends a test webhook when
   you add it.
3. Stop something that you monitor. The monitor turns red and the webhook gets
   a `monitor.down` event. Start it again to get `monitor.up`.

## Everyday tasks

**Upgrade** (take a backup first):

```sh
docker compose pull && docker compose up -d
```

To stay on one version, change `latest` in `docker-compose.yml` to a version
from the [releases page](https://github.com/cwebb612/we-up/releases), such as `0.2.0`.

**Back up and restore:**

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

**Forgot the password:**

```sh
docker compose exec we-up /we-up reset-password
```

It prints a new password one time and logs out every browser.

**Read the logs:** `docker compose logs -f we-up`

## Settings

Change these in the `environment` part of `docker-compose.yml`, then run
`docker compose up -d`.

| Variable | Default | Description |
|---|---|---|
| `WEUP_RETENTION_DAYS` | `90` | Days of history to keep |
| `WEUP_LOG_LEVEL` | `info` | `debug`, `info`, `warn`, or `error` |
| `WEUP_PORT` | `3001` | Port inside the container. To use another port on the host, change only `ports` |

## Behind a reverse proxy

Point the proxy at port 3001. The proxy must send `X-Forwarded-Proto: https`,
so that the login cookie stays on HTTPS. Caddy and Traefik do this. In nginx, add
`proxy_set_header X-Forwarded-Proto $scheme;`.

```
uptime.home.example {
    reverse_proxy localhost:3001
}
```

## Webhooks and API

- [API.md](API.md), "What We Up sends", shows the webhook payload and how to
  check the `X-WeUp-Signature` header.
- Create an API key on the **API keys** page, then read data with it:

  ```sh
  curl -H "Authorization: Bearer wu_..." http://<host>:3001/api/v1/summary
  ```

  [API.md](API.md) lists every endpoint.

## Contributing

[DESIGN.md](DESIGN.md) explains how We Up works and what it will not do.
[CLAUDE.md](CLAUDE.md) has the build commands, the conventions, and the
release process.

## License

MIT. See [LICENSE](LICENSE).
