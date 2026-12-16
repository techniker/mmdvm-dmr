#!/usr/bin/env bash
# Run the vocoder test under qemu-arm user emulation inside the build
# container (no binfmt or ARM host required).
set -euo pipefail
HERE="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
ROOT="$(cd "$HERE/.." && pwd)"
BUILDER_TAG="${BUILDER_TAG:-dmr-vocoder-build:trixie}"
docker run --rm -i \
	-v "$HERE/test:/test:ro" \
	-v "$ROOT/dist:/dist:ro" \
	"$BUILDER_TAG" python3 -I /test/vocoder_test.py qemu-arm /dist/dmr-vocoder-armhf
