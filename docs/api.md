# HTTP and WebSocket API

dmr-edge and dmr-hub have the same API; the web interface uses nothing else. What
only one of them offers is marked below, and `GET /api/info` tells a client what
is available.

Everything is JSON unless stated otherwise. Times are RFC 3339 strings in UTC. Radio
IDs are DMR IDs.

`POST /api/login` starts a session and sets a cookie, which has to be sent with
every further request. It is called `__Host-dmr-sid` over HTTPS and `dmr-sid` over plain
HTTP. Browsers may only call the API from the node's own address: requests and
WebSocket connections from other websites are refused.

The API may still change between versions.

## Roles

| role | may |
|---|---|
| (anonymous) | `/api/info`, `/api/login`, `/api/setup` (only while no user exists), `/api/pair` (hub, needs a pairing code), `/api/public/*` **only if** `publicDashboard` is enabled |
| `viewer` | read everything except users/config, listen to audio, play recordings |
| `dispatcher` | viewer + PTT, send messages, location requests, radio check, ACK/clear emergencies, tag recordings, edit subscriber directory |
| `admin` | dispatcher + config, users, talkgroups, peers, system actions |

Errors: HTTP status + `{"error":"text"}`. 401 = not logged in, 403 = role too low.

## Login and general information

- `GET /api/info` →
  ```json
  {"mode":"edge","name":"DL0XYZ hotspot","version":"0.1.0",
   "setupRequired":false,"publicDashboard":true,
   "features":{"vocoder":true,"wifi":true,"rf":true,"peers":false,"uplink":true},
   "user":{"username":"operator","role":"admin"}}
  ```
  `user` is `null` when not logged in.
- `POST /api/setup` `{"username","password","code"}` → creates first admin, logs in. 409 if users exist. A hub asks for
  the `code` it writes to its log at the start; `setupCode` in `/api/info` is then `true`. A wrong code gives 403.
- A fresh device image has the login `admin`/`admin` instead (`DMR_DEFAULT_LOGIN=1`). While it is active,
  `user` in `/api/info` carries `"mustChangePassword":true` and every other endpoint answers 401.
- `POST /api/password` `{"password"}` → replaces that default password (at least 8 characters) and signs out all
  other sessions of the account. 409 once it was changed.
- `POST /api/login` `{"username","password"}` → `{"username","role"}`; `POST /api/logout`.

## Pairing a hotspot with a hub

An administrator of the hub makes a code with `POST /api/pairing`. It is valid for ten minutes and works once.
The hotspot sends it to the hub:

- `POST /api/pair` `{"code":"K7QM-4XPD","id":2620001,"callsign":"DL1ABC"}` →
  `{"name":"My hub","address":"10.8.0.1","port":62031,"password":"..."}`. `address` is missing if the hotspot should
  use the one it sent the request to. 403 = wrong or expired code, 429 = too many attempts.

