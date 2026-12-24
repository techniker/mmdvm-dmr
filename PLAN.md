# Architecture and status

Status: 2026-12-24, version 0.1.42. Running on a Raspberry Pi 4 and in field test on a Zero 2 W, both with an MMDVM_HS hat; MOTOTRBO radios (DP4801e, R7).

## Decisions

| Topic | Decision | Why |
|---|---|---|
| Edge hardware | Raspberry Pi 4 or Zero 2 W, 32-bit Raspberry Pi OS Lite (Trixie, armhf) | 4 cores for local transcoding; the md380 vocoder needs ARMv7 Thumb-2 (not available on Zero W) |
| First login | `admin`/`admin` on a fresh image, shown on the OLED, locked until changed | Set up without a second device; the well-known password never reaches the transmitter |
| Modem host | Own Go implementation (`internal/mmdvm`), no MMDVMHost | Full control of framing, data and CSBK paths, one process |
| Local function | Complete dispatcher on the Pi (console, PTT, audio, data, recordings) | Works without hub; hub is optional |
| Vocoder | md380 firmware vocoder (DVSI AMBE+2 code), helper process per stream | Best available software AMBE+2; firmware is fetched at build time, never committed |
| Recording | Raw AMBE (27 bytes / 60 ms) + metadata in SQLite; WAV rendered on demand and cached | Bit-exact, tiny, no CPU while recording |
| Storage | SQLite WAL on both nodes | One binary, no database server, robust on SD |
| Web | One Svelte SPA embedded in both binaries; WebSocket events + PCM audio | Same UI for edge and hub |
| Hub routing | Homebrew master, group calls bridged, private calls to last-heard hotspot, "all hotspots" channel | Works with dmr-edge and stock hotspots |
| Arbitration | First stream owns a channel; RF/network traffic beats PTT; PTT lease 1.5 s, hard cap 120 s | No stuck channels, no fragmented calls |

## Data flow

```
modem frame ─► slotTracker (LC/late entry, stream IDs) ─► engine.Observe ─┬─► call tracking + recorder
                                                                          ├─► live decode (only with listeners) ─► audio WS
                                                                          ├─► data reassembly ─► ARS / TMS / LRRP / Hytera
                                                                          └─► CSBK (emergency alarm, radio check)
              └─► uplink (Homebrew) ─► hub ─► engine.Observe + bridge to other hotspots

browser mic ─► audio WS ─► PTT session ─► vocoder encode ─► VoiceTx bursts ─► channel Send (modem / peer)
```

## Verified without radio hardware

- DMR layer 2 against golden vectors from the real MMDVMHost C++ code (FEC, LC, EMB, CSBK, data headers, trellis, AMBE FEC).
- Data layer against captured Motorola/Hytera packets (ok-dmrlib samples).
- Engine: voice call, late entry, emergency (call flag and alarm CSBK), TMS round trip with delivery receipt, ARS registration + ack, LRRP position, PTT arbitration, competing streams.
- Hub over real UDP with simulated hotspots: login, ARS, LRRP, bridging, emergency with last position.
- Full voice chain: browser PCM ─► AMBE encode ─► DMR bursts ─► recording ─► WAV decode (440 Hz in, 440 Hz out).
- ARM binary and vocoder in an emulated armv7 container; SD image builds and verifies.

## Hardware validation

Passed (2026-12-24). The checklist, for repeating it after larger changes:

1. Flash the image, boot a Zero 2 W with the hat; check UART (`/dev/ttyAMA0`), modem handshake, OLED, Wi-Fi fallback.
2. Calibrate TX/RX levels and frequency offset with a radio (BER on the dashboard).
3. Radio voice both directions; browser PTT to a radio; check simplex sync (MS-sourced) on the radio.
4. Motorola CPS: ARS/TMS server ID = dispatcher ID; test registration, text with receipt, locate, periodic tracking.
5. Confirmed data timing over the hub link (radio data response timeout).
6. Emergency alarm from a real radio: it keeps retrying until an operator acknowledges, then must stop.
7. IMPRES battery: enable over-the-air battery management in CPS, check registration and percent.
8. Pull power during a config save; drop Wi-Fi while transmitting; two radios back to back.
9. Pi 4: measure vocoder throughput under the 64-bit kernel.

## Known gaps

See docs/research.md for the evidence behind each item.

- Battery level only for Motorola radios with IMPRES batteries (UDP 4012). Hytera: no published format found; report types that are not understood are logged with their payload, a log from a Hytera radio with battery reporting would settle it (docs/research.md §3).
- Motorola proprietary header compression (SAP 9) is not decoded; set radios to "DMR standard" or no compression. Proprietary data headers (DPF 15) in front of a packet are handled.
- Job tickets: radio tickets are received and logged; the enhanced format, sending tickets and the status workflow wait for a capture from a radio (docs/research.md §6).
- Not yet tested on air: POCSAG paging (including the per-page frequency switch), timeslot 1 + 2 simplex ("both"), analog FM with a real radio, Enhanced Privacy with key IDs other than 1.
- Outbound data is unconfirmed rate 1/2 only (accepted by MOTOTRBO).
- Inhibit/uninhibit (Motorola) follow the documented layout but have not been tried on a radio. Use a spare radio first, with the programming cable at hand.
- Remote monitor needs the signalling frame, which is not published: capture it from a radio and enter it as `dispatch.remoteMonitorFrame` (docs/research.md §1).
- DVSI USB hardware vocoder backend not implemented (helper protocol allows adding it).
- Germany: shared remote dispatch of a personal hotspot by other amateurs is not covered by §13a AFuV (club stations only); see docs/research.md §5.
