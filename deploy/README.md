# Running a hub

The hub runs as two containers: `hub` is the application, `caddy` in front of it takes
care of HTTPS and certificates.

## What you need

- A server with Docker and the compose plugin (x86_64 or arm64).
- A domain name that points to it.
- Open ports: 80 and 443 (TCP), 443 (UDP, for HTTP/3), and 62031 (UDP) for the
  hotspots.

The hotspots' protocol isn't encrypted. If you can, put the server and the hotspots
into a VPN such as WireGuard and don't open 62031 to the internet.

## Start

In the repository root:

```sh
vocoder-helper/build.sh        # builds dist/dmr-vocoder-armhf
cd deploy
cp .env.example .env           # enter your domain
docker compose up -d --build
docker compose logs -f hub
```

At its first start the hub writes a setup code to the log. Open
`https://<your domain>/` and create the admin account with that code; without it nobody
can. The code changes with every restart until the account exists, so use the last one.

To try it without a domain, set `DMR_HUB_DOMAIN=localhost`. Caddy then makes its own
certificate, and the browser warns about it.

## Connect hotspots

1. On the hub, open Settings, Homebrew master, and choose **Pair a hotspot**. The code
   it shows works once, for ten minutes.
2. On the hotspot, open Settings, Hub uplink, and enter your domain and the code.

The hotspot gets a password of its own, appears in the hub's list and connects. It
needs its own DMR ID for that. To lock a hotspot out again, delete it from the list and
save; it is disconnected within seconds. Do the same before you pair a hotspot again, for
example after writing a new SD card.

Pairing runs over HTTPS and needs a valid certificate, so it doesn't work with
`localhost`. The connection afterwards is the unencrypted Homebrew protocol. If your
hotspots reach the hub through a VPN, or you changed `DMR_HOMEBREW_PORT`, enter that
address and port in "Address for hotspots" before pairing.

You can also do it by hand, for example for Pi-Star or WPSD: set a default password on
the hub, or add the hotspot with its own one, and enter the server's address, port
62031 and the password on the hotspot.

## Settings in `.env`

| Variable | Default | Meaning |
|---|---|---|
| `DMR_HUB_DOMAIN` | `localhost` | domain name for HTTPS |
| `DMR_HOMEBREW_PORT` | `62031` | UDP port for hotspots |
| `DMR_HUB_VERSION` | `dev` | version shown in the interface |
| `DMR_HUB_IMAGE` | `dmr-hub:latest` | name of the container image |
| `TZ` | `Europe/Berlin` | time zone, used for scheduled announcements |

Everything else is set in the web interface. To be told about certificate problems,
enter your email address in the `Caddyfile`.

If you use your own reverse proxy instead of Caddy, let it pass WebSockets through and
set the `X-Real-IP` header, and enter its address in `DMR_TRUSTED_PROXIES` in
`docker-compose.yml`. Failed logins are then counted per visitor.

## Audio

The vocoder is a 32-bit ARM program. On a PC server it runs under qemu, which is
included and needs no setup. Up to 8 audio streams run at the same time; the
`-vocoder-max` option of `dmr-hub` changes that.

The container image contains the MD-380 vocoder firmware. Don't push it to a public
registry; see the [licence section](../README.md#licence).

## Update

```sh
git pull
vocoder-helper/build.sh
cd deploy && docker compose up -d --build
```

## Backup

The volume `hub-data` holds the settings, accounts, database and recordings. Stop the
hub while copying it, so that the database is complete:

```sh
cd deploy
docker compose stop hub
docker run --rm -v dmr-hub_hub-data:/data -v "$PWD":/backup debian:trixie-slim \
  tar czf /backup/dmr-hub-$(date +%F).tar.gz -C /data .
docker compose start hub
```

The backup contains passwords for hotspots and MQTT, so keep it somewhere safe.

## Forgotten password

Another admin can set a new one under Users. If there is none, remove all accounts. Calls,
settings and hotspots stay:

```sh
cd deploy
docker compose stop hub
docker run --rm -v dmr-hub_hub-data:/data debian:trixie-slim sh -c \
  'apt-get update -qq && apt-get install -yqq sqlite3 &&
   sqlite3 /data/dispatch.db "DELETE FROM sessions; DELETE FROM users;"'
docker compose start hub
docker compose logs hub | grep "setup code"
```

Then create the admin account again with the last setup code shown.
