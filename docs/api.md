# HTTP / WebSocket API (shared by dmr-edge and dmr-hub)

Both binaries serve the same single-page app and the same API. `GET /api/info`
tells the UI which mode it runs in and which features exist; the UI hides what
is not available (e.g. Wi-Fi and RF settings only exist on `edge`, peer
management only on `hub`).

All JSON. Timestamps are RFC 3339 strings (UTC). IDs of radios are DMR IDs
(uint32). Authentication is a session cookie (`sid`, HttpOnly, SameSite=Strict).

## Roles

| role | may |
|---|---|
| (anonymous) | `/api/info`, `/api/login`, `/api/setup` (only while no user exists), `/api/public/*` **only if** `publicDashboard` is enabled |
| `viewer` | read everything except users/config, listen to audio, play recordings |
| `dispatcher` | viewer + PTT, send messages, location requests, radio check, ACK/clear emergencies, tag recordings, edit subscriber directory |
| `admin` | dispatcher + config, users, talkgroups, peers, system actions |

Errors: HTTP status + `{"error":"text"}`. 401 = not logged in, 403 = role too low.

## Info / auth

- `GET /api/info` →
  ```json
  {"mode":"edge","name":"DL0XYZ hotspot","version":"0.1.0",
   "setupRequired":false,"publicDashboard":true,
   "features":{"vocoder":true,"wifi":true,"rf":true,"peers":false,"uplink":true},
   "user":{"username":"operator","role":"admin"}}
  ```
  `user` is `null` when not logged in.
- `POST /api/setup` `{"username","password"}` → creates first admin, logs in. 409 if users exist.
- A fresh device image has the login `admin`/`admin` instead (`DMR_DEFAULT_LOGIN=1`). While it is active,
  `user` in `/api/info` carries `"mustChangePassword":true` and every other endpoint answers 401.
- `POST /api/password` `{"password"}` → replaces that default password (min. 8 characters) and signs out all
  other sessions of the account. 409 once it was changed.
- `POST /api/login` `{"username","password"}` → `{"username","role"}`; `POST /api/logout`.

## Public dashboard

- `GET /api/public/status` →
  ```json
  {"name":"...","mode":"hub","uptimeSec":1234,
   "channels":[Channel...],
   "lastHeard":[{"src":2620001,"callsign":"DL1ABC","dst":262,"dstName":"TG 262","type":"group","channel":"node1:2","start":"...","durationMs":4200,"ber":0.4}],
   "stats":{"callsToday":12,"activeRadios":5,"peersOnline":2}}
  ```

## Core objects

```ts
Channel = { id:"edge:2"|"<peerId>:<slot>", idx:number /* stable small int for audio frames */,
  name:string, node:string, slot:1|2,
  state:"idle"|"rx"|"tx"|"hang", owner?:string /* dispatcher username while tx/hang */,
  call?: { callId:string, src:number, srcCallsign?:string, dst:number, type:"group"|"private",
           emergency:boolean, start:string, talkerAlias?:string },
  rssi?:number /* dBm */, ber?:number /* % */, online:boolean }

Call = { id:string, channel:string, slot:1|2, src:number, srcCallsign?:string, srcName?:string,
  dst:number, dstName?:string, type:"group"|"private", emergency:boolean,
  start:string, end?:string, durationMs:number, ber?:number, rssi?:number,
  talkerAlias?:string, position?:{lat:number,lon:number,ts:string},
  origin:"rf"|"network"|"dispatcher", dispatcher?:string,
  tags:string[], notes?:string, hasAudio:boolean,
  restricted?:boolean /* remote monitor call: sent to admins only */ }

Subscriber = { id:number, callsign?:string, name?:string, unit?:string, notes?:string,
  vendor?:"motorola"|"hytera"|"generic", online:boolean /* ARS presence */,
  lastSeen?:string, lastChannel?:string,
  position?:Position, battery?:{percent?:number, voltage?:number, ts:string},
  inhibited?:boolean /* the radio confirmed being disabled */ }

Position = { id:number, ts:string, lat:number, lon:number, alt?:number, speedKmh?:number,
  heading?:number, accuracyM?:number, source:"lrrp"|"embedded"|"hytera"|"manual" }

Message = { id:string, direction:"in"|"out", src:number, dst:number, group:boolean, text:string,
  state:"queued"|"sent"|"delivered"|"failed"|"received", attempts:number,
  ts:string, updated:string, dispatcher?:string }

Emergency = { id:string, radio:number, callsign?:string, channel:string,
  state:"active"|"acked"|"cleared", kind:"alarm"|"call",
  started:string, ackedAt?:string, ackedBy?:string, clearedAt?:string, clearedBy?:string,
  position?:Position }

Command = { id:string, type:"radio_check"|"locate"|"locate_periodic"|"locate_stop"|
    "battery"|"call_alert"|"inhibit"|"uninhibit"|"remote_monitor",
  target:number, state:"pending"|"sent"|"acked"|"failed"|"timeout",
  result?:any, ts:string, updated:string, dispatcher:string }
```

