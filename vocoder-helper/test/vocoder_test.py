#!/usr/bin/env python3
"""Protocol and audio round-trip test for dmr-vocoder.

Usage: vocoder_test.py <command...>
  e.g. vocoder_test.py qemu-arm dist/dmr-vocoder-armhf

Checks:
  * "VOC1" banner, 'P' -> "PONG"
  * 'D' on the DMR AMBE+2 silence frame -> near-silent PCM
  * 1 kHz sine and a synthetic speech-like signal survive encode/decode:
    output is non-silent, correlates with the input (best lag search)
    and, for the sine, keeps its energy around 1 kHz
  * unknown opcode -> exit status 2, EOF -> exit status 0
  * throughput (frames/second) for pipelined encode and decode
Only the Python standard library is used.
"""
import math
import random
import struct
import subprocess
import sys
import time

RATE = 8000
N = 160  # samples per 20 ms frame
SILENCE = bytes.fromhex("b9e881526173002a6b")


def read_exact(f, n):
    buf = b""
    while len(buf) < n:
        chunk = f.read(n - len(buf))
        if not chunk:
            raise EOFError("helper closed stdout after %d/%d bytes" % (len(buf), n))
        buf += chunk
    return buf


class Vocoder:
    def __init__(self, cmd):
        self.p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, bufsize=0)
        banner = read_exact(self.p.stdout, 4)
        if banner != b"VOC1":
            raise RuntimeError("bad banner %r" % banner)

    def ping(self):
        self.p.stdin.write(b"P")
        return read_exact(self.p.stdout, 4)

    def encode(self, samples):
        self.p.stdin.write(b"E" + struct.pack("<160h", *samples))
        return read_exact(self.p.stdout, 9)

    def decode(self, ambe):
        self.p.stdin.write(b"D" + ambe)
        return list(struct.unpack("<160h", read_exact(self.p.stdout, 320)))

    def close(self):
        self.p.stdin.close()
        return self.p.wait(timeout=30)


def rms(x):
    return math.sqrt(sum(v * v for v in x) / max(1, len(x)))


def best_correlation(a, b, max_lag):
    """Max normalized cross-correlation of b against a over lags 0..max_lag."""
    best, best_lag = -1.0, 0
    for lag in range(0, max_lag + 1):
        xa = a[: len(a) - lag]
        xb = b[lag: lag + len(xa)]
        n = min(len(xa), len(xb))
        xa, xb = xa[:n], xb[:n]
        ma, mb = sum(xa) / n, sum(xb) / n
        num = sum((p - ma) * (q - mb) for p, q in zip(xa, xb))
        den = math.sqrt(sum((p - ma) ** 2 for p in xa) * sum((q - mb) ** 2 for q in xb))
        c = num / den if den else 0.0
        if c > best:
            best, best_lag = c, lag
    return best, best_lag


def envelope_correlation(a, b, max_lag, win=80):
    """Correlation of short-term energy envelopes (robust for a parametric
    vocoder, which does not preserve waveform phase on voiced speech)."""
    ea = [rms(a[i:i + win]) for i in range(0, len(a) - win, win)]
    eb = [rms(b[i:i + win]) for i in range(0, len(b) - win, win)]
    return best_correlation(ea, eb, max_lag // win)


def goertzel_power(x, freq):
    k = 2 * math.cos(2 * math.pi * freq / RATE)
    s1 = s2 = 0.0
    for v in x:
        s0 = v + k * s1 - s2
        s2, s1 = s1, s0
    return s1 * s1 + s2 * s2 - k * s1 * s2


def sine(freq, seconds, amp=8000):
    return [int(amp * math.sin(2 * math.pi * freq * i / RATE)) for i in range(int(seconds * RATE))]


def speech_like(seconds, seed=1):
    """Glottal-pulse-like harmonic source with a gliding pitch, two moving
    formant resonances and a syllabic amplitude envelope (~4 Hz)."""
    rnd = random.Random(seed)
    out = []
    phase = 0.0
    # two-pole resonators
    y1 = [0.0, 0.0]
    y2 = [0.0, 0.0]
    for i in range(int(seconds * RATE)):
        t = i / RATE
        f0 = 120 + 30 * math.sin(2 * math.pi * 0.7 * t)
        phase += f0 / RATE
        src = 1.0 if phase >= 1.0 else 0.0
        if phase >= 1.0:
            phase -= 1.0
        src += 0.02 * (rnd.random() - 0.5)
        sig = 0.0
        for (y, fc, bw) in ((y1, 500 + 200 * math.sin(2 * math.pi * 1.3 * t), 80),
                            (y2, 1500 + 400 * math.sin(2 * math.pi * 0.9 * t), 120)):
            r = math.exp(-math.pi * bw / RATE)
            a1 = 2 * r * math.cos(2 * math.pi * fc / RATE)
            a2 = -r * r
            v = src + a1 * y[0] + a2 * y[1]
            y[1], y[0] = y[0], v
            sig += v
        env = 0.5 * (1 - math.cos(2 * math.pi * 4 * t)) if (t % 0.5) < 0.25 else 0.15 * (1 - math.cos(2 * math.pi * 4 * t))
        out.append(sig * env)
    peak = max(abs(v) for v in out) or 1.0
    return [int(9000 * v / peak) for v in out]


def roundtrip(voc, signal):
    frames = [signal[i:i + N] for i in range(0, len(signal) - N + 1, N)]
    ambe = [voc.encode(f) for f in frames]
    out = []
    for a in ambe:
        out.extend(voc.decode(a))
    return signal[: len(out)], out, ambe


def throughput(cmd, frames=500):
    """Pipeline `frames` requests in one go and time the replies."""
    results = {}
    pcm = struct.pack("<160h", *sine(1000, N / RATE))
    for name, req, rsp in (("encode", b"E" + pcm, 9), ("decode", b"D" + SILENCE, 320)):
        p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE, bufsize=0)
        read_exact(p.stdout, 4)
        payload = req * frames
        t0 = time.monotonic()
        # write in a thread-free way: interleave chunks to avoid pipe deadlock
        import threading
        w = threading.Thread(target=lambda: (p.stdin.write(payload), p.stdin.close()))
        w.start()
        read_exact(p.stdout, rsp * frames)
        dt = time.monotonic() - t0
        w.join()
        p.wait(timeout=30)
        results[name] = frames / dt
    return results


