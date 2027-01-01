#!/usr/bin/env bash
# Build the dmr-edge microSD image (Raspberry Pi 4 and Zero 2 W, Pi OS Lite armhf).
#
# Requirements: bash and Docker (privileged containers). Runs on macOS and Linux.
#
# Inputs (built beforehand):
#   dist/dmr-edge-linux-armv7    Go binary   (make, GOARCH=arm GOARM=7)
#   dist/dmr-vocoder-armhf       vocoder     (vocoder-helper/build.sh)
# Output:
#   dist/dmr-edge-<version>-<YYYYMMDD>.img.xz (+ .sha256, + .credentials.txt)
#
# Settings: image/config.env, overridable from the environment, e.g.
#   ENABLE_SSH=1 ADMIN_PASSWORD='s3cret!' image/build.sh
#   CACHE_DIR=~/.cache/dmr-image image/build.sh
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/.." && pwd)"
# shellcheck source=config.env
. "$HERE/config.env"

CACHE_DIR="${CACHE_DIR:-$HERE/.cache}"
TOOLS_TAG="${TOOLS_TAG:-dmr-image-tools:trixie}"
DEBIAN_IMAGE="${DEBIAN_IMAGE:-debian:trixie-slim}"
DIST="$ROOT/dist"

die() { echo "ERROR: $*" >&2; exit 1; }

command -v docker >/dev/null || die "docker is required"
docker info >/dev/null 2>&1 || die "docker daemon not reachable"

mkdir -p "$CACHE_DIR" "$DIST"
CACHE_DIR="$(cd "$CACHE_DIR" && pwd)"

# ------------------------------------------------------------------ inputs
for f in dmr-edge-linux-armv7 dmr-vocoder-armhf; do
	[ -s "$DIST/$f" ] || die "missing $DIST/$f (build it first)"
done
elf_arm() { # true if file is a 32-bit little endian ARM ELF executable
	local hdr
	hdr=$(od -An -tx1 -N20 "$1" | tr -d ' \n')
	[ "${hdr:0:8}" = "7f454c46" ] && [ "${hdr:8:2}" = "01" ] && [ "${hdr:36:4}" = "2800" ]
}
elf_arm "$DIST/dmr-vocoder-armhf" || die "dist/dmr-vocoder-armhf is not a 32-bit ARM ELF"
elf_arm "$DIST/dmr-edge-linux-armv7" || echo "WARNING: dist/dmr-edge-linux-armv7 is not a 32-bit ARM ELF (placeholder?)"

case "$ENABLE_SSH" in 0|1) ;; *) die "ENABLE_SSH must be 0 or 1";; esac
case "$SWAP_MECHANISM" in none|zram) ;; *) die "SWAP_MECHANISM must be none or zram";; esac
[[ "$ADMIN_USER" =~ ^[a-z][a-z0-9-]{0,31}$ ]] || die "invalid ADMIN_USER"

BUILD_DATE="$(date -u +%Y%m%d)"
OUT_NAME="dmr-edge-${DMR_VERSION}-${BUILD_DATE}"

# ------------------------------------------------------------------ credentials
generated=0
expire=0
if [ -z "$ADMIN_PASSWORD" ]; then
	ADMIN_PASSWORD="$(set +o pipefail; LC_ALL=C tr -dc 'A-Za-z0-9' < /dev/urandom 2>/dev/null | head -c 16)"
	generated=1
elif [ "$ADMIN_PASSWORD" = admin ]; then
	expire=1 # well-known password: force a change at the first console login
fi

echo "==> Tools container"
docker build -q --pull --build-arg "DEBIAN_IMAGE=$DEBIAN_IMAGE" -t "$TOOLS_TAG" "$HERE/docker" >/dev/null

# Hash the password inside the container (yescrypt, the trixie default) and
# hand only the hash to the build, so the clear text never appears in the
# container environment.
ADMIN_HASH="$(printf '%s' "$ADMIN_PASSWORD" | docker run --rm -i "$TOOLS_TAG" mkpasswd -m yescrypt --stdin)"
[[ "$ADMIN_HASH" == \$y\$* ]] || die "password hashing failed"