## Endpoints

| method | path | role | notes |
|---|---|---|---|
| GET | `/api/channels` | viewer | `Channel[]` |
| GET | `/api/calls?limit=50&before=<id>&src=&dst=&tag=&q=` | viewer | `Call[]` newest first |
| GET | `/api/calls/{id}` | viewer | `Call` |
| GET | `/api/calls/{id}/audio.wav` | viewer | 8 kHz 16-bit mono WAV, decoded on demand and cached |
| PUT | `/api/calls/{id}` | dispatcher | `{"tags":[...],"notes":"..."}` |
| POST | `/api/calls/delete` | dispatcher | `{"ids":[...]}` → `{"deleted":[...]}`; removes calls and recordings, calls in progress are skipped; event `calls_deleted` |
| GET | `/api/subscribers` | viewer | `Subscriber[]` |
| PUT | `/api/subscribers/{id}` | dispatcher | edit directory fields |
| POST | `/api/subscribers/delete` | dispatcher | `{"ids":[...]}` → `{"deleted":[...]}`; removes directory entries and position history (calls and messages stay); event `subscribers_deleted` |
| GET | `/api/positions?id=&since=` | viewer | `Position[]` (track) |
| GET | `/api/messages?peer=<id>&group=<bool>&limit=` | viewer | `Message[]` |
| POST | `/api/messages` | dispatcher | `{"dst":2620001,"group":false,"text":"..."}` → `Message` |
| POST | `/api/messages/delete` | dispatcher | `{"ids":[...]}` (single messages) or `{"peer":2620001,"group":false}` (whole thread) → `{"deleted":n}`; event `messages_deleted` |
| POST | `/api/announce/trigger` | dispatcher | `{"what":"id"\|"clock"\|"event","id":"<event id>"}` → `Playout`; runs a scheduled announcement now |
| GET | `/api/emergencies?active=1` | viewer | `Emergency[]` |
| POST | `/api/emergencies/{id}/ack` | dispatcher | → `Emergency` |
| POST | `/api/emergencies/{id}/clear` | dispatcher | → `Emergency` |
| GET | `/api/commands?limit=` | viewer | `Command[]` |
| POST | `/api/commands` | dispatcher | `{"type":"locate","target":2620001,"params":{"intervalSec":60}}` → `Command`. `inhibit` (disable the radio), `uninhibit` and `remote_monitor` need admin and a single radio as target; `remote_monitor` also needs `dispatch.remoteMonitorFrame` |
| | config `dispatch.remoteMonitorFrame` | admin | Motorola CSBK that opens a radio's microphone, 10 bytes as hex without CRC, with `TTTTTT` for the target and `SSSSSS` for the sender ID in bytes 4–9; empty = off |
| GET | `/api/mqtt` | admin | `{enabled, connected, error?}`: state of the broker connection; topics in [mqtt.md](mqtt.md) |
| | config `mqtt` | admin | `{enabled, broker: "tcp://host:1883" \| "ssl://host:8883", username, password, topic, tlsInsecure}`; applied without a restart |
| | config `dispatch.homeTalkgroup`, `homeReturnSec` | admin | consoles return to this talkgroup when the channel has been free that long after one of their calls; 0 = off. `/api/info` gives it to signed-in users as `home: {talkgroup, afterSec}` |
| GET | `/api/talkgroups` | viewer | `[{id, name, slot?, monitored:boolean}]` |
| PUT | `/api/talkgroups` | admin | replace list |
| GET | `/api/peers` | viewer (hub) | `[{id, callsign, address, online, connectedSince, rxFreq, txFreq, slots, software, lastPing}]` |
| GET/PUT | `/api/config` | admin | mode-specific config object (see below). PUT takes the whole object or parts of it: objects are merged, lists replaced, `null` ignored. It returns the saved config and applies it (some fields need restart → `{"restartRequired":true}`) |
| POST | `/api/modem/profile` | admin | `{"name":"Site A"}` → saved config (edge). Copies the RF settings of the named entry of `modemProfiles` (`[{name, modem}]`, names unique, case-insensitive) into `modem`, keeping `port`, `speed`, `resetPin` and `bootPin`, and restarts the modem |
| GET | `/api/modem/autotune` | admin | automatic RX tuning status (edge): `{enabled, followTx, state: off\|waiting\|measure\|probe\|settled\|search, bestOffset, liveOffset, step, searchDone?, searchTotal?, offsets:[{offset, ber, calls, frames}], history:[…], error?, pending?}`. Enabled by `modem.autoTune` (`modem.autoTuneTx` moves the TX offset along) |
| POST | `/api/modem/autotune/reset` | admin | forget the measurements and tune again from the saved `modem.rxOffset` |
| POST | `/api/modem/autotune/search` | admin | search ±3200 Hz around the saved offset in 400 Hz steps (one call, or 6 s of silence, per step); for a radio that is not heard at all. 409 when automatic tuning is off |
| | config `analog` | admin | analog FM radio through a sound card (edge): `{enabled, name, device (ALSA, e.g. plughw:1,0), playbackDevice?, pttPin (BCM, -1 = none), pttInvert, squelch: vox\|cos, voxLevel (dBFS), cosPin, cosInvert, hangMs, rxGain, txGain (dB), txDelayMs, tailMs, radioId, talkgroup}`. Adds channel `analog:1`: receptions are logged as calls from `radioId` to `talkgroup` (vocoder-encoded, so recordings and live audio work as for DMR); console PTT and announcements on it key the radio. Never encrypted |
| | config `paging` | admin | POCSAG paging (edge): `{frequencies: [{name, frequency (Hz)}], pagers: [{name, ric, kind: alpha\|numeric\|tone, function, frequency (Hz, 0 = default)}]}`. The first frequency is the default; the TX offset applies. Replaces `modem.pocsagFrequency`, which older configs migrate into the list on load |
| GET | `/api/pocsag/pages` | viewer | recent pages, newest first (edge, since start, at most 100): `[{id, at, ric, kind, function, text, user, status: sent\|failed, error?, batches, frequency, freqName?, pager?}]` |
| GET | `/api/pocsag/setup` | viewer | what operators page with: `{enabled, frequencies: [{name, frequency}] (the first is the default; the TX frequency when none are configured), pagers: [{name, ric, kind, function, frequency (0 = default)}]}` from `paging` in the config |
| POST | `/api/pocsag/pages` | dispatcher | send a POCSAG page `{ric (0..2097151), kind: alpha\|numeric\|tone, function (0..3), text, frequency (Hz; 0 = default)}`; the frequency must be one of `paging.frequencies` (409 otherwise). Waits for a quiet DMR channel (up to 30 s), then the hat leaves DMR, tunes the paging transmitter, sends the page at 1200 bit/s and returns. 409 when paging is off or the send failed. Needs `modem.pocsag` |
| GET | `/api/modem/live?since=<unix s>` | admin | live hat status (edge): `{now, online, firmware, slot1Firmware, warning?, mode, tx, carrier, lockout, bufferSpace:[ts1,ts2], queue:[ts1,ts2], faults, lastStatus, rxFrequency, txFrequency, rxOffset, txOffset (live), colorCode, duplex, slots, txSync, radiosDirect:{1,2}, totals:{1:{voice,data,lost},2:{…}}, noiseSyncs, countingSince, samples:[{t, slot, voice, data, lost, rssi?, rssiMin?, rssiMax?, ber?, direct, ms}]}`; samples are per second and slot, after `since`, at most the last 600 s. `modem.slots` (`"1"`, `"2"`, `"both"`) selects the simplex timeslots; timeslot 1 reception needs the `-ts1` hat firmware (`firmware/mmdvm_hs`) |
| | config `dispatch.privacyKeys` | admin | `[{id, name, key, set}]`: Motorola Enhanced Privacy (ARC4) keys by key ID (1..255), `key` = 40 bits as 10 hex digits. Never returned: reads give `key: ""` and `set: true`; saving an entry with an empty `key` keeps the stored one. `dispatch.enhancedPrivacyTxKey` (key ID, 0 = off) sends console/announcement voice encrypted; `dispatch.basicPrivacyKey` (1..255) / `basicPrivacyTx` for Basic Privacy. Encrypted calls are tagged (`Enhanced Privacy, key ID n`, `basic privacy`, `encrypted: …`) and muted when no key matches |
| GET | `/api/users` / POST `/api/users` / PUT `/api/users/{name}` / DELETE `/api/users/{name}` | admin | `{username, role, password?}` |
| GET | `/api/system` | admin | `{cpuPct, memUsedMb, memTotalMb, tempC, uptimeSec, diskFreeMb, load:[3], version}` |
| POST | `/api/system/reboot` / `/api/system/restart` | admin | |
| GET | `/api/wifi/scan` | admin (edge) | `[{ssid, signal, security}]` |
| GET | `/api/wifi/status` | admin (edge) | `{mode:"client"|"ap"|"lan"|"unknown", ssid, ip, signal}` |
| GET | `/api/log?lines=200` | admin | `string[]` |

