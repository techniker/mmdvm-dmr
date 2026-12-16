<script lang="ts">
  import Icon from './Icon.svelte';
  import type { Channel } from '../lib/types';
  import { app, radioLabel, tgName } from '../lib/state.svelte';
  import { audio, prefsFor, setPrefs, saveTarget } from '../lib/audio/engine.svelte';
  import { fmtDuration, fmtBer, fmtRssi, berClass, rssiClass } from '../lib/format';

  let { ch, selected = false, onselect }: { ch: Channel; selected?: boolean; onselect?: () => void } = $props();

  const p = $derived(prefsFor(ch.id));
  const lvl = $derived(audio.levels[ch.idx]);
  const peak = $derived(p.monitor && !p.mute && lvl ? Math.min(1, lvl.peak * 1.4) : 0);
  const call = $derived(ch.call);
  const isTxTarget = $derived(audio.target.channel === ch.id);
  const STATE = { idle: 'Idle', rx: 'RX', tx: 'TX', hang: 'Hang' } as const;

  function useForTx() {
    audio.target.channel = ch.id;
    saveTarget();
  }
</script>

<div
  class="strip s-{ch.state}"
  class:emergency={call?.emergency && ch.state !== 'idle'}
  class:offline={!ch.online}
  class:selected
  role="group"
  aria-label="Channel {ch.name}"
>
  <button class="head ghost" onclick={onselect} aria-label="Show details for {ch.name}">
    <span class="lamp" aria-hidden="true"></span>
    <span class="name">{ch.name}</span>
    <span class="state">{ch.online ? STATE[ch.state] : 'Offline'}</span>
  </button>

  <div class="body">
    {#if call && ch.state !== 'idle'}
      <div class="who">
        <strong>{radioLabel(call.src, call.srcCallsign)}</strong>
        <span class="num timer">{fmtDuration(app.now - Date.parse(call.start))}</span>
      </div>
      <div class="dst muted">
        {call.type === 'group' ? tgName(call.dst) : `Private ${radioLabel(call.dst)}`}
        {#if ch.owner}· {ch.owner}{/if}
      </div>
    {:else}
      <div class="dst muted">{ch.node} · TS{ch.slot}</div>
    {/if}
    {#if ch.state !== 'idle'}
      <div class="q num">
        <span class="q-{berClass(ch.ber)}">BER {fmtBer(ch.ber)}</span>
        <span class="q-{rssiClass(ch.rssi)}">{fmtRssi(ch.rssi)}</span>
      </div>
    {/if}
  </div>

  <div class="controls">
    <button
      class="small"
      aria-pressed={p.monitor}
      onclick={() => setPrefs(ch.id, { monitor: !p.monitor })}
      title="Stream this channel's audio"
      aria-label="Monitor {ch.name}"
    >
      <Icon name="headphones" size={18} /> Monitor
    </button>
    <button
      class="small"
      class:muted-on={p.mute}
      aria-pressed={p.mute}
      onclick={() => setPrefs(ch.id, { mute: !p.mute })}
      aria-label="Mute {ch.name}"
      title="Mute locally"
    >
      <Icon name={p.mute ? 'mute' : 'speaker'} size={18} />
    </button>
    <input
      type="range"
      min="0"
      max="1.5"
      step="0.05"
      value={p.volume}
      oninput={(e) => setPrefs(ch.id, { volume: +(e.currentTarget as HTMLInputElement).value })}
      aria-label="Volume {ch.name}"
      disabled={!p.monitor}
    />
    <span class="meter" aria-hidden="true"><i style="width:{Math.round(peak * 100)}%"></i></span>
  </div>
  <label class="txsel">
    <input type="radio" name="txch" checked={isTxTarget} onchange={useForTx} disabled={!ch.online} />
    Transmit here
  </label>
</div>

<style>
  .strip {
    --c: var(--faint);
    position: relative;
    background: var(--panel);
    border: 1px solid var(--line-soft);
    border-left: 5px solid var(--c);
    border-radius: var(--r-md);
    padding: 6px 10px 8px 10px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .strip.selected {
    border-color: var(--line);
    border-left-color: var(--c);
    background: var(--raised);
  }
  .s-rx {
    --c: var(--rx);
  }
  .s-tx {
    --c: var(--tx);
  }
  .s-hang {
    --c: var(--hang);
  }
  .emergency {
    --c: var(--emerg);
    box-shadow: 0 0 0 2px var(--emerg);
  }
  .offline {
    opacity: 0.55;
  }
  .head {
    display: flex;
    align-items: center;
    gap: 8px;
    justify-content: flex-start;
    padding: 2px 0;
    min-height: var(--hit);
    width: 100%;
  }
  .head:hover:not(:disabled) {
    background: transparent;
  }
  .lamp {
    width: 12px;
    height: 12px;
    border-radius: 50%;
    background: var(--c);
  }
  .s-rx .lamp,
  .s-tx .lamp {
    box-shadow: 0 0 8px var(--c);
  }
  .name {
    flex: 1;
    text-align: left;
    font-family: var(--font-din);
    font-size: var(--fs-md);
  }
  .state {
    font-family: var(--font-din);
    color: var(--c);
    font-size: var(--fs-md);
  }
  .s-idle .state {
    color: var(--muted);
  }
  .who {
    display: flex;
    justify-content: space-between;
    align-items: baseline;
  }
  .who strong {
    font-family: var(--font-din);
    font-size: var(--fs-xl);
    line-height: 1.1;
  }
  .timer {
    color: var(--c);
    font-size: var(--fs-lg);
  }
  .dst {
    font-size: var(--fs-xs);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .q {
    display: flex;
    gap: 12px;
    font-size: var(--fs-xs);
  }
  .controls {
    display: grid;
    grid-template-columns: auto auto 1fr;
    align-items: center;
    gap: 6px;
    margin-top: 2px;
  }
  .controls input[type='range'] {
    width: 100%;
  }
  .meter {
    grid-column: 1 / -1;
    height: 4px;
    background: var(--bg-deep);
    border-radius: 2px;
    overflow: hidden;
  }
  .meter i {
    display: block;
    height: 100%;
    background: var(--c);
    transition: width 60ms linear;
  }
  .muted-on {
    color: var(--bad) !important;
    border-color: var(--bad) !important;
    background: transparent !important;
  }
  .txsel {
    display: flex;
    align-items: center;
    gap: 6px;
    font-size: var(--fs-xs);
    color: var(--muted);
  }
</style>