# ------------------------------------------------------------------ extras
# Downloaded on the host into the cache; the container only copies them.
EXTRAS="$CACHE_DIR/extras"
mkdir -p "$EXTRAS/piper-voices" "$EXTRAS/hatfw"
fetch() { # url dest [sha256]
	if [ ! -s "$2" ]; then
		echo "    fetch $(basename "$2")"
		curl -fsSL --retry 3 -o "$2.part" "$1" || die "download failed: $1"
		mv "$2.part" "$2"
	fi
	if [ -n "${3:-}" ]; then
		echo "$3  $2" | shasum -a 256 -c - >/dev/null || die "checksum mismatch: $2"
	fi
}
# Checksum from extras.sha256. Files you add in config.env need a line there.
sum_of() { awk -v f="$1" '$2 == f { print $1; found = 1 } END { exit !found }' "$HERE/extras.sha256" ||
	{ echo "ERROR: no checksum for $1 in image/extras.sha256" >&2; echo missing; }; }
echo "==> Extras"
fetch "$STM32FLASH_URL" "$EXTRAS/stm32flash.deb" "$STM32FLASH_SHA256"
for f in $HATFW_FILES; do
	fetch "https://github.com/juribeparada/MMDVM_HS/releases/download/$HATFW_VERSION/$f" "$EXTRAS/hatfw/$f" "$(sum_of "$f")"
done
# Timeslot 1 direct-mode builds (firmware/mmdvm_hs/build.sh)
cp "$ROOT"/firmware/mmdvm_hs/*-ts1.bin "$EXTRAS/hatfw/"
if [ "$TTS" = 1 ]; then
	fetch "$PIPER_URL" "$EXTRAS/piper.tar.gz" "$(sum_of "$(basename "$PIPER_URL")")"
	for v in $PIPER_VOICES; do
		n=$(basename "$v")
		fetch "https://huggingface.co/rhasspy/piper-voices/resolve/v1.0.0/$v.onnx" "$EXTRAS/piper-voices/$n.onnx" "$(sum_of "$n.onnx")"
		fetch "https://huggingface.co/rhasspy/piper-voices/resolve/v1.0.0/$v.onnx.json" "$EXTRAS/piper-voices/$n.onnx.json" "$(sum_of "$n.onnx.json")"
	done
fi
[ -s "$DIST/mmdvm-probe-linux-armv6" ] || echo "WARNING: dist/mmdvm-probe-linux-armv6 missing (make probe); not included"

# ------------------------------------------------------------------ build
echo "==> Building $OUT_NAME (this takes a few minutes)"
docker run --rm --privileged \
	-v "$ROOT:/work" \
	-v "$CACHE_DIR:/cache" \
	-e PIOS_URL="$PIOS_URL" -e PIOS_SHA256="$PIOS_SHA256" \
	-e OUT_NAME="$OUT_NAME" -e DMR_VERSION="$DMR_VERSION" -e BUILD_DATE="$BUILD_DATE" \
	-e HOSTNAME_DEFAULT="$HOSTNAME_DEFAULT" -e WIFI_COUNTRY="$WIFI_COUNTRY" -e TIMEZONE="$TIMEZONE" \
	-e ADMIN_USER="$ADMIN_USER" -e ADMIN_HASH="$ADMIN_HASH" -e ADMIN_EXPIRE="$expire" -e ENABLE_SSH="$ENABLE_SSH" \
	-e SWAP_MECHANISM="$SWAP_MECHANISM" -e HEADLESS="$HEADLESS" -e XZ_LEVEL="$XZ_LEVEL" \
	-e TTS="$TTS" -e HATFW_VERSION="$HATFW_VERSION" \
	-e HOST_UID="$(id -u)" -e HOST_GID="$(id -g)" \
	"$TOOLS_TAG" bash /work/image/docker/customize.sh

# ------------------------------------------------------------------ credentials file
cred="$DIST/$OUT_NAME.credentials.txt"
umask 077
cat > "$cred" <<EOF
dmr-edge image $OUT_NAME
hostname:        $HOSTNAME_DEFAULT  (mDNS: $HOSTNAME_DEFAULT.local, web UI https://$HOSTNAME_DEFAULT.local)
console login:   $ADMIN_USER
password:        $ADMIN_PASSWORD$([ $expire = 1 ] && echo '  (must be changed at the first login)')
web login:       admin / admin  (must be changed at the first login; not created if provisioning sets an admin)
ssh:             $([ "$ENABLE_SSH" = 1 ] && echo enabled || echo "disabled (empty file 'ssh' on the boot partition enables it)")
EOF
chmod 600 "$cred"

echo
echo "==> Done"
ls -l "$DIST/$OUT_NAME.img.xz" "$DIST/$OUT_NAME.img.xz.sha256" "$cred"
echo
echo "Admin login: $ADMIN_USER / $ADMIN_PASSWORD$([ $generated = 1 ] && echo '  (generated)')"
echo "Credentials written to $cred"