### Config objects

edge:
```json
{"node":{"name":"","callsign":"","dmrId":0,"latitude":0,"longitude":0,"location":"","description":""},
 "modem":{"port":"/dev/ttyAMA0","speed":115200,"rxFrequency":433625000,"txFrequency":433625000,
          "rxOffset":0,"txOffset":0,"rfLevel":100,"rxLevel":50,"txLevel":50,"colorCode":1,
          "duplex":false,"rxInvert":false,"txInvert":true,"pttInvert":false,"txDelay":100},
 "dispatch":{"dispatcherId":0,"hangTimeMs":3000,"pttTimeoutSec":120,"arsEnabled":true,
             "locatePeriodSec":0,"talkgroups":[]},
 "uplink":{"enabled":false,"address":"","port":62031,"password":"","options":""},
 "wifi":{"networks":[{"ssid":"","psk":"","priority":0}],"apSsid":"DMR-Setup","apPsk":"","fallbackSec":30},
 "display":{"enabled":true,"driver":"ssd1306","i2cBus":1,"address":60,"rotate":false,"dimAfterSec":60},
 "leds":{"enabled":true,"hub":5,"rx":6,"tx":13,"alarm":19},
 "web":{"publicDashboard":true}}
```
hub:
```json
{"node":{"name":"","dispatcherId":0},
 "homebrew":{"listen":":62031","password":"","peers":[{"id":0,"password":"","name":""}]},
 "dispatch":{"hangTimeMs":3000,"pttTimeoutSec":120,"talkgroups":[]},
 "web":{"publicDashboard":true}}
```

