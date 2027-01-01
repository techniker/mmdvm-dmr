# MMDVM DMR Dispatch

Turn a Raspberry Pi with an MMDVM hotspot hat into a small DMR dispatch centre:
listen and talk from the browser, send texts to radios, see them on a map, play
back recorded calls and handle emergency alarms.

![Dispatcher console with two active channels, caller details, messages and push-to-talk](docs/screenshots/console.png)

There are two programs. You can start with the first and add the second later, or
never:

- **dmr-edge** runs on the Pi. It talks to the hat directly, without MMDVMHost,
  and serves the console over HTTPS. It needs no internet connection and no server.
- **dmr-hub** runs in Docker on a server. It connects several hotspots, passes
  calls between them and shows them all in one console. Besides dmr-edge it
  accepts ordinary MMDVMHost, Pi-Star and WPSD hotspots.

```
 radios ))) MMDVM hat ── dmr-edge (Pi) ──── Homebrew/UDP ──┐
                             │                             ├── dmr-hub (Docker) ── HTTPS ── browsers
                             └── HTTPS ── browsers         │
 radios ))) other hotspots ───────────── Homebrew/UDP ─────┘
```

It runs on a Raspberry Pi 4 and a Zero 2 W with an MMDVM_HS hat and has been
tested with MOTOTRBO radios (DP4801e and R7). Some functions still need testing on
the air; they are listed under [Known gaps](docs/architecture.md#known-gaps).

**Contents:** [Try it](#try-it-without-hardware) · [What it does](#what-it-does) ·
[Hardware](#hardware) · [Build](#build) · [Set up a hotspot](#set-up-a-hotspot) ·
[Set up a hub](#set-up-a-hub) · [Troubleshooting](#troubleshooting) ·
[Documentation](#documentation) · [Before you transmit](#before-you-transmit) ·
[Licence](#licence)

## Try it without hardware

The demo server makes up calls, positions, messages and emergencies. All you need
is Node 22 or newer:

```sh
cd web
npm ci && npm run build
npm run mock          # a hotspot; "npm run mock:hub" shows a hub
```

Open http://127.0.0.1:8787 and sign in with `admin` / `admin`.

You can also run the real hub with a simulated hotspot. This needs Go as well.
Build the web interface as above, then run in the repository root:

```sh
go run ./cmd/dmr-hub -data /tmp/hub -http 127.0.0.1:8080
```

Open http://127.0.0.1:8080 and create the admin account with the setup code from the
first terminal. Set a Homebrew password and a dispatcher ID in Settings. Then start the
hotspot in a second terminal:

```sh
go run ./cmd/dmr-fakespot -hub 127.0.0.1:62031 -password <password> -dispatcher <id>
```

## What it does

The screenshots show demo data.

| | |
|---|---|
| ![Red emergency banner with acknowledge and clear buttons above the console](docs/screenshots/emergency.png)<br>An emergency stays on screen until someone acknowledges and clears it. | ![Map with radio positions and the track of one radio](docs/screenshots/map.png)<br>Positions and the track of a radio. |
| ![List of recorded calls with player, tags and notes](docs/screenshots/recordings.png)<br>Recorded calls with tags and notes. | ![Hub status page with the channels of four hotspots](docs/screenshots/hub.png)<br>A hub with four hotspots. |
| ![Modem page with live signal strength and bit error rate graphs](docs/screenshots/modem.png)<br>Signal strength and bit error rate, live. | ![Paging form and list of sent pages](docs/screenshots/paging.png)<br>POCSAG paging with an address book. |

**On both hotspot and hub**

- **Voice:** listen to several channels at once and talk from the browser. The
  console can return to a home talkgroup after a call.
- **Recordings:** calls are stored exactly as received and can be played,
  downloaded as WAV, tagged and annotated.
- **Text messages** to and from radios, with delivery receipts on MOTOTRBO.
  Hytera and ETSI short data texts can be received.
- **Positions:** ask for one, track a radio at an interval, or use the GPS data
  sent along with a call. If the map server can't be reached, the positions are
  drawn without a map.
- **Emergencies:** alarms and emergency calls, with a log of who acknowledged
  them. The radio gets its acknowledgement when the operator does so.
- **Radio functions:** presence, radio check, call alert and battery level
  (Motorola IMPRES batteries only). Administrators can also
  [disable a radio or open its microphone](#disabling-a-radio-and-remote-monitor).
- **Announcements:** play audio files or have text spoken, right away or on a
  schedule, including station ID and time.
- **MQTT:** let other software send texts, alerts and speech and query radios. See
  [docs/mqtt.md](docs/mqtt.md).
- **Accounts** for viewers, dispatchers and administrators, and a public
  read-only page that you can switch off.

**On the hotspot only**

- Automatic tuning of the receive frequency, which cheap hats often need.
- Motorola Basic Privacy and Enhanced Privacy (40-bit ARC4), in both directions.
- POCSAG paging through the hat, between DMR calls.
- An analog FM radio as an extra channel, connected through a USB sound card. The
  hat itself can't do FM.
- Wi-Fi with a setup access point as fallback, a status display and LEDs.

### Disabling a radio and remote monitor

These two functions are for administrators, work with Motorola radios only, and
the radio has to allow them in its programming.

**Disable** makes a radio unusable until it is enabled again, and that includes
emergency calls. Try it on a spare radio first and keep the programming cable at
hand. If the radio doesn't answer over the air, only the programming software can
bring it back.

**Remote monitor** makes a radio open its microphone and call the dispatcher.
Motorola hasn't published the command, so you have to record it once from a radio
that has the function:

1. Send a remote monitor request from that radio and look for `unknown signalling`
   in the log.
2. Enter the frame in Settings under Dispatch. Put `TTTTTT` in place of the
   target ID and `SSSSSS` in place of the sender ID.
3. If the hotspot is connected to a hub, enter it on both. Otherwise the other side
   treats the answer as a normal private call.

Only administrators can see, hear and replay the answering call. Everyone else
sees a busy channel. Emergency calls are never hidden. Listening to people without
their consent is a crime in many countries, in Germany under §201 StGB.

### Job tickets

MOTOTRBO job tickets are received and written to the log, but not shown in the
console yet. Motorola doesn't publish the current format. If you have radios that
use it, a recording would help; [docs/research.md](docs/research.md#6-mototrbo-job-tickets)
explains what is missing.

## Hardware

- A Raspberry Pi 4 or Zero 2 W. A Zero W works too, but can't decode audio: live
  audio, talking and playback then need a hub.
- An MMDVM_HS hat, simplex or duplex. A small SSD1306 or SH1106 display is
  optional.
- A microSD card.

The same image boots on all of these boards.

On simplex hats, the original firmware hears direct mode on timeslot 2 only. For
timeslot 1, flash one of the builds from
[firmware/mmdvm_hs](firmware/mmdvm_hs/README.md).

## Build

You need Docker, Node 22 or newer, and Go 1.21 or newer. Go downloads the exact
version it needs by itself.

```sh
make image       # everything below, plus the SD card image in dist/
```

There is no image to download, because it would contain vocoder code from the
firmware of the TYT MD-380 radio, which this project doesn't pass on. The build
fetches that firmware for you and checks it. See [Licence](#licence).

To build single parts:

```sh
make ui          # web interface; the Go programs need it
make edge        # dist/dmr-edge-linux-armv7
make hub         # dist/dmr-hub
make vocoder     # dist/dmr-vocoder-armhf
make test        # go vet and unit tests
```

## Set up a hotspot

1. **Flash the card.** Replace `diskN` with your card's device:

   ```sh
   ./image/flash.sh dist/dmr-edge-<version>-<date>.img.xz diskN
   ```

   To configure the hotspot in advance, copy
   [`image/dmr-provision.example.json`](image/dmr-provision.example.json), edit it
   and add its name to the command. The Pi reads the file on first boot and then
   deletes it from the card.

2. **Boot the Pi** with a network cable, or with a Wi-Fi from that file. If it finds
   no network, it opens an access point called `DMR-Setup` and shows its key on the
   display. Without a display, set the key yourself with `apPsk` in that file.

3. **Open the address on the display**, or https://dmr-edge.local. The browser
   warns about the certificate, because the Pi made it itself. Sign in with
   `admin` / `admin`. You have to choose a new password before anything else works.

   <img src="docs/screenshots/oled-setup.png" width="344" alt="Display of a new device with the address 192.168.1.50 and the login admin / admin">

4. **Set callsign, frequency and colour code** in Settings.

5. **Set the dispatcher ID** in Settings under Dispatch and enter the same ID in
   your radios as ARS and TMS server. Radios can then register, exchange texts and
   answer position requests.

6. **Add talkgroups** in Settings under Talkgroups, so that they can be picked in the
   console. The [user guide](docs/user-guide.md) shows how to go on from here.

The login at the Pi itself, with keyboard and screen, is separate. It is also
`admin` / `admin` and also has to be changed. SSH is off; to turn it on, put an
empty file named `ssh` on the boot partition.

**Behind a reverse proxy?** It has to pass WebSockets through. Also set
`DMR_TRUSTED_PROXIES` in `/etc/default/dmr-edge` to the proxy's address. Otherwise all
visitors look like one to the login limit, and a stranger's failed attempts lock you
out too.

**No network at hand?** Connect the USB-C port of the Pi 4 or the inner USB port of
the Zero to a computer. The Pi then answers at https://10.55.0.1 and offers a serial
console.

## Set up a hub

```sh
make vocoder
cd deploy
cp .env.example .env      # enter your domain
docker compose up -d --build
```

Open the hub in a browser and create the admin account. You need the setup code that
the hub writes to its log: `docker compose logs hub | grep "setup code"`.

To connect a hotspot, choose Pair a hotspot in the hub's settings. Then enter the
hub's address and the code it shows in the hotspot's settings, under Hub uplink.
Hotspots with other software, such as Pi-Star, connect to port 62031 with the
Homebrew password from the hub's settings.

The Homebrew protocol isn't encrypted, so run it through a VPN such as WireGuard.
[deploy/README.md](deploy/README.md) explains this and the rest.

## Troubleshooting

**The log says `modem not responding`.** After a power cut the hat sometimes stays
silent until it is reset. dmr-edge does that through GPIO 21 (reset) and GPIO 20
(boot). If your hat is wired differently, set `modem.resetPin` to `-1`.

**Audio drops out, or the bit error rate is 5 to 10 %.** The hat is probably off
frequency, often by several hundred hertz. Switch on automatic tuning, or measure the
error yourself with `mmdvm-probe -bersweep` and enter the best value as `rxOffset`
and `txOffset`.

**Nothing is heard at all.** Check frequency and colour code with
`mmdvm-probe -scan`. In direct mode, also check the timeslot, see
[Hardware](#hardware).

These tools are on the Pi:

| Command | What it does |
|---|---|
| `mmdvm-probe -scan -freqs <Hz>` | tries all colour codes and prints what it hears |
| `mmdvm-probe -bersweep -freqs <Hz>` | measures the frequency error while a radio transmits |
| `mmdvm-probe -frames -freqs <Hz> -rxoffset <Hz>` | logs every burst it receives |
| `dmr-hat-flash [firmware]` | backs up the hat's firmware and writes a new one |
| `dmr-install-tts` | installs the voices, if you left them out of the image |

Stop the service before using `mmdvm-probe`: `sudo systemctl stop dmr-edge`.

## Documentation

Using it:

- [User guide](docs/user-guide.md): the console, page by page
- [Settings](docs/settings.md): every option and its default
- [Maintaining a hotspot](docs/maintenance.md): update, backup, forgotten password
- [Running a hub](deploy/README.md)
- [Changelog](CHANGELOG.md)

Technical:

- [Architecture](docs/architecture.md): how it works, what is tested, known gaps
- [Development](docs/development.md): where things are in the code, tests
- [HTTP and WebSocket API](docs/api.md)
- [MQTT](docs/mqtt.md)
- [Protocol notes](docs/research.md): what is known about Motorola and Hytera
  signalling, with sources

## Before you transmit

You need a licence for the frequency you use, and you are responsible for what goes
on the air. The default of 433.625 MHz lies in the German 70 cm amateur band.
Amateur radio rules usually forbid encryption and messages for third parties, and
dispatching with unlicensed staff needs a commercial frequency. The
[notes on Germany](docs/research.md#5-germany-what-the-rules-say) go into more detail.

Don't rely on a hotspot to call for help. It is not a certified emergency system.

## Licence

Copyright (C) 2026 Sixtopia.net. This program is free software under the GNU General
Public License, version 2 or later; see [LICENSE](LICENSE).

It builds on the work of others:

- The DMR coding follows [MMDVMHost](https://github.com/g4klx/MMDVMHost) by Jonathan
  Naylor G4KLX (GPLv2).
- `vocoder-helper/vendor/md380_vocoder` is by Doug McLain AD8DP and based on
  [md380tools](https://github.com/travisgoodspeed/md380tools) (GPLv2 or later).
- `firmware/mmdvm_hs` holds builds of
  [MMDVM_HS](https://github.com/juribeparada/MMDVM_HS) (GPLv2) with a small patch.
- Test data comes from the MMDVMHost code, ok-dmrlib and node-dmr-lib.
- MQTT uses Eclipse Paho under the Eclipse Distribution License 1.0.
- Maps: © OpenStreetMap contributors.

**The vocoder is a special case.** The MD-380 firmware is not part of this repository
and not covered by its licence. The build downloads it, and it ends up in
`dmr-vocoder-armhf`, in the SD card image and in the hub's container image. Please
don't pass those on. Whether you may use them where you live is for you to check.
