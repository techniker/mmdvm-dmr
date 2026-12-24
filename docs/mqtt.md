# MQTT

With `mqtt` switched on (Settings, MQTT), the node connects to an MQTT 3.1.1
broker. Every radio and talkgroup has its own topics. `dmr` below is the topic
prefix (`mqtt.topic`); give every node its own when they share a broker.

IDs are DMR IDs. Messages are sent with QoS 1.

## Requests: application → node

The payload is plain text or a JSON object. In JSON, `ref` is any text of yours;
it is returned with every answer.

| topic | payload | effect |
|---|---|---|
| `dmr/radio/<id>/send/message` | `Text` or `{"text":"…","ref":"…"}` | text message to a radio, at most 140 characters, repeated until it is confirmed (3 attempts) |
| `dmr/radio/<id>/send/alert` | empty or `{"ref":"…"}` | call alert |
| `dmr/radio/<id>/send/speech` | `Text` or `{"text":"…","voice":"…","channel":"…","ref":"…"}` | private call in which the text is spoken, at most 500 characters |
| `dmr/radio/<id>/get` | parameter name or `{"parameter":"…","ref":"…"}` | query, see below |
| `dmr/talkgroup/<id>/send/message` | as above | text message to a talkgroup (never confirmed by radios) |
| `dmr/talkgroup/<id>/send/speech` | as above | the text is spoken on the talkgroup |
| `dmr/speech/stop` | any | stops everything that is being spoken or waiting |

Speech waits up to 60 s for a free channel. Without `channel` it goes to the
channel the radio was last heard on, for a talkgroup to its timeslot, otherwise
to the channel for scheduled announcements. `{time}`, `{date}`, `{weekday}` and
`{callsign}` are filled in. Voices are listed on the Announce page.

Parameters for `get`:

| parameter | source |
|---|---|
| `online`, `position`, `battery` | the radio is asked over the air; needs a radio that supports it |
| `state` | everything the node knows, without asking the radio |
| `callsign`, `name`, `unit`, `notes`, `vendor`, `lastSeen`, `lastChannel`, `inhibited` | one value of it |
| empty or `all` | `state`, `online`, `position` and `battery` |

Requests must not be retained: retained ones are ignored, and requests sent while
the node is offline are lost, so that no old text goes on air later. Disabling
radios and remote monitor are not available over MQTT.

## Answers: `dmr/radio/<id>/result`, `dmr/talkgroup/<id>/result`

```json
{"request":"battery","ref":"q7","id":"887c327fd1f60f19","state":"acked","result":{"percent":69,"voltage":7.37},"ts":"2026-12-25T10:00:00Z"}
```

`request` is `message`, `alert`, `speech` or the parameter. One answer is sent
for every change of `state`:

| request | states |
|---|---|
| `message` | `queued`, `sent`, then `delivered` or `failed` |
| `alert`, `online`, `position`, `battery` | `sent`, then `acked`, `failed` or `timeout` |
| `speech` | `queued`, `onair`, then `done` or `failed` |
| other parameters | `ok` or `failed` |

`error` says why a request was refused.

## What happens on the radio side: node → application

| topic | retained | payload |
|---|---|---|
| `dmr/status` | yes | `online` or `offline` (also after a crash or loss of power) |
| `dmr/radio/<id>/state` | yes | `Subscriber`: callsign, name, online, last seen, position, battery … |
| `dmr/radio/<id>/call` | yes | last finished `Call`: target, duration, BER, RSSI, talker alias … |
| `dmr/radio/<id>/emergency` | yes | last `Emergency` with `state` `active`, `acked` or `cleared` |
| `dmr/radio/<id>/message` | no | `Message` received from the radio; `dst` and `group` say to whom |
| `dmr/radio/<id>/alert` | no | call alert received from the radio |

The objects are those of [api.md](api.md). Remote monitor calls are not published.

## Example

```sh
mosquitto_sub -h broker -u app -P … -t 'dmr/radio/+/result' -v &
mosquitto_pub -h broker -u app -P … -t dmr/radio/2620001/send/message -m 'Report to gate A'
mosquitto_pub -h broker -u app -P … -t dmr/talkgroup/9/send/speech -m 'Shift change in ten minutes'
```

## Security

Whoever may write to these topics can transmit, and whoever may read them sees
positions and messages. Require a password on the broker, use `ssl://` outside a
trusted network, and restrict the topics. For Mosquitto:

```
user dmr-node
topic readwrite dmr/#

user app
topic read dmr/#
topic write dmr/radio/+/send/+
topic write dmr/radio/+/get
topic write dmr/talkgroup/+/send/+
topic write dmr/speech/stop
```
