#!/usr/bin/env bash
# Mount a built image read-only (inside the tools container) and print the
# dmr-edge customizations, so a build can be checked without hardware.
#
#   image/verify.sh dist/dmr-edge-0.1.0-20261209.img.xz
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
TOOLS_TAG="${TOOLS_TAG:-dmr-image-tools:trixie}"
[ $# -eq 1 ] && [ -f "$1" ] || { echo "usage: $0 <image.img.xz|image.img>" >&2; exit 2; }
img_dir="$(cd "$(dirname "$1")" && pwd)"
img_name="$(basename "$1")"

docker build -q -t "$TOOLS_TAG" "$HERE/docker" >/dev/null
docker run --rm -i --privileged -v "$img_dir:/in:ro" -e IMG_NAME="$img_name" "$TOOLS_TAG" bash -s <<'EOS'
set -euo pipefail
src="/in/$IMG_NAME"
img=/var/tmp/verify.img
case "$src" in
	*.xz) xz -dc -T0 "$src" > "$img" ;;
	*) cp "$src" "$img" ;;
esac
LOOPS=()
cleanup() { umount /mnt/b /mnt/r 2>/dev/null || true; for l in "${LOOPS[@]}"; do losetup -d "$l" 2>/dev/null || true; done; }
trap cleanup EXIT
attach() {
	local dev n i
	for i in 1 2 3 4 5 6 7 8; do
		dev=$(losetup -f); n=${dev#/dev/loop}
		[ -b "$dev" ] || mknod "$dev" b 7 "$n"
		if losetup -r -o "$1" --sizelimit "$2" "$dev" "$img" 2>/dev/null; then echo "$dev"; return 0; fi
	done
	return 1
}
pt=$(sfdisk -d "$img")
read -r s1 n1 < <(awk -F'[=,]' '/\.img1 /{print $2+0, $4+0}' <<<"$pt")
read -r s2 n2 < <(awk -F'[=,]' '/\.img2 /{print $2+0, $4+0}' <<<"$pt")
L1=$(attach $((s1*512)) $((n1*512))); LOOPS+=("$L1")
L2=$(attach $((s2*512)) $((n2*512))); LOOPS+=("$L2")
mkdir -p /mnt/b /mnt/r
mount -o ro "$L1" /mnt/b
mount -o ro,noload "$L2" /mnt/r
R=/mnt/r B=/mnt/b
sec() { printf '\n--- %s\n' "$*"; }

sec "edge-release";            cat $R/etc/edge-release
sec "binaries";                ls -l $R/usr/local/bin/dmr-edge $R/usr/local/bin/dmr-vocoder
sec "boot: cmdline.txt";       cat $B/cmdline.txt
sec "boot: config.txt (changed lines)"; grep -nE 'dmr-edge|^enable_uart|^dtoverlay|^dtparam|^gpu_mem|^#dtoverlay=vc4|^#camera|^#display|^#max_fb' $B/config.txt
sec "boot: dmr / cloud-init files"; ls -l $B | grep -E 'dmr-|user-data|meta-data|network-config' || true
sec "fstab";                   cat $R/etc/fstab
sec "hostname / hosts";        cat $R/etc/hostname; grep 127.0.1.1 $R/etc/hosts
sec "timezone";                readlink $R/etc/localtime
sec "machine-id (must be 'uninitialized')"; cat $R/etc/machine-id
sec "Pi 4 boot files";         ls $B/bcm2711-rpi-4-b.dtb $B/kernel8.img $B/initramfs8 $B/start4cd.elf $B/fixup4cd.dat; ls $R/lib/modules
sec "dmr-edge environment";    grep -v '^#' $R/etc/default/dmr-edge
sec "cloud-init disabled";     ls -l $R/etc/cloud/cloud-init.disabled
sec "default target";          readlink $R/etc/systemd/system/default.target
sec "masked units";            for u in $R/etc/systemd/system/*; do [ "$(readlink "$u")" = /dev/null ] && basename "$u"; done | sort | tr '\n' ' '; echo
sec "enabled (multi-user.target.wants)"; ls $R/etc/systemd/system/multi-user.target.wants | tr '\n' ' '; echo
sec "getty.target.wants";      ls $R/etc/systemd/system/getty.target.wants 2>/dev/null || echo "(none)"
sec "timers.target.wants";     ls $R/etc/systemd/system/timers.target.wants | tr '\n' ' '; echo
sec "dmr units";               ls -l $R/etc/systemd/system/dmr-*.service; grep -E '^(Type|NotifyAccess|WatchdogSec|Restart|ExecStart|ProtectSystem|StateDirectory)=' $R/etc/systemd/system/dmr-edge.service
sec "drop-ins";                for f in $R/etc/systemd/system.conf.d/* $R/etc/systemd/journald.conf.d/* $R/etc/rpi/swap.conf.d/* $R/etc/modules-load.d/dmr-edge.conf; do echo "# ${f#$R}"; grep -v '^#' "$f" | grep -v '^$'; done
sec "users";                   grep -E '^(dmr|admin):' $R/etc/passwd; grep -E '^(dmr|admin):' $R/etc/shadow | cut -d: -f1-3 | sed -E 's/(\$y\$[^$]*\$).*/\1.../'; id_groups() { awk -F: -v u="$1" '{n=split($4,m,","); for(i=1;i<=n;i++) if(m[i]==u) printf "%s ", $1} END{print ""}' $R/etc/group; }; echo "admin groups: $(id_groups admin)"; echo "dmr groups: $(id_groups dmr)"; ls -ld $R/home/admin
sec "leftover pi user/groups"; grep -E "^pi:|[:,]pi(,|$)" $R/etc/passwd $R/etc/group $R/etc/subuid || echo none; ls $R/home
sec "ssh";                     ls $R/etc/systemd/system/multi-user.target.wants/ssh.service 2>/dev/null && echo enabled || echo disabled; ls $R/etc/ssh/sshd_config.d/
sec "state dir";               ls -ld $R/var/lib/dmr-edge
sec "avahi service";           ls $R/etc/avahi/services/
EOS