The hub adds the hotspot to `homebrew.peers` with the new password. An ID that already has a password there gives 400:
delete it from the list first. The code stays valid in that case.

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
| GET | `/api/calls/count` | admin | `{"calls":n,"recordings":n}` |
| POST | `/api/calls/delete-all` | admin | `{"confirm":"DELETE","keepCalls":true}` → `{"deleted":n}`; deletes every recording, with `keepCalls` false also the call list. Calls in progress are skipped; event `recordings_deleted` or `calls_deleted` with the call IDs |
| PUT | `/api/calls/{id}` | dispatcher | `{"tags":[...],"notes":"..."}` |
| POST | `/api/calls/delete` | dispatcher | `{"ids":[...]}` → `{"deleted":[...]}`; removes calls and recordings, calls in progress are skipped; event `calls_deleted` |
| GET | `/api/subscribers` | viewer | `Subscriber[]` |
| PUT | `/api/subscribers/{id}` | dispatcher | edit directory fields |
| POST | `/api/subscribers/delete` | dispatcher | `{"ids":[...]}` → `{"deleted":[...]}`; removes directory entries and position history (calls and messages stay); event `subscribers_deleted` |
| GET | `/api/positions?id=&since=` | viewer | `Position[]` (track) |
| GET | `/api/messages?peer=<id>&group=<bool>&limit=` | viewer | `Message[]` |
| POST | `/api/messages` | dispatcher | `{"dst":2620001,"group":false,"text":"..."}` → `Message` |
| POST | `/api/messages/delete` | dispatcher | `{"ids":[...]}` (single messages) or `{"peer":2620001,"group":false}` (whole thread) → `{"deleted":n}`; event `messages_deleted` |
| GET | `/api/emergencies?active=1` | viewer | `Emergency[]` |
| POST | `/api/emergencies/{id}/ack` | dispatcher | → `Emergency` |
| POST | `/api/emergencies/{id}/clear` | dispatcher | → `Emergency` |
| GET | `/api/commands?limit=` | viewer | `Command[]` |
| POST | `/api/commands` | dispatcher | `{"type":"locate","target":2620001,"params":{"intervalSec":60}}` → `Command`. `inhibit` (disable the radio), `uninhibit` and `remote_monitor` need admin and a single radio as target; `remote_monitor` also needs `dispatch.remoteMonitorFrame` |
| GET | `/api/talkgroups` | viewer | `[{id, name, slot?, monitored:boolean}]` |
| PUT | `/api/talkgroups` | admin | replace list |
| GET | `/api/peers` | viewer (hub) | `[{id, callsign, address, online, connectedSince, rxFreq, txFreq, slots, software, lastPing}]` |
| GET / POST / DELETE | `/api/pairing` | admin (hub) | state of pairing, make a new code, withdraw it → `{code?, expires?, paired?:{id,name}}` |
| POST | `/api/uplink/pair` | admin (edge) | `{"address":"hub.example.org","code":"K7QM-4XPD"}` → `{hub, uplink}`; sends the code to the hub, saves its answer and connects |
| GET | `/api/users` / POST `/api/users` / PUT `/api/users/{name}` / DELETE `/api/users/{name}` | admin | `{username, role, password?}` |
| GET | `/api/system` | admin | `{cpuPct, memUsedMb, memTotalMb, tempC, uptimeSec, diskFreeMb, load:[3], version}` |
| POST | `/api/system/reboot` / `/api/system/restart` | admin | |
| GET | `/api/wifi/scan` | admin (edge) | `[{ssid, signal, security}]` |
| GET | `/api/wifi/status` | admin (edge) | `{mode:"client"|"ap"|"lan"|"unknown", ssid, ip, signal}` |
| GET | `/api/log?lines=200` | admin | `string[]` |

## Announcements

| method | path | role | notes |
|---|---|---|---|
| GET | `/api/announce` | viewer | `{voices, files, vocoder, active, schedule}`: voices, uploaded files, whether audio can be encoded, what is playing or waiting, what comes next |
| POST | `/api/announce/files?name=` | dispatcher | upload a WAV file as the request body, at most 40 MB |
| GET | `/api/announce/files/{id}/audio.wav` | viewer | listen to it |
| DELETE | `/api/announce/files/{id}` | dispatcher | |
| POST | `/api/announce/preview` | dispatcher | `{"text","voice"}` → WAV; nothing is transmitted |
| POST | `/api/announce/play` | dispatcher | `{"file"}` or `{"text","voice"}`, with `"channel","dst","group"` → `Playout`. Waits up to 60 s for a free channel |
| POST | `/api/announce/trigger` | dispatcher | `{"what":"id"\|"clock"\|"event","id":"<event id>"}` → `Playout`; runs a scheduled announcement now |
| POST | `/api/announce/stop` | dispatcher | `{"id"}` of one playout; without it, all are stopped |

## Modem (edge)

All of these need the admin role.

**`GET /api/modem/live?since=<unix s>`** returns the current state of the hat and one
sample per second and timeslot, for the last 600 s at most:

```
{now, online, firmware, slot1Firmware, warning?, mode, tx, carrier, lockout,
 bufferSpace:[ts1,ts2], queue:[ts1,ts2], faults, lastStatus,
 rxFrequency, txFrequency, rxOffset, txOffset, colorCode, duplex, slots, txSync,
 radiosDirect:{1,2}, totals:{1:{voice,data,lost},2:{…}}, noiseSyncs, countingSince,
 samples:[{t, slot, voice, data, lost, rssi?, rssiMin?, rssiMax?, ber?, direct, ms}]}
```

**`POST /api/modem/profile`** with `{"name":"Site A"}` switches to one of the saved
`modemProfiles` and restarts the modem. Port, speed and reset pins stay as they are.
Profile names are unique; upper and lower case don't matter.

