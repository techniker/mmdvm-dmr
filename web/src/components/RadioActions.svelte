<script lang="ts">
  import Icon from './Icon.svelte';
  import type { Command, CommandType } from '../lib/types';
  import { api } from '../lib/api';
  import { app, can, channels, commands, radioLabel, subscribers, toast } from '../lib/state.svelte';
  import { audio, saveTarget } from '../lib/audio/engine.svelte';
  import { ageMs, fmtAge } from '../lib/format';

  let {
    radio,
    compact = false,
    onmessage,
  }: { radio: number; compact?: boolean; onmessage?: (id: number) => void } = $props();

  let busy = $state<CommandType | null>(null);
  let interval = $state(60);

  const mine = $derived([...commands.values()].filter((c) => c.target === radio).sort((a, b) => b.ts.localeCompare(a.ts)));
  // Latest command of the given types for this radio (mine is newest first).
  // Old results say nothing about the radio now.
  function lastOf(types: CommandType[]): Command | undefined {
    const c = mine.find((c) => types.includes(c.type));
    return c && ageMs(c.updated, app.now) < 24 * 3600_000 ? c : undefined;
  }
  const tracking = $derived.by(() => {
    // A start or stop the radio did not confirm changes nothing.
    const c = mine.find((c) => (c.type === 'locate_periodic' || c.type === 'locate_stop') && c.state !== 'failed' && c.state !== 'timeout');
    return c?.type === 'locate_periodic';
  });
  const allowed = $derived(can('dispatcher'));
  const admin = $derived(can('admin'));
  const inhibited = $derived(!!subscribers.get(radio)?.inhibited);

  // Disable or Enable without an answer: the operator must know what that means.
  const unanswered = $derived.by(() => {
    const c = lastOf(['inhibit', 'uninhibit']);
    return c?.state === 'timeout';
  });

  const LABEL: Record<CommandType, string> = {
    radio_check: 'Radio check',
    locate: 'Locate',
    locate_periodic: 'Tracking start',
    locate_stop: 'Tracking stop',
    battery: 'Battery read',
    call_alert: 'Call alert',
    inhibit: 'Disable radio',
    uninhibit: 'Enable radio',
    remote_monitor: 'Remote monitor',
  };
  const STATE_TEXT: Record<Command['state'], string> = {
    pending: 'sending',
    sent: 'sent',
    acked: 'acked',
    failed: 'failed',
    timeout: 'timeout',
  };
  const STATE_CLASS: Record<Command['state'], string> = {
    pending: '',
    sent: 'tx',
    acked: 'ok',
    failed: 'bad',
    timeout: 'warn',
  };

  async function run(type: CommandType) {
    busy = type;
    try {
      const body: Record<string, unknown> = { type, target: radio };
      if (type === 'locate_periodic') body.params = { intervalSec: interval };
      const c = await api.post<Command>('/api/commands', body);
      commands.set(c.id, c);
    } catch (e) {
      toast(`${LABEL[type]} failed: ${(e as Error).message}`, 'error');
    } finally {
      busy = null;
    }
  }

  function control(type: 'inhibit' | 'uninhibit' | 'remote_monitor') {
    const cs = radioLabel(radio);
    const who = cs === String(radio) ? cs : `${cs} (${radio})`;
    const ask = {
      inhibit: `Disable radio ${who} over the air? It can then neither transmit nor receive, not even an emergency call, until it is enabled again from here or with the programming software.`,
      uninhibit: `Enable radio ${who} over the air?`,
      remote_monitor: `Open the microphone of radio ${who}? The radio transmits what is heard around it, without telling its user. Only do this where you are allowed to.`,
    }[type];
    if (confirm(ask)) run(type);
  }

  function callPrivate() {
    if (audio.ptt.state !== 'idle') {
      toast('Finish the current transmission first', 'warn');
      return;
    }
    const last = subscribers.get(radio)?.lastChannel;
    if (last && channels.has(last)) audio.target.channel = last;
    audio.target.group = false;
    audio.target.dst = radio;
    saveTarget();
    toast(`Talk key now calls ${radio} privately`, 'info', 2500);
  }
</script>

