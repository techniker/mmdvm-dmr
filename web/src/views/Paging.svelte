<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import { api } from '../lib/api';
  import { app, can, toast } from '../lib/state.svelte';

  interface PageRec {
    id: string;
    at: string;
    ric: number;
    kind: 'numeric' | 'alpha' | 'tone';
    function: number;
    text: string;
    user: string;
    status: 'sent' | 'failed';
    error?: string;
    batches: number;
    frequency?: number;
    freqName?: string;
    pager?: string;
  }
  interface PagingFreq {
    name: string;
    frequency: number;
  }
  interface PagerEntry {
    name: string;
    ric: number;
    kind: 'numeric' | 'alpha' | 'tone';
    function: number;
    frequency: number;
  }
  interface Setup {
    enabled: boolean;
    frequencies: PagingFreq[];
    pagers: PagerEntry[];
  }

  const enabled = $derived(!!app.info?.features.pocsag);
  const canSend = $derived(can('dispatcher'));
  let pages = $state<PageRec[]>([]);
  let ric = $state('');
  let kind = $state<'alpha' | 'numeric' | 'tone'>('alpha');
  let fn = $state(3);
  let text = $state('');
  let sending = $state(false);
  let setup = $state<Setup>({ enabled: false, frequencies: [], pagers: [] });
  let freq = $state(0);
  let pagerName = $state('');

  const ricNum = $derived(Number(ric));
  const ricOk = $derived(ric !== '' && Number.isInteger(ricNum) && ricNum >= 0 && ricNum <= 2097151);
  const numericOk = $derived(kind !== 'numeric' || /^[0-9 *U\-()[\]]*$/.test(text));
  const textOk = $derived(kind === 'tone' || (text.trim() !== '' && numericOk));
  const recentRics = $derived([...new Set(pages.map((p) => p.ric))].filter((r) => !setup.pagers.some((p) => p.ric === r)).slice(0, 20));
  const mhz = (hz: number) => (hz / 1e6).toFixed(4);
  const freqLabel = (f: PagingFreq) => (f.name ? `${f.name} · ${mhz(f.frequency)} MHz` : `${mhz(f.frequency)} MHz`);
  // The address book entry matching the typed RIC, if any.
  const known = $derived(ricOk ? setup.pagers.find((p) => p.ric === ricNum) : undefined);

  async function load() {
    if (!enabled) return;
    try {
      pages = await api.get<PageRec[]>('/api/pocsag/pages');
    } catch {
      /* shown as empty */
    }
  }
  async function loadSetup() {
    if (!enabled) return;
    try {
      setup = await api.get<Setup>('/api/pocsag/setup');
      if (!setup.frequencies.some((f) => f.frequency === freq)) freq = setup.frequencies[0]?.frequency ?? 0;
    } catch {
      /* the form falls back to the default frequency */
    }
  }
  $effect(() => {
    void loadSetup();
  });

  function pickPager(name: string) {
    pagerName = name;
    const p = setup.pagers.find((x) => x.name === name);
    if (!p) return;
    ric = String(p.ric);
    setKind(p.kind);
    fn = p.function;
    freq = p.frequency || (setup.frequencies[0]?.frequency ?? 0);
  }
  function typedRic() {
    // Typing an address clears the picked pager unless it still matches.
    if (pagerName && setup.pagers.find((x) => x.name === pagerName)?.ric !== Number(ric)) pagerName = '';
  }
  $effect(() => {
    void load();
  });

  function setKind(k: typeof kind) {
    kind = k;
    // Usual function bits: alphanumeric 3, numeric 0.
    if (k === 'alpha') fn = 3;
    if (k === 'numeric') fn = 0;
  }

  async function send(e: SubmitEvent) {
    e.preventDefault();
    if (!ricOk || !textOk) return;
    sending = true;
    try {
      const r = await api.post<PageRec>('/api/pocsag/pages', { ric: ricNum, kind, function: fn, text: kind === 'tone' ? '' : text, frequency: freq });
      toast(`Page to ${r.pager ? `${r.pager} (${r.ric})` : r.ric} sent`, 'ok');
      text = '';
    } catch (err) {
      toast(`Page not sent: ${(err as Error).message}`, 'error', 8000);
    } finally {
      sending = false;
      void load();
    }
  }

  function again(p: PageRec) {
    ric = String(p.ric);
    pagerName = setup.pagers.find((x) => x.ric === p.ric)?.name ?? '';
    if (p.frequency && setup.frequencies.some((f) => f.frequency === p.frequency)) freq = p.frequency;
    kind = p.kind;
    fn = p.function;
    text = p.text;
  }
  const kindName = { alpha: 'Text', numeric: 'Numeric', tone: 'Tone only' };
</script>

