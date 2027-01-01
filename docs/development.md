# Development

## Getting started

```sh
make ui       # once, and after changes to the web interface
make test     # go vet and all unit tests
```

The Go programs embed `web/dist`, so build the web interface first.

For work on the web interface, start the demo server and Vite side by side:

```sh
cd web
npm run mock      # API with simulated traffic on port 8787
npm run dev       # web interface with live reload
```

`npm run check` checks types; `npm run build` includes it.

To run the edge on a computer without a modem, use `-insecure-http -http :8080` and a
`-data` directory of your own. For the hub, `dmr-fakespot` plays a hotspot with a few
radios.

## Where things are

| Directory | Contents |
|---|---|
| `cmd/dmr-edge`, `cmd/dmr-hub` | the two main programs |
| `cmd/dmr-fakespot` | simulated hotspot |
| `cmd/mmdvm-probe` | tool for setting up a modem |
| `internal/engine` | dispatch core: calls, recording, audio, data, emergencies, PTT |
| `internal/edge` | hotspot: modem, uplink, analog radio, paging, Wi-Fi, display, LEDs |
| `internal/hub` | hub: connected hotspots and routing between them |
| `internal/dmr` | DMR bursts: error correction, link control, signalling, privacy |
| `internal/dmrdata` | data over DMR: IP, ARS, TMS, LRRP, battery, Hytera |
| `internal/mmdvm` | serial protocol of the modem |
| `internal/homebrew` | network protocol between hotspot and hub |
| `internal/pocsag` | POCSAG encoder |
| `internal/vocoder`, `internal/audio` | vocoder processes, WAV and resampling |
| `internal/announce`, `internal/tts` | announcements, schedules and speech |
| `internal/mqtt` | MQTT connection |
| `internal/pair` | pairing a hotspot with a hub: codes, request and answer |
| `internal/store`, `internal/model` | SQLite storage and the shared data types |
| `internal/web` | HTTP and WebSocket API |
| `internal/netmgr`, `internal/oled`, `internal/sysutil`, `internal/app` | Wi-Fi control, display and system helpers |
| `web` | Svelte interface and demo server |
| `vocoder-helper` | the C program around the MD-380 vocoder |
| `firmware/mmdvm_hs` | hat firmware with timeslot 1 support |
| `image`, `deploy` | SD card image, Docker setup for the hub |

Each package describes itself at the top of its source. `go doc -all ./internal/dmr`
prints everything it offers.

## Things worth knowing

**Bursts.** A burst is always 33 bytes, exactly as sent on the air and as carried in
Homebrew packets: 108 bits of payload, 48 bits of sync or signalling, 108 bits of
payload. `dmr` works on bursts. `dmrdata` only sees data after error correction.

**No cgo.** Everything in Go cross-compiles without a C toolchain. The only C code is
the vocoder helper, a separate program that speaks a small protocol on standard input
and output; it is described at the top of `vocoder-helper/dmr-vocoder.c`.

**32 bits.** On the Pi, an `int` has 32 bits. Check lengths from received packets before
converting them, or a large value turns negative. On Linux, `GOARCH=386 go test ./...`
finds such mistakes.

**Data services by UDP port:** 4001 positions (LRRP), 4005 registration (ARS), 4007
texts (TMS), 4012 battery, 4013 job tickets. A radio's IP address is 12.x.y.z, where
x.y.z is its DMR ID.

**The API is shared.** A change to an endpoint affects both programs, the demo server
in `web/mock/server.mjs`, and [api.md](api.md).

## Contributing

Bug reports and pull requests are welcome. Please run `make test` and, for changes to
the interface, `npm run build` first. For problems on the air, the hotspot's log and
the model and firmware of the radio help a lot. Logs contain radio IDs, positions and
texts, so remove what shouldn't be public.