{#snippet status(types: CommandType[])}
  {@const c = lastOf(types)}
  {#if c}
    <span class="st {STATE_CLASS[c.state]}" title="{LABEL[c.type]}: {c.state}, {fmtAge(c.updated, app.now)} ago">
      {STATE_TEXT[c.state]}{#if !compact}<span class="age"> · {fmtAge(c.updated, app.now)}</span>{/if}
    </span>
  {:else if !compact}
    <span class="st blank" aria-hidden="true">&nbsp;</span>
  {/if}
{/snippet}

<div class="actions" class:compact role="group" aria-label="Actions for radio {radio}">
  <div class="act">
    <button class="small" disabled={!allowed || busy !== null} onclick={() => run('radio_check')} title="Radio check">
      <Icon name="radio" size={18} />{#if !compact}Check{/if}<span class="sr-only">Radio check</span>
    </button>
    {@render status(['radio_check'])}
  </div>
  <div class="act">
    <button class="small" disabled={!allowed || busy !== null} onclick={() => run('call_alert')} title="Call alert (page the radio)">
      <Icon name="bell" size={18} />{#if !compact}Alert{/if}<span class="sr-only">Call alert</span>
    </button>
    {@render status(['call_alert'])}
  </div>
  <div class="act">
    <button class="small" disabled={!allowed || busy !== null} onclick={() => run('battery')} title="Read battery (IMPRES)">
      <Icon name="battery" size={18} />{#if !compact}Battery{/if}<span class="sr-only">Read battery</span>
    </button>
    {@render status(['battery'])}
  </div>
  <div class="act">
    <button class="small" disabled={!allowed || busy !== null} onclick={() => run('locate')} title="Locate now">
      <Icon name="locate" size={18} />{#if !compact}Locate{/if}<span class="sr-only">Locate now</span>
    </button>
    {@render status(['locate'])}
  </div>
  <div class="act">
    {#if tracking}
      <button class="small" aria-pressed="true" disabled={!allowed || busy !== null} onclick={() => run('locate_stop')} title="Stop periodic location">
        <Icon name="clock" size={18} />{#if !compact}Stop tracking{/if}<span class="sr-only">Stop periodic location</span>
      </button>
    {:else}
      <span class="track">
        <button class="small" disabled={!allowed || busy !== null} onclick={() => run('locate_periodic')} title="Start periodic location">
          <Icon name="clock" size={18} />{#if !compact}Track{/if}<span class="sr-only">Start periodic location</span>
        </button>
        {#if !compact}
          <select bind:value={interval} aria-label="Tracking interval" disabled={!allowed}>
            <option value={30}>30 s</option>
            <option value={60}>1 min</option>
            <option value={300}>5 min</option>
            <option value={900}>15 min</option>
          </select>
        {/if}
      </span>
    {/if}
    {@render status(['locate_periodic', 'locate_stop'])}
  </div>
  {#if onmessage}
    <div class="act">
      <button class="small" disabled={!allowed} onclick={() => onmessage?.(radio)} title="Send text message">
        <Icon name="message" size={18} />{#if !compact}Text{/if}<span class="sr-only">Send text message</span>
      </button>
      {#if !compact}<span class="st blank" aria-hidden="true">&nbsp;</span>{/if}
    </div>
  {/if}
  <div class="act">
    <button class="small" disabled={!allowed} onclick={callPrivate} title="Set talk key to a private call">
      <Icon name="mic" size={18} />{#if !compact}Call{/if}<span class="sr-only">Private call</span>
    </button>
    {#if !compact}<span class="st blank" aria-hidden="true">&nbsp;</span>{/if}
  </div>
  {#if admin && !compact}
    <div class="act">
      <button class="small" disabled={busy !== null} onclick={() => control('remote_monitor')} title="Open the radio's microphone and listen">
        <Icon name="speaker" size={18} />Monitor<span class="sr-only">Remote monitor</span>
      </button>
      {@render status(['remote_monitor'])}
    </div>
    <div class="act">
      <button class="small" class:danger={!inhibited} disabled={busy !== null} onclick={() => control('inhibit')} title="Disable the radio over the air">
        <Icon name="ban" size={18} />Disable<span class="sr-only"> radio</span>
      </button>
      {@render status(['inhibit'])}
    </div>
    <div class="act">
      <button class="small" class:primary={inhibited} disabled={busy !== null} onclick={() => control('uninhibit')} title="Enable the radio over the air">
        <Icon name="power" size={18} />Enable<span class="sr-only"> radio</span>
      </button>
      {@render status(['uninhibit'])}
    </div>
  {/if}
</div>
{#if admin && unanswered && !compact}
  <p class="hint" role="status">No answer to the last Disable or Enable, so its effect is unknown. The radio must allow being disabled in its programming.</p>
{/if}
{#if inhibited && !compact}<p class="off" role="status">This radio is disabled.</p>{/if}

<style>
  .hint {
    margin: 6px 0 0;
    font-size: var(--fs-sm);
    color: var(--warn);
  }
  .off {
    margin: 6px 0 0;
    font-size: var(--fs-sm);
    font-weight: 600;
    color: var(--bad);
  }
  .actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    align-items: flex-start;
  }
  .act {
    position: relative; /* keeps the hidden labels inside */
    display: inline-flex;
    flex-direction: column;
    align-items: center;
    gap: 3px;
    min-width: 0;
  }
  .st {
    font-size: var(--fs-xs);
    font-weight: 600;
    line-height: 1.25;
    color: var(--muted);
    white-space: nowrap;
    max-width: 100%;
  }
  .st.ok {
    color: var(--ok);
  }
  .st.warn {
    color: var(--warn);
  }
  .st.bad {
    color: var(--bad);
  }
  .st.tx {
    color: var(--tx);
  }
  .st .age {
    font-weight: 400;
    color: var(--muted);
  }
  .track {
    display: inline-flex;
    gap: 2px;
  }
  .track select {
    min-height: var(--hit-sm);
    padding: 4px 8px;
    font-size: var(--fs-sm);
  }
  .compact button {
    padding: 6px;
    min-width: var(--hit);
    min-height: var(--hit);
  }
</style>