## WebSocket: events — `GET /api/ws`

Server → client JSON text frames `{"type":..., "data":...}`:

`channel` (Channel), `call_start` (Call), `call_end` (Call), `call_update` (Call),
`message` (Message, new or state change), `emergency` (Emergency),
`position` (Position), `subscriber` (Subscriber), `command` (Command),
`peer` (Peer), `system` (system object, every 10 s for admins),
`settings` (no data: settings changed, read `/api/info` again).

Anonymous public dashboard clients receive only `channel`, `call_start`, `call_end`.
On connect the server sends `{"type":"hello","data":{"channels":[...]}}`.

## WebSocket: audio — `GET /api/audio` (viewer+)

Audio is 8 kHz, signed 16-bit little-endian, mono, 20 ms frames (160 samples).

Client → server (text JSON):
- `{"type":"listen","channels":[idx,...]}` — set the channels to monitor (replaces previous).
- `{"type":"ptt_request","channel":"edge:2","dst":91,"group":true}` (dispatcher+)
- `{"type":"ptt_release"}`
- `{"type":"ping"}` every 500 ms while transmitting (lease keep-alive; lease 1.5 s).

Server → client (text JSON):
- `{"type":"ptt_granted","channel":"edge:2"}` / `{"type":"ptt_denied","reason":"channel busy"}` /
  `{"type":"ptt_ended","reason":"timeout"|"released"|"preempted"}`

Binary frames:
- server → client: 4-byte header `[idx uint16 LE][flags uint16 LE]` + 320 bytes PCM. flags bit0 = emergency call, bit1 = transmitted from this system (console PTT or announcement), bit2 = announcement, bit3 = this connection's own PTT. The console drops bit1–3 frames according to the user's playback choices.
- client → server while granted: 320 bytes PCM (no header).

The browser needs a secure context for the microphone: the edge serves HTTPS
(self-signed certificate generated on first boot), the hub sits behind a TLS proxy.
