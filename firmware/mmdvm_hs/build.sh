#!/usr/bin/env bash
# Build MMDVM_HS hat firmware v1.5.2 with timeslot 1 direct-mode reception
# (dmo-ts1.patch). Needs Docker; output: firmware/mmdvm_hs/*-ts1.bin
#
# Stock MMDVM_HS detects the TDMA direct-mode sync of slot 2 only. The patch
# adds the slot 1 patterns to the simplex (DMO) receiver and reports such
# streams to the host as slot 1; everything else is unchanged.
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TAG=v1.5.2
WORK=$(mktemp -d)
trap 'rm -rf "$WORK"' EXIT
git clone -q --branch "$TAG" https://github.com/juribeparada/MMDVM_HS.git "$WORK/MMDVM_HS"
git -C "$WORK/MMDVM_HS" submodule update --init -q
git -C "$WORK/MMDVM_HS" apply "$HERE/dmo-ts1.patch"
docker build -q -t mmdvm-hs-build "$HERE" >/dev/null
for v in "MMDVM_HS_Hat:mmdvm_hs_hat_fw-ts1" "MMDVM_HS_Hat-12mhz:mmdvm_hs_hat_fw-12mhz-ts1"; do
	cfg=${v%%:*} out=${v##*:}
	docker run --rm -v "$WORK/MMDVM_HS":/src -w /src mmdvm-hs-build sh -c \
		"git config --global --add safe.directory /src && cp configs/$cfg.h Config.h && make clean >/dev/null && make -j8 >/dev/null"
	cp "$WORK/MMDVM_HS/bin/mmdvm_f1.bin" "$HERE/$out.bin"
	echo "$out.bin: $(strings "$HERE/$out.bin" | grep 'FW by')"
done
