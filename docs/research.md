# Protocol notes

Much of what DMR radios say to each other beyond voice isn't officially documented.
These notes collect what is known about it, where it comes from, and how far to
trust it. They were written in December 2026.

The tables rate each finding: **high** means it is in a specification, was recorded
on the air, or is confirmed by several independent projects. **Medium** means one
project or a strong similarity, **low** an educated guess.

## 1. Motorola signalling

Signalling is sent in CSBK blocks of 12 bytes. Byte 0 is the opcode with two flags,
byte 1 the manufacturer (`10` for Motorola), bytes 2 to 9 the data, and bytes 10 and
11 the checksum (CRC-CCITT, XOR `A5A5`).

| Function | Bytes | Trust | In this project |
|---|---|---|---|
| Radio check | `A4 10 00 00 <sender 3> <target 3>` | high, recorded | yes |
| Answer to it | the same with byte 3 = `80` | high | yes |
| Emergency alarm | `A7 10 xx 00 <group 3> <radio 3>` | high for the IDs | yes |
| Alarm acknowledgement | `A0 10 A7 00 <radio 3> <sender 3>` | high, confirmed with a radio | yes |
| Call alert | opcode 1F, `<target> <caller>`; answer opcode 20, `<caller> <target>` | high for the IDs | yes |
| Disable, enable | `A4 10 00 7F` or `7E`, then `<sender 3> <target 3>`; the radio answers with byte 3 = `FF` or `FE` | medium | yes, not tried on a radio yet |
| Remote monitor | not published | – | with a frame you record yourself |

**Emergency alarms.** Repeaters never acknowledge an alarm. That is done by a radio
set up as supervisor, and here by the dispatcher, once an operator presses
Acknowledge or Clear. Repeats of the same alarm are then answered automatically.
There may only be one such station per group and timeslot, so switch off
`emergencyAutoAck` if you use a supervisor radio.

Radios set to *Alarm Only* or *Alarm and Call* repeat the alarm until it is
acknowledged or their attempts run out. *Alarm with Voice to Follow* sends it once,
expects no answer and opens the microphone.

**Disabling.** The function codes come from dvmhost. The order of the two IDs is
taken from the recorded radio check, which uses the same opcode. A disabled radio
still answers the enable and remote monitor commands.

**Remote monitor.** The radio answers with a private call to whoever asked, and that
is how success is recognised here. The command itself is in none of dvmhost,
node-dmr-lib, ok-dmrlib, dmr-kaitai, dsd-fme, dsd-neo, SDRTrunk, dmrgo, RadioFoundry
or Moto.Net. Unknown signalling is written to the log as `unknown signalling`, with
all data bytes and both IDs.

**Hytera** has commands for disabling and remote monitor on the network side of its
repeaters (`0849`, `084A`, `0834`). What is sent on the air isn't published.

MMDVMHost names the radio check and its answer the wrong way round. The IDs it shows
are right.

*Sources: MOTOTRBO System Planner 68007024085, section 2.3.4; RadioFoundry pull
request 917; dvmhost (`CSBK_EXT_FNCT`); node-dmr-lib (`src/DMR/CSBK`); MMDVMHost
commits ecf21f9 and 82024fa.*

## 2. Data to and from MOTOTRBO radios

| Topic | Finding | Trust |
|---|---|---|
| Sending to radios | Unconfirmed data at rate 1/2 with full IPv4 and UDP headers is accepted. Data to groups is always unconfirmed. | high |
| Confirmed data from radios | They expect an answer within about 180 ms and otherwise send up to three more times. | high |
| Compressed headers (SAP 3) | With "DMR standard", the port is the Motorola index plus 94: 95 LRRP, 97 ARS, 98 TMS, 99 telemetry. | high for 97 and 98, medium for the others |
| Motorola's own compression | A second header with SAP 9 and the plain index. Not supported here; radios also accept uncompressed data. | high |
| Preamble | The programming software often sets 960 ms, meant for scanning radios. Otherwise 120 to 360 ms are enough. | medium |
| Texts (TMS) | The address field is empty for direct messages. Text is UCS-2, low byte first, with a 5-bit counter. A leading line break means an empty subject. | high |
| Position requests (LRRP) | The requests sent here match known examples byte for byte. | high |
| Position errors | `10` no fix, `200` GPS starting, `16` tracking already active, `0A` invalid | medium |
| Registration (ARS) | Acknowledged with `BF` and a refresh time in units of 30 minutes, or with `3F`. The answer must come from the address the radio wrote to. | high |
| Registration timing | 5 to 15 s after switching on; if unanswered, five more tries 49 to 91 s apart, then every 300 s | high |

A few consequences in this project: repeated packets are recognised and handled
once. Data is confirmed only if it was addressed to the dispatcher. Tracking starts
after the radio has registered. The preamble length can be set with
`dataPreambleMs`.

*Sources: ETSI TS 102 361-3 V1.3.1, section 7.2.4 and annex A; Motorola's ARS and TMS
documents and the System Planner ("MototrboDocuments" on archive.org); node-dmr-lib
(`Motorola/Network.js`); dsd-neo pull request 762; KD8EYF/TRBO-NET; Moto.Net; SDRTrunk
(`ResponseCode.java`); the tests of ok-dmrlib.*

## 3. Battery level

Only one method has a known format: Motorola's over-the-air battery management for
IMPRES batteries, on UDP port 4012. It has to be enabled in the radio's programming,
and the radio must register with the dispatcher.

1. Dispatcher asks who is there: `01 00`
2. The radio registers.
3. Dispatcher acknowledges: `03 02`, followed by the registration ID encrypted with
   RC4
