# MMDVM DMR Dispatch

A DMR hotspot and dispatch system in two parts:

- **dmr-edge** runs on a Raspberry Pi Zero 2 W (recommended) or Zero W with an MMDVM hotspot hat. It
  drives the modem itself (no MMDVMHost), and serves a complete local dispatcher
  console and admin UI over HTTPS: live audio and push-to-talk from the browser,
  text messages, GPS positions, emergencies, recordings. It works stand-alone and
  can additionally connect to a hub.
- **dmr-hub** runs in Docker. It is a Homebrew master for any number of hotspots
  (dmr-edge, or stock MMDVMHost / Pi-Star / WPSD hotspots), bridges calls between
  them and offers the same console across all hotspots, plus admin and public
  dashboards.

Both share one Go engine and one web UI.

```
 radios ))) MMDVM hat ── UART ── dmr-edge (Pi Zero 2 W) ── Homebrew/UDP ──┐
                                  │  HTTPS console (local)                 │
 radios ))) other hotspots ───────┼──────────────── Homebrew/UDP ─────────┤
                                  │                                        ▼
                                  │                            dmr-hub (Docker) ── HTTPS (Caddy) ── browsers
```

## Features

| | edge | hub |
|---|---|---|
| Modem driver (MMDVM protocol v1/v2, simplex and duplex) | ✓ | – |
| Homebrew peer / master | peer | master |
| Live audio monitor per channel, browser PTT with arbitration and lease | ✓ | ✓ |
| AMBE+2 transcoding (md380 firmware vocoder, native ARM / qemu on x86) | ✓ | ✓ |
| Call recording (raw AMBE, bit-exact), replay as WAV, tags and notes | ✓ | ✓ |
| Talker alias, embedded GPS, late entry | ✓ | ✓ |
| Motorola ARS (presence), TMS (text with delivery receipts), LRRP (locate, periodic tracking) | ✓ | ✓ |
| Hytera location and text, ETSI short data text (receive) | ✓ | ✓ |
| Radio check (CSBK), emergency alarm acknowledgement on air | ✓ | ✓ |
| Battery level (Motorola IMPRES, UDP 4012), periodic and on demand | ✓ | ✓ |
| Call alerts (page a radio, radios page the dispatcher) | ✓ | ✓ |
| Announcements: uploaded audio files, text to speech (Piper / eSpeak NG), stoppable | ✓ | ✓ |
| Scheduled station ID and time/date announcements | ✓ | ✓ |
| Simplex TX sync auto-detection (repeater mode or Dual Capacity Direct Mode) | ✓ | – |
| OLED screen saver (sleeps after 5 s without new status) | ✓ | – |
| Emergency: voice-call flag and alarm CSBK, latched until ACK + clear, audit trail | ✓ | ✓ |
| Map with tracks (OSM tiles, offline fallback) | ✓ | ✓ |
| Subscriber directory | ✓ | ✓ |
| Public dashboard (optional, read-only) | ✓ | ✓ |
| Roles: viewer, dispatcher, admin | ✓ | ✓ |
| Wi-Fi client with access-point fallback, OLED, status LEDs, watchdog | ✓ | – |
| Motorola Basic Privacy and Enhanced Privacy (ARC4, 40-bit keys by key ID): decrypt, encrypted PTT | ✓ | ✓ |
| Simplex on timeslot 1, 2 or both (`modem.slots`, timeslot 1 needs the `-ts1` hat firmware) | ✓ | – |
| Automatic RX frequency tuning and offset search; Modem tab with live RSSI/BER/frame graphs | ✓ | – |
| Noise filter: syncs without a valid header are not logged as calls | ✓ | – |
| Analog FM radio through a USB sound card (VOX or COS squelch, GPIO PTT) as channel `analog:1` | ✓ | – |
| POCSAG paging from the hat: several paging frequencies, pager address book, POCSAG page in the console | ✓ | – |
| Radios added by hand in the directory (before they are heard) | ✓ | ✓ |
| Job tickets: tickets from radios are reassembled and logged (capture stage, see below) | ✓ | ✓ |