**`GET /api/modem/autotune`** returns the state of the automatic tuning, which is
switched on with `modem.autoTune`. With `modem.autoTuneTx`, the transmit offset
moves along.

```
{enabled, followTx, state: off|waiting|measure|probe|settled|search,
 bestOffset, liveOffset, step, searchDone?, searchTotal?,
 offsets:[{offset, ber, calls, frames}], history:[…], error?, pending?}
```

**`POST /api/modem/autotune/reset`** forgets the measurements and starts again from the
saved `modem.rxOffset`.

**`POST /api/modem/autotune/search`** is for a radio that isn't heard at all. It tries
3200 Hz to both sides of the saved offset in steps of 400 Hz and stays on each for one
call or 6 s of silence. Answers 409 when automatic tuning is off.

## Paging (edge)

Paging is switched on with `modem.pocsag`.

| method | path | role | notes |
|---|---|---|---|
| GET | `/api/pocsag/setup` | viewer | `{enabled, frequencies:[{name, frequency}], pagers:[{name, ric, kind, function, frequency}]}`; the first frequency is the default |
| GET | `/api/pocsag/pages` | viewer | the last 100 pages since the start, newest first: `[{id, at, ric, kind, function, text, user, status: sent\|failed, error?, batches, frequency, freqName?, pager?}]` |
| POST | `/api/pocsag/pages` | dispatcher | `{ric, kind: alpha\|numeric\|tone, function, text, frequency}` sends a page |

`ric` is 0 to 2097151 and `function` 0 to 3. `frequency` is in Hz and has to be one of
the configured ones; 0 means the default. The request waits up to 30 s for a quiet
channel and returns when the page has been sent. It answers 409 if paging is off, the
frequency isn't configured or sending failed.

## Configuration

`GET /api/config` returns the whole configuration, `PUT /api/config` changes it. Both
need the admin role. You can send all of it or only parts: objects are merged, lists
are replaced, and `null` is ignored. The answer is the saved configuration. If a
change only takes effect after a restart, it contains `"restartRequired":true`.

The examples show the main fields.

Hotspot:

```json
{"node":{"name":"","callsign":"","dmrId":0,"latitude":0,"longitude":0,"location":"","description":""},
 "modem":{"port":"/dev/ttyAMA0","speed":115200,"rxFrequency":433625000,"txFrequency":433625000,
          "rxOffset":0,"txOffset":0,"rfLevel":100,"rxLevel":50,"txLevel":50,"colorCode":1,
          "duplex":false,"rxInvert":false,"txInvert":true,"pttInvert":false,"txDelay":100},
 "dispatch":{"dispatcherId":0,"hangTimeMs":3000,"pttTimeoutSec":120,"arsEnabled":true,
             "locatePeriodSec":0,"talkgroups":[]},
 "uplink":{"enabled":false,"address":"","port":62031,"password":"","options":""},
 "wifi":{"networks":[{"ssid":"","psk":"","priority":0}],"apSsid":"DMR-Setup","apPsk":"","fallbackSec":30},
 "display":{"enabled":true,"driver":"ssd1306","i2cBus":1,"address":60,"rotate":false,"sleepAfterSec":5},
 "leds":{"enabled":true,"hub":5,"rx":6,"tx":13,"alarm":19},
 "web":{"publicDashboard":true}}
```

Hub:

```json
{"node":{"name":"","dispatcherId":0},
 "homebrew":{"listen":":62031","password":"","publicAddress":"","peers":[{"id":0,"password":"","name":""}]},
 "dispatch":{"hangTimeMs":3000,"pttTimeoutSec":120,"talkgroups":[]},
 "web":{"publicDashboard":true}}
```

Some sections need explaining:

**`dispatch.homeTalkgroup`, `dispatch.homeReturnSec`**: after one of their calls, consoles
return to this talkgroup once the channel has been free that long. 0 switches it off.
Signed-in clients find it in `/api/info` as `home: {talkgroup, afterSec}`.

**`dispatch.basicPrivacyKey`** (1 to 255, edge) decrypts Motorola Basic Privacy;
`basicPrivacyTx` also encrypts what the console sends.

