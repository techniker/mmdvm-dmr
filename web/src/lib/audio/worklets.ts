// AudioWorklet processors, loaded as inline modules through Blob URLs.

/**
 * RX mixer. Receives 8 kHz Float32 frames per channel index, keeps a jitter
 * buffer per channel, resamples to the context rate with 4-point Hermite
 * interpolation, applies a smoothed per-channel gain and mixes to mono.
 */
export const RX_WORKLET = /* js */ `
const SIZE = 8192, MASK = SIZE - 1;
class DmrRx extends AudioWorkletProcessor {
  constructor(options) {
    super();
    const o = (options && options.processorOptions) || {};
    this.target = Math.round(((o.targetMs || 80) * 8000) / 1000);
    this.maxFill = this.target + 8 * 160;
    this.step = 8000 / sampleRate;
    this.ch = new Map();
    this.tick = 0;
    // Voice leveling: decoded DMR speech sits around -20 dBFS with peaks at
    // full scale. A per-channel AGC lifts speech towards -14 dBFS (at most
    // +12 dB, frozen in pauses so noise is not pumped up) and a look-ahead
    // limiter on the mix keeps the peaks below -1 dBFS.
    const sr = sampleRate, k = (s) => 1 - Math.exp(-1 / (s * sr));
    this.agc = o.agc !== false;
    this.master = 1;
    this.envK = k(0.05); // 50 ms RMS window
    this.agDown = k(0.08); this.agUp = k(1.5);
    this.L = Math.max(1, Math.round(0.003 * sr));
    this.dl = new Float32Array(this.L); this.di = 0;
    this.pk = 0; this.hold = 0; this.lg = 1;
    this.pkRel = Math.exp(-1 / (0.12 * sr));
    this.lgAtt = k(this.L / 5 / sr); this.lgRel = k(0.12);
    this.port.onmessage = (e) => this.onMsg(e.data);
  }
  get(idx) {
    let c = this.ch.get(idx);
    if (!c) {
      c = { buf: new Float32Array(SIZE), r: 1, w: 1, n: 0, frac: 0, playing: false,
            gain: 1, g: 1, peak: 0, under: 0, env: 0, ag: 2 };
      this.ch.set(idx, c);
    }
    return c;
  }
  onMsg(m) {
    if (m.t === 'pcm') {
      const c = this.get(m.idx);
      const pcm = m.pcm;
      for (let i = 0; i < pcm.length; i++) { c.buf[c.w] = pcm[i]; c.w = (c.w + 1) & MASK; }
      c.n += pcm.length;
      if (c.n > this.maxFill) {
        const drop = c.n - this.target;
        c.r = (c.r + drop) & MASK; c.n -= drop;
      }
      if (!c.playing && c.n >= this.target) c.playing = true;
    } else if (m.t === 'gain') {
      this.get(m.idx).gain = m.gain;
    } else if (m.t === 'master') {
      this.master = m.v;
    } else if (m.t === 'agc') {
      this.agc = !!m.on;
    } else if (m.t === 'target') {
      this.target = Math.round((m.ms * 8000) / 1000);
      this.maxFill = this.target + 8 * 160;
    } else if (m.t === 'reset') {
      this.ch.delete(m.idx);
    }
  }
  process(inputs, outputs) {
    const out = outputs[0][0];
    if (!out) return true;
    out.fill(0);
    const len = out.length, step = this.step;
    for (const [, c] of this.ch) {
      if (!c.playing) { c.peak *= 0.9; continue; }
      const b = c.buf;
      let r = c.r, frac = c.frac, n = c.n, g = c.g, peak = 0, env = c.env, ag = c.ag;
      const gt = c.gain, agc = this.agc;
      for (let i = 0; i < len; i++) {
        if (n < 3) { c.playing = false; c.under++; break; }
        const xm1 = b[(r - 1) & MASK], x0 = b[r], x1 = b[(r + 1) & MASK], x2 = b[(r + 2) & MASK];
        const c1 = 0.5 * (x1 - xm1);
        const c2 = xm1 - 2.5 * x0 + 2 * x1 - 0.5 * x2;
        const c3 = 0.5 * (x2 - xm1) + 1.5 * (x0 - x1);
        const y = ((c3 * frac + c2) * frac + c1) * frac + x0;
        g += (gt - g) * 0.002;
        const p2 = y * y;
        env += (p2 - env) * this.envK;
        if (agc && env > 2.5e-4) { // above -36 dBFS: speech, not a pause
          let want = 0.2 / Math.sqrt(env);
          want = want > 4 ? 4 : want < 0.5 ? 0.5 : want;
          ag += (want - ag) * (want < ag ? this.agDown : this.agUp);
        }
        const v = y * g * (agc ? ag : 1);
        out[i] += v;
        const a = v < 0 ? -v : v;
        if (a > peak) peak = a;
        frac += step;
        while (frac >= 1) { frac -= 1; r = (r + 1) & MASK; n--; }
      }
      c.r = r; c.frac = frac; c.n = n; c.g = g; c.env = env; c.ag = ag;
      c.peak = Math.max(peak, c.peak * 0.85);
    }
    const L = this.L, dl = this.dl, m = this.master;
    let di = this.di, pk = this.pk, hold = this.hold, lg = this.lg;
    for (let i = 0; i < len; i++) {
      const xin = out[i] * m;
      const a = xin < 0 ? -xin : xin;
      if (a >= pk) { pk = a; hold = L; } else if (hold > 0) hold--; else pk *= this.pkRel;
      const t = pk > 0.89 ? 0.89 / pk : 1;
      lg += (t - lg) * (t < lg ? this.lgAtt : this.lgRel);
      const x = dl[di] * lg;
      dl[di] = xin; di = di + 1 === L ? 0 : di + 1;
      out[i] = x > 0.95 ? 0.95 + (x - 0.95) / (1 + (x - 0.95) * 20)
             : x < -0.95 ? -0.95 + (x + 0.95) / (1 - (x + 0.95) * 20) : x;
    }
    this.di = di; this.pk = pk; this.hold = hold; this.lg = lg;
    if (++this.tick >= 8) {
      this.tick = 0;
      const lv = {};
      for (const [idx, c] of this.ch) lv[idx] = { peak: c.peak, ms: (c.n / 8), playing: c.playing };
      this.port.postMessage({ t: 'levels', lv });
    }
    return true;
  }
}
registerProcessor('dmr-rx', DmrRx);
`;

