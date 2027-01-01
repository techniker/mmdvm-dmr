# Hat firmware with timeslot 1

On simplex hats, the original MMDVM_HS firmware hears direct mode on timeslot 2 only.
These builds also hear timeslot 1. Nothing else is changed.

| File | For |
|---|---|
| `mmdvm_hs_hat_fw-ts1.bin` | MMDVM_HS_Hat with a 14.7456 MHz crystal |
| `mmdvm_hs_hat_fw-12mhz-ts1.bin` | MMDVM_HS_Hat with a 12.288 MHz crystal |

The frequency is usually printed on the crystal oscillator. With the wrong file
the hat hears nothing, but you can simply flash it again.

The SD card image already contains both files. On the Pi:

```sh
sudo dmr-hat-flash mmdvm_hs_hat_fw-ts1.bin
```

This saves the current firmware first.

## Source

The files are built from [MMDVM_HS](https://github.com/juribeparada/MMDVM_HS) `v1.5.2`
(GPLv2) with [`dmo-ts1.patch`](dmo-ts1.patch). To build them yourself, run `./build.sh`;
it needs Docker and git.
