<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api';
  import { can, lists, onEvent, sortedChannels, toast, chanName } from '../lib/state.svelte';

  interface Voice { id: string; name: string; engine: string; lang: string }
  interface AFile { id: string; name: string; durationMs: number; created: string }
  interface Periodic { enabled: boolean; intervalMin: number; text: string; dst: number; group: boolean; onlyAfterActivity?: boolean }
  interface Playout {
    id: string; label: string; file?: string; channel: string; dst: number; group: boolean;
    state: 'waiting' | 'onair'; queued: string; started?: string; durationMs: number; user: string;
  }
  interface AnnEvent {
    id: string; name: string; enabled: boolean; text: string; voice?: string; dst: number; group: boolean;
    repeat: 'once' | 'daily' | 'interval'; at?: string; time?: string; days?: number[]; intervalMin?: number;
  }
  interface AnnCfg { voice: string; channel: string; id: Periodic; clock: Periodic; events: AnnEvent[] }

  let voices = $state<Voice[]>([]);
  let files = $state<AFile[]>([]);
  let vocoder = $state(true);
  let loaded = $state(false);
  let active = $state<Playout[]>([]);
  let now = $state(Date.now());

  $effect(() => {
    const off = onEvent((type, data) => {
      if (type === 'announcements') active = (data as Playout[]) ?? [];
    });
    const t = setInterval(() => (now = Date.now()), 500);
    return () => {
      off();
      clearInterval(t);
    };
  });

  const playingFile = $derived(new Map(active.filter((p) => p.file).map((p) => [p.file!, p])));

  function progress(p: Playout) {
    if (p.state !== 'onair' || !p.started) return 'waiting for a free channel';
    const el = Math.min(p.durationMs, now - Date.parse(p.started));
    return `${fmtDur(el)} / ${fmtDur(p.durationMs)}`;
  }

  async function stop(p?: Playout) {
    try {
      await api.post('/api/announce/stop', { id: p?.id ?? '' });
    } catch (e) {
      toast(`Not stopped: ${(e as Error).message}`, 'error');
    }
  }

  // On-air target shared by files and speech.
  let channel = $state('');
  let group = $state(true);
  let dst = $state<number>(0);

  let ttsText = $state('');
  let ttsVoice = $state('');
  let busy = $state('');
  let uploadName = $state('');
  let preview = $state<string | null>(null);

  let cfg = $state<AnnCfg | null>(null);
  let saved = $state(''); // JSON of the schedule as stored on the node
  let fullCfg: Record<string, unknown> | null = null;
  let savingCfg = $state(false);
  const editable = $derived(can('admin'));
  const dirty = $derived(!!cfg && JSON.stringify(cfg) !== saved);

  function normalize(a: Partial<AnnCfg>): AnnCfg {
    return {
      voice: a.voice ?? '',
      channel: a.channel ?? '',
      id: { enabled: false, intervalMin: 15, text: '', dst: 0, group: true, onlyAfterActivity: true, ...(a.id ?? {}) },
      clock: { enabled: false, intervalMin: 60, text: '', dst: 0, group: true, ...(a.clock ?? {}) },
      events: (a.events ?? []).map((e) => ({ ...e, days: e.days ?? [] })),
    };
  }

  async function trigger(what: 'id' | 'clock' | 'event', id = '', label = '') {
    busy = `run:${what}:${id}`;
    try {
      const r = await api.post<Playout>('/api/announce/trigger', { what, id });
      if (!active.some((p) => p.id === r.id)) active = [...active, r];
      toast(`Queued: ${label || r.label} (${fmtDur(r.durationMs)}). Transmits as soon as the channel is free.`, 'ok', 5000);
    } catch (e) {
      toast(`Not transmitted: ${(e as Error).message}`, 'error');
    } finally {
      busy = '';
    }
  }

  const DAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
  const DAY_ORDER = [1, 2, 3, 4, 5, 6, 0];

  function addEvent() {
    if (!cfg) return;
    const t = new Date(Date.now() + 3600_000);
    const pad = (n: number) => String(n).padStart(2, '0');
    cfg.events.push({
      id: Math.random().toString(36).slice(2, 10) + Date.now().toString(36),
      name: '', enabled: true, text: '', voice: '', group: true,
      dst: cfg.id.dst || lists.talkgroups[0]?.id || 0,
      repeat: 'daily', time: `${pad(t.getHours())}:00`, days: [],
      at: `${t.getFullYear()}-${pad(t.getMonth() + 1)}-${pad(t.getDate())}T${pad(t.getHours())}:00`, intervalMin: 60,
    });
  }

  function toggleDay(ev: AnnEvent, d: number) {
    const days = ev.days ?? [];
    ev.days = days.includes(d) ? days.filter((x) => x !== d) : [...days, d].sort();
  }

  /** Next transmission time, computed like the node's scheduler (local time). */
  function nextRun(ev: AnnEvent, nowMs: number): Date | null {
    const now = new Date(nowMs);
    if (ev.repeat === 'once') {
      const t = ev.at ? new Date(ev.at) : null;
      return t && !isNaN(+t) && +t > nowMs ? t : null;
    }
    if (ev.repeat === 'interval') {
      const step = (ev.intervalMin ?? 0) * 60_000;
      if (step <= 0) return null;
      const mid = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
      let t = mid + Math.ceil((nowMs - mid + 1) / step) * step;
      if (t >= mid + 86_400_000) t = mid + 86_400_000;
      return new Date(t);
    }
    const m = /^(\d{1,2}):(\d{2})$/.exec(ev.time ?? '');
    if (!m) return null;
    for (let i = 0; i < 8; i++) {
      const d = new Date(now.getFullYear(), now.getMonth(), now.getDate() + i, +m[1], +m[2]);
      if (+d <= nowMs) continue;
      if ((ev.days ?? []).length && !ev.days!.includes(d.getDay())) continue;
      return d;
    }
    return null;
  }

  function fmtNext(d: Date | null) {
    if (!d) return 'not scheduled';
    const today = new Date(now).toDateString() === d.toDateString();
    const hm = d.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    return today ? `today ${hm}` : `${d.toLocaleDateString([], { weekday: 'short', day: 'numeric', month: 'short' })} ${hm}`;
  }

  const chans = $derived(sortedChannels());

  async function load() {
    try {
      const r = await api.get<{ voices: Voice[]; files: AFile[]; vocoder: boolean; active: Playout[]; schedule?: Partial<AnnCfg> }>('/api/announce');
      voices = r.voices ?? [];
      active = r.active ?? [];
      files = r.files ?? [];
      vocoder = r.vocoder;
      if (!ttsVoice && voices.length) ttsVoice = voices[0].id;
      if (!channel && chans.length) channel = chans[0].id;
      if (!dst && lists.talkgroups.length) dst = lists.talkgroups[0].id;
      if (can('admin')) {
        fullCfg = await api.get<Record<string, unknown>>('/api/config');
        cfg = normalize((fullCfg.announce ?? {}) as Partial<AnnCfg>);
      } else if (r.schedule) {
        cfg = normalize(r.schedule);
      }
      if (cfg) saved = JSON.stringify(cfg);
    } catch (e) {
      toast(`Announcements: ${(e as Error).message}`, 'error');
    } finally {
      loaded = true;
    }
  }
  load();

  function fmtDur(ms: number) {
    const s = Math.round(ms / 1000);
    return `${Math.floor(s / 60)}:${String(s % 60).padStart(2, '0')}`;
  }

  // ---- upload: decode any format in the browser, resample to 8 kHz mono WAV ----

  function toWav(samples: Float32Array, rate: number): ArrayBuffer {
    const buf = new ArrayBuffer(44 + samples.length * 2);
    const v = new DataView(buf);
    const w = (o: number, s: string) => [...s].forEach((c, i) => v.setUint8(o + i, c.charCodeAt(0)));
    w(0, 'RIFF'); v.setUint32(4, 36 + samples.length * 2, true); w(8, 'WAVEfmt ');
    v.setUint32(16, 16, true); v.setUint16(20, 1, true); v.setUint16(22, 1, true);
    v.setUint32(24, rate, true); v.setUint32(28, rate * 2, true); v.setUint16(32, 2, true); v.setUint16(34, 16, true);
    w(36, 'data'); v.setUint32(40, samples.length * 2, true);
    for (let i = 0; i < samples.length; i++) {
      const x = Math.max(-1, Math.min(1, samples[i]));
      v.setInt16(44 + i * 2, x < 0 ? x * 0x8000 : x * 0x7fff, true);
    }
    return buf;
  }

  async function upload(ev: Event) {
    const input = ev.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    if (!file) return;
    busy = 'upload';
    try {
      const raw = await file.arrayBuffer();
      const ctx = new AudioContext();
      const decoded = await ctx.decodeAudioData(raw);
      await ctx.close();
      if (decoded.duration > 600) throw new Error('longer than 10 minutes');
      const off = new OfflineAudioContext(1, Math.ceil(decoded.duration * 8000), 8000);
      const src = off.createBufferSource();
      src.buffer = decoded;
      src.connect(off.destination);
      src.start();
      const rendered = await off.startRendering();
      const wav = toWav(rendered.getChannelData(0), 8000);
      const name = uploadName.trim() || file.name.replace(/\.[^.]+$/, '');
      const res = await fetch(`/api/announce/files?name=${encodeURIComponent(name)}`, {
        method: 'POST', body: wav, credentials: 'same-origin', headers: { 'Content-Type': 'audio/wav' },
      });
      const body = await res.json();
      if (!res.ok) throw new Error(body.error || res.statusText);
      files = [body as AFile, ...files];
      uploadName = '';
      toast(`Uploaded "${name}" (${fmtDur((body as AFile).durationMs)})`, 'ok');
    } catch (e) {
      toast(`Upload failed: ${(e as Error).message}`, 'error');
    } finally {
      busy = '';
      input.value = '';
    }
  }

  async function remove(f: AFile) {
    if (!confirm(`Delete "${f.name}"?`)) return;
    try {
      await api.del(`/api/announce/files/${f.id}`);
      files = files.filter((x) => x.id !== f.id);
    } catch (e) {
      toast(`Not deleted: ${(e as Error).message}`, 'error');
    }
  }

  function target() {
    if (!channel) throw new Error('choose a channel');
    if (!dst) throw new Error('choose a talkgroup or radio');
    return { channel, dst: Number(dst), group };
  }

  async function onAir(what: { file?: string; text?: string; voice?: string }, label: string) {
    busy = label;
    try {
      const r = await api.post<Playout>('/api/announce/play', { ...what, ...target() });
      if (!active.some((p) => p.id === r.id)) active = [...active, r];
      toast(`Queued: ${label} (${fmtDur(r.durationMs)}). Transmits as soon as the channel is free.`, 'ok', 5000);
    } catch (e) {
      toast(`Not transmitted: ${(e as Error).message}`, 'error');
    } finally {
      busy = '';
    }
  }

  async function previewTTS() {
    busy = 'preview';
    try {
      const res = await fetch('/api/announce/preview', {
        method: 'POST', credentials: 'same-origin', headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ text: ttsText, voice: ttsVoice }),
      });
      if (!res.ok) throw new Error((await res.json()).error || res.statusText);
      if (preview) URL.revokeObjectURL(preview);
      preview = URL.createObjectURL(await res.blob());
    } catch (e) {
      toast(`Preview failed: ${(e as Error).message}`, 'error');
    } finally {
      busy = '';
    }
  }

  async function saveCfg() {
    if (!cfg || !fullCfg) return;
    savingCfg = true;
    try {
      const next = { ...fullCfg, announce: cfg };
      await api.put('/api/config', next);
      fullCfg = next;
      saved = JSON.stringify(cfg);
      toast('Announcement schedule saved', 'ok');
    } catch (e) {
      toast(`Not saved: ${(e as Error).message}`, 'error');
    } finally {
      savingCfg = false;
    }
  }