/**
 * TX capture. Band-limits the microphone signal (windowed-sinc low-pass at
 * 3.5 kHz, Blackman window) while resampling to 8 kHz at fractional input
 * positions, so any context rate (44.1k, 48k, ...) works. Emits 160-sample
 * int16 frames while active.
 */
export const TX_WORKLET = /* js */ `
const HSIZE = 8192, HMASK = HSIZE - 1, OS = 128;
class DmrTx extends AudioWorkletProcessor {
  constructor() {
    super();
    this.ratio = sampleRate / 8000;
    const fc = 3500 / sampleRate;           // cycles per input sample
    const zeros = 12;
    this.half = Math.ceil(zeros / (2 * fc)); // half kernel length in input samples
    const n = this.half * OS + 2;
    this.kern = new Float32Array(n);
    for (let i = 0; i < n; i++) {
      const u = i / OS;
      const s = u === 0 ? 1 : Math.sin(2 * Math.PI * fc * u) / (2 * Math.PI * fc * u);
      const w = u >= this.half ? 0 : 0.42 + 0.5 * Math.cos(Math.PI * u / this.half) + 0.08 * Math.cos(2 * Math.PI * u / this.half);
      this.kern[i] = 2 * fc * s * w;
    }
    this.hist = new Float32Array(HSIZE);
    this.n = 0;              // absolute count of input samples written
    this.t = 0;              // absolute input position of next output sample
    this.frame = new Int16Array(160);
    this.fi = 0;
    this.active = false;
    this.gain = 1;
    this.x1 = 0; this.y1 = 0; // DC blocker state
    this.peak = 0; this.tick = 0;
    this.port.onmessage = (e) => {
      const m = e.data;
      if (m.t === 'active') { this.active = !!m.on; this.fi = 0; }
      else if (m.t === 'gain') this.gain = m.gain;
    };
  }
  k(u) {
    if (u < 0) u = -u;
    const p = u * OS, i = p | 0;
    if (i >= this.kern.length - 1) return 0;
    const f = p - i;
    return this.kern[i] + (this.kern[i + 1] - this.kern[i]) * f;
  }
  process(inputs) {
    const inp = inputs[0] && inputs[0][0];
    if (!inp) return true;
    const h = this.hist;
    let peak = 0;
    for (let i = 0; i < inp.length; i++) {
      const x = inp[i] * this.gain;
      const y = x - this.x1 + 0.995 * this.y1;
      this.x1 = x; this.y1 = y;
      h[this.n & HMASK] = y;
      this.n++;
      const a = y < 0 ? -y : y;
      if (a > peak) peak = a;
    }
    this.peak = Math.max(peak, this.peak * 0.8);
    const half = this.half;
    if (!this.active) {
      this.t = this.n - half - 1;
    } else {
      while (this.t + half < this.n) {
        const c = Math.floor(this.t), frac = this.t - c;
        let acc = 0;
        for (let j = -half + 1; j <= half; j++) acc += h[(c + j) & HMASK] * this.k(j - frac);
        let s = Math.round(acc * 32767);
        if (s > 32767) s = 32767; else if (s < -32768) s = -32768;
        this.frame[this.fi++] = s;
        if (this.fi === 160) {
          const f = this.frame;
          this.port.postMessage({ t: 'frame', pcm: f.buffer }, [f.buffer]);
          this.frame = new Int16Array(160);
          this.fi = 0;
        }
        this.t += this.ratio;
      }
    }
    if (++this.tick >= 6) { this.tick = 0; this.port.postMessage({ t: 'level', peak: this.peak }); }
    return true;
  }
}
registerProcessor('dmr-tx', DmrTx);
`;
