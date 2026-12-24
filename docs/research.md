# Research notes: open questions resolved (2026-12-09)

Confidence: **H** high (spec text, on-air capture or several independent
implementations), **M** medium (one implementation or strong analogy),
**L** low (inference).

## 1. MOTOTRBO signalling (CSBK, FID 0x10)

Bytes are the 12-byte CSBK: 0 = LB/PF/opcode, 1 = FID, 2–9 data, 10–11 CRC-CCITT ^ A5A5.

| Function | Layout | Conf. | Implemented |
|---|---|---|---|
| Radio check request | `A4 10 00 00 <checker 3> <checked 3>` | H (on-air capture) | yes, test against capture |
| Radio check answer | same, byte 3 = `0x80` | H | yes |
| Emergency alarm | `A7 10 xx 00 <group 3> <radio 3>` | H for IDs | yes |
| Emergency alarm ack | `A0 10 A7 00 <radio 3> <acknowledger 3>` (opcode 0x20, byte 2 = 0x80 \| 0x27) | H (confirmed with a radio, 2026-12-24) | yes, sent when an operator acknowledges (`emergencyAutoAck`, default on) |
| Call alert / ack | 0x1F: `<alerted> <caller>`; 0x20: `<caller> <alerted>` | H for IDs | not used |
| Inhibit / uninhibit | `A4 10 00 7F` / `7E <sender 3> <target 3>`; the radio returns the frame with byte 3 = `0xFF` / `0xFE` | M (function codes from dvmhost; ID order as in the captured radio check, same opcode) | yes, not yet tried on a radio |
| Remote monitor | not public | – | with a captured frame (`dispatch.remoteMonitorFrame`) |

- The repeater never acknowledges an alarm itself; an "acknowledging supervisor"
  radio does (System Planner §2.3.4). The hub takes that role, but only once an
  operator presses Acknowledge (or Clear); later alarm retries are answered again. Only one
  acknowledger per group/slot: turn `emergencyAutoAck` off if a supervisor radio
  exists.
- A disabled radio still answers uninhibit and remote monitor (System Planner).
- Remote monitor: the target radio starts a private call to the requester (System
  Planner), which is how the command is counted as answered. The frame is in none
  of dvmhost, node-dmr-lib, ok-dmrlib, dmr-kaitai, dsd-fme, dsd-neo, SDRTrunk,
  dmrgo, RadioFoundry and Moto.Net (checked 2026-12-24); IPSC only has the call
  types 0x4D/0x4E for it. Unknown vendor CSBKs are logged as `unknown signalling`
  with all 10 bytes and both IDs.
- Hytera inhibit and remote monitor exist as RCP commands on the wired/IP side
  (0x0849/0x084A, 0x0834); the on-air frames are not published.
- Radio behaviour: *Alarm Only* and *Alarm and Call* retry (impolite, then polite)
  until acked or retries exhausted; *Alarm with Voice to Follow* sends one alarm,
  unacknowledged, then hot-mic.
- MMDVMHost labels the radio-check request/answer the wrong way round (the IDs are right).
- Sources: MOTOTRBO System Planner 68007024085; RadioFoundry PR #917 (capture);
  DVMProject dvmhost `CSBK_EXT_FNCT`; rick51231/node-dmr-lib `src/DMR/CSBK`;
  g4klx/MMDVMHost commits ecf21f9, 82024fa.

## 2. Data transport to MOTOTRBO radios

| Topic | Finding | Conf. |
|---|---|---|
| Outbound mode | Unconfirmed rate 1/2, SAP 4, full IPv4/UDP is accepted; group data is always unconfirmed | H |
| Inbound confirmed data | Response header (DPF 1, class 0 type 1, status N(S)) within ~180 ms (TS 102 361-3 A.1); radio retries up to 3× | H |
| Compressed header (SAP 3) | Motorola "DMR standard" port IDs = index + 94: 95 LRRP, 97 ARS, 98 TMS, 99 telemetry; DAID 2 = group network | H (97/98), M (95/99) |
| Motorola proprietary compression | SAP 9 second header with raw indices 1/3/4/5 | H — not implemented (radios also accept uncompressed) |
| Preambles | CPS "TX Preamble Duration"; 960 ms often default (scanning radios), 120–360 ms enough otherwise | M |
| TMS | Empty address field correct for direct messages; UCS-2LE; 5-bit sequence; leading CR-LF = empty subject | H |
| LRRP requests | Our immediate/triggered/stop encodings match reference vectors byte for byte | H |
| LRRP results | 0x10 no fix, 0x200 GPS initialising, 0x16 duplicate (trigger active), 0x0A invalid | M |
| ARS | Ack `BF <refresh>` (30-min units) or `3F`; reply from the identity the radio addressed (DMR + IP), ports swapped | H |
| ARS timing | Radio registers 5–15 s after power-on; retries 49–91 s ×5 then every 300 s | H |