The MMDVM_HS hat uses an ADF7021, a 2FSK/4FSK transceiver: it cannot carry
analog FM audio. Analog FM therefore goes through a separate radio on a sound
card; POCSAG (2FSK at 1200 bit/s) is sent by the hat itself, between DMR traffic.

Battery level comes from Motorola IMPRES over-the-air battery management
(UDP 4012, radios with IMPRES batteries). No other vendor reports battery over
the air; see docs/research.md.

## Boards

| | Zero 2 W | Zero W |
|---|---|---|
| Hotspot, web UI, data, GPS, texts, emergencies, battery, raw recordings | ✓ | ✓ |
| Local live audio, browser PTT, recording playback on the Pi | ✓ | – (the md380 vocoder needs ARMv7; use the hub) |

The same image boots on both. The inner micro-USB port is a service port:
connected to a computer it provides a serial console and a network link with
the Pi at `10.55.0.1` (SSH, https://10.55.0.1).

## Bring-up and maintenance tools (on the device)

| Command | Purpose |
|---|---|
| `mmdvm-probe -scan -freqs <Hz>` | find colour code/talkgroup/ID: scans colour codes 0-15 and prints what is heard |
| `mmdvm-probe -bersweep -freqs <Hz> [-from -1500 -to 1500 -step 250]` | measure the hat's frequency error while a radio transmits; set the best value as `rxOffset`/`txOffset` |
| `mmdvm-probe -frames -freqs <Hz> -rxoffset <Hz>` | log every received burst (BER, sync losses, gaps) |
| `dmr-hat-flash [firmware]` | back up and update the MMDVM_HS firmware (bundled v1.5.2 builds for 14.7456 and 12.288 MHz TCXOs) |
| `dmr-install-tts` | (re)install Piper and voices if they were left out of the image |

Stop the service first (`systemctl stop dmr-edge`) when using `mmdvm-probe`.

Notes from bring-up with a MOTOTRBO radio in Dual Capacity Direct Mode:
the MMDVM_HS firmware only hears direct mode on **timeslot 2**; cheap hats are
often several hundred Hz off frequency (measure with the BER sweep; uncorrected
offsets show as 5-10 % BER and audio drop-outs).

After a power cycle the hat's STM32 can stay silent until it is reset
(`modem not responding` in the log). `dmr-edge` therefore pulses the hat's
NRST line (GPIO21, BOOT0 on GPIO20 held low) at start and whenever the modem
stops answering; set `modem.resetPin` to `-1` for boards wired differently.

## Layout

```
cmd/dmr-edge        Pi binary
cmd/dmr-hub         hub binary
cmd/dmr-fakespot    simulated hotspot for tests and demos
cmd/mmdvm-probe     modem bring-up tool (scan, BER sweep, frame log)
internal/dmr        DMR layer 2: FEC, LC, EMB, CSBK, data headers, voice framing, privacy
internal/dmrdata    DMR layer 3: packet data, IP/UDP, ARS, TMS, LRRP, Hytera
internal/mmdvm      MMDVM modem serial protocol (DMR, POCSAG, frequency changes)
internal/pocsag     POCSAG encoder (alphanumeric, numeric, tone)
internal/homebrew   Homebrew protocol (peer and master)
internal/engine     dispatch core: calls, recording, audio, data, emergencies, PTT
internal/vocoder    AMBE+2 helper process client
internal/audio      PCM, resampling, WAV
internal/announce   announcements and schedules
internal/tts        Piper / eSpeak NG text to speech
internal/store      SQLite (WAL) persistence
internal/web        REST + WebSocket API (docs/api.md)
internal/edge       hotspot node: modem, uplink, analog radio, paging, Wi-Fi, OLED, LEDs
internal/netmgr     NetworkManager control (client / access point)
internal/oled       SSD1306 / SH1106 status display
internal/hub        hub node: peers, bridging
firmware/           MMDVM_HS hat firmware builds (incl. timeslot 1 variants)
web/                Svelte UI (embedded into both binaries)
vocoder-helper/     dmr-vocoder (md380 firmware AMBE+2), static armhf
image/              microSD image builder, flasher, provisioning schema
deploy/             hub Dockerfile, docker-compose, Caddy
docs/               API and package contracts
```

## Build

Requirements: Go 1.23+, Node 22+, Docker.

```sh
make ui          # web/dist
make edge        # dist/dmr-edge-linux-armv7
make vocoder     # dist/dmr-vocoder-armhf (downloads and verifies the md380 firmware)
make image       # dist/dmr-edge-<version>-<date>.img.xz
make test        # go vet + unit tests
```

## Provision a new hotspot

1. `make image`, then flash: `./image/flash.sh dist/dmr-edge-*.img.xz /dev/diskN my-node.json`
   (`my-node.json` follows `image/provision.schema.json`; see `image/dmr-provision.example.json`).
   Alternatively copy `dmr-provision.json` onto the card's boot partition yourself.
2. Boot the Pi. The provisioning file is imported once and deleted.
3. Without a known Wi-Fi it opens the access point shown on the OLED
   (default `DMR-Setup`, key `dmr-<last 8 digits of the board serial>`).
4. Open `https://dmr-edge.local` (or `https://192.168.4.1` in AP mode). Without
   provisioning, the first visitor creates the admin account.

Set **Dispatch → Dispatcher DMR ID** and program it into the radios as the ARS
and TMS server ID; radios then register, accept text messages and answer location
requests.

## Job tickets

MOTOTRBO job tickets (CPS: Job Tickets) are partly supported. A ticket a radio
creates arrives as a TMS message whose text starts with `<JTS>`, sent to the
Job Ticket Server (UDP 4013), often behind a Motorola proprietary data header.
dmr-edge reassembles these packets, including the proprietary header, and logs
them with the full packet (`job ticket data`, `data proprietary header`,
`data to unmapped port identifier` in the log).

The enhanced job ticket protocol (assign, modify, cancel, priority) is not
published. To capture it, program a radio with Job Ticket Server ID = the
dispatcher ID, UDP port 4013, "Enhanced Job Ticket" on, a few statuses and at
least one template, then create and send a ticket from the radio. Sending
tickets to radios and the status workflow follow once the format is decoded
(docs/research.md §6).

## Hub

See `deploy/README.md`. In short:

```sh
cd deploy && cp .env.example .env && docker compose up -d --build
```

Point hotspots at `<hub>:62031` with the Homebrew password set in the hub admin
UI. Keep that port inside a VPN (WireGuard): Homebrew is not encrypted.

## Try without hardware

```sh
go run ./cmd/dmr-hub -data /tmp/hub -http 127.0.0.1:8080
# set a Homebrew password and a dispatcher ID in Settings, then:
go run ./cmd/dmr-fakespot -hub 127.0.0.1:62031 -password <password> -dispatcher <id>
```

## Licence

GPL-2.0-or-later. The DMR coding layer follows G4KLX MMDVMHost (GPLv2); the
vocoder helper links the md380_vocoder library (GPLv2+). The md380 firmware
image is downloaded at build time and never redistributed in this repository;
using it is your responsibility.

## Regulatory note

Germany (AFuV/AFuG), summarised in docs/research.md §5: an attended hotspot runs
under your own callsign; an unattended, internet-linked one needs a separate §13
assignment; remote operation (§13a) is for Class A holders under their own
callsign, and shared remote use by several amateurs only for club stations. No
encryption, no third-party traffic. Default frequency 433.625 MHz (DARC band plan
segment for attended DV hotspots). Dispatch with non-licensed staff needs a
commercial frequency assignment. A Wi-Fi hotspot is not a certified emergency system.