<div class="view">
  <div class="view-head">
    <h1>POCSAG paging</h1>
    <span class="muted">POCSAG 1200 bit/s, transmit only</span>
  </div>

  {#if !enabled}
    <div class="empty panel">
      Paging is off. An administrator can turn it on in Settings → Modem and RF → Paging (POCSAG), and set the paging frequencies and pagers under Settings → Paging (POCSAG).
    </div>
  {:else}
    {#if canSend}
      <form class="panel compose" onsubmit={send}>
        {#if setup.pagers.length}
          <label class="field pager">
            <span>Pager</span>
            <select value={pagerName} onchange={(e) => pickPager((e.currentTarget as HTMLSelectElement).value)}>
              <option value="">Other address</option>
              {#each setup.pagers as p (p.name)}<option value={p.name}>{p.name} · {p.ric}</option>{/each}
            </select>
          </label>
        {/if}
        <label class="field ric">
          <span>Pager address (RIC)</span>
          <input bind:value={ric} oninput={typedRic} inputmode="numeric" pattern="[0-9]*" maxlength="7" required list="rics" placeholder="e.g. 1234567" class:bad={ric !== '' && !ricOk} />
          <datalist id="rics">{#each recentRics as r (r)}<option value={r}></option>{/each}</datalist>
        </label>
        <label class="field freq">
          <span>Frequency</span>
          <select bind:value={freq} disabled={setup.frequencies.length < 2}>
            {#each setup.frequencies as f (f.frequency)}<option value={f.frequency}>{freqLabel(f)}</option>{/each}
          </select>
        </label>
        <div class="field">
          <span id="ptype">Type</span>
          <div class="seg" role="radiogroup" aria-labelledby="ptype">
            {#each ['alpha', 'numeric', 'tone'] as const as k (k)}
              <button type="button" role="radio" aria-checked={kind === k} class:on={kind === k} onclick={() => setKind(k)}>{kindName[k]}</button>
            {/each}
          </div>
        </div>
        <label class="field fn">
          <span>Function</span>
          <select bind:value={fn}>
            {#each [0, 1, 2, 3] as f (f)}<option value={f}>{f}{f === 3 ? ' (text)' : f === 0 ? ' (numeric)' : ''}</option>{/each}
          </select>
        </label>
        {#if kind !== 'tone'}
          <label class="field msg">
            <span>Message <span class="muted num">{text.length} / {kind === 'numeric' ? 40 : 240}</span></span>
            <input bind:value={text} maxlength={kind === 'numeric' ? 40 : 240} required placeholder={kind === 'numeric' ? 'digits, space, - ( ) * U' : 'Text for the pager'}
              class:bad={!numericOk} />
          </label>
        {/if}
        <button class="primary send" type="submit" disabled={!ricOk || !textOk || sending}>
          <Icon name="bell" size={18} /> {sending ? 'Sending' : 'Send page'}
        </button>
        {#if known && !pagerName}<p class="hint muted">This address is {known.name} in the pager list.</p>{/if}
        {#if !numericOk}<p class="hint bad">Numeric pagers show only digits, space, -, (, ), * and U.</p>{/if}
        <p class="hint muted">While a page is on air (about a second or two) the DMR channel pauses. Pages wait for a quiet channel.</p>
      </form>
    {/if}

    <section class="panel">
      <header class="phead"><h2>Recent pages</h2><button class="small ghost" onclick={load}>Refresh</button></header>
      {#if pages.length}
        <div class="scroll">
          <table class="grid">
            <thead><tr><th>Time</th><th>Pager</th><th>Frequency</th><th>Type</th><th>Message</th><th>By</th><th>Status</th><th></th></tr></thead>
            <tbody>
              {#each pages as p (p.id)}
                <tr>
                  <td class="num">{new Date(p.at).toLocaleString()}</td>
                  <td><span class="num">{p.ric}</span>{#if p.pager}<span class="muted"> · {p.pager}</span>{/if}</td>
                  <td class="num" title={p.freqName ?? ''}>{p.frequency ? `${mhz(p.frequency)} MHz` : '–'}</td>
                  <td>{kindName[p.kind] ?? p.kind} · {p.function}</td>
                  <td class="text">{p.text || '–'}</td>
                  <td>{p.user}</td>
                  <td class:bad={p.status === 'failed'} title={p.error ?? ''}>{p.status === 'sent' ? 'Sent' : `Failed: ${p.error}`}</td>
                  <td>{#if canSend}<button class="small ghost" onclick={() => again(p)}>Reuse</button>{/if}</td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {:else}
        <p class="muted pad">No pages sent since the service started.</p>
      {/if}
    </section>
  {/if}
</div>

<style>
  .compose {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: 12px;
    padding: 14px;
    margin-bottom: var(--gap);
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: var(--fs-sm);
  }
  .ric input {
    width: 11ch;
  }
  .pager select {
    min-width: 16ch;
  }
  .msg {
    flex: 1 1 280px;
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
  }
  .seg button + button {
    border-left: none;
  }
  .seg button.on {
    background: var(--tx-bg);
    color: var(--tx);
    border-color: var(--tx);
  }
  .send {
    min-height: var(--hit);
  }
  .hint {
    flex-basis: 100%;
    margin: 0;
    font-size: var(--fs-sm);
  }
  .bad {
    color: var(--bad);
  }
  input.bad {
    border-color: var(--bad);
  }
  .phead {
    display: flex;
    align-items: center;
    justify-content: space-between;
    padding: 12px 14px 0;
  }
  .phead h2 {
    margin: 0;
    font-size: var(--fs-lg);
  }
  .scroll {
    overflow-x: auto;
    padding: 8px 14px 12px;
  }
  .text {
    overflow-wrap: anywhere;
  }
  .pad {
    padding: 0 14px 12px;
  }
</style>
