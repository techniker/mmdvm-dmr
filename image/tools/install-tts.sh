#!/bin/sh
# Installs offline text-to-speech for dmr-edge / dmr-hub:
#   - Piper (neural voices) in /usr/local/lib/piper, voices in /usr/local/share/piper
#   - eSpeak NG as lightweight fallback
# Run as root on the device. Needs internet access once.
set -eu
PIPER_VERSION=2023.11.14-2
VOICES="de/de_DE/thorsten/medium/de_DE-thorsten-medium en/en_GB/alan/medium/en_GB-alan-medium"

case "$(uname -m)" in
	armv7l|aarch64) [ "$(getconf LONG_BIT)" = 32 ] && ARCH=armv7l || ARCH=aarch64 ;;
	x86_64) ARCH=x86_64 ;;
	*) echo "unsupported CPU $(uname -m) (Piper needs ARMv7 or newer)"; ARCH="" ;;
esac

if command -v apt-get >/dev/null; then
	DEBIAN_FRONTEND=noninteractive apt-get -qq install -y espeak-ng >/dev/null && echo "espeak-ng installed"
fi

if [ -n "$ARCH" ]; then
	tmp=$(mktemp -d)
	curl -fsSL -o "$tmp/piper.tgz" "https://github.com/rhasspy/piper/releases/download/$PIPER_VERSION/piper_linux_$ARCH.tar.gz"
	mkdir -p /usr/local/lib /usr/local/share/piper
	rm -rf /usr/local/lib/piper
	tar -xzf "$tmp/piper.tgz" -C /usr/local/lib
	rm -rf "$tmp"
	for v in $VOICES; do
		n=$(basename "$v")
		curl -fsSL -o "/usr/local/share/piper/$n.onnx" "https://huggingface.co/rhasspy/piper-voices/resolve/v1.0.0/$v.onnx"
		curl -fsSL -o "/usr/local/share/piper/$n.onnx.json" "https://huggingface.co/rhasspy/piper-voices/resolve/v1.0.0/$v.onnx.json"
		echo "voice $n installed"
	done
	echo "Dies ist ein Test." | LD_LIBRARY_PATH=/usr/local/lib/piper /usr/local/lib/piper/piper \
		--model /usr/local/share/piper/de_DE-thorsten-medium.onnx --output_file /tmp/piper-test.wav >/dev/null 2>&1 \
		&& echo "piper works" || echo "piper test failed"
fi
systemctl restart dmr-edge 2>/dev/null || true
echo "done - reload the Announce page"
