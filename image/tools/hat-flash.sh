#!/bin/sh
# dmr-hat-flash: update the firmware of an MMDVM_HS hotspot hat on the GPIO
# UART (BOOT0 = GPIO20, NRST = GPIO21). The current firmware is backed up first.
#
#   dmr-hat-flash                 list bundled firmware
#   dmr-hat-flash <file|name>     flash, e.g. mmdvm_hs_hat_fw.bin or the -12mhz variant
#
# Pick the build matching the hat's TCXO (14.7456 MHz is the default; 12.288 MHz
# boards need the "-12mhz" file). A wrong build leaves the hat deaf on air but it
# can always be reflashed: the STM32 ROM bootloader cannot be overwritten.
set -eu
FWDIR=/usr/local/share/mmdvm-hs-fw
PORT=${PORT:-/dev/ttyAMA0}
if [ $# -eq 0 ]; then
	echo "Bundled firmware ($(cat $FWDIR/VERSION 2>/dev/null)):"; ls -1 "$FWDIR"/*.bin | xargs -n1 basename; exit 0
fi
[ "$(id -u)" = 0 ] || { echo "run as root"; exit 1; }
FW=$1; [ -f "$FW" ] || FW="$FWDIR/$1"
[ -f "$FW" ] || { echo "firmware not found: $1"; exit 1; }
boot_loader() { pinctrl set 20 op dh; pinctrl set 21 op dl; sleep 0.1; pinctrl set 21 op dh; sleep 0.5; }
run_fw() { pinctrl set 20 op dl; pinctrl set 21 op dl; sleep 0.1; pinctrl set 21 op dh; sleep 0.2; pinctrl set 20 ip pd; pinctrl set 21 ip pd; }
systemctl stop dmr-edge 2>/dev/null || true
trap 'run_fw; systemctl start dmr-edge 2>/dev/null || true' EXIT
BK=/var/lib/dmr-edge/hat-backup-$(date +%Y%m%d-%H%M%S).bin
boot_loader; stm32flash -r "$BK" "$PORT" >/dev/null && echo "backup: $BK"; run_fw
boot_loader; stm32flash -v -w "$FW" "$PORT"
echo "flashed $(basename "$FW"); dmr-edge restarts and logs the new firmware version"