Implemented: replies from the addressed identity, ARS refresh 30 min with
presence timeout, ARS query answers count as presence, confirmed-data responses
only for data addressed to the dispatcher ID, retransmission de-duplication,
port-ID mapping, LRRP result texts, stable LRRP trigger ID started after the ARS
ack, configurable preamble length (`dataPreambleMs`).

Sources: ETSI TS 102 361-3 V1.3.1 §7.2.4 and Annex A; MOTOTRBO ARS spec, TMS ADK
guide and System Planner (archive.org "MototrboDocuments"); node-dmr-lib
`Motorola/Network.js`; dsd-neo PR #762; KD8EYF/TRBO-NET; pboyd04/Moto.Net;
SDRTrunk `lrrp/token/ResponseCode.java`; ok-dmrlib tests.

## 3. Battery level

The one method with a known format is **Motorola IMPRES over-the-air battery
management, UDP 4012** (MOTOTRBO with IMPRES/IMPRES 2 batteries, codeplug option
"over-the-air battery management", ARS pointing at the dispatcher).
Exchange: DISCOVERY `01 00` → REGISTRATION → ACK `03 02 <RC4 hash of reg. ID>`
→ QUERY `04 <id LE> 01 01 02` → REPLY (91 bytes; percent at byte 90, voltage
bytes 38–39 LE /100 + 0.135 V, temperature bytes 40–41). Implemented and tested
against six real pcaps (node-dmr-lib dumps); polled every `batteryPollMin`
(default 15 min) plus a manual "Battery" action. Non-IMPRES batteries report
status 0x07 and are shown as such; radios in a charger report 0x02.

**Hytera: open.** The published descriptions of RRS, location, telemetry and text
(ok-dmrlib, dmr-kaitai) have no battery level field; text acknowledgements only have a
result code 0x06 "low battery". Location reports 0xA003/0xA004/0xD005, however,
are described inconsistently ("variable data", "RSSI", "GPS and Bluetooth"), so newer
radios may report it there. Hytera payloads that are not understood are
logged in full; a log from such a radio is needed to go on.

No over-the-air battery format known: Anytone, TYT/Retevis, Kenwood, Icom, Caltta, Ailunce; Motorola LRRP, ARRP and
telemetry carry none either. TRBOnet Swift option boards can report battery but
use an unpublished format.

## 4. Raspberry Pi Zero 2 W / Raspberry Pi OS Trixie

- **Fixed (critical):** the base image ships NetworkManager state
  `WirelessEnabled=false`; NM keeps wlan0 soft-blocked regardless of rfkill. The
  image now sets it to true and dmr-edge runs `nmcli radio wifi on`.
- Wi-Fi power save disabled (`/etc/NetworkManager/conf.d/90-dmr-wifi.conf`) for audio latency.
- AP profile: WPA2-only CCMP, PMF off, fixed channel 6 (brcmfmac AP quirks);
  no rescans while in AP mode (they drop setup clients) — a scan cached before
  the AP starts is shown instead. `ipv4.method shared` uses dnsmasq-base + nftables (both present).
- First boot (resize, SSH keys, machine-id) is unaffected by disabling cloud-init
  and masking userconfig; keep ` resize` in cmdline and `auto_initramfs=1`.
- Pi 4 boots the 64-bit `kernel8.img` with the 32-bit userland. The image has no
  `kernel7l.img`, so do not set `arm_64bit=0` for it.
- Zero 2 W boots the 32-bit `kernel7.img` by default; `gpu_mem=16` without KMS is fine.
- **UART:** `dtoverlay=disable-bt` puts the PL011 on GPIO14/15 = `/dev/ttyAMA0`;
  MMDVM_HS firmware runs at a fixed **115200** baud.
- **RSSI** is only sent by firmware built with `SEND_RSSI_DATA` (official HS_Hat,
  ZUMspot builds yes; generic Jumbospot builds usually not). 12.288 MHz TCXO hats
  need the `-12mhz` firmware.
- **Firmware flashing:** BOOT0 = GPIO20, NRST = GPIO21. Kernels ≥ 6.6 number
  GPIOs from 512, so `stm32flash -i 20,-21,21:-20` no longer works; use `pinctrl`:
  `pinctrl set 20 op dh; pinctrl set 21 op dl; sleep 0.1; pinctrl set 21 op dh; sleep 0.2;
  stm32flash -v -w fw.bin -g 0x0 /dev/ttyAMA0; pinctrl set 20 op dl; pinctrl set 21 op dl; sleep 0.1; pinctrl set 21 op dh`
  (stop dmr-edge first; stm32flash is not in the image).
