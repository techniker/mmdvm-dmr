# MMDVM DMR Dispatch

A DMR hotspot and dispatch system in two parts:

- **dmr-edge** runs on a Raspberry Pi 4, Zero 2 W or Zero W with an MMDVM hotspot hat. It
  drives the modem itself (no MMDVMHost), and serves a complete local dispatcher
  console and admin UI over HTTPS: live audio and push-to-talk from the browser,
  text messages, GPS positions, emergencies, recordings. It works stand-alone and
  can additionally connect to a hub.
- **dmr-hub** runs in Docker. It is a Homebrew master for any number of hotspots
  (dmr-edge, or stock MMDVMHost / Pi-Star / WPSD hotspots), bridges calls between
  them and offers the same console across all hotspots, plus admin and public
  dashboards.

Both share one Go engine and one web UI.

![Dispatcher console with two active channels, caller details, messages and push-to-talk](docs/screenshots/console.png)

**Status:** version 0.1.43, running on a Raspberry Pi 4 and a Zero 2 W with an
MMDVM_HS hat; hardware validation with MOTOTRBO radios is done. [PLAN.md](PLAN.md) lists what is verified and the known gaps.

**Contents:** [Screenshots](#screenshots) · [Try it without hardware](#try-it-without-hardware) ·
[Features](#features) · [Boards](#boards) · [Build](#build) ·
[Set up a hotspot](#set-up-a-hotspot) · [Hub](#hub) · [Tools](#bring-up-and-maintenance-tools-on-the-device) ·
[Job tickets](#job-tickets) · [Layout](#layout) · [Licence](#licence) · [Regulatory note](#regulatory-note)

```
 radios ))) MMDVM hat ── UART ── dmr-edge (Pi Zero 2 W) ── Homebrew/UDP ──┐
                                  │  HTTPS console (local)                 │
 radios ))) other hotspots ───────┼──────────────── Homebrew/UDP ─────────┤
                                  │                                        ▼
                                  │                            dmr-hub (Docker) ── HTTPS (Caddy) ── browsers
```

## Screenshots

All names, units and IDs are demo data.

| | |
|---|---|
| ![Red emergency banner with acknowledge and clear buttons above the console](docs/screenshots/emergency.png)<br>**Emergency**: latched until it is acknowledged and cleared | ![Map with radio positions and the track of one radio](docs/screenshots/map.png)<br>**Map**: positions and the track of a radio |
| ![List of recorded calls with player, tags and notes](docs/screenshots/recordings.png)<br>**Calls**: recordings with tags and notes | ![Hub status page with the channels of four hotspots](docs/screenshots/hub.png)<br>**Hub**: all hotspots on one page |
| ![Modem page with live signal strength and bit error rate graphs](docs/screenshots/modem.png)<br>**Modem**: live signal strength and bit error rate | ![Paging form and list of sent pages](docs/screenshots/paging.png)<br>**POCSAG**: paging with an address book |

## Try it without hardware

The demo server simulates calls, positions, messages, emergencies and voice.
It needs only Node:

```sh
cd web && npm ci && npm run build
npm run mock          # hotspot; "npm run mock:hub" for the hub
```

Open http://127.0.0.1:8787 and sign in with `admin` / `admin`.

To run the real hub with a simulated hotspot (needs Go; build the web UI first
as above, then run from the repository root):

```sh
go run ./cmd/dmr-hub -data /tmp/hub -http 127.0.0.1:8080
# set a Homebrew password and a dispatcher ID in Settings, then:
go run ./cmd/dmr-fakespot -hub 127.0.0.1:62031 -password <password> -dispatcher <id>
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
| Disable / enable a radio over the air (Motorola, admin only) | ✓ | ✓ |
| Remote monitor (Motorola, admin only; needs a captured frame, see below) | ✓ | ✓ |
| Call alerts (page a radio, radios page the dispatcher) | ✓ | ✓ |
| Announcements: uploaded audio files, text to speech (Piper / eSpeak NG), stoppable | ✓ | ✓ |
| Scheduled station ID and time/date announcements | ✓ | ✓ |
| MQTT: text messages, alerts, queries and spoken text per radio or talkgroup ([docs/mqtt.md](docs/mqtt.md)) | ✓ | ✓ |
| Console returns to a home talkgroup after a call (Settings, Dispatch) | ✓ | ✓ |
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
(UDP 4012, radios with IMPRES batteries). For Hytera no published format was
found; unknown Hytera reports are written to the log with their payload. See
docs/research.md.

Disable and Enable use the Motorola inhibit signalling; the radio must allow it
in its programming, and its confirmation is shown in the directory. The buttons
are in the panel at the top of the console (click any radio in the list to show it
there) and under Edit in the directory. A disabled
radio cannot make emergency calls. Try it on a spare radio first: without an
answer over the air, only the programming software enables a radio again.

Remote monitor opens a radio's microphone; the radio then calls the dispatcher.
Motorola has not published the frame, so it has to be captured once: send a
remote monitor request from a radio that has the function, find `unknown
signalling` in the log and enter the frame under Settings, Dispatch, with
`TTTTTT` for the target ID and `SSSSSS` for the sender ID. The call that answers
is shown, played and recorded for administrators only; others see a busy channel.
With an uplink, enter the frame on the hotspot and on the hub, otherwise the
other side treats the answer as a normal private call. Emergency calls are never
hidden. Listening in without
consent is a criminal offence in many countries (Germany: §201 StGB).

## Boards

| | Pi 4 / Zero 2 W | Zero W |
|---|---|---|
| Hotspot, web UI, data, GPS, texts, emergencies, battery, raw recordings | ✓ | ✓ |
| Local live audio, browser PTT, recording playback on the Pi | ✓ | – (the md380 vocoder needs ARMv7; use the hub) |

The same image boots on all of them. The USB-C port of the Pi 4 (also its power
input) and the inner micro-USB port of the Zero are a service port:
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

Requirements: Go 1.21+ (`make` fetches the exact version from `go.mod`), Node 22+, Docker.

```sh
make ui          # web/dist (needed by the Go builds)
make edge        # dist/dmr-edge-linux-armv7
make vocoder     # dist/dmr-vocoder-armhf (downloads and verifies the md380 firmware)
make image       # dist/dmr-edge-<version>-<date>.img.xz
make test        # go vet + unit tests
```

`make image` runs all of these steps. There are no ready-made images to download:
the vocoder contains the md380 radio firmware, which this project does not
redistribute (see [Licence](#licence)), so build the image yourself.

## Set up a hotspot

1. `make image`, then flash: `./image/flash.sh dist/dmr-edge-<version>-<date>.img.xz diskN my-node.json`
   (`my-node.json` is optional and follows `image/provision.schema.json`; see `image/dmr-provision.example.json`).
   Alternatively copy `dmr-provision.json` onto the card's boot partition yourself.
2. Boot the Pi. The provisioning file is imported once and deleted.
3. It takes an address by DHCP on the LAN port or a known Wi-Fi. Without
   either it opens the access point shown on the OLED (default `DMR-Setup`, key
   `dmr-<last 8 digits of the board serial>`).
4. Until the device is set up, the OLED stays on and shows the address and the
   default login. Open `https://<address>` or `https://dmr-edge.local` and sign
   in with `admin` / `admin`; the first login asks for a new password, and
   nothing else works before that. A provisioning file with an `admin` section
   replaces the default login.

   <img src="docs/screenshots/oled-setup.png" width="344" alt="OLED of a new device: address 192.168.1.50 and login admin / admin">

The console login (HDMI and keyboard, USB service port) is also `admin` /
`admin` with a forced change at the first login. It is separate from the web
login. SSH is off; an empty file `ssh` on the boot partition enables it.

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

## Licence

Copyright (C) 2026 Sixtopia.net. GPL-2.0-or-later, see [LICENSE](LICENSE).

- The DMR coding layer follows G4KLX MMDVMHost (GPLv2).
- `vocoder-helper/vendor/md380_vocoder` is by Doug McLain AD8DP, based on
  md380tools (GPLv2+).
- `firmware/mmdvm_hs` holds builds of MMDVM_HS (GPLv2) with a patch; source and
  build steps are in [its README](firmware/mmdvm_hs/README.md).
- The md380 firmware image is not part of this repository. It is downloaded at
  build time and ends up in `dmr-vocoder-armhf`, in the SD card image and in the
  hub container image. Do not redistribute those builds; using them is your
  responsibility.
- `github.com/eclipse/paho.mqtt.golang` is used under the Eclipse Distribution
  License 1.0 (BSD-3-Clause).
- Map tiles: © OpenStreetMap contributors.

## Regulatory note

Germany (AFuV/AFuG), summarised in docs/research.md §5: an attended hotspot runs
under your own callsign; an unattended, internet-linked one needs a separate §13
assignment; remote operation (§13a) is for Class A holders under their own
callsign, and shared remote use by several amateurs only for club stations. No
encryption, no third-party traffic. Default frequency 433.625 MHz (DARC band plan
segment for attended DV hotspots). Dispatch with non-licensed staff needs a
commercial frequency assignment. A Wi-Fi hotspot is not a certified emergency system.
