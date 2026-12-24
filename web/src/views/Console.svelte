<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import ChannelStrip from '../components/ChannelStrip.svelte';
  import PttPanel from '../components/PttPanel.svelte';
  import CallerPanel from '../components/CallerPanel.svelte';
  import Messages from '../components/Messages.svelte';
  import RadioActions from '../components/RadioActions.svelte';
  import { app, can, sortedChannels, subscribers, radioLabel } from '../lib/state.svelte';
  import { audio, startAudio, setMaster, setAgc, setPlay } from '../lib/audio/engine.svelte';
  import { fmtAge } from '../lib/format';

  const chans = $derived(sortedChannels());
  let focusId = $state('');
  let follow = $state(true);
  let picked = $state<number | undefined>(); // radio shown on top instead of the last caller
  let playMenu = $state<HTMLDetailsElement>();

  function closePlayMenu(e: PointerEvent) {
    if (playMenu?.open && !playMenu.contains(e.target as Node)) playMenu.open = false;
  }
  let thread = $state<{ peer: number; group: boolean } | null>(null);
  let filter = $state('');

  // Follow activity: jump the caller panel to whichever channel keys up.
  let prevStates: Record<string, string> = {};
  $effect(() => {
    for (const c of chans) {
      const was = prevStates[c.id];
      if (follow && c.state === 'rx' && was !== 'rx') focusId = c.id;
      prevStates[c.id] = c.state;
    }
    if (!focusId && chans.length) focusId = chans[0].id;
  });

  const roster = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    return [...subscribers.values()]
      .filter((s) => !q || `${s.id} ${s.callsign ?? ''} ${s.name ?? ''} ${s.unit ?? ''}`.toLowerCase().includes(q))
      .sort((a, b) => Number(b.online) - Number(a.online) || (b.lastSeen ?? '').localeCompare(a.lastSeen ?? ''));
  });

  // The picked radio was removed from the directory.
  $effect(() => {
    if (picked !== undefined && !subscribers.has(picked)) picked = undefined;
  });

  function openMessage(id: number) {
    thread = { peer: id, group: false };
  }
</script>

<svelte:window onpointerdown={closePlayMenu} />

