#!/usr/bin/env bash
# Build dist/dmr-vocoder-armhf (static, armhf) inside a Debian container.
# Works on any Docker host (x86_64 or arm64, Linux or macOS).
#
#   vocoder-helper/build.sh            build
#   vocoder-helper/build.sh test       build, then run the protocol/audio test under emulation
#   vocoder-helper/build.sh clean      remove build outputs (keeps downloaded firmware)
#   vocoder-helper/build.sh distclean  also remove the downloaded firmware images
set -euo pipefail

HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
ROOT="$(cd "$HERE/.." && pwd)"
DEBIAN_IMAGE="${DEBIAN_IMAGE:-debian:trixie-slim}"
BUILDER_TAG="${BUILDER_TAG:-dmr-vocoder-build:trixie}"
# Fixed timestamp for reproducible output (2026-01-01T00:00:00Z).
SOURCE_DATE_EPOCH="${SOURCE_DATE_EPOCH:-1767225600}"

command -v docker >/dev/null || { echo "docker is required" >&2; exit 1; }

mkdir -p "$ROOT/dist"

docker build -q --pull --build-arg "DEBIAN_IMAGE=$DEBIAN_IMAGE" -t "$BUILDER_TAG" \
	-f "$HERE/Dockerfile.build" "$HERE" >/dev/null

run_make() {
	docker run --rm \
		-u "$(id -u):$(id -g)" \
		-e SOURCE_DATE_EPOCH="$SOURCE_DATE_EPOCH" \
		-e HOME=/tmp \
		-v "$HERE:/src/vocoder-helper" \
		-v "$ROOT/dist:/src/dist" \
		"$BUILDER_TAG" make DIST=/src/dist "$@"
}

case "${1:-build}" in
	build)
		run_make all
		;;
	clean)
		run_make clean
		;;
	distclean)
		run_make distclean
		;;
	test)
		run_make all
		"$HERE/test/run-test.sh"
		;;
	*)
		echo "usage: $0 [build|test|clean|distclean]" >&2
		exit 2
		;;
esac

if [ -f "$ROOT/dist/dmr-vocoder-armhf" ]; then
	if command -v sha256sum >/dev/null; then
		sha256sum "$ROOT/dist/dmr-vocoder-armhf"
	else
		shasum -a 256 "$ROOT/dist/dmr-vocoder-armhf"
	fi
fi