def main():
    cmd = sys.argv[1:]
    if not cmd:
        print(__doc__)
        return 2
    failures = []

    def check(cond, msg):
        print(("PASS " if cond else "FAIL ") + msg)
        if not cond:
            failures.append(msg)

    voc = Vocoder(cmd)
    check(True, "banner VOC1")
    check(voc.ping() == b"PONG", "ping -> PONG")

    # Silence frame: decode a few times (decoder state settles)
    sil = []
    for _ in range(5):
        sil = voc.decode(SILENCE)
    peak = max(abs(v) for v in sil)
    check(rms(sil) < 100 and peak < 500, "silence frame decodes to near-silence (rms=%.1f peak=%d)" % (rms(sil), peak))

    # 1 kHz sine
    x = sine(1000, 2.0)
    xin, y, ambe = roundtrip(voc, x)
    skip = 10 * N  # let encoder/decoder settle
    xs, ys = xin[skip:], y[skip:]
    c, lag = best_correlation(xs, ys, 400)
    p1k = goertzel_power(ys, 1000)
    p_other = sum(goertzel_power(ys, f) for f in (300, 600, 1600, 2500, 3200)) / 5
    print("     sine: in_rms=%.0f out_rms=%.0f corr=%.3f lag=%d samples, 1kHz/other=%.1f dB, frame0=%s" % (
        rms(xs), rms(ys), c, lag, 10 * math.log10(p1k / max(p_other, 1e-9)), ambe[20].hex()))
    check(rms(ys) > 500, "sine output is non-silent")
    check(c > 0.5, "sine output correlates with input (corr=%.3f)" % c)
    check(p1k > 100 * p_other, "sine output energy concentrated at 1 kHz")

    # speech-like signal
    x = speech_like(3.0)
    xin, y, _ = roundtrip(voc, x)
    xs, ys = xin[skip:], y[skip:]
    c, lag = best_correlation(xs, ys, 400)
    ce, lage = envelope_correlation(xs, ys, 800)
    print("     speech: in_rms=%.0f out_rms=%.0f wave_corr=%.3f lag=%d env_corr=%.3f env_lag=%d frames" % (
        rms(xs), rms(ys), c, lag, ce, lage))
    check(rms(ys) > 300, "speech output is non-silent")
    check(ce > 0.7, "speech output envelope correlates with input (env_corr=%.3f)" % ce)

    rc = voc.close()
    check(rc == 0, "EOF -> exit 0 (got %d)" % rc)

    p = subprocess.Popen(cmd, stdin=subprocess.PIPE, stdout=subprocess.PIPE)
    out, _ = p.communicate(b"X", timeout=30)
    check(p.returncode == 2 and out == b"VOC1", "unknown opcode -> exit 2, no reply (rc=%d, out=%r)" % (p.returncode, out))

    tp = throughput(cmd)
    print("     throughput: encode %.0f frames/s (%.1fx realtime), decode %.0f frames/s (%.1fx realtime)" % (
        tp["encode"], tp["encode"] / 50, tp["decode"], tp["decode"] / 50))

    print("RESULT: %s" % ("OK" if not failures else "%d FAILED" % len(failures)))
    return 0 if not failures else 1


if __name__ == "__main__":
    sys.exit(main())
