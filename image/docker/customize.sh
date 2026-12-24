#!/usr/bin/env bash
# Runs inside the privileged tools container started by image/build.sh.
# Customizes a Raspberry Pi OS Lite (armhf) image without executing any ARM
# code: files are edited in place, systemd units are wired with
# `systemctl --root`, users are created with `useradd --prefix`.
#
# Mounts: /work = repository (read/write: dist/), /cache = download cache.
set -euo pipefail

: "${PIOS_URL:?}" "${PIOS_SHA256:?}" "${OUT_NAME:?}" "${ADMIN_USER:?}" "${ADMIN_HASH:?}"
: "${HOSTNAME_DEFAULT:=dmr-edge}" "${WIFI_COUNTRY:=DE}" "${TIMEZONE:=Europe/Berlin}"
: "${ADMIN_EXPIRE:=0}" "${ENABLE_SSH:=0}" "${SWAP_MECHANISM:=none}" "${HEADLESS:=1}" "${XZ_LEVEL:=6}"
: "${DMR_VERSION:=0.0.0}" "${BUILD_DATE:=unknown}" "${HOST_UID:=0}" "${HOST_GID:=0}"

REPO=/work
IMGDIR="$REPO/image"
DIST="$REPO/dist"
WORK=/var/tmp/dmr-image
IMG="$WORK/$OUT_NAME.img"
BOOT=/mnt/boot
ROOT=/mnt/root

step() { printf '\n==> %s\n' "$*"; }
die() { echo "ERROR: $*" >&2; exit 1; }

LOOPS=()
cleanup() {
	set +e
	umount "$BOOT" 2>/dev/null
	umount "$ROOT" 2>/dev/null
	for l in "${LOOPS[@]}"; do losetup -d "$l" 2>/dev/null; done
}
trap cleanup EXIT

