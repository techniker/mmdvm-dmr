#!/usr/bin/env bash
# Write a dmr-edge image to a microSD card (macOS or Linux) and optionally
# drop a provisioning file onto its boot partition.
#
#   image/flash.sh <image.img.xz|image.img> <device> [provision.json]
#
#   macOS:  image/flash.sh dist/dmr-edge-0.1.0-20261209.img.xz disk4 site.json
#   Linux:  image/flash.sh dist/dmr-edge-0.1.0-20261209.img.xz /dev/sdb site.json
#
# Safety: only external/removable whole disks are accepted, never the disk
# holding the running system, and the device name has to be typed again to
# confirm. Set FLASH_YES=<device> to confirm non-interactively (CI rigs).
set -euo pipefail

die() { echo "ERROR: $*" >&2; exit 1; }
usage() { sed -n '2,13p' "$0" | sed 's/^# \{0,1\}//'; exit 2; }

[ $# -ge 2 ] && [ $# -le 3 ] || usage
IMAGE="$1"
DEV="$2"
PROV="${3:-}"

[ -f "$IMAGE" ] || die "image not found: $IMAGE"
[ -z "$PROV" ] || [ -f "$PROV" ] || die "provisioning file not found: $PROV"

OS="$(uname -s)"
SUDO=""
[ "$(id -u)" -eq 0 ] || SUDO="sudo"

# ------------------------------------------------------------ checks
if [ -f "$IMAGE.sha256" ]; then
	echo "Verifying checksum ..."
	expected="$(awk '{print $1}' "$IMAGE.sha256")"
	if command -v sha256sum >/dev/null; then actual="$(sha256sum "$IMAGE" | awk '{print $1}')"
	else actual="$(shasum -a 256 "$IMAGE" | awk '{print $1}')"; fi
	[ "$expected" = "$actual" ] || die "checksum mismatch for $IMAGE"
	echo "checksum ok"
fi

if [ -n "$PROV" ]; then
	if command -v python3 >/dev/null; then
		python3 -c 'import json,sys; d=json.load(open(sys.argv[1])); assert isinstance(d, dict)' "$PROV" \
			|| die "$PROV is not a valid JSON object"
	elif command -v jq >/dev/null; then
		jq -e 'type == "object"' "$PROV" >/dev/null || die "$PROV is not a valid JSON object"
	else
		echo "WARNING: neither python3 nor jq found, provisioning file not validated"
	fi
fi

case "$IMAGE" in
	*.xz) command -v xz >/dev/null || die "xz is required to write .xz images (brew install xz / apt install xz-utils)"
	      SIZE_HINT="$(xz --robot --list "$IMAGE" 2>/dev/null | awk '$1=="totals"{print $5}')" ;;
	*)    SIZE_HINT="$(wc -c < "$IMAGE" | tr -d ' ')" ;;
esac

image_stream() {
	case "$IMAGE" in
		*.xz) xz -dc "$IMAGE" ;;
		*) cat "$IMAGE" ;;
	esac
}

if [ "$OS" = "Darwin" ]; then
	DEV="${DEV#/dev/}"; DEV="${DEV#r}"
	[[ "$DEV" =~ ^disk[0-9]+$ ]] || die "give a whole disk like disk4 (see: diskutil list external)"
	info="$(diskutil info "$DEV" 2>/dev/null)" || die "no such disk: $DEV"
	field() { awk -F': *' -v k="$1" '$1 ~ "^ *"k"$" {print $2; exit}' <<<"$info"; }
	[ "$(field 'Whole')" = "Yes" ] || die "$DEV is not a whole disk"
	[ "$(field 'Device Location')" = "External" ] || [ "$(field 'Removable Media')" = "Removable" ] \
		|| die "$DEV is not an external/removable disk, refusing"
	[ "$(field 'Virtual')" != "Yes" ] || die "$DEV is a virtual (APFS container/disk image) disk, refusing"
	[ "$DEV" != "disk0" ] || die "refusing disk0"
	sysdisk="$(diskutil info / | awk -F': *' '/Part of Whole/{print $2}')"
	sysstore="$(diskutil info / | awk -F': *' '/APFS Physical Store/{print $2}' | sed -E 's/s[0-9]+$//')"
	[ "$DEV" != "$sysdisk" ] && [ "$DEV" != "$sysstore" ] || die "$DEV holds the running system, refusing"
	DESC="$(field 'Device / Media Name') $(field 'Disk Size' | cut -d'(' -f1)"
	RAW="/dev/r$DEV"
