# dmr-vocoder - static armhf vocoder helper
#
# Normally invoked through ./build.sh, which runs this Makefile inside a
# pinned Debian container with the gcc-arm-linux-gnueabihf cross toolchain.
#
# The MD380 firmware and RAM images are NOT part of the repository. They are
# downloaded on first build, verified against the pinned SHA-256 sums below
# and converted into ELF objects that the linker places at the addresses the
# firmware code expects (flash 0x0800C000, SRAM 0x20000000).

CROSS    ?= arm-linux-gnueabihf-
CC       := $(CROSS)gcc
OBJCOPY  := $(CROSS)objcopy
STRIP    := $(CROSS)strip

FW_BASE_URL ?= http://www.dudetronics.com/radio
FW_IMG      := md380fw.img
RAM_IMG     := md380ram.img
FW_SHA256   := c0351f250a834660641bca3b06be931c80cc1ed0ef808356c550b99cd0f4c632
RAM_SHA256  := d40398183e9aa8db6288a62d9a0e0c233cb143ef5633680abd829cc03c719f66

BUILD ?= build
DIST  ?= ../dist
FWDIR ?= $(BUILD)/firmware
OUT   := $(DIST)/dmr-vocoder-armhf

# The firmware is Thumb-2 code for a Cortex-M4. The glue must be Thumb as
# well so plain BL instructions (plus linker veneers) reach it without mode
# switches. Reproducibility: no build paths or timestamps in the binary.
CFLAGS  ?= -O2
CFLAGS  += -march=armv7-a -mthumb -mfpu=vfpv3-d16 -mfloat-abi=hard \
           -std=gnu99 -Wall -Wno-unused-variable -Wno-unused-but-set-variable \
           -fno-pie -ffile-prefix-map=$(CURDIR)=. -Ivendor/md380_vocoder
LDFLAGS += -static -no-pie \
           -Wl,--section-start=.firmware=0x0800C000 \
           -Wl,--section-start=.sram=0x20000000 \
           -Wl,--build-id=none

OBJS := $(BUILD)/dmr-vocoder.o $(BUILD)/md380_vocoder.o $(BUILD)/firmware.o $(BUILD)/ram.o

.PHONY: all clean distclean fetch

all: $(OUT)

$(OUT): $(OBJS) | $(DIST)
	$(CC) $(CFLAGS) -o $@ $(OBJS) $(LDFLAGS)
	$(STRIP) --strip-all $@

$(BUILD) $(FWDIR) $(DIST):
	mkdir -p $@

$(BUILD)/dmr-vocoder.o: dmr-vocoder.c vendor/md380_vocoder/md380_vocoder.h | $(BUILD)
	$(CC) $(CFLAGS) -c -o $@ $<

$(BUILD)/md380_vocoder.o: vendor/md380_vocoder/md380_vocoder.c | $(BUILD)
	$(CC) $(CFLAGS) -c -o $@ $<

fetch: $(FWDIR)/$(FW_IMG) $(FWDIR)/$(RAM_IMG)

# Download into a temp name, verify, then rename: a corrupt or changed blob
# never ends up in the build directory.
$(FWDIR)/$(FW_IMG): | $(FWDIR)
	curl -fsSL --retry 3 -o $@.tmp $(FW_BASE_URL)/$(FW_IMG)
	echo "$(FW_SHA256)  $@.tmp" | sha256sum -c - || { rm -f $@.tmp; echo "ERROR: $(FW_IMG) checksum mismatch" >&2; exit 1; }
	mv $@.tmp $@

$(FWDIR)/$(RAM_IMG): | $(FWDIR)
	curl -fsSL --retry 3 -o $@.tmp $(FW_BASE_URL)/$(RAM_IMG)
	echo "$(RAM_SHA256)  $@.tmp" | sha256sum -c - || { rm -f $@.tmp; echo "ERROR: $(RAM_IMG) checksum mismatch" >&2; exit 1; }
	mv $@.tmp $@

# objcopy -I binary names its symbols after the input path, so run it from
# inside $(FWDIR) to keep symbol names stable.
$(BUILD)/firmware.o: $(FWDIR)/$(FW_IMG)
	echo "$(FW_SHA256)  $<" | sha256sum -c --quiet -
	cd $(FWDIR) && $(OBJCOPY) \
		-I binary $(FW_IMG) \
		--change-addresses=0x0800C000 \
		--rename-section .data=.firmware \
		--add-symbol ambe_encode_thing=0x08050d91 \
		--add-symbol ambe_unpack=0x08048c9d \
		--add-symbol ambe_decode_wav=0x08051249 \
		-O elf32-littlearm -B arm $(abspath $@)

$(BUILD)/ram.o: $(FWDIR)/$(RAM_IMG)
	echo "$(RAM_SHA256)  $<" | sha256sum -c --quiet -
	cd $(FWDIR) && $(OBJCOPY) \
		-I binary $(RAM_IMG) \
		--change-addresses=0x20000000 \
		--rename-section .data=.sram \
		--add-symbol ambe_inbuffer=0x20011c8e \
		--add-symbol ambe_outbuffer0=0x20011aa8 \
		--add-symbol ambe_outbuffer1=0x20011b48 \
		--add-symbol ambe_mystery=0x20011224 \
		--add-symbol ambe_en_mystery=0x2000c730 \
		--add-symbol wav_inbuffer0=0x2000de82 \
		--add-symbol wav_inbuffer1=0x2000df22 \
		--add-symbol ambe_outbuffer=0x2000dfc6 \
		-O elf32-littlearm -B arm $(abspath $@)

clean:
	rm -f $(BUILD)/*.o $(OUT)

distclean:
	rm -rf $(BUILD) $(OUT)
