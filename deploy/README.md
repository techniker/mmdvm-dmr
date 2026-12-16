# dmr-hub deployment

The hub runs as two containers:

| service | role | ports |
|---|---|---|
| `hub`   | `dmr-hub`: Homebrew server for the edge nodes, dispatch engine, REST/WebSocket API and web UI | `62031/udp` published (Homebrew), `8080/tcp` internal only |
| `caddy` | TLS termination (Let's Encrypt), HTTP/2 + HTTP/3, WebSocket pass-through to `hub:8080` | `80/tcp`, `443/tcp`, `443/udp` |

State lives in named volumes: `hub-data` (`/var/lib/dmr-hub`: database, recordings,
config) and `caddy-data` (certificates). Back up `hub-data`.

## Requirements

- Docker Engine with the compose plugin (x86_64 or arm64 host).
- A DNS name pointing at the host, and inbound `80/tcp`, `443/tcp+udp`, `62031/udp`.
- `dist/dmr-vocoder-armhf` built before the image (see below).

## Build and start

```sh
# from the repository root
vocoder-helper/build.sh            # -> dist/dmr-vocoder-armhf

cd deploy
cp .env.example .env               # set DMR_HUB_DOMAIN (and optionally the Homebrew port)
docker compose up -d --build
docker compose logs -f hub
```

Open `https://<DMR_HUB_DOMAIN>/`. On first start the UI asks for the initial admin
account (`/api/setup`).

Without a public DNS name (lab use), leave `DMR_HUB_DOMAIN=localhost`; Caddy then
serves a certificate from its internal CA, which browsers will warn about.

## Vocoder

Transcoding between AMBE+2 and PCM (browser audio) uses `dmr-vocoder`, a static
32-bit ARM program. On x86_64 and arm64 hosts the hub starts it as
`qemu-arm-static /usr/local/bin/dmr-vocoder` (user-mode emulation, no binfmt or
privileges needed); one helper process runs per active audio stream. Under
emulation one process encodes several thousand frames per second, so a single core
serves dozens of simultaneous streams (a stream needs 50 frames/s).

## Configuration

| variable | default | purpose |
|---|---|---|
| `DMR_HUB_DOMAIN` | `localhost` | Public host name for HTTPS (Caddyfile) |
| `DMR_HOMEBREW_PORT` | `62031` | Published UDP port for edge uplinks |
| `DMR_HUB_VERSION` | `dev` | Version string baked into the binary |
| `DMR_HUB_IMAGE` | `dmr-hub:latest` | Image tag (set to a registry path to pull instead of build) |
| `TZ` | `Europe/Berlin` | Time zone of the hub container |

The hub process itself gets `DMR_DATA_DIR`, `DMR_HTTP_LISTEN`, `DMR_HOMEBREW_LISTEN`
and `DMR_VOCODER` from `docker-compose.yml`. Everything else (Homebrew password,
peers, talkgroups) is configured in the web UI and stored in `hub-data`.

Edge nodes point their uplink (`uplink.address`, `uplink.port`, `uplink.password`) at
this host.

## Security notes

- The `hub` container runs as an unprivileged user with a read-only root filesystem,
  no capabilities and `no-new-privileges`.
- Port 8080 is not published; only Caddy reaches it on the compose network.
- For certificate expiry mails, set `email` in the global block of the `Caddyfile`.

## Updating

```sh
git pull
vocoder-helper/build.sh
cd deploy && docker compose up -d --build
```

## Backup

```sh
docker run --rm -v dmr-hub_hub-data:/data -v "$PWD":/backup debian:trixie-slim \
  tar czf /backup/dmr-hub-$(date +%F).tar.gz -C /data .
```
