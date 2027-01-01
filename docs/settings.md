# Settings

All settings are in the web interface under Settings and need an admin account. Changes
apply when you press Save and apply; if something needs a restart, the page says so.
Saving radio settings restarts the modem and interrupts traffic for a few seconds.

The same names in [JSON form](api.md#configuration) are used in the API and in the
[provisioning file](maintenance.md#configuring-from-the-sd-card).

## Node (hotspot)

| Setting | Meaning |
|---|---|
| Display name | name of this device in the interface |
| Callsign, DMR ID | identity towards the hub. The ID may carry a two-digit suffix, so it can have 9 digits. Each hotspot needs its own |
| Latitude, Longitude, Location, Description | sent to the hub as information |

## Modem and RF (hotspot)

| Setting | Default | Meaning |
|---|---|---|
| Serial port, Baud rate | `/dev/ttyAMA0`, 115200 | connection to the hat |
| RX and TX frequency | 433.625 MHz | the same on a simplex hat |
| RX and TX offset | 0 Hz | corrects the frequency error of the hat |
| Tune RX offset automatically | off | finds the RX offset with the fewest bit errors from received calls |
| TX offset follows | off | moves the TX offset by the same amount |
| Color code | 1 | must match the radios |
| RF level | 100 % | transmit power of the hat |
| RX level, TX level | 50 % | modulation levels, rarely need changing |
| TX delay | 100 ms | time between keying up and data |
| TX sync pattern | automatic | what radios expect differs between repeater and direct mode. Automatic follows the radios |
| Timeslots (simplex) | 2 | timeslot of the radios in direct mode. Timeslot 1 needs [other firmware](../firmware/mmdvm_hs/README.md) on the hat to be received |
| Paging (POCSAG) | off | allows pages to be sent |
| Duplex hat | off | for hats with two antennas; uses both timeslots |
| Invert RX, TX, PTT | only TX on | depends on the hat |
| Hat reset GPIO, BOOT0 GPIO | 21, 20 | pins that reset the hat. -1 switches the reset off |

**Profiles** save all of this except port, baud rate and GPIOs under a name, so that
you can switch between sites or frequencies with one click.

**Automatic tuning.** To start a search, transmit for one or two seconds every few
seconds until a clean call comes in. After that it keeps adjusting between calls.

## Paging (hotspot)

Lists the frequencies for paging and the pagers that can be picked by name. Without an
entry, pages go out on the TX frequency. Each pager has a name, address (RIC), type
(text, numeric or tone), function (0 to 3) and frequency.

## Dispatch

| Setting | Default | Meaning |
|---|---|---|
| Dispatcher DMR ID | empty | the console's own ID. Enter it in the radios as ARS and TMS server. Without it, texts, commands to radios and announcements don't work |
| Hang time | 3000 ms | how long a channel stays reserved after you transmit |
| Transmit time limit | 120 s | longest transmission from the console |
| Home talkgroup, Return after | off, 15 s | the talk target returns to this talkgroup once the channel has been free this long |
| Bridge group calls | on | hub only: passes group calls to the other hotspots |
| Accept ARS registrations | on | radios sign on and are shown as registered |
| Default tracking interval | 0 s | asks every radio that registers to send its position at this interval; 0 switches that off |
| Keep recordings | 30 days, hub 90 | 0 keeps them forever |
| Battery query interval | 15 min | Motorola IMPRES batteries; 0 switches it off |
| Data preamble | 360 ms | wakes sleeping radios before data. Radios that scan need about 960 ms |
| Acknowledge emergency alarms on air | on | when an operator acknowledges, the radio is told. Switch it off if a supervisor radio does this |
| Remote monitor frame | empty | see [the README](../README.md#disabling-a-radio-and-remote-monitor) |

**Privacy (hotspot only).** Basic Privacy takes the key number from the radios, 1 to 255.
Enhanced Privacy takes keys with their ID and ten hex digits. Received calls with a known
key are decrypted. You choose separately whether the console transmits encrypted; radios
without that key then hear nothing. AES is recognised but can't be decrypted. Saved
Enhanced Privacy keys are never shown again.

## Hub uplink (hotspot)

Pair with a hub fills in everything here with a code from the hub; see
[Connect hotspots](../deploy/README.md#connect-hotspots). You can also enter address,
port and password by hand. Options is for hubs of other makers that expect an options
string; leave it empty for dmr-hub.

## Homebrew master (hub)

| Setting | Default | Meaning |
|---|---|---|
| Listen address | `:62031` | UDP port for hotspots. In Docker, change `DMR_HOMEBREW_PORT` instead |
| Default password | empty | for hotspots without a password of their own. Empty means that only listed hotspots may connect |
| Address for hotspots | empty | what paired hotspots connect to, for example the VPN address. Empty means the address of the web page |
| Allowed hotspots | | hotspots with their own password. Deleting one disconnects it |

## Wi-Fi (hotspot)

Known networks are tried by priority, the highest number first. If neither a cable nor a
known network works, the device opens its own access point.

| Setting | Default | Meaning |
|---|---|---|
| Access point name | `DMR-Setup` | |
| Access point password | random | at least 8 characters. The random one is shown on the display |
| Open access point after | 30 s | waiting time without a network |
| Regulatory country | `DE` | two letters; decides which Wi-Fi channels are allowed |

## Analog radio (hotspot)

Connects an FM radio through a USB sound card: its speaker to the input, the output to
its microphone, and a GPIO through a transistor or optocoupler to its push-to-talk. It
becomes a channel of its own. This hasn't been tried with a real radio yet.

| Setting | Default | Meaning |
|---|---|---|
| Sound card, Sound card output | `plughw:1,0`, same | ALSA device; `arecord -l` lists them |
| PTT GPIO, Invert PTT | -1, off | -1 if the radio keys by voice (VOX) |
| Squelch | audio level | or the carrier signal (COS) of the radio on a GPIO |
| VOX level | -40 dBFS | sound above this opens the channel |
| COS GPIO, Invert COS | -1, off | only with COS |
| Squelch hang | 800 ms | bridges short pauses |
| Receive gain, Transmit gain | 0 dB | |
| TX delay, TX tail | 150 ms, 250 ms | keyed before and after the sound |
| Logged as radio ID, to talkgroup | 1, 1 | how these calls appear in the list |

## Display and LEDs (hotspot)

The display can be an SSD1306 or SH1106 on I²C, normally bus 1 at address 60 (0x3C). It
goes dark after 5 seconds without news; 0 keeps it on.

LEDs are off by default. Hub link, receive, transmit and alarm each have a GPIO, in BCM
numbers: 5, 6, 13 and 19.

## MQTT

Broker, user name, password and topic prefix. `tcp://host:1883` is a plain connection,
`ssl://host:8883` an encrypted one. Anyone who can write to these topics can transmit,
so read [Security](mqtt.md#security) first.

## Web access

Public status page without sign-in is on by default. Switch it off if the device can be
reached from the internet and strangers shouldn't see your traffic.

## Talkgroups

The tab Talkgroups holds the list for the console. With a timeslot, speech and returning
to the home talkgroup use that slot. "Monitored" is saved but has no effect yet.

## Options at start

These are for the service itself, not for the web interface. On a hotspot they belong in
`/etc/default/dmr-edge`, on a hub in `deploy/docker-compose.yml`. Each has a command line
option too; `-help` lists them.

| Variable | Program | Meaning |
|---|---|---|
| `DMR_TRUSTED_PROXIES` | both | addresses or networks of your reverse proxy, comma-separated. Its `X-Real-IP` header is then used to count failed logins per visitor |
| `DMR_DATA_DIR` | both | data directory |
| `DMR_VOCODER` | both | path of the vocoder program |
| `DMR_HTTP_LISTEN` | both | address for HTTP. On a hotspot it only redirects to HTTPS |
| `DMR_HTTPS_LISTEN` | hotspot | address for HTTPS |
| `DMR_PROVISION_FILE` | hotspot | file that is read once and then deleted |
| `DMR_DEFAULT_LOGIN` | hotspot | `1` creates `admin` / `admin` if there is no account |
| `DMR_EDGE_ARGS` | hotspot | further command line options, for example `-debug` |
| `DMR_HOMEBREW_LISTEN` | hub | UDP address for hotspots; overrides the setting |
