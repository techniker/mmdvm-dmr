VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo 0.1.0)
LDFLAGS := -s -w -X main.version=$(VERSION)
GO ?= go
# Fetch the Go version named in go.mod when the installed one is older.
export GOTOOLCHAIN ?= auto

.PHONY: all ui edge hub fakespot vocoder image test clean

all: ui edge hub

ui:
	cd web && npm ci && npm run build

# Raspberry Pi Zero 2 W, 32-bit Raspberry Pi OS (armhf, ARMv6 userland: runs on Zero W and Zero 2 W)
edge:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/dmr-edge-linux-armv7 ./cmd/dmr-edge

hub:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/dmr-hub ./cmd/dmr-hub

fakespot:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/dmr-fakespot ./cmd/dmr-fakespot

vocoder:
	./vocoder-helper/build.sh build

image: ui edge probe vocoder
	DMR_VERSION=$(patsubst v%,%,$(VERSION)) ./image/build.sh

test:
	$(GO) vet ./...
	$(GO) test ./...

clean:
	rm -f dist/dmr-edge-linux-armv7 dist/dmr-hub dist/dmr-fakespot

# Bring-up tool for modems (colour-code/frequency scan, BER sweep, frame log)
probe:
	CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=6 $(GO) build -trimpath -ldflags "$(LDFLAGS)" -o dist/mmdvm-probe-linux-armv6 ./cmd/mmdvm-probe