</script>

{#snippet runNow(what: 'id' | 'clock' | 'event', id: string, label: string)}
  {#if can('dispatcher')}
    <button class="small run" disabled={busy !== '' || !vocoder || (dirty && editable)}
      title={dirty && editable ? 'Save the schedule first' : 'Transmit this announcement now'}
      onclick={() => trigger(what, id, label)}>
      <Icon name="send" size={18} /> {busy === `run:${what}:${id}` ? 'Preparing…' : 'Run now'}
    </button>
  {/if}
{/snippet}

<div class="view">
  <div class="view-head">
    <h1>Announcements</h1>
    <span class="muted">Audio files, text to speech, station ID and time announcements</span>
  </div>

  {#if loaded && !vocoder}
    <p class="note bad">This node has no AMBE vocoder, so nothing can be transmitted from here. Use the hub.</p>
  {/if}

  {#if active.length}
    <section class="panel playing" aria-label="Now playing" aria-live="polite">
      <header>
        <Icon name="speaker" size={20} /><strong>Now playing / queued</strong>
        {#if can('dispatcher') && active.length > 1}
          <button class="small danger" onclick={() => stop()}>Stop all</button>
        {/if}
      </header>
      <ul class="files">
        {#each active as p (p.id)}
          <li class:onair={p.state === 'onair'}>
            <div class="fname">
              <span class="chip {p.state === 'onair' ? 'tx' : ''}">{p.state === 'onair' ? 'ON AIR' : 'queued'}</span>
              <strong>{p.label}</strong>
              <span class="muted">→ {chanName(p.channel)} · {p.group ? 'TG' : 'radio'} {p.dst}</span>
            </div>
            <span class="num muted">{progress(p)}</span>
            {#if can('dispatcher')}
              <button class="small danger" onclick={() => stop(p)} aria-label={`Stop ${p.label}`}>
                <Icon name="x" size={18} /> Stop
              </button>
            {/if}
          </li>
        {/each}
      </ul>
    </section>
  {/if}

  <section class="panel target" aria-label="On-air target">
    <header><Icon name="send" size={20} /><strong>Transmit to</strong></header>
    <div class="row">
      <label>Channel
        <select bind:value={channel}>
          {#each chans as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
        </select>
      </label>
      <div class="seg" role="group" aria-label="Call type">
        <button class:on={group} onclick={() => (group = true)}>Talkgroup</button>
        <button class:on={!group} onclick={() => (group = false)}>Private</button>
      </div>
      {#if group && lists.talkgroups.length}
        <label>Talkgroup
          <select bind:value={dst}>
            {#each lists.talkgroups as t (t.id)}<option value={t.id}>{t.name} ({t.id})</option>{/each}
          </select>
        </label>
      {:else}
        <label>{group ? 'Talkgroup ID' : 'Radio ID'}
          <input type="number" min="1" max="16777215" bind:value={dst} class="num" />
        </label>
      {/if}
    </div>
  </section>

  <div class="cols">
    <section class="panel" aria-label="Audio files">
      <header><Icon name="recordings" size={20} /><strong>Audio files</strong></header>
      <div class="body">
        {#if can('dispatcher')}
          <div class="row">
            <input placeholder="Name (optional)" bind:value={uploadName} aria-label="Name for the upload" />
            <label class="button primary" class:disabled={busy !== ''}>
              <Icon name="plus" size={18} /> {busy === 'upload' ? 'Converting…' : 'Upload audio'}
              <input type="file" accept="audio/*,.wav,.mp3,.m4a,.ogg,.opus,.flac" onchange={upload} disabled={busy !== ''} hidden />
            </label>
          </div>
          <p class="muted hint">Any audio format; it is converted to 8 kHz mono in the browser and stored pre-encoded for the air.</p>
        {/if}
        {#if files.length === 0}
          <p class="empty">No audio files yet.</p>
        {:else}
          <ul class="files">
            {#each files as f (f.id)}
              <li>
                <div class="fname"><strong>{f.name}</strong> <span class="muted num">{fmtDur(f.durationMs)}</span></div>
                <audio controls preload="none" src={`/api/announce/files/${f.id}/audio.wav`}></audio>
                {#if can('dispatcher')}
                  <div class="act">
                    {#if playingFile.get(f.id)}
                      <button class="small danger" onclick={() => stop(playingFile.get(f.id))}>
                        <Icon name="x" size={18} /> Stop
                      </button>
                    {:else}
                      <button class="primary small" disabled={busy !== '' || !vocoder} onclick={() => onAir({ file: f.id }, f.name)}>
                        <Icon name="send" size={18} /> On air
                      </button>
                    {/if}
                    <button class="small ghost" onclick={() => remove(f)} aria-label={`Delete ${f.name}`}><Icon name="trash" size={18} /></button>
                  </div>
                {/if}
              </li>
            {/each}
          </ul>
        {/if}
      </div>
    </section>

    <section class="panel" aria-label="Text to speech">
      <header><Icon name="message" size={20} /><strong>Text to speech</strong></header>
      <div class="body">
        {#if voices.length === 0}
          <p class="note warn">No speech engine installed on this node (Piper or eSpeak NG).</p>
        {:else}
          <label>Voice
            <select bind:value={ttsVoice}>
              {#each voices as v (v.id)}<option value={v.id}>{v.name}</option>{/each}
            </select>
          </label>
          <textarea rows="4" bind:value={ttsText} maxlength="2000"
            placeholder="Text to speak. Placeholders: {'{callsign}'} {'{time}'} {'{date}'} {'{weekday}'}"></textarea>
          {#if can('dispatcher')}
            <div class="row">
              <button disabled={busy !== '' || !ttsText.trim()} onclick={previewTTS}>
                <Icon name="play" size={18} /> {busy === 'preview' ? 'Speaking…' : 'Preview'}
              </button>
              <button class="primary" disabled={busy !== '' || !ttsText.trim() || !vocoder}
                onclick={() => onAir({ text: ttsText, voice: ttsVoice }, 'speech')}>
                <Icon name="send" size={18} /> On air
              </button>
            </div>
          {/if}
          {#if preview}<audio controls autoplay src={preview}></audio>{/if}
        {/if}
      </div>
    </section>
  </div>

  {#if cfg}
    <section class="panel" aria-label="Scheduled announcements">
      <header>
        <Icon name="clock" size={20} /><strong>Scheduled announcements</strong>
        {#if dirty && editable}<span class="chip warn">unsaved changes</span>{/if}
      </header>
      {#if !editable}
        <ul class="files summary">
          {#each [{ key: 'id', title: 'Station ID', p: cfg.id }, { key: 'clock', title: 'Time and date', p: cfg.clock }] as blk (blk.key)}
            <li>
              <div class="fname">
                <strong>{blk.title}</strong>
                <span class="muted">{blk.p.enabled ? `every ${blk.p.intervalMin} min` : 'disabled'} · {blk.p.group ? 'TG' : 'radio'} {blk.p.dst || '–'}</span>
              </div>
              {@render runNow(blk.key as 'id' | 'clock', '', blk.title)}
            </li>
          {/each}
          {#each cfg.events as ev (ev.id)}
            <li>
              <div class="fname">
                <strong>{ev.name || 'Event'}</strong>
                <span class="muted">next: {ev.enabled ? fmtNext(nextRun(ev, now)) : 'disabled'} · {ev.group ? 'TG' : 'radio'} {ev.dst || '–'}</span>
                <span class="muted ellip">{ev.text}</span>
              </div>
              {@render runNow('event', ev.id, ev.name || 'event')}
            </li>
          {/each}
        </ul>
        <p class="muted hint pad">Only administrators can change the schedule.</p>
      {:else}
      <div class="body sched">
        <div class="row">
          <label>Voice
            <select bind:value={cfg.voice}>
              <option value="">Default</option>
              {#each voices as v (v.id)}<option value={v.id}>{v.name}</option>{/each}
            </select>
          </label>
          <label>Channel
            <select bind:value={cfg.channel}>
              <option value="">Default</option>
              {#each chans as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
            </select>
          </label>
        </div>

        {#each [{ key: 'id', title: 'Station ID' }, { key: 'clock', title: 'Time and date' }] as blk (blk.key)}
          {@const p = cfg[blk.key as 'id' | 'clock']}
          <fieldset>
            <legend>
              <label class="chk"><input type="checkbox" bind:checked={p.enabled} /> {blk.title}</label>
            </legend>
            <div class="row">
              <label>Every
                <input type="number" min="1" max="1440" bind:value={p.intervalMin} class="num short" /> min
              </label>
              <div class="seg" role="group" aria-label="Call type">
                <button class:on={p.group} onclick={() => (p.group = true)}>Talkgroup</button>
                <button class:on={!p.group} onclick={() => (p.group = false)}>Private</button>
              </div>
              <label>{p.group ? 'Talkgroup' : 'Radio'} ID
                <input type="number" min="1" max="16777215" bind:value={p.dst} class="num" />
              </label>
              {#if blk.key === 'id'}
                <label class="chk"><input type="checkbox" bind:checked={p.onlyAfterActivity} /> Only after traffic</label>
              {/if}
            </div>
            <input class="wide" bind:value={p.text}
              placeholder={blk.key === 'id' ? 'Hier ist {callsign}.' : 'Es ist {time}. Heute ist {weekday}, der {date}.'} />
            <div class="row between">
              <p class="muted hint">
                {blk.key === 'clock' ? 'Aligned to the clock (60 = on the hour). ' : ''}Placeholders:
                {'{callsign}'} {'{time}'} {'{date}'} {'{weekday}'}. Sent only when the channel is free.
              </p>
              {@render runNow(blk.key as 'id' | 'clock', '', blk.title)}
            </div>
          </fieldset>
        {/each}

        <h3 class="evhead">Text-to-speech events</h3>
        {#if cfg.events.length === 0}
          <p class="muted hint">No events yet. Events speak a text at a set time: once, on chosen weekdays, or at a fixed interval.</p>
        {/if}
        {#each cfg.events as ev, i (ev.id)}
          <fieldset class="event" class:off={!ev.enabled}>
            <legend>
              <label class="chk"><input type="checkbox" bind:checked={ev.enabled} /> {ev.name || `Event ${i + 1}`}</label>
            </legend>
            <div class="row">
              <label class="grow">Name
                <input bind:value={ev.name} placeholder="e.g. Shift change" />
              </label>
              <label>Repeat
                <select bind:value={ev.repeat}>
                  <option value="once">Once</option>
                  <option value="daily">Daily / weekdays</option>
                  <option value="interval">Interval</option>
                </select>
              </label>
              {#if ev.repeat === 'once'}
                <label>Date and time <input type="datetime-local" bind:value={ev.at} /></label>
              {:else if ev.repeat === 'daily'}
                <label>Time <input type="time" bind:value={ev.time} /></label>
              {:else}
                <label>Every
                  <input type="number" min="1" max="1440" bind:value={ev.intervalMin} class="num short" /> min
                </label>
              {/if}
            </div>
            {#if ev.repeat === 'daily'}
              <div class="days" role="group" aria-label="Weekdays">
                {#each DAY_ORDER as d (d)}
                  <button class:on={(ev.days ?? []).includes(d)} aria-pressed={(ev.days ?? []).includes(d)} onclick={() => toggleDay(ev, d)}>{DAYS[d]}</button>
                {/each}
                <span class="muted hint">{(ev.days ?? []).length ? '' : 'every day'}</span>
              </div>
            {/if}
            <div class="row">
              <div class="seg" role="group" aria-label="Call type">
                <button class:on={ev.group} onclick={() => (ev.group = true)}>Talkgroup</button>
                <button class:on={!ev.group} onclick={() => (ev.group = false)}>Private</button>
              </div>
              <label>{ev.group ? 'Talkgroup' : 'Radio'} ID
                <input type="number" min="1" max="16777215" bind:value={ev.dst} class="num" />
              </label>
              <label>Voice
                <select bind:value={ev.voice}>
                  <option value="">Schedule default</option>
                  {#each voices as v (v.id)}<option value={v.id}>{v.name}</option>{/each}
                </select>
              </label>
            </div>
            <textarea rows="2" bind:value={ev.text} maxlength="2000"
              placeholder="Text to speak. Placeholders: {'{callsign}'} {'{time}'} {'{date}'} {'{weekday}'}"></textarea>
            <div class="row between">
              <span class="muted hint">Next: <strong class="num">{ev.enabled ? fmtNext(nextRun(ev, now)) : 'disabled'}</strong></span>
              <div class="act">
                {@render runNow('event', ev.id, ev.name || 'event')}
                {#if editable}
                  <button class="small danger" onclick={() => cfg && (cfg.events = cfg.events.filter((x) => x.id !== ev.id))} aria-label="Delete event {ev.name || i + 1}">
                    <Icon name="trash" size={18} /> Delete
                  </button>
                {/if}
              </div>
            </div>
          </fieldset>
        {/each}
        {#if editable}
          <div class="row">
            <button onclick={addEvent}><Icon name="plus" size={18} /> Add event</button>
            <span class="spacer"></span>
            <button class="primary" disabled={savingCfg || !dirty} onclick={saveCfg}>{savingCfg ? 'Saving' : 'Save schedule'}</button>
          </div>
        {/if}
      </div>
      {/if}
    </section>
  {/if}
</div>

<style>
  .view { display: flex; flex-direction: column; gap: 12px; }
  .body { padding: 12px; display: flex; flex-direction: column; gap: 10px; }
  .target .row { padding: 12px; }
  .row { display: flex; flex-wrap: wrap; gap: 10px; align-items: end; }
  label { display: flex; flex-direction: column; gap: 4px; font-size: var(--fs-sm); }
  label.chk { flex-direction: row; align-items: center; gap: 6px; }
  .cols { display: grid; grid-template-columns: 1fr 1fr; gap: 12px; }
  @media (max-width: 900px) { .cols { grid-template-columns: 1fr; } }
  .files { list-style: none; margin: 0; padding: 0; display: flex; flex-direction: column; gap: 8px; }
  .files li { display: grid; grid-template-columns: 1fr auto; gap: 6px 10px; align-items: center;
    padding: 8px; border: 1px solid var(--line-soft); border-radius: var(--r-md); }
  .files audio { grid-column: 1 / -1; width: 100%; height: 32px; }
  .act { display: flex; gap: 6px; }
  textarea, .wide { width: 100%; box-sizing: border-box; }
  .short { width: 5em; }
  .hint { margin: 0; font-size: var(--fs-sm); }
  fieldset { border: 1px solid var(--line-soft); border-radius: var(--r-md); padding: 10px; display: flex; flex-direction: column; gap: 8px; }
  legend { padding: 0 6px; font-weight: 600; }
  .seg { display: flex; }
  .seg button { border-radius: 0; }
  .seg button:first-child { border-radius: var(--r-md) 0 0 var(--r-md); }
  .seg button:last-child { border-radius: 0 var(--r-md) var(--r-md) 0; }
  .seg button.on { background: var(--accent); color: var(--on-accent, #fff); }
  label.button { flex-direction: row; align-items: center; gap: 6px; cursor: pointer; }
  label.disabled { opacity: 0.6; pointer-events: none; }
  .playing .files { padding: 12px; }
  .playing li { grid-template-columns: 1fr auto auto; }
  .playing li.onair { border-color: var(--tx, var(--accent)); }
  .playing header button { margin-left: auto; }
  button.danger { color: var(--bad); border-color: currentColor; }
  .note { margin: 0; padding: 6px 10px; border: 1px solid currentColor; border-radius: var(--r-md); font-size: var(--fs-sm); }
  .note.warn { color: var(--warn); }
  .note.bad { color: var(--bad); }
  .empty { margin: 0; }
  .summary { padding: 12px; }
  .summary .fname { display: flex; flex-direction: column; gap: 2px; min-width: 0; }
  .ellip { white-space: nowrap; overflow: hidden; text-overflow: ellipsis; }
  .pad { padding: 0 12px 12px; }
  .between { justify-content: space-between; align-items: center; }
  .grow { flex: 1; min-width: 180px; }
  .spacer { flex: 1; }
  .evhead { margin: 6px 0 0; font-size: var(--fs-md); }
  .event.off { opacity: 0.7; }
  .days { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
  .days button { min-width: 56px; }
  .days button.on { background: var(--tx-bg); border-color: var(--tx); color: var(--tx); }
</style>
