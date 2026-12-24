<script lang="ts">
  import { untrack } from 'svelte';
  import Icon from './Icon.svelte';
  import { app, can, channels, lists, subscribers, sortedChannels, radioLabel, tgName } from '../lib/state.svelte';
  import { audio, pttDown, pttUp, saveTarget } from '../lib/audio/engine.svelte';
  import { fmtDuration } from '../lib/format';

  const chans = $derived(sortedChannels().filter((c) => c.online));
  const st = $derived(audio.ptt.state);
  const allowed = $derived(can('dispatcher'));
  const txChannel = $derived(channels.get(audio.target.channel));
  const me = $derived(app.info?.user?.username);
  const busyNow = $derived(
    !!txChannel &&
      (txChannel.state === 'rx' ||
        ((txChannel.state === 'tx' || txChannel.state === 'hang') && !!txChannel.owner && txChannel.owner !== me)),
  );
  // Short data bursts (registrations, positions) flip the channel to "rx" for
  // a moment; only warn once it has been busy for a while.
  let busyByOther = $state(false);
  $effect(() => {
    if (!busyNow) {
      busyByOther = false;
      return;
    }
    const t = setTimeout(() => (busyByOther = true), 600);
    return () => clearTimeout(t);
  });
  // Target controls fold into one summary line; open when nothing valid is set.
  let editTarget = $state(false);
  const targetOk = $derived(!!audio.target.channel && !!audio.target.dst && chans.some((c) => c.id === audio.target.channel));
  const showTarget = $derived(editTarget || !targetOk);
  const subs = $derived([...subscribers.values()].sort((a, b) => (a.callsign ?? '').localeCompare(b.callsign ?? '')));

  $effect(() => {
    // Default to the first online channel / first talkgroup.
    if (!audio.target.channel && chans.length) audio.target.channel = chans[0].id;
    if (!audio.target.dst && lists.talkgroups.length) audio.target.dst = lists.talkgroups[0].id;
  });

  // After a call the target goes back to the home talkgroup, once the channel
  // has been quiet for the configured time. Answers start the time again.
  const home = $derived(app.info?.home);
  const isHome = $derived(audio.target.group && audio.target.dst === home?.talkgroup);
  const returning = $derived(!!home?.talkgroup && !isHome && audio.returnFrom > 0 && !editTarget);
  const returnIn = $derived(returning ? Math.max(0, Math.ceil(home!.afterSec - (app.now - audio.returnFrom) / 1000)) : 0);
  $effect(() => {
    const now = app.now;
    const active = st !== 'idle' || (!!txChannel && txChannel.state !== 'idle');
    untrack(() => {
      if (!returning) return;
      if (active) audio.returnFrom = now;
      else if (now - audio.returnFrom >= home!.afterSec * 1000) goHome();
    });
  });
  function goHome() {
    const slot = lists.talkgroups.find((t) => t.id === home!.talkgroup)?.slot;
    const ch = slot ? chans.find((c) => c.slot === slot) : undefined;
    if (ch) audio.target.channel = ch.id;
    audio.target.group = true;
    audio.target.dst = home!.talkgroup;
    saveTarget();
  }

  const label = $derived(
    st === 'requesting' ? 'Requesting channel' : st === 'tx' ? 'On air' : st === 'hang' ? 'Channel held' : allowed ? 'Hold to talk' : 'Listen only',
  );
  const sub = $derived(
    st === 'tx'
      ? fmtDuration(app.now - audio.ptt.since)
      : st === 'hang'
        ? `press again within ${Math.max(0, Math.ceil((audio.hangMs - (app.now - audio.ptt.since)) / 1000))} s to keep the channel`
        : st === 'requesting'
          ? 'waiting for grant'
          : 'Space or press and hold',
  );

  function setType(group: boolean) {
    audio.target.group = group;
    audio.target.dst = group ? (lists.talkgroups[0]?.id ?? 0) : (subs[0]?.id ?? 0);
    saveTarget();
  }

  function isTextEntry(el: EventTarget | null): boolean {
    if (!(el instanceof HTMLElement)) return false;
    if (el.isContentEditable) return true;
    if (el instanceof HTMLTextAreaElement || el instanceof HTMLSelectElement) return true;
    if (el instanceof HTMLInputElement) return !['checkbox', 'radio', 'range', 'button'].includes(el.type);
    return false;
  }

  function keydown(e: KeyboardEvent) {
    if (e.code !== 'Space' || isTextEntry(e.target) || !allowed) return;
    e.preventDefault();
    if (!e.repeat) void pttDown();
  }
  function keyup(e: KeyboardEvent) {
    if (e.code !== 'Space') return;
    if (!isTextEntry(e.target)) e.preventDefault();
    pttUp();
  }

  function down(e: PointerEvent) {
    if (e.button !== 0) return;
    (e.currentTarget as HTMLElement).setPointerCapture(e.pointerId);
    void pttDown();
  }
</script>

<svelte:window onkeydown={keydown} onkeyup={keyup} />