**`dispatch.privacyKeys`** (edge) holds the keys for Motorola Enhanced Privacy:
`[{id, name, key, set}]`, with `id` from 1 to 255 and `key` as 10 hex digits. Keys are never
returned. You get an empty `key` and `set: true`, and saving an empty `key` keeps the
stored one. `enhancedPrivacyTxKey` is the ID of the key used for sending, 0 for none.
Encrypted calls are tagged, and muted if no key fits.

**`dispatch.remoteMonitorFrame`** is the Motorola command that opens a radio's
microphone: 10 bytes in hex without checksum, with `TTTTTT` for the target ID and
`SSSSSS` for the sender ID in bytes 4 to 9. Empty switches the function off.

**`mqtt`**: `{enabled, broker, username, password, topic, tlsInsecure}`, where `broker` is
`tcp://host:1883` or `ssl://host:8883`. Changes apply at once. `GET /api/mqtt` (admin)
returns `{enabled, connected, error?}`. The topics are described in [mqtt.md](mqtt.md).

**`paging`** (edge): `{frequencies: [{name, frequency}], pagers: [{name, ric, kind, function,
frequency}]}`. The first frequency is the default. The transmit offset applies here too.

**`modem.slots`** (edge) is `"1"`, `"2"` or `"both"` on simplex hats. Timeslot 1 needs
[other hat firmware](../firmware/mmdvm_hs/README.md).

**`analog`** (edge) connects an FM radio through a sound card. It appears as channel
`analog:1`, and its calls are logged as coming from `radioId` to `talkgroup`.

| field | meaning |
|---|---|
| `enabled`, `name` | |
| `device`, `playbackDevice` | ALSA device such as `plughw:1,0`; the second only if playback uses another one |
| `pttPin`, `pttInvert` | GPIO that keys the radio, -1 for none |
| `squelch` | `vox` opens on sound, `cos` follows a signal from the radio |
| `voxLevel` | threshold in dBFS |
| `cosPin`, `cosInvert` | GPIO for `cos` |
| `hangMs` | keeps a call open through short pauses |
| `rxGain`, `txGain` | in dB |
| `txDelayMs`, `tailMs` | time before and after the audio while transmitting |
| `radioId`, `talkgroup` | IDs used in the call list |

## Events: WebSocket `/api/ws`

The server sends JSON messages of the form `{"type":..., "data":...}`:

`channel` (Channel), `call_start` (Call), `call_end` (Call), `call_update` (Call),
`message` (Message, new or state change), `emergency` (Emergency),
`position` (Position), `subscriber` (Subscriber), `command` (Command),
`peer` (Peer), `system` (system object, every 10 s for admins),
`settings` (no data: settings changed, read `/api/info` again),
`announcements` (what is playing or waiting has changed).

When something is deleted, the IDs are sent as `calls_deleted`, `recordings_deleted`,
`messages_deleted` or `subscribers_deleted`.

Anonymous public dashboard clients receive only `channel`, `call_start`, `call_end`,
without user names, radio user names, talker aliases, notes, tags or positions.
On connect the server sends `{"type":"hello","data":{"channels":[...]}}`.

## Audio: WebSocket `/api/audio`

Needs the viewer role; talking needs dispatcher.

Audio is 8 kHz, signed 16-bit little-endian, mono, 20 ms frames (160 samples).

From the client, as JSON text:
- `{"type":"listen","channels":[idx,...]}` sets the channels to listen to and replaces the previous list.
- `{"type":"ptt_request","channel":"edge:2","dst":91,"group":true}` (dispatcher+)
- `{"type":"ptt_release"}`
- `{"type":"ping"}` every 500 ms while transmitting. After 1.5 s without one, the server ends the transmission.

From the server, as JSON text:
- `{"type":"ptt_granted","channel":"edge:2"}` / `{"type":"ptt_denied","reason":"channel busy"}` /
  `{"type":"ptt_ended","reason":"timeout"|"released"|"preempted"}`

Binary frames:
- from the server: 4-byte header `[idx uint16 LE][flags uint16 LE]` + 320 bytes PCM. flags bit0 = emergency call, bit1 = transmitted from this system (console PTT or announcement), bit2 = announcement, bit3 = this connection's own PTT. The console drops bit1–3 frames according to the user's playback choices.
- from the client while it may talk: 320 bytes PCM without a header.

Browsers only allow the microphone over HTTPS. The edge makes its own certificate on
first boot; the hub needs a proxy such as Caddy in front of it.
