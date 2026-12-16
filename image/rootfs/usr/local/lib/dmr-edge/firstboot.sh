#!/bin/sh
# dmr-firstboot: one-time device setup and provisioning import.
# Called by dmr-firstboot.service before dmr-edge.service starts.
set -u

STATE=/var/lib/dmr-edge
BOOT=/boot/firmware
SRC="$BOOT/dmr-provision.json"
DST="$STATE/provision.json"

log() { echo "dmr-firstboot: $*"; }

install -d -m 0700 -o root -g root "$STATE"

# Wi-Fi: Raspberry Pi OS keeps WLAN soft-blocked until a country is set.
# The regulatory domain comes from cmdline.txt (cfg80211.ieee80211_regdom).
rfkill unblock wifi 2>/dev/null || true

if [ -f "$SRC" ]; then
	tmp="$STATE/.provision.json.tmp"
	# Strip a UTF-8 BOM and CRLF line ends that Windows editors like to add.
	sed -e '1s/^\xEF\xBB\xBF//' -e 's/\r$//' "$SRC" > "$tmp"
	chmod 0600 "$tmp"
	if python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert isinstance(d, dict)' "$tmp" 2>/dev/null; then
		sync "$tmp"
		mv -f "$tmp" "$DST"
		sync "$STATE"
		rm -f "$SRC"
		sync "$BOOT" 2>/dev/null || sync
		log "imported provisioning file to $DST"
	else
		rm -f "$tmp"
		mv -f "$SRC" "$BOOT/dmr-provision.invalid.json"
		sync
		log "ERROR: $SRC is not a valid JSON object, renamed to dmr-provision.invalid.json"
	fi
fi

if [ ! -e "$STATE/firstboot.done" ]; then
	date -u +%Y-%m-%dT%H:%M:%SZ > "$STATE/firstboot.done"
	sync "$STATE"
	log "first boot setup complete"
fi
exit 0
