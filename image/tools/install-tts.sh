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
	get() { # url dest sha256
		curl -fsSL -o "$2.part" "$1"
		echo "$3  $2.part" | sha256sum -c - >/dev/null || { rm -f "$2.part"; echo "checksum mismatch: $1"; exit 1; }
		mv "$2.part" "$2"
	}
	case $ARCH in
		armv7l) sum=c6946fcd57c705ed1d4666ea880f80ba0bbbd14de62ecbdd13460baf3bac8e37 ;;
		aarch64) sum=fea0fd2d87c54dbc7078d0f878289f404bd4d6eea6e7444a77835d1537ab88eb ;;
		x86_64) sum=a50cb45f355b7af1f6d758c1b360717877ba0a398cc8cbe6d2a7a3a26e225992 ;;
	esac
	get "https://github.com/rhasspy/piper/releases/download/$PIPER_VERSION/piper_linux_$ARCH.tar.gz" "$tmp/piper.tgz" "$sum"
	mkdir -p /usr/local/lib /usr/local/share/piper
	rm -rf /usr/local/lib/piper
	tar -xzf "$tmp/piper.tgz" -C /usr/local/lib
	rm -rf "$tmp"
	for v in $VOICES; do
		n=$(basename "$v")
		case $n in
			de_DE-thorsten-medium) model=7e64762d8e5118bb578f2eea6207e1a35a8e0c30595010b666f983fc87bb7819 config=974adee790533adb273a1ac88f49027d2a1b8f0f2cf4905954a4791e79264e85 ;;
			en_GB-alan-medium) model=0a309668932205e762801f1efc2736cd4b0120329622adf62be09e56339d3330 config=c0f0d124e5895c00e7c03b35dcc8287f319a6998a365b182deb5c8e752ee8c1e ;;
		esac
		get "https://huggingface.co/rhasspy/piper-voices/resolve/v1.0.0/$v.onnx" "/usr/local/share/piper/$n.onnx" "$model"
		get "https://huggingface.co/rhasspy/piper-voices/resolve/v1.0.0/$v.onnx.json" "/usr/local/share/piper/$n.onnx.json" "$config"
		echo "voice $n installed"
	done
	echo "Dies ist ein Test." | LD_LIBRARY_PATH=/usr/local/lib/piper /usr/local/lib/piper/piper \
		--model /usr/local/share/piper/de_DE-thorsten-medium.onnx --output_file /tmp/piper-test.wav >/dev/null 2>&1 \
		&& echo "piper works" || echo "piper test failed"
fi
systemctl restart dmr-edge 2>/dev/null || true
echo "done - reload the Announce page"
