/*
 * dmr-vocoder - AMBE+2 (DMR) vocoder helper process.
 *
 * Copyright (C) 2026 Sixtopia.net
 *
 * This program is free software; you can redistribute it and/or modify
 * it under the terms of the GNU General Public License as published by
 * the Free Software Foundation; either version 2 of the License, or
 * (at your option) any later version.
 *
 * Runs the MD380 firmware vocoder (ARMv7 Thumb code, see vendor/) and
 * exposes it over a tiny binary protocol on stdin/stdout:
 *
 *   startup            -> "VOC1"                       (after md380_init)
 *   'D' + 9 bytes      -> 320 bytes PCM16LE             (AMBE+2 72-bit frame with FEC)
 *   'E' + 320 bytes    -> 9 bytes                       (PCM16LE 8 kHz, 160 samples)
 *   'P'                -> "PONG"
 *   EOF                -> exit 0
 *   anything else      -> exit 2 (nothing written)
 *
 * All I/O is done with raw read(2)/write(2), so every reply is flushed
 * immediately. The process is single threaded and fully blocking.
 */

#include <errno.h>
#include <signal.h>
#include <stdint.h>
#include <string.h>
#include <sys/mman.h>
#include <unistd.h>

#include "md380_vocoder.h"

/* Load address and size of md380fw.img (see Makefile). */
#define FW_BASE 0x0800C000UL
#define FW_SIZE 0x000F2C00UL

#define AMBE_BYTES 9
#define PCM_SAMPLES 160
#define PCM_BYTES (PCM_SAMPLES * 2)

/* Read exactly n bytes. Returns 1 on success, 0 on clean EOF before the
 * first byte, -1 on error or EOF in the middle of a record. */
static int read_full(int fd, void *buf, size_t n)
{
	uint8_t *p = buf;
	size_t got = 0;

	while (got < n) {
		ssize_t r = read(fd, p + got, n - got);
		if (r == 0)
			return got == 0 ? 0 : -1;
		if (r < 0) {
			if (errno == EINTR)
				continue;
			return -1;
		}
		got += (size_t)r;
	}
	return 1;
}

static int write_full(int fd, const void *buf, size_t n)
{
	const uint8_t *p = buf;

	while (n > 0) {
		ssize_t w = write(fd, p, n);
		if (w < 0) {
			if (errno == EINTR)
				continue;
			return -1;
		}
		p += w;
		n -= (size_t)w;
	}
	return 0;
}

static void pcm_from_le(int16_t *dst, const uint8_t *src)
{
	for (int i = 0; i < PCM_SAMPLES; i++)
		dst[i] = (int16_t)((uint16_t)src[2 * i] | ((uint16_t)src[2 * i + 1] << 8));
}

static void pcm_to_le(uint8_t *dst, const int16_t *src)
{
	for (int i = 0; i < PCM_SAMPLES; i++) {
		uint16_t v = (uint16_t)src[i];
		dst[2 * i] = (uint8_t)(v & 0xff);
		dst[2 * i + 1] = (uint8_t)(v >> 8);
	}
}

int main(void)
{
	uint8_t op;
	uint8_t ambe[AMBE_BYTES];
	uint8_t raw[PCM_BYTES];
	int16_t pcm[PCM_SAMPLES];

	/* The parent may go away while we are writing; exit quietly instead
	 * of being killed by SIGPIPE so the exit status stays meaningful. */
	signal(SIGPIPE, SIG_IGN);

	if (md380_init() != 0)
		return 3;
	/* md380_init() maps the firmware PROT_EXEC only. On kernels that
	 * implement execute-only mappings (arm64 kernels running 32-bit
	 * userland, as on a Pi Zero 2 W with the 64-bit kernel) the firmware
	 * could then no longer read its own literal pools and tables. */
	if (mprotect((void *)FW_BASE, FW_SIZE, PROT_READ | PROT_EXEC) != 0)
		return 3;

	if (write_full(STDOUT_FILENO, "VOC1", 4) != 0)
		return 1;

	for (;;) {
		int r = read_full(STDIN_FILENO, &op, 1);
		if (r == 0)
			return 0;
		if (r < 0)
			return 1;

		switch (op) {
		case 'D':
			if (read_full(STDIN_FILENO, ambe, AMBE_BYTES) != 1)
				return 1;
			memset(pcm, 0, sizeof(pcm));
			md380_decode_fec(ambe, pcm);
			pcm_to_le(raw, pcm);
			if (write_full(STDOUT_FILENO, raw, PCM_BYTES) != 0)
				return 1;
			break;

		case 'E':
			if (read_full(STDIN_FILENO, raw, PCM_BYTES) != 1)
				return 1;
			pcm_from_le(pcm, raw);
			memset(ambe, 0, sizeof(ambe));
			md380_encode_fec(ambe, pcm);
			if (write_full(STDOUT_FILENO, ambe, AMBE_BYTES) != 0)
				return 1;
			break;

		case 'P':
			if (write_full(STDOUT_FILENO, "PONG", 4) != 0)
				return 1;
			break;

		default:
			return 2;
		}
	}
}