# Docker does not create /dev/loopN nodes for loop devices that the kernel
# allocates after the container started, so create them on demand.
attach_loop() { # offset size -> prints device
	local off=$1 size=$2 dev n i
	for i in 1 2 3 4 5 6 7 8; do
		dev=$(losetup -f) || return 1
		n=${dev#/dev/loop}
		[ -b "$dev" ] || mknod "$dev" b 7 "$n"
		if losetup -o "$off" --sizelimit "$size" "$dev" "$IMG" 2>/dev/null; then
			echo "$dev"
			return 0
		fi
	done
	return 1
}

# ---------------------------------------------------------------- download
step "Base image"
xzname=$(basename "$PIOS_URL")
xzfile="/cache/$xzname"
if [ -f "$xzfile" ] && echo "$PIOS_SHA256  $xzfile" | sha256sum -c --status; then
	echo "cached: $xzname (sha256 ok)"
else
	echo "downloading $PIOS_URL"
	curl -fL --retry 3 --progress-bar -o "$xzfile.part" "$PIOS_URL"
	echo "$PIOS_SHA256  $xzfile.part" | sha256sum -c --status \
		|| { rm -f "$xzfile.part"; die "sha256 mismatch for $xzname (expected $PIOS_SHA256)"; }
	mv "$xzfile.part" "$xzfile"
	echo "downloaded and verified: $xzname"
fi

mkdir -p "$WORK" "$BOOT" "$ROOT" "$DIST"
rm -f "$IMG"
echo "decompressing"
xz -dc -T0 "$xzfile" > "$IMG"

# ---------------------------------------------------------------- mount
step "Mount partitions"
pt=$(sfdisk -d "$IMG")
read -r s1 n1 < <(awk -F'[=,]' '/\.img1 /{print $2+0, $4+0}' <<<"$pt")
read -r s2 n2 < <(awk -F'[=,]' '/\.img2 /{print $2+0, $4+0}' <<<"$pt")
[ -n "${s1:-}" ] && [ -n "${s2:-}" ] || die "unexpected partition table:\n$pt"
LB=$(attach_loop $((s1 * 512)) $((n1 * 512))) || die "no loop device for boot"
LOOPS+=("$LB")
LR=$(attach_loop $((s2 * 512)) $((n2 * 512))) || die "no loop device for root"
LOOPS+=("$LR")
mount "$LR" "$ROOT"
mount "$LB" "$BOOT"
[ -f "$BOOT/config.txt" ] && [ -f "$ROOT/etc/os-release" ] || die "partitions do not look like Raspberry Pi OS"
grep -q 'VERSION_CODENAME=trixie' "$ROOT/etc/os-release" || echo "WARNING: base image is not trixie"
[ "$(cat "$ROOT/etc/machine-id")" = "uninitialized" ] || echo "WARNING: machine-id is not 'uninitialized'; ConditionFirstBoot units may not run"

# Never touch /etc/machine-id: it must stay "uninitialized" so the first-boot
# units of Raspberry Pi OS (SSH host keys, rpi-resize, ...) run on the device.

# ---------------------------------------------------------------- binaries
step "Install binaries"
install -D -m 0755 "$DIST/dmr-edge-linux-armv7" "$ROOT/usr/local/bin/dmr-edge"
install -D -m 0755 "$DIST/dmr-vocoder-armhf" "$ROOT/usr/local/bin/dmr-vocoder"
[ -s "$DIST/mmdvm-probe-linux-armv6" ] && install -D -m 0755 "$DIST/mmdvm-probe-linux-armv6" "$ROOT/usr/local/bin/mmdvm-probe"
install -D -m 0755 "$IMGDIR/tools/install-tts.sh" "$ROOT/usr/local/sbin/dmr-install-tts"
install -D -m 0755 "$IMGDIR/tools/hat-flash.sh" "$ROOT/usr/local/sbin/dmr-hat-flash"

step "Extras (stm32flash, modem firmware, text to speech)"
X=/cache/extras
# stm32flash: unpack the Debian armhf package (no ARM code runs here).
dpkg-deb -x "$X/stm32flash.deb" "$ROOT"
install -d "$ROOT/usr/local/share/mmdvm-hs-fw"
cp "$X"/hatfw/*.bin "$ROOT/usr/local/share/mmdvm-hs-fw/"
echo "$HATFW_VERSION" > "$ROOT/usr/local/share/mmdvm-hs-fw/VERSION"
if [ "${TTS:-0}" = 1 ] && [ -s "$X/piper.tar.gz" ]; then
	tar -xzf "$X/piper.tar.gz" -C "$ROOT/usr/local/lib"
	install -d "$ROOT/usr/local/share/piper"
	cp "$X"/piper-voices/* "$ROOT/usr/local/share/piper/"
	echo "    piper $(ls "$ROOT/usr/local/share/piper" | grep -c onnx$) voice(s)"
fi

# Overlay of config files and units shipped in image/rootfs/.
cp -a --no-preserve=ownership "$IMGDIR/rootfs/." "$ROOT/"
install -d -m 0700 "$ROOT/var/lib/dmr-edge"
cat > "$ROOT/etc/edge-release" <<EOF
DMR_EDGE_VERSION=$DMR_VERSION
DMR_EDGE_BUILD_DATE=$BUILD_DATE
DMR_EDGE_BASE_IMAGE=$xzname
DMR_EDGE_BASE_SHA256=$PIOS_SHA256
EOF

# ---------------------------------------------------------------- boot partition
step "Boot partition (config.txt, cmdline.txt)"
cfg="$BOOT/config.txt"
if [ "$HEADLESS" = "1" ]; then
	sed -i -E \
		-e 's/^(dtoverlay=vc4-kms-v3d.*)$/#\1  # dmr-edge: headless/' \
		-e 's/^(max_framebuffers=.*)$/#\1  # dmr-edge: headless/' \
		-e 's/^(camera_auto_detect=.*)$/#\1  # dmr-edge: headless/' \
		-e 's/^(display_auto_detect=.*)$/#\1  # dmr-edge: headless/' \
		"$cfg"
fi
sed -i -e '/^# --- dmr-edge begin ---$/,/^# --- dmr-edge end ---$/d' "$cfg"
cat >> "$cfg" <<'EOF'

# --- dmr-edge begin ---
[all]
# MMDVM hat on the PL011 UART (GPIO14/15 -> /dev/ttyAMA0); Bluetooth off.
enable_uart=1
dtoverlay=disable-bt
# SSD1306 OLED on I2C-1 (GPIO2/3).
dtparam=i2c_arm=on
dtparam=i2c_arm_baudrate=400000
# Hardware watchdog, used by systemd (RuntimeWatchdogSec).
dtparam=watchdog=on
gpu_mem=16
# Service port: the USB-C (Pi 4) or inner micro-USB (Zero) port acts as a USB device (network +
# serial console) when connected to a computer.
dtoverlay=dwc2,dr_mode=peripheral
# --- dmr-edge end ---
EOF

cmd="$BOOT/cmdline.txt"
line=$(tr -d '\r\n' < "$cmd")
line=$(sed -E \
	-e 's/(^| )console=(serial0|ttyAMA0|ttyS0),[0-9]+//g' \
	-e 's/(^| )cfg80211\.ieee80211_regdom=[^ ]*//g' \
	-e 's/  +/ /g' -e 's/^ //' <<<"$line")
line="$line cfg80211.ieee80211_regdom=$WIFI_COUNTRY"
printf '%s\n' "$line" > "$cmd"
grep -q 'root=' "$cmd" || die "cmdline.txt lost root="

# cloud-init is disabled (see below); remove its seed files so nobody edits
# them expecting an effect. Provisioning is dmr-provision.json instead.
rm -f "$BOOT/user-data" "$BOOT/meta-data" "$BOOT/network-config"
install -m 0644 "$IMGDIR/dmr-provision.example.json" "$BOOT/dmr-provision.example.json"

# ---------------------------------------------------------------- first boot
step "First-boot behaviour (cloud-init, userconf, getty)"
# Raspberry Pi OS trixie runs cloud-init (NoCloud seed on the FAT partition)
# and userconfig.service (userconf-pi). On Lite, userconfig.service shows an
# interactive "create user" dialog on tty8 that blocks multi-user.target
# until someone answers it (unless a userconf.txt is present), and cloud-init
# would apply its default user and hostname handling on top of ours and slow
# down every boot. Both are replaced by our own setup.
touch "$ROOT/etc/cloud/cloud-init.disabled"
systemctl --root="$ROOT" --quiet disable userconfig.service 2>/dev/null || true
systemctl --root="$ROOT" --quiet mask userconfig.service
rm -f "$ROOT/etc/ssh/sshd_config.d/rename_user.conf"
rm -rf "$ROOT/var/lib/userconf-pi"
# What cancel-rename would do on the device: console login on tty1, text boot.
systemctl --root="$ROOT" --quiet enable getty@tty1.service
systemctl --root="$ROOT" --quiet set-default multi-user.target

# ---------------------------------------------------------------- users
step "Users"
# The base image ships a locked placeholder user 'pi' (uid 1000, nologin)
# that userconf-pi would rename on first boot. Do the same rename here, so
# the admin keeps uid 1000 (raspi-config and friends treat uid 1000 as the
# primary user) and inherits the standard group memberships.
ADMIN_GROUPS=sudo,adm,dialout,i2c,gpio,spi,netdev,video,plugdev,users
if grep -q '^pi:' "$ROOT/etc/passwd" && ! grep -q "^${ADMIN_USER}:" "$ROOT/etc/passwd"; then
	usermod --prefix "$ROOT" -l "$ADMIN_USER" -d "/home/$ADMIN_USER" -m pi
	groupmod --prefix "$ROOT" -n "$ADMIN_USER" pi
	sed -i "s/^pi:/${ADMIN_USER}:/" "$ROOT/etc/subuid" "$ROOT/etc/subgid"
elif ! grep -q "^${ADMIN_USER}:" "$ROOT/etc/passwd"; then
	useradd --prefix "$ROOT" -m -k "$ROOT/etc/skel" "$ADMIN_USER"
fi
usermod --prefix "$ROOT" -s /bin/bash -c "DMR edge admin" -aG "$ADMIN_GROUPS" -p "$ADMIN_HASH" "$ADMIN_USER"
if [ "$ADMIN_EXPIRE" = 1 ]; then
	# Last change = day 0: login asks for a new password (like chage -d 0).
	sed -i -E "s/^(${ADMIN_USER}:[^:]*):[^:]*:/\\1:0:/" "$ROOT/etc/shadow"
	grep -qE "^${ADMIN_USER}:[^:]+:0:" "$ROOT/etc/shadow" || die "password expiry not set"
fi
uid=$(awk -F: -v u="$ADMIN_USER" '$1==u{print $3}' "$ROOT/etc/passwd")
gid=$(awk -F: -v u="$ADMIN_USER" '$1==u{print $4}' "$ROOT/etc/passwd")
[ -d "$ROOT/home/$ADMIN_USER" ] || { install -d -m 0700 "$ROOT/home/$ADMIN_USER"; cp -a "$ROOT/etc/skel/." "$ROOT/home/$ADMIN_USER/"; }
chown -R "$uid:$gid" "$ROOT/home/$ADMIN_USER"
# Service user for helper processes and device access (see dmr-edge.service
# for why the main service itself runs as root).
if ! grep -q '^dmr:' "$ROOT/etc/passwd"; then
	useradd --prefix "$ROOT" --system --no-create-home -d /var/lib/dmr-edge \
		-s /usr/sbin/nologin -c "DMR edge service" -G dialout,i2c,gpio,netdev dmr
fi

# ---------------------------------------------------------------- services
step "Services"
systemctl --root="$ROOT" --quiet enable dmr-firstboot.service dmr-edge.service
systemctl --root="$ROOT" --quiet enable NetworkManager.service avahi-daemon.service avahi-daemon.socket
# USB service port: login console on the gadget serial line.
mkdir -p "$ROOT/etc/systemd/system/getty.target.wants"
ln -sfn /usr/lib/systemd/system/serial-getty@.service "$ROOT/etc/systemd/system/getty.target.wants/serial-getty@ttyGS0.service"
chmod 0600 "$ROOT"/etc/NetworkManager/system-connections/*.nmconnection 2>/dev/null || true
# The base image ships NetworkManager with the Wi-Fi radio switched off
# (WirelessEnabled=false); NM then keeps wlan0 soft-blocked no matter what
# rfkill says. Needed for Wi-Fi and the setup access point.
NMSTATE="$ROOT/var/lib/NetworkManager/NetworkManager.state"
mkdir -p "$(dirname "$NMSTATE")"
if [ -f "$NMSTATE" ] && grep -q '^WirelessEnabled=' "$NMSTATE"; then
	sed -i 's/^WirelessEnabled=.*/WirelessEnabled=true/' "$NMSTATE"
elif [ -f "$NMSTATE" ] && grep -q '^\[main\]' "$NMSTATE"; then
	sed -i '/^\[main\]/a WirelessEnabled=true' "$NMSTATE"
else
	printf '[main]\nWirelessEnabled=true\n' >>"$NMSTATE"
fi
# Serial console off: the UART belongs to the modem.
systemctl --root="$ROOT" --quiet mask hciuart.service serial-getty@ttyAMA0.service serial-getty@serial0.service \
	serial-getty@ttyS0.service
# Bluetooth hardware is disabled by dtoverlay=disable-bt.
systemctl --root="$ROOT" --quiet disable bluetooth.service 2>/dev/null || true
# SD card wear: no periodic apt/man-db/dpkg backup jobs, no swap on SD.
for t in apt-daily.timer apt-daily-upgrade.timer man-db.timer dpkg-db-backup.timer apt-listchanges.timer; do
	systemctl --root="$ROOT" --quiet disable "$t" 2>/dev/null || true
	systemctl --root="$ROOT" --quiet mask "$t"
done
if [ -e "$ROOT/usr/lib/systemd/system/dphys-swapfile.service" ] || [ -e "$ROOT/lib/systemd/system/dphys-swapfile.service" ]; then
	systemctl --root="$ROOT" --quiet disable dphys-swapfile.service 2>/dev/null || true
	systemctl --root="$ROOT" --quiet mask dphys-swapfile.service
fi
if [ -d "$ROOT/etc/rpi" ]; then  # rpi-swap (trixie)
	case "$SWAP_MECHANISM" in none|zram) ;; *) die "SWAP_MECHANISM must be none or zram";; esac
	install -d "$ROOT/etc/rpi/swap.conf.d"
	cat > "$ROOT/etc/rpi/swap.conf.d/90-dmr-edge.conf" <<EOF