- md380 vocoder: fixed mappings at 0x0800C000/0x20000000 are far above
  `mmap_min_addr` (4096) and below the 2 GB VMSPLIT limit — fine. No published
  throughput numbers for Zero 2 W; measure on the device.

## 5. Germany: regulatory frame for this system (not legal advice)

- **Attended hotspot** under your own callsign: an ordinary personal station.
- **Unattended / internet-linked hotspot:** a remote-controlled or automatic
  station (§13 AFuV) — needs a separate callsign assignment (site-specific
  compatibility study, fixed frequency, fee).
- **Remote operation** (§13a): Class A licensees only, with their personal
  callsign; access protection to the state of the art; reachable by phone during
  operation; contact details filed with BNetzA. **Shared remote use by a group
  of amateurs is provided for club stations only** — dispatchers other than the
  owner operating a personal hotspot over the hub are not covered.
- Content: no third-party traffic except emergencies/disasters (§5(5) AFuG), no
  encryption (§16(8) AFuV), no commercial interest.
- **Frequency:** DARC 70 cm band plan (05/2025): 433.6125–433.6875 MHz
  "Digital, e.g. attended DV hotspots or simplex"; 433.450 MHz DV calling.
  The default is now **433.625 MHz** (was 438.800 MHz, an FM repeater output segment).
- Power: hotspots run 10–20 mW; remote/automatic stations > 30 MHz are capped at 50 W ERP.
- For dispatch with non-licensed operators, the system must run on a commercial
  (Betriebsfunk) frequency assignment.

Sources: gesetze-im-internet.de AFuV §§13, 13a, 16 and Anlage 1, AFuG §5; DARC
VUS "Automatische Stationen"; DARC UHF band plan 05/2025.

## 6. MOTOTRBO job tickets (2026-12-16)

| Topic | Finding | Conf. |
|---|---|---|
| CPS settings | Job Ticket Server ID (radio ID of the server = dispatcher ID), Job Ticket Server UDP port (default 4013), "Enable Enhanced Job Ticket" / new protocol | H (CPS help, DP4801e user guide) |
| Statuses | Up to 12 (action/response text, status folder, last-state flag); keys 1–9 send a status directly | H |
| Templates | Let the user create a task on the radio (Job Tickets → Create Task → Send) | H |
| Legacy format | TMS text starting `<JTS>`, tags such as `<T1><I1>` before the text | H (on-air capture, see below) |
| Enhanced format | Assign/modify/cancel, user ID, priority, alert tone; R2.8.0+, all topologies. Layout is in the Motorola ADK (NDA), not published | – |
| R7 | No public statement on job ticket support | – |

Capture of a radio-created ticket (OK-DMR discussion #16), decoded:

- Data header DPF 15 (proprietary): `1F 10 02 01 44 AF 93 00 40 E0` + CRC. Byte 0 =
  SAP field 1, DPF 15; byte 1 = MFID 0x10 (Motorola),
  bytes 2–9 are the first 8 octets of the packet itself.
- Octets 0–4: compressed UDP/IP header (ID 0x0201, SAID 4, DAID 4, SPID 47, DPID 19).
- Rest: a TMS PDU (length 0x0040, header E0, empty address, sequence 0x9B,
  encoding 04 = UCS-2LE) with text `<JTS>\r\n<T1><I1>Template1 Oring`.
- The packet CRC did not match with or without the prefix octets; the capture
  probably omits bytes. dmr-edge accepts either.

Implemented (0.1.38): the proprietary header is kept and prepended to the
reassembled packet (it counts as one of the blocks to follow); job ticket
packets (port 4013, or TMS text starting `<JTS>`), proprietary headers and
unmapped port IDs are logged with the full packet so the enhanced format can be
captured from a radio. Not implemented yet: sending tickets, status replies, UI.

Sources: MOTOTRBO CPS help "Job Tickets"; DP4801e/DP4801 Ex user guide;
Motorola R2.8.0 release notes; github.com/orgs/OK-DMR/discussions/16.

## 7. MMDVM_HS hat limits

- **Analog FM:** the ADF7021 is a 2FSK/4FSK data transceiver and the MMDVM_HS
  firmware has no FM mode; only the full MMDVM repeater board (STM32 with audio
  ADC/DAC) does FM. dmr-edge drives an analog radio through a USB sound card
  instead (config `analog`).
- **POCSAG:** supported by the hat firmware (mode 6, SetFreq carries the paging
  frequency in bytes 10–13). dmr-edge switches the paging frequency per page:
  idle → SetFreq → POCSAG data → back to DMR.
- **Timeslot 1 in simplex:** stock MMDVM_HS firmware only receives timeslot 2 in
  direct mode; the `-ts1` builds in `firmware/mmdvm_hs` receive timeslot 1 as well.