else
	[ "$OS" = "Linux" ] || die "unsupported OS: $OS"
	[ -b "$DEV" ] || die "not a block device: $DEV"
	[ "$(lsblk -dno TYPE "$DEV")" = "disk" ] || die "$DEV is not a whole disk"
	rm_flag="$(lsblk -dno RM "$DEV" | tr -d ' ')"
	tran="$(lsblk -dno TRAN "$DEV" | tr -d ' ')"
	case "$DEV" in /dev/mmcblk*) mmc=1 ;; *) mmc=0 ;; esac
	[ "$rm_flag" = "1" ] || [ "$tran" = "usb" ] || [ "$mmc" = "1" ] \
		|| die "$DEV is neither removable, USB nor an SD slot, refusing"
	for mp in / /boot /boot/efi /home /usr /var; do
		src="$(findmnt -no SOURCE "$mp" 2>/dev/null || true)"
		[ -n "$src" ] || continue
		pk="$(lsblk -no PKNAME "$src" 2>/dev/null | head -n1)"
		[ "/dev/$pk" != "$DEV" ] && [ "$src" != "$DEV" ] || die "$DEV holds $mp of the running system, refusing"
	done
	DESC="$(lsblk -dno VENDOR,MODEL,SIZE "$DEV" | tr -s ' ')"
	RAW="$DEV"
fi

echo
echo "Image : $IMAGE"
echo "Target: $DEV  ($DESC)"
[ -z "$PROV" ] || echo "Provisioning: $PROV -> dmr-provision.json on the boot partition"
echo
echo "ALL DATA ON $DEV WILL BE DESTROYED."
if [ "${FLASH_YES:-}" = "$DEV" ]; then
	echo "confirmed via FLASH_YES"
else
	read -r -p "Type the device name ($DEV) to continue: " answer
	[ "$answer" = "$DEV" ] || die "not confirmed"
fi

# ------------------------------------------------------------ write
echo "Unmounting ..."
if [ "$OS" = "Darwin" ]; then
	diskutil unmountDisk "$DEV" >/dev/null
else
	for p in $(lsblk -lnpo NAME "$DEV" | tail -n +2); do
		$SUDO umount "$p" 2>/dev/null || true
	done
fi

echo "Writing (enter your password if sudo asks) ..."
[ -z "$SUDO" ] || $SUDO -v
if [ "$OS" = "Darwin" ]; then BS=4m; else BS=4M; fi
if command -v pv >/dev/null; then
	image_stream | pv ${SIZE_HINT:+-s "$SIZE_HINT"} | $SUDO dd of="$RAW" bs=$BS 2>/dev/null
elif [ "$OS" = "Darwin" ]; then
	# macOS dd prints progress with status=progress (macOS 13+); fall back otherwise.
	if dd if=/dev/null of=/dev/null status=progress 2>/dev/null; then
		image_stream | $SUDO dd of="$RAW" bs=4m status=progress
	else
		echo "(press Ctrl-T for progress)"
		image_stream | $SUDO dd of="$RAW" bs=4m
	fi
else
	image_stream | $SUDO dd of="$RAW" bs=4M iflag=fullblock oflag=direct conv=fsync status=progress
fi
sync

# ------------------------------------------------------------ provisioning
if [ -n "$PROV" ]; then
	echo "Copying provisioning file ..."
	if [ "$OS" = "Darwin" ]; then
		diskutil mountDisk "$DEV" >/dev/null 2>&1 || true
		mnt=""
		for i in 1 2 3 4 5 6 7 8 9 10; do
			mnt="$(diskutil info "${DEV}s1" 2>/dev/null | awk -F': *' '/Mount Point/{print $2}')"
			[ -n "$mnt" ] && [ -f "$mnt/config.txt" ] && break
			sleep 1
		done
		[ -n "$mnt" ] && [ -f "$mnt/config.txt" ] || die "boot partition did not mount; copy $PROV to it as dmr-provision.json manually"
		cp "$PROV" "$mnt/dmr-provision.json"
		sync
		diskutil eject "$DEV" >/dev/null
	else
		$SUDO partprobe "$DEV" 2>/dev/null || $SUDO blockdev --rereadpt "$DEV" 2>/dev/null || true
		sleep 2
		part="$(lsblk -lnpo NAME "$DEV" | sed -n 2p)"
		[ -n "$part" ] || die "boot partition not found on $DEV"
		mnt="$(mktemp -d)"
		$SUDO mount "$part" "$mnt"
		$SUDO cp "$PROV" "$mnt/dmr-provision.json"
		sync
		$SUDO umount "$mnt"
		rmdir "$mnt"
		$SUDO eject "$DEV" 2>/dev/null || true
	fi
	echo "dmr-provision.json written."
else
	[ "$OS" = "Darwin" ] && diskutil eject "$DEV" >/dev/null 2>&1 || true
fi

echo
echo "Done. The card can be removed. First boot takes 1-2 minutes (filesystem resize, key generation)."