# dmr-edge: no swap file on the SD card.
[Main]
Mechanism=$SWAP_MECHANISM
EOF
fi
# Without a syslog daemon logs only go to the volatile journal.
if [ -e "$ROOT/usr/lib/systemd/system/rsyslog.service" ]; then
	systemctl --root="$ROOT" --quiet disable rsyslog.service syslog.socket 2>/dev/null || true
fi
if [ "$ENABLE_SSH" = "1" ]; then
	systemctl --root="$ROOT" --quiet enable ssh.service
	echo "SSH: enabled"
else
	systemctl --root="$ROOT" --quiet disable ssh.service ssh.socket 2>/dev/null || true
	echo "SSH: disabled (placing an empty file 'ssh' on the boot partition enables it once)"
fi

# ---------------------------------------------------------------- system
step "Hostname, time zone, fstab"
echo "$HOSTNAME_DEFAULT" > "$ROOT/etc/hostname"
sed -i -E "s/^127\.0\.1\.1\s+.*/127.0.1.1\t$HOSTNAME_DEFAULT/" "$ROOT/etc/hosts"
grep -q '^127\.0\.1\.1' "$ROOT/etc/hosts" || printf '127.0.1.1\t%s\n' "$HOSTNAME_DEFAULT" >> "$ROOT/etc/hosts"
if [ -e "$ROOT/usr/share/zoneinfo/$TIMEZONE" ]; then
	ln -sfn "/usr/share/zoneinfo/$TIMEZONE" "$ROOT/etc/localtime"
	echo "$TIMEZONE" > "$ROOT/etc/timezone"