4. Dispatcher asks: `04 <request ID, low byte first> 01 01 02`
5. The radio answers with 91 bytes. Percent is in byte 90, temperature in bytes 40 and
   41. Voltage is in bytes 38 and 39, low byte first: divide by 100 and add 0.135 V.

This was tested against six recordings from node-dmr-lib. Radios are asked every
`batteryPollMin` minutes (15 by default) or at the press of a button. A battery without
IMPRES reports status `07`, a radio in its charger `02`.

**Hytera** remains open. The published descriptions of its services contain no battery
level. Its position reports `A003`, `A004` and `D005` have parts that different sources
describe differently, so newer radios may send it there. Payloads that aren't
understood are logged in full.

No format is known for Anytone, TYT, Retevis, Kenwood, Icom, Caltta or Ailunce.

## 4. Raspberry Pi

These points are easy to trip over when changing the image.

**Wi-Fi**

- Raspberry Pi OS ships with Wi-Fi switched off in NetworkManager
  (`WirelessEnabled=false`). `rfkill` alone doesn't change that. The image sets it to
  true, and dmr-edge also runs `nmcli radio wifi on`.
- Power saving is off, because it delays live audio.
- The setup access point uses WPA2 and channel 6, which the Pi's Wi-Fi driver handles
  reliably. While it is active the Pi doesn't scan, since that would disconnect
  clients. It shows the networks it found before.

**Booting**

- Keep `resize` in `cmdline.txt` and `auto_initramfs=1` in `config.txt`; the first boot
  needs them.
- A Pi 4 starts the 64-bit kernel with 32-bit programs. The image has no 32-bit kernel
  for it, so don't set `arm_64bit=0`.
- A Zero 2 W starts the 32-bit kernel.

**The hat**

- `dtoverlay=disable-bt` puts the good serial port on the header, as `/dev/ttyAMA0`. The
  hat always runs at 115200 baud.
- Signal strength is only reported by firmware built with `SEND_RSSI_DATA`. The official
  builds for MMDVM_HS_Hat and ZUMspot have it, many Jumbospot builds don't.
- Hats with a 12.288 MHz crystal need the `-12mhz` firmware.
- Since kernel 6.6, `stm32flash` can no longer switch the reset and boot pins itself,
  because GPIO numbers now start at 512. `dmr-hat-flash` uses `pinctrl` for that.

## 5. Germany: what the rules say

This is a summary and not legal advice.

- **A hotspot you attend** and run under your own callsign is an ordinary amateur
  station.
- **An unattended or internet-linked hotspot** counts as a remote-controlled or
  automatic station (§13 AFuV). It needs its own callsign for a fixed site and
  frequency.
- **Remote operation** (§13a AFuV) is for holders of a class A licence with their own
  callsign. Access must be protected, you must be reachable by phone during operation,
  and the Bundesnetzagentur must have your contact details. Only club stations may be
  shared by several people, so other amateurs dispatching through your personal
  hotspot isn't covered.
- **Content:** no encryption (§16 (8) AFuV), nothing for third parties except in
  emergencies and disasters (§5 (5) AFuG), nothing commercial.
- **Frequency:** the DARC band plan of May 2025 lists 433.6125 to 433.6875 MHz for
  uses such as attended hotspots. The default here is 433.625 MHz.
- **Power:** hotspots have 10 to 20 mW. Automatic stations above 30 MHz may use up to
  50 W ERP.
- **Dispatching with people who have no licence** needs a commercial frequency
  assignment (Betriebsfunk).

*Sources: AFuV sections 13, 13a and 16 with annex 1, and AFuG section 5, on
gesetze-im-internet.de; DARC, "Automatische Stationen" and UHF band plan 05/2025.*

## 6. MOTOTRBO job tickets

| Topic | Finding | Trust |
|---|---|---|
| Settings | The radio needs the server's ID, which is the dispatcher ID here, and its UDP port, normally 4013. "Enhanced Job Ticket" switches to the newer format. | high |
| Statuses | Up to 12. Keys 1 to 9 send one directly. | high |
| Templates | Allow the user to create a ticket on the radio. | high |
| Old format | A text message starting with `<JTS>`, with tags such as `<T1><I1>` before the text | high, recorded |
| Enhanced format | From firmware R2.8.0. Adds changing, cancelling and priority. Described only in Motorola documents under a confidentiality agreement. | – |
| R7 | No public statement on whether it supports job tickets | – |

One ticket created on a radio has been published. It starts with a data header of the
manufacturer type (DPF 15): `1F 10 02 01 44 AF 93 00 40 E0`. Byte 1 is the
manufacturer. Bytes 2 to 9 are already the first 8 bytes of the packet: a compressed
UDP header followed by a text message reading
`<JTS>\r\n<T1><I1>Template1 Oring`. The packet's checksum doesn't match, probably
because the recording is incomplete.

dmr-edge puts these packets together and logs them in full. Look for
`job ticket data`, `data proprietary header` and `data to unmapped port identifier`.

**What would help:** a log of the enhanced format. Set the job ticket server ID to
the dispatcher ID and the port to 4013, switch on "Enhanced Job Ticket", and add a few
statuses and a template. Then create and send a ticket from the radio.

*Sources: MOTOTRBO programming software help; user guide of the DP4801e; release notes
for R2.8.0; OK-DMR discussion 16 on GitHub.*

## 7. Limits of the MMDVM_HS hat

- **No analog FM.** Its radio chip, the ADF7021, only handles digital modulation. Only
  the larger MMDVM repeater boards do FM. dmr-edge connects an analog radio through a
  sound card instead.
- **POCSAG works.** For each page, dmr-edge switches the hat to the paging frequency,
  sends, and returns to DMR.
- **Timeslot 1 in direct mode** isn't received by the original firmware. The builds in
  [firmware/mmdvm_hs](../firmware/mmdvm_hs/README.md) add it.