<div class="console">
  <div class="audiobar" class:off={!audio.running}>
    {#if !audio.supported}
      <span class="warnline"><Icon name="alert" size={20} /> This browser cannot play live audio (no AudioWorklet). Use a current Chrome, Edge, Firefox or Safari.</span>
    {:else if !audio.running && (audio.stopped || app.now - audio.missedAt < 15000)}
      <button class="primary" onclick={startAudio} disabled={audio.starting}>
        <Icon name="speaker" size={20} /> {audio.starting ? 'Starting audio' : 'Resume audio'}
      </button>
      <span class="lost" role="alert">
        <Icon name="alert" size={20} />
        {app.now - audio.missedAt < 15000 ? 'Calls are coming in but nothing is played.' : 'The browser stopped audio output. Nothing is played.'}
        Click anywhere or press Resume audio.
      </span>
    {:else if !audio.running}
      <button class="primary" onclick={startAudio} disabled={audio.starting}>
        <Icon name="speaker" size={20} /> {audio.starting ? 'Starting audio' : 'Start audio'}
      </button>
      <span class="muted">Browsers only play sound after a click. Audio starts with your first click or tap on the page.</span>
    {:else}
      <span class="on"><Icon name="speaker" size={20} /> Audio on</span>
      <label class="master">
        <span class="muted">Master</span>
        <input type="range" min="0" max="2.5" step="0.05" value={audio.master} oninput={(e) => setMaster(+(e.currentTarget as HTMLInputElement).value)} aria-label="Master volume" />
        <span class="muted pct">{Math.round(audio.master * 100)} %</span>
      </label>
      <label class="boost" title="Levels radio speech to a steady loudness and limits peaks">
        <input type="checkbox" checked={audio.agc} onchange={(e) => setAgc((e.currentTarget as HTMLInputElement).checked)} />
        <span>Voice boost</span>
      </label>
    {/if}
    {#if audio.supported}
      <details class="playopts" bind:this={playMenu}>
        <summary class="button"><Icon name="headphones" size={20} /> Playback</summary>
        <div class="menu panel" role="group" aria-label="What this browser plays">
          <p class="muted">Play in this browser:</p>
          <label>
            <input type="checkbox" checked={audio.play.own} onchange={(e) => setPlay({ own: (e.currentTarget as HTMLInputElement).checked })} />
            <span>My own transmissions<small class="muted">Your voice after it went out on air</small></span>
          </label>
          <label>
            <input type="checkbox" checked={audio.play.dispatchers} onchange={(e) => setPlay({ dispatchers: (e.currentTarget as HTMLInputElement).checked })} />
            <span>Other dispatchers<small class="muted">Transmissions from other consoles</small></span>
          </label>
          <label>
            <input type="checkbox" checked={audio.play.announcements} onchange={(e) => setPlay({ announcements: (e.currentTarget as HTMLInputElement).checked })} />
            <span>Announcements<small class="muted">Station ID, time and scheduled messages</small></span>
          </label>
          <p class="muted note">Radio calls and emergencies always play. Saved in this browser.</p>
        </div>
      </details>
    {/if}
    <span class="spacer"></span>
    {#if !audio.secure}
      <span class="chip warn" title="Microphone needs HTTPS">Mic unavailable: not a secure connection</span>
    {/if}
    {#if can('dispatcher')}
      <span class="muted hint">Hold <kbd>Space</kbd> to talk</span>
    {/if}
  </div>

  <div class="cols">
    <section class="strips" aria-label="Channels">
      <div class="colhead">
        <h2>Channels</h2>
        <label class="follow"><input type="checkbox" bind:checked={follow} /> Follow activity</label>
      </div>
      {#each chans as ch (ch.id)}
        <ChannelStrip {ch} selected={focusId === ch.id} onselect={() => { focusId = ch.id; follow = false; picked = undefined; }} />
      {:else}
        <div class="empty panel">No channels configured.</div>
      {/each}
    </section>

    <div class="center">
      {#if focusId}<CallerPanel channelId={focusId} selected={picked} onmessage={openMessage} onclose={() => (picked = undefined)} />{/if}
      <section class="panel roster" aria-label="Radios">
        <header>
          <h2>Radios</h2>
          <input type="search" placeholder="Filter by ID, callsign, name, unit" bind:value={filter} aria-label="Filter radios" />
        </header>
        <div class="scroll">
          <ul class="rlist">
            {#each roster as s (s.id)}
              <li class:picked={picked === s.id}>
                <i class="dot" class:on={s.online} title={s.online ? 'Registered' : 'Not registered'}></i>
                <button class="who" aria-pressed={picked === s.id} title="Show this radio on top, with all actions"
                  onclick={() => (picked = picked === s.id ? undefined : s.id)}>
                  <span><strong>{radioLabel(s.id)}</strong> {#if radioLabel(s.id) !== String(s.id)}<span class="num muted">{s.id}</span>{/if}{#if s.inhibited} <span class="inh">disabled</span>{/if}</span>
                  <span class="muted sub">
                    {#if s.name || s.unit}<span>{s.name ?? ''}{s.unit ? `${s.name ? ', ' : ''}${s.unit}` : ''}</span>{/if}
                    <span class="num">{s.lastSeen ? fmtAge(s.lastSeen, app.now) : '–'}</span>
                  </span>
                </button>
                <div class="acts"><RadioActions radio={s.id} compact onmessage={openMessage} /></div>
              </li>
            {:else}
              <li class="empty">No radios match.</li>
            {/each}
          </ul>
        </div>
      </section>
      <div class="pttdock"><PttPanel /></div>
    </div>

    <Messages bind:thread />
  </div>
</div>

<style>
  .console {
    display: flex;
    flex-direction: column;
    height: 100%;
    min-height: 0;
  }
  .audiobar {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 8px var(--gap);
    border-bottom: 1px solid var(--line-soft);
    font-size: var(--fs-sm);
    flex-wrap: wrap;
  }
  .audiobar.off {
    background: var(--rx-bg);
  }
  .audiobar .lost {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    color: var(--bad);
    font-weight: 700;
  }
  .audiobar:has(.lost) {
    background: color-mix(in srgb, var(--bad) 14%, transparent);
  }
  .audiobar .on {
    display: inline-flex;
    gap: 6px;
    align-items: center;
    color: var(--ok);
    font-weight: 600;
  }
  .master,
  .playopts {
    position: relative;
  }
  .playopts summary {
    list-style: none;
    display: inline-flex;
    gap: 8px;
    align-items: center;
    min-height: var(--hit);
    padding: 8px 16px;
    border: 1px solid var(--line);
    border-radius: var(--r-md);
    cursor: pointer;
    user-select: none;
    touch-action: manipulation;
  }
  .playopts summary::-webkit-details-marker {
    display: none;
  }
  .playopts[open] summary {
    border-color: var(--tx);
  }
  .playopts .menu {
    position: absolute;
    z-index: 20;
    top: calc(100% + 6px);
    left: 0;
    width: min(340px, calc(100vw - var(--rail) - 2 * var(--gap) - 16px));
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    box-shadow: var(--shadow);
  }
  .playopts .menu p {
    margin: 0 0 4px;
    font-size: var(--fs-sm);
  }
  .playopts .menu p.note {
    margin: 6px 0 0;
    font-size: var(--fs-xs);
  }
  .playopts label {
    display: flex;
    gap: 12px;
    align-items: center;
    min-height: var(--hit);
  }
  .playopts label span {
    display: flex;
    flex-direction: column;
  }
  .playopts small {
    font-size: var(--fs-xs);
  }
  .boost {
    display: flex;
    gap: 8px;
    align-items: center;
  }
  .pct {
    min-width: 4ch;
    text-align: right;
    font-variant-numeric: tabular-nums;
  }
  .spacer {
    flex: 1;
  }
  .warnline {
    color: var(--bad);
    display: inline-flex;
    gap: 6px;
    align-items: center;
  }
  kbd {
    font-family: inherit;
    font-size: var(--fs-xs);
    border: 1px solid var(--line);
    border-bottom-width: 2px;
    border-radius: 4px;
    padding: 0 5px;
    color: var(--text);
  }
  .cols {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: 280px minmax(0, 1fr) 320px;
    gap: var(--gap);
    padding: var(--gap);
  }
  .strips {
    display: flex;
    flex-direction: column;
    gap: 8px;
    overflow-y: auto;
    min-height: 0;
    padding-right: 2px;
  }
  .colhead {
    display: flex;
    align-items: center;
    justify-content: space-between;
    min-height: var(--hit);
  }
  .colhead h2 {
    font-size: var(--fs-md);
  }
  .follow {
    display: flex;
    gap: 8px;
    align-items: center;
    font-size: var(--fs-sm);
    color: var(--muted);
  }
  /* Caller on top, the radio list takes the remaining height, the talk key
     sits at the bottom where a thumb reaches it. */
  .center {
    position: relative;
    display: flex;
    flex-direction: column;
    gap: var(--gap);
    min-height: 0;
    overflow-y: auto;
  }
  .center > :global(*) {
    flex: none;
  }
  .center > .roster {
    flex: 1 1 auto;
    display: flex;
    flex-direction: column;
    min-height: 260px;
  }
  /* The talk key stays at the bottom edge even when the column scrolls. */
  .pttdock {
    position: sticky;
    bottom: 0;
    z-index: 2;
    margin-top: auto;
    background: var(--bg);
    padding-top: 2px;
    box-shadow: 0 -10px 14px -8px rgba(0, 0, 0, 0.45);
  }
  .roster header input {
    width: min(240px, 50%);
  }
  .roster .scroll {
    position: relative;
    flex: 1;
    min-height: 0;
    overflow: auto;
  }
  .rlist {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .rlist li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    padding: 10px 14px;
    border-bottom: 1px solid var(--line-soft);
  }
  .rlist li.empty {
    display: block;
  }
  .who {
    flex: 1 1 180px;
    min-width: 0;
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 0;
    padding: 4px 6px;
    text-align: left;
    font-weight: 400;
    background: none;
    border-color: transparent;
  }
  .who:hover {
    border-color: var(--line);
  }
  .rlist li.picked {
    background: var(--raised);
    box-shadow: inset 3px 0 0 var(--tx);
  }
  .inh {
    margin-left: 8px;
    color: var(--bad);
    font-size: var(--fs-sm);
    font-weight: 600;
  }
  .who strong {
    font-size: var(--fs-md);
  }
  .who .sub {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    font-size: var(--fs-sm);
  }
  .acts {
    margin-left: auto;
  }
  .cols > :global(.msgs) {
    min-height: 0;
  }
  @media (max-width: 1180px) {
    .console {
      height: auto;
    }
    .cols {
      flex: none;
      grid-template-columns: 260px minmax(0, 1fr);
      grid-template-rows: auto auto;
    }
    .strips,
    .center {
      overflow: visible;
    }
    .center > .roster {
      min-height: 0;
    }
    .roster .scroll {
      max-height: 480px;
    }
    .cols > :global(.msgs) {
      grid-column: 1 / -1;
      height: 420px;
    }
  }
  @media (max-width: 860px) {
    .cols {
      grid-template-columns: minmax(0, 1fr);
    }
    .strips {
      max-height: none;
    }
    .roster header input {
      width: 140px;
    }
  }
</style>