fi

fstab="$ROOT/etc/fstab"
awk 'BEGIN{OFS="  "}
	$2=="/" && $3=="ext4" {
		n=split($4, o, ","); s="";
		for (i=1;i<=n;i++) if (o[i]!="noatime" && o[i] !~ /^commit=/) s = s (s==""?"":",") o[i];
		$4 = s ",noatime,commit=60"
	}
	$2=="/tmp" || $2=="/var/tmp" { next }
	{ print }' "$fstab" > "$fstab.new"
cat >> "$fstab.new" <<'EOF'
tmpfs  /tmp      tmpfs  defaults,noatime,nosuid,nodev,mode=1777,size=64M  0  0
tmpfs  /var/tmp  tmpfs  defaults,noatime,nosuid,nodev,mode=1777,size=16M  0  0
EOF
mv "$fstab.new" "$fstab"
chmod 0644 "$fstab"

# ---------------------------------------------------------------- finish
step "Unmount and check"
sync
umount "$BOOT"
umount "$ROOT"
e2fsck -fy "$LR" || [ $? -le 1 ] || die "e2fsck failed"
fsck.vfat -n "$LB" >/dev/null || echo "WARNING: fsck.vfat reported issues"
for l in "${LOOPS[@]}"; do losetup -d "$l"; done
LOOPS=()

step "Compress"
out="$DIST/$OUT_NAME.img.xz"
rm -f "$out" "$out.sha256"
xz -T0 -"$XZ_LEVEL" -c "$IMG" > "$out.part"
mv "$out.part" "$out"
(cd "$DIST" && sha256sum "$OUT_NAME.img.xz" > "$OUT_NAME.img.xz.sha256")
rm -f "$IMG"
chown "$HOST_UID:$HOST_GID" "$out" "$out.sha256" 2>/dev/null || true
ls -l "$out"
cat "$out.sha256"
