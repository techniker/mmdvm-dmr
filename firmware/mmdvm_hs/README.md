# MMDVM_HS firmware with timeslot 1 direct mode

| File | Hat |
|---|---|
| `mmdvm_hs_hat_fw-ts1.bin` | MMDVM_HS_Hat, 14.7456 MHz TCXO |
| `mmdvm_hs_hat_fw-12mhz-ts1.bin` | MMDVM_HS_Hat, 12.288 MHz TCXO |

Stock firmware receives only timeslot 2 in simplex direct mode. These builds
also receive timeslot 1; everything else is unchanged.

## Source

Both files are built from [MMDVM_HS](https://github.com/juribeparada/MMDVM_HS)
tag `v1.5.2` (GPLv2) with [`dmo-ts1.patch`](dmo-ts1.patch). `./build.sh`
rebuilds them (needs Docker and git).

On the device, `dmr-hat-flash` backs up the installed firmware before writing.