<section class="ptt panel" aria-label="Transmit">
  {#if !showTarget}
    <div class="summary">
      <span class="muted">To</span>
      <strong>{audio.target.group ? tgName(audio.target.dst) : radioLabel(audio.target.dst)}</strong>
      <span class="muted">{audio.target.group ? 'talkgroup' : 'private'} · {txChannel?.name ?? '–'}</span>
      {#if returning}
        <button class="small ghost" onclick={goHome} disabled={st !== 'idle'} title="Return now">Back to {tgName(home!.talkgroup)}{st === 'idle' && txChannel?.state === 'idle' ? ` in ${returnIn} s` : ''}</button>
      {/if}
      <button class="small ghost change" onclick={() => (editTarget = true)} disabled={st !== 'idle' || !allowed}>Change</button>
    </div>
  {:else}
  <div class="target">
    <label class="field ch">
      <span>Channel</span>
      <select bind:value={audio.target.channel} onchange={saveTarget} disabled={st !== 'idle' || !allowed}>
        {#each chans as c (c.id)}
          <option value={c.id}>{c.name}</option>
        {/each}
      </select>
    </label>
    <div class="field">
      <span id="calltype">Call type</span>
      <div class="seg" role="radiogroup" aria-labelledby="calltype">
        <button role="radio" aria-checked={audio.target.group} class:on={audio.target.group} onclick={() => setType(true)} disabled={st !== 'idle' || !allowed}>Talkgroup</button>
        <button role="radio" aria-checked={!audio.target.group} class:on={!audio.target.group} onclick={() => setType(false)} disabled={st !== 'idle' || !allowed}>Private</button>
      </div>
    </div>
    <label class="field dst">
      <span>{audio.target.group ? 'Talkgroup' : 'Radio ID'}</span>
      {#if audio.target.group}
        <select bind:value={audio.target.dst} onchange={saveTarget} disabled={st !== 'idle' || !allowed}>
          {#each lists.talkgroups as tg (tg.id)}
            <option value={tg.id}>{tg.name} ({tg.id})</option>
          {/each}
        </select>
      {:else}
        <input
          type="number"
          inputmode="numeric"
          min="1"
          max="16777215"
          list="radio-ids"
          bind:value={audio.target.dst}
          onchange={saveTarget}
          disabled={st !== 'idle' || !allowed}
        />
        <datalist id="radio-ids">
          {#each subs as s (s.id)}<option value={s.id}>{s.callsign ?? ''} {s.name ?? ''}</option>{/each}
        </datalist>
      {/if}
    </label>
    {#if targetOk}
      <button class="small primary done" onclick={() => (editTarget = false)}>Done</button>
    {/if}
  </div>
  {/if}

  <button
    class="talk s-{st}"
    class:busy={busyByOther && st === 'idle'}
    disabled={!allowed || audio.link !== 'online' || !audio.target.channel}
    onpointerdown={down}
    onpointerup={pttUp}
    onpointercancel={pttUp}
    onlostpointercapture={pttUp}
    oncontextmenu={(e) => e.preventDefault()}
    aria-label="Push to talk on {txChannel?.name ?? 'channel'} to {audio.target.group ? tgName(audio.target.dst) : radioLabel(audio.target.dst)}. Hold Space or press and hold."
    aria-live="polite"
  >
    <span class="ring" aria-hidden="true"></span>
    <Icon name="mic" size={34} />
    <span class="big">{label}</span>
    <span class="small num">{sub}</span>
    <span class="to">
      {txChannel?.name ?? '–'} → {audio.target.group ? tgName(audio.target.dst) : radioLabel(audio.target.dst)}
    </span>
    {#if st === 'tx'}
      <span class="meter" aria-hidden="true"><i style="--lvl:{Math.min(100, audio.micLevel * 140)}%"></i></span>
    {/if}
  </button>

  <!-- Always rendered so the layout does not jump when the channel becomes busy. -->
  <p class="note warn busynote" class:hidden={!(busyByOther && st === 'idle')} aria-hidden={!(busyByOther && st === 'idle')}>
    Channel is busy. Your request may be denied.
  </p>
  {#if !audio.secure}
    <p class="note bad" role="alert">
      Microphone unavailable: this page is not loaded over HTTPS. Open the node with https:// to transmit. Listening still
      works.
    </p>
  {:else if audio.mic === 'denied'}
    <p class="note bad" role="alert">Microphone access was refused. Allow it in the browser's site settings.</p>
  {/if}
  {#if audio.link !== 'online'}
    <p class="note bad">Audio link is down. Reconnecting.</p>
  {/if}
</section>

<style>
  .ptt {
    position: relative;
    container: ptt / inline-size;
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .summary {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 10px;
    min-height: var(--hit);
  }
  .summary strong {
    font-size: var(--fs-lg);
  }
  .change {
    margin-left: auto;
  }
  .done {
    grid-column: 1 / -1;
    justify-self: end;
  }
  .target {
    display: grid;
    grid-template-columns: 1fr auto 1fr;
    gap: 10px;
    align-items: end;
  }
  .seg {
    display: flex;
  }
  .seg button {
    border-radius: 0;
    min-height: var(--hit);
  }
  .seg button:first-child {
    border-radius: var(--r-md) 0 0 var(--r-md);
  }
  .seg button:last-child {
    border-radius: 0 var(--r-md) var(--r-md) 0;
    border-left: none;
  }
  .seg button.on {
    background: var(--tx-bg);
    color: var(--tx);
    border-color: var(--tx);
  }

  /* The talk key: the one loud object on the console. */
  .talk {
    --c: var(--line);
    --fg: var(--text);
    position: relative;
    display: flex;
    flex-direction: column;
    gap: 4px;
    width: 100%;
    min-height: 124px;
    padding-bottom: 30px;
    border-radius: var(--r-lg);
    border: 2px solid var(--c);
    background:
      radial-gradient(120% 90% at 50% 0%, color-mix(in srgb, var(--c) 18%, transparent), transparent 70%),
      var(--raised);
    color: var(--fg);
    user-select: none;
    -webkit-user-select: none;
    touch-action: none;
    overflow: hidden;
    transition:
      background-color 80ms,
      transform 60ms;
  }
  .talk:hover:not(:disabled) {
    background:
      radial-gradient(120% 90% at 50% 0%, color-mix(in srgb, var(--c) 26%, transparent), transparent 70%),
      var(--hover);
  }
  .talk.s-idle {
    --c: color-mix(in srgb, var(--tx) 55%, var(--line));
  }
  .talk.busy {
    --c: var(--rx);
  }
  .talk.s-requesting {
    --c: var(--rx);
    --fg: var(--rx);
  }
  .talk.s-tx {
    --c: var(--tx);
    --fg: #fff;
    background: var(--tx);
    transform: scale(0.995);
  }
  .talk.s-tx:hover:not(:disabled) {
    background: var(--tx);
  }
  .talk.s-hang {
    --c: var(--hang);
    --fg: var(--hang);
  }
  .ring {
    position: absolute;
    inset: 6px;
    border-radius: calc(var(--r-lg) - 4px);
    border: 1px dashed color-mix(in srgb, var(--c) 60%, transparent);
    pointer-events: none;
  }
  .s-requesting .ring {
    animation: req 0.6s linear infinite;
  }
  @keyframes req {
    50% {
      opacity: 0.2;
    }
  }
  .big {
    font-family: var(--font-din);
    font-size: 2rem;
    line-height: 1;
    font-weight: 700;
  }
  .small {
    font-size: var(--fs-sm);
    font-weight: 500;
    opacity: 0.85;
  }
  .to {
    font-size: var(--fs-sm);
    font-weight: 600;
    opacity: 0.8;
  }
  /* Microphone level: an LED strip along the bottom edge of the key. The
     bottom padding of .talk keeps this strip clear of the labels. */
  .meter {
    position: absolute;
    left: 16px;
    right: 16px;
    bottom: 11px;
    height: 9px;
    border-radius: 3px;
    background: rgba(0, 0, 0, 0.22);
    box-shadow: inset 0 1px 2px rgba(0, 0, 0, 0.35);
    -webkit-mask: repeating-linear-gradient(90deg, #000 0 7px, transparent 7px 9px);
    mask: repeating-linear-gradient(90deg, #000 0 7px, transparent 7px 9px);
  }
  /* The gradient spans the whole strip and is revealed by clipping, so a
     segment's colour always says how loud that level is. */
  .meter i {
    position: absolute;
    inset: 0;
    background: linear-gradient(90deg, rgba(255, 255, 255, 0.7), #fff 68%, #ffe27a 82%, #ffb347);
    box-shadow: 0 0 6px rgba(255, 255, 255, 0.6);
    clip-path: inset(0 calc(100% - var(--lvl)) 0 0);
    transition: clip-path 70ms linear;
  }
  .note {
    margin: 0;
    font-size: var(--fs-sm);
    padding: 6px 10px;
    border-radius: var(--r-md);
    border: 1px solid currentColor;
  }
  .note.warn {
    color: var(--warn);
  }
  /* Overlays the bottom of the talk key instead of taking a line of its own. */
  .busynote {
    position: absolute;
    left: 50%;
    bottom: 22px;
    transform: translateX(-50%);
    width: max-content;
    max-width: calc(100% - 24px);
    pointer-events: none;
    background: var(--panel);
    z-index: 1;
  }
  .note.hidden {
    visibility: hidden;
  }
  .note.bad {
    color: var(--bad);
  }
  /* Follows the panel's own width, not the window: the console column can be
     narrow on a wide screen. */
  @container ptt (max-width: 620px) {
    .target {
      grid-template-columns: auto minmax(0, 1fr);
    }
    .target > :first-child {
      grid-column: 1 / -1;
    }
  }
  @container ptt (max-width: 420px) {
    .target {
      grid-template-columns: 1fr;
    }
  }
</style>
