# Architecture

This page explains how the system is put together and why, what has been tested, and
what doesn't work yet.

## Overview

dmr-edge and dmr-hub share almost all of their code: the dispatch engine, the
storage, the web interface and the API. They differ in where the radio traffic comes
from. The edge gets it from a modem on the serial port, the hub from hotspots over
the network.

```
modem frame ─► slotTracker (link control, late entry) ─► engine.Observe ─┬─► calls and recordings
                                                                         ├─► live audio, if anyone listens
                                                                         ├─► data ─► ARS / TMS / LRRP / Hytera
                                                                         └─► signalling (alarms, radio check)
              └─► uplink (Homebrew) ─► hub ─► engine.Observe, and on to other hotspots

microphone ─► WebSocket ─► PTT session ─► vocoder ─► voice bursts ─► modem or hotspot
```

Every burst passes through `engine.Observe`, wherever it came from. The engine
follows calls, records them and reads the data services. Passing traffic on is the
job of the edge or the hub, not of the engine.

## Why it is built this way

**No MMDVMHost.** Talking to the modem directly gives full control over timing, data
and signalling, and there is only one process to look after.

**The Pi can do everything by itself.** A hotspot in the field should keep working
without a connection, so the hub is an addition and never a requirement.

**The MD-380 vocoder.** It is the best AMBE+2 software available. It is ARM code and
needs an ARMv7 processor, which is why the Pi runs a 32-bit system and the Zero W
can't decode audio. Each audio stream gets its own helper process. On other
processors the helper runs under qemu.

**Recordings hold the original AMBE data.** That takes 27 bytes per 60 ms and no
computing time during the call. The WAV file is made when somebody first plays it.

**SQLite and embedded web files.** Each node is one program and one data directory.

**The first caller owns the channel.** Radio traffic takes precedence over the
console. A console that stops responding loses the channel after 1.5 seconds, and no
transmission lasts longer than the configured limit (120 seconds by default). A
channel therefore can't get stuck.

**A new device starts as `admin` / `admin`.** The login is shown on the display and
everything else stays locked until the password is changed. You can set up a hotspot
without a second device, and the well-known password never gives access to the
transmitter.

**Connecting a hotspot to a hub takes a code.** The hub shows it, the hotspot sends it over
HTTPS and gets its own random password. Hotspots cannot ask for access by themselves, so
strangers cannot fill a list with requests. The first account of a hub needs a code from
its log, which only its operator can read.

**Routing on the hub.** Group calls go to all other hotspots, unless bridging is switched
off. Private calls go to the hotspot that last heard the radio. The channel "All
hotspots" transmits everywhere.

## What has been tested

Automated tests cover:

- the DMR coding, compared with results from the original MMDVMHost code
- the data services, using packets recorded from Motorola and Hytera radios
- calls, late entry, emergencies, texts, positions and competing transmissions in the
  engine
- hub and hotspot talking to each other over real UDP

With hardware (Pi 4 and Zero 2 W, MMDVM_HS hat, MOTOTRBO DP4801e and R7), these were
checked in December 2026: voice in both directions, registration, texts, positions,
battery level, and the acknowledgement of emergency alarms.

To repeat the hardware check after a larger change:

1. Flash an image and boot. Check modem, display and the Wi-Fi fallback.
2. Adjust levels and frequency offset until the bit error rate is low.
3. Talk in both directions.
4. Test registration, a text with receipt, a position request and tracking.
5. Do the same through a hub, where answers take longer.
6. Trigger an emergency. The radio must stop repeating it once it is acknowledged.
7. Check the battery level of a radio with an IMPRES battery.
8. Pull the plug while saving settings, drop the Wi-Fi during a transmission, and
   let two radios transmit right after each other.

## Known gaps

**Not yet tried on the air**

- disabling and enabling a radio
- POCSAG paging
- simplex on both timeslots at once
- an analog radio on the sound card
- Enhanced Privacy with a key ID other than 1

**Missing or limited**

- Battery level works with Motorola IMPRES batteries only. No description of a Hytera
  format was found. Unknown Hytera reports are logged in full, so a log from such a
  radio would help.
- Motorola's own header compression isn't decoded. Set the radios to "DMR standard" or
  switch compression off.
- Job tickets are received and logged, nothing more.
- Remote monitor needs a frame recorded from a radio.
- Voice privacy exists on the hotspot, not on the hub.
- Data is sent to radios without confirmation on the DMR level. MOTOTRBO radios accept
  that, and texts have their own receipts.
- DVSI hardware vocoders aren't supported.

[Protocol notes](research.md) has the details and sources.
