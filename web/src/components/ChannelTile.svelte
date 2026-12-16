<script lang="ts">
  import type { Channel } from '../lib/types';
  import { app, radioLabel, subscribers, tgName } from '../lib/state.svelte';
  import { fmtDuration, fmtBer, fmtRssi, berClass, rssiClass } from '../lib/format';

  let { ch }: { ch: Channel } = $props();

  const STATE_LABEL = { idle: 'Idle', rx: 'Receiving', tx: 'Dispatcher talking', hang: 'Hang time' } as const;
  const call = $derived(ch.call);
  const elapsed = $derived(call ? app.now - Date.parse(call.start) : 0);
  const emergency = $derived(!!call?.emergency);
  const sub = $derived(call ? subscribers.get(call.src) : undefined);
</script>

<article
  class="tile s-{ch.state}"
  class:emergency
  class:offline={!ch.online}
  aria-label="{ch.name}: {ch.online ? STATE_LABEL[ch.state] : 'offline'}"
>
  <header>
    <h3>{ch.name}</h3>
    <span class="where">{ch.node} · TS{ch.slot}</span>
  </header>
  <div class="state">
    <span class="lamp" aria-hidden="true"></span>
    {#if !ch.online}Offline{:else if emergency}Emergency call{:else}{STATE_LABEL[ch.state]}{/if}
    {#if (ch.state === 'tx' || ch.state === 'hang') && ch.owner}<span class="owner">{ch.owner}</span>{/if}
  </div>
  {#if call && ch.state !== 'idle'}
    <div class="caller">
      <strong>{radioLabel(call.src, call.srcCallsign)}</strong>
      <span class="num muted">{call.src}</span>
    </div>
    <div class="sub">
      {#if sub?.name}{sub.name}{:else if call.talkerAlias}{call.talkerAlias}{:else}&nbsp;{/if}
    </div>
    <div class="dst">
      <span>{call.type === 'group' ? tgName(call.dst) : `Private to ${radioLabel(call.dst)}`}</span>
      <span class="timer num">{fmtDuration(elapsed)}</span>
    </div>
  {:else}
    <div class="caller quiet">No traffic</div>
    <div class="sub">&nbsp;</div>
    <div class="dst">&nbsp;</div>
  {/if}
  <footer class="num">
    <span>BER <b class="q-{berClass(ch.ber)}">{fmtBer(ch.ber)}</b></span>
    <span>RSSI <b class="q-{rssiClass(ch.rssi)}">{fmtRssi(ch.rssi)}</b></span>
  </footer>
</article>

<style>
  .tile {
    --c: var(--faint);
    background: var(--panel);
    border: 1px solid var(--line-soft);
    border-top: 4px solid var(--c);
    border-radius: var(--r-md);
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 3px;
    min-width: 0;
  }
  .s-rx {
    --c: var(--rx);
    background: linear-gradient(var(--rx-bg), var(--rx-bg)), var(--panel);
  }
  .s-tx {
    --c: var(--tx);
    background: linear-gradient(var(--tx-bg), var(--tx-bg)), var(--panel);
  }
  .s-hang {
    --c: var(--hang);
  }
  .emergency {
    --c: var(--emerg);
    border-color: var(--emerg);
    box-shadow: 0 0 0 2px var(--emerg);
  }
  .offline {
    opacity: 0.55;
  }
  header {
    display: flex;
    align-items: baseline;
    gap: 8px;
  }
  header h3 {
    flex: 1;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .where {
    color: var(--muted);
    font-size: var(--fs-xs);
  }
  .state {
    display: flex;
    align-items: center;
    gap: 7px;
    color: var(--c);
    font-weight: 700;
    font-size: var(--fs-sm);
  }
  .s-idle .state {
    color: var(--muted);
  }
  .lamp {
    width: 10px;
    height: 10px;
    border-radius: 50%;
    background: var(--c);
  }
  .s-rx .lamp,
  .s-tx .lamp {
    box-shadow: 0 0 8px var(--c);
  }
  .owner {
    color: var(--muted);
    font-weight: 500;
  }
  .caller {
    display: flex;
    align-items: baseline;
    gap: 8px;
    margin-top: 4px;
  }
  .caller strong {
    font-family: var(--font-din);
    font-size: var(--fs-xxl);
    line-height: 1;
    letter-spacing: 0.01em;
  }
  .caller.quiet {
    color: var(--faint);
    font-family: var(--font-din);
    font-size: var(--fs-xl);
    line-height: 36px;
  }
  .sub {
    color: var(--muted);
    font-size: var(--fs-sm);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .dst {
    display: flex;
    justify-content: space-between;
    font-size: var(--fs-sm);
    font-weight: 600;
  }
  .timer {
    font-size: var(--fs-lg);
    color: var(--c);
  }
  footer {
    display: flex;
    gap: 14px;
    border-top: 1px solid var(--line-soft);
    padding-top: 6px;
    margin-top: 4px;
    color: var(--muted);
    font-size: var(--fs-xs);
  }
  footer b {
    font-weight: 600;
    color: var(--text);
  }
</style>
