<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import SelectionBar from '../components/SelectionBar.svelte';
  import DeleteAllCalls from '../components/DeleteAllCalls.svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import type { Call } from '../lib/types';
  import { api, qs } from '../lib/api';
  import { can, chanName, radioLabel, tgName, toast, onEvent } from '../lib/state.svelte';
  import { fmtDateTime, fmtDuration, fmtBer, fmtRssi, berClass, fmtCoord } from '../lib/format';
  import { navigate } from '../lib/router.svelte';
  import { onDestroy } from 'svelte';

  let src = $state('');
  let dst = $state('');
  let tag = $state('');
  let q = $state('');
  let calls = $state<Call[]>([]);
  let loading = $state(false);
  let more = $state(true);
  let sel = $state<Call | null>(null);
  let tagInput = $state('');
  let tags = $state<string[]>([]);
  let notes = $state('');
  let saving = $state(false);
  let newCount = $state(0);
  const picked = new SvelteSet<string>();
  let deleting = $state(false);

  const PAGE = 50;

  const MAX_PAGE = 500; // the most the server sends at once
  let all = $state(false); // the whole list was asked for
  let run = 0; // a newer request makes older ones stop
  let askAll = $state(false);

  async function load(append = false) {
    const me = ++run;
    loading = true;
    try {
      // Read at the start: typing in the filters must not mix two lists.
      const filter = { src, dst, tag, q };
      const limit = all ? MAX_PAGE : PAGE;
      if (!append) newCount = 0;
      let list = append ? calls : [];
      do {
        const next = await api.get<Call[]>(`/api/calls${qs({ limit, before: list.at(-1)?.id, ...filter })}`);
        if (me !== run) return;
        const known = new Set(list.map((c) => c.id));
        list = [...list, ...next.filter((c) => !known.has(c.id))];
        more = next.length === limit;
      } while (all && more);
      calls = list;
    } catch (e) {
      if (me === run) toast(`Could not load calls: ${(e as Error).message}`, 'error');
    } finally {
      if (me === run) loading = false;
    }
  }

  function loadAll() {
    all = true;
    void load();
  }

  void load();
  const off = onEvent((type, data) => {
    if (type === 'call_end') newCount++;
    if (type === 'calls_deleted') dropLocal(data as string[]);
    if (type === 'recordings_deleted') {
      const gone = new Set(data as string[]);
      calls = calls.map((c) => (gone.has(c.id) ? { ...c, hasAudio: false } : c));
      if (sel && gone.has(sel.id)) sel = { ...sel, hasAudio: false };
    }
  });

  function dropLocal(ids: string[]) {
    const gone = new Set(ids);
    calls = calls.filter((c) => !gone.has(c.id));
    for (const id of ids) picked.delete(id);
    if (sel && gone.has(sel.id)) sel = null;
  }

  function toggle(id: string, on: boolean) {
    if (on) picked.add(id);
    else picked.delete(id);
  }

  async function remove(ids: string[]) {
    if (!ids.length) return;
    const what = ids.length === 1 ? 'this call and its recording' : `${ids.length} calls and their recordings`;
    if (!confirm(`Delete ${what}? This cannot be undone.`)) return;
    deleting = true;
    try {
      const r = await api.post<{ deleted: string[] }>('/api/calls/delete', { ids });
      dropLocal(r.deleted);
      const skipped = ids.length - r.deleted.length;
      toast(`${r.deleted.length} call${r.deleted.length === 1 ? '' : 's'} deleted${skipped ? `, ${skipped} skipped (still in progress)` : ''}`, skipped ? 'warn' : 'ok');
    } catch (e) {
      toast(`Not deleted: ${(e as Error).message}`, 'error');
    } finally {
      deleting = false;
    }
  }

  const allPicked = $derived(calls.length > 0 && calls.every((c) => picked.has(c.id)));
  onDestroy(off);

  function pick(c: Call) {
    sel = c;
    tags = [...c.tags];
    notes = c.notes ?? '';
    tagInput = '';
  }

  function addTag(ev?: Event) {
    ev?.preventDefault();
    const t = tagInput.trim().toLowerCase();
    if (t && !tags.includes(t)) tags = [...tags, t];
    tagInput = '';
  }

  const dirty = $derived(!!sel && (JSON.stringify(tags) !== JSON.stringify(sel.tags) || notes !== (sel.notes ?? '')));

  async function save() {
    if (!sel) return;
    saving = true;
    try {
      const r = await api.put<Call | undefined>(`/api/calls/${sel.id}`, { tags, notes });
      const upd: Call = r && r.id ? r : { ...sel, tags: [...tags], notes };
      calls = calls.map((c) => (c.id === upd.id ? upd : c));
      sel = upd;
      toast('Call details saved', 'ok');
    } catch (e) {
      toast(`Not saved: ${(e as Error).message}`, 'error');
    } finally {
      saving = false;
    }
  }

  function search(ev: Event) {
    ev.preventDefault();
    sel = null;
    all = false;
    void load();
  }

  const ORIGIN = { rf: 'Radio', network: 'Network', dispatcher: 'Dispatcher' } as const;
</script>

<div class="view rec">
  <div class="view-head">
    <h1>Call recordings</h1>
    {#if newCount}
      <button class="small" onclick={() => load()}><Icon name="refresh" size={18} /> {newCount} new call{newCount > 1 ? 's' : ''}</button>
    {/if}
    <span class="spacer"></span>
    {#if calls.length && !more}
      <span class="muted">{calls.length === 1 ? '1 call' : `All ${calls.length} calls`} shown</span>
    {:else if calls.length}
      <button class="small" onclick={loadAll} disabled={loading}>{loading && all ? 'Loading all calls' : 'Show all calls'}</button>
    {/if}
    {#if can('admin')}
      <button class="small danger" onclick={() => (askAll = true)}><Icon name="trash" size={18} /> Delete all recordings</button>
    {/if}
  </div>
  {#if askAll}<DeleteAllCalls onclose={() => (askAll = false)} ondone={() => load()} />{/if}
  <form class="filters panel" onsubmit={search} role="search">
    <label class="field"><span>Source ID</span><input bind:value={src} inputmode="numeric" placeholder="Any" /></label>
    <label class="field"><span>Destination</span><input bind:value={dst} inputmode="numeric" placeholder="Any" /></label>
    <label class="field"><span>Tag</span><input bind:value={tag} placeholder="Any" /></label>
    <label class="field grow"><span>Text in notes or names</span><input type="search" bind:value={q} placeholder="Callsign, name, alias, note" /></label>
    <button class="primary" type="submit"><Icon name="search" size={20} /> Search</button>
    <button type="button" class="ghost" onclick={() => { src = dst = tag = q = ''; all = false; void load(); }}>Reset</button>
  </form>

  <div class="split">
    <section class="panel list">
      {#if picked.size && can('dispatcher')}
        <SelectionBar count={picked.size} total={calls.length} noun="call" busy={deleting}
          onall={() => calls.forEach((c) => picked.add(c.id))} onclear={() => picked.clear()} ondelete={() => remove([...picked])} />
      {/if}
      <div class="scroll">
        <table class="grid">
          <thead>
            <tr>{#if can('dispatcher')}<th class="ck"><input type="checkbox" checked={allPicked} aria-label="Select all listed calls"
              onchange={(e) => { const on = (e.currentTarget as HTMLInputElement).checked; calls.forEach((c) => toggle(c.id, on)); }} /></th>{/if}<th>Start</th><th>Radio</th><th>Target</th><th>Channel</th><th>Length</th><th>Tags</th><th><span class="sr-only">Audio</span></th></tr>
          </thead>
          <tbody>
            {#each calls as c (c.id)}
              <tr class:selected={sel?.id === c.id} class:picked={picked.has(c.id)} onclick={() => pick(c)}>
                {#if can('dispatcher')}
                  <td class="ck" onclick={(e) => e.stopPropagation()}>
                    <label class="hit"><input type="checkbox" checked={picked.has(c.id)} aria-label="Select call {fmtDateTime(c.start)}"
                      onchange={(e) => toggle(c.id, (e.currentTarget as HTMLInputElement).checked)} /></label>
                  </td>
                {/if}
                <td class="num">{fmtDateTime(c.start)}</td>
                <td>
                  <button class="link ghost" onclick={(e) => { e.stopPropagation(); pick(c); }}>
                    {#if c.emergency}<span class="chip emerg">SOS</span>{/if}
                    <strong>{radioLabel(c.src, c.srcCallsign)}</strong>
                  </button>
                  <span class="num muted">{c.src}</span>
                </td>
                <td>{c.dstName ?? (c.type === 'group' ? tgName(c.dst) : radioLabel(c.dst))}</td>
                <td class="muted">{chanName(c.channel)}</td>
                <td class="num">{fmtDuration(c.durationMs)}</td>
                <td>{#if c.restricted}<span class="chip" title="Only administrators see this call">remote monitor</span> {/if}{#each c.tags as t (t)}<span class="chip">{t}</span> {/each}</td>
                <td>{#if c.hasAudio}<Icon name="play" size={18} label="Has audio" />{/if}</td>
              </tr>
            {:else}
              <tr><td colspan="8" class="empty">{loading ? 'Loading' : 'No calls match these filters.'}</td></tr>
            {/each}
          </tbody>
        </table>
        {#if more && calls.length}
          <div class="more"><button onclick={() => load(true)} disabled={loading}>{loading ? 'Loading' : 'Load older calls'}</button>
            <button onclick={loadAll} disabled={loading}>Show all calls</button></div>
        {/if}
      </div>
    </section>

    <aside class="panel detail" aria-label="Call details">
      {#if sel}
        <header>
          <h2>{radioLabel(sel.src, sel.srcCallsign)} → {sel.dstName ?? (sel.type === 'group' ? tgName(sel.dst) : radioLabel(sel.dst))}</h2>
          <button class="ghost small" onclick={() => (sel = null)} aria-label="Close details"><Icon name="x" size={20} /></button>
        </header>
        <div class="body">
          {#if sel.hasAudio}
            {#key sel.id}
              <audio controls preload="none" src={`/api/calls/${encodeURIComponent(sel.id)}/audio.wav`}>
                <a href={`/api/calls/${encodeURIComponent(sel.id)}/audio.wav`}>Download audio</a>
              </audio>
            {/key}
          {:else}
            <p class="muted">No audio stored for this call.</p>
          {/if}
          <dl>
            <dt>Start</dt><dd class="num">{fmtDateTime(sel.start)}</dd>
            <dt>End</dt><dd class="num">{fmtDateTime(sel.end)}</dd>
            <dt>Length</dt><dd class="num">{fmtDuration(sel.durationMs)}</dd>
            <dt>Source</dt><dd>{sel.src} {sel.srcCallsign ?? ''} {sel.srcName ?? ''}</dd>
            <dt>Talker alias</dt><dd>{sel.talkerAlias ?? '–'}</dd>
            <dt>Destination</dt><dd>{sel.type === 'group' ? 'Group' : 'Private'} {sel.dst}</dd>
            <dt>Channel</dt><dd>{chanName(sel.channel)}, TS{sel.slot}</dd>
            <dt>Origin</dt><dd>{ORIGIN[sel.origin]}{sel.dispatcher ? `, ${sel.dispatcher}` : ''}</dd>
            <dt>BER / RSSI</dt><dd class="num"><span class="q-{berClass(sel.ber)}">{fmtBer(sel.ber)}</span> / {fmtRssi(sel.rssi)}</dd>
            <dt>Position</dt>
            <dd>
              {#if sel.position}
                <span class="num">{fmtCoord(sel.position.lat, sel.position.lon)}</span>
                <button class="small ghost" onclick={() => navigate(`/map?focus=${sel?.src}`)}><Icon name="pin" size={18} />Map</button>
              {:else}–{/if}
            </dd>
          </dl>
          <div class="field">
            <span>Tags</span>
            <div class="tags">
              {#each tags as t (t)}
                <span class="chip">{t}
                  {#if can('dispatcher')}
                    <button class="x ghost" onclick={() => (tags = tags.filter((x) => x !== t))} aria-label="Remove tag {t}"><Icon name="x" size={11} /></button>
                  {/if}
                </span>
              {/each}
              {#if can('dispatcher')}
                <form onsubmit={addTag} class="addtag">
                  <input bind:value={tagInput} placeholder="Add tag" aria-label="Add tag" />
                </form>
              {/if}
            </div>
          </div>
          <label class="field">
            <span>Notes</span>
            <textarea rows="4" bind:value={notes} disabled={!can('dispatcher')}></textarea>
          </label>
          {#if can('dispatcher')}
            <div class="detail-actions">
              <button class="primary" disabled={!dirty || saving} onclick={save}>{saving ? 'Saving' : 'Save tags and notes'}</button>
              <button class="danger" disabled={deleting} onclick={() => sel && remove([sel.id])}><Icon name="trash" size={18} />Delete call</button>
            </div>
          {/if}
        </div>
      {:else}
        <div class="empty">Select a call to play it and edit its tags and notes.</div>
      {/if}
    </aside>
  </div>
</div>

<style>
  .rec {
    height: 100%;
  }
  .spacer {
    flex: 1;
  }
  .filters {
    display: flex;
    gap: 10px;
    align-items: end;
    padding: 10px 12px;
    flex-wrap: wrap;
  }
  .filters .field {
    width: 140px;
  }
  .filters .grow {
    flex: 1;
    min-width: 180px;
  }
  .split {
    flex: 1;
    min-height: 0;
    display: grid;
    grid-template-columns: minmax(0, 1fr) 380px;
    gap: var(--gap);
  }
  .list {
    min-height: 0;
    display: flex;
    flex-direction: column;
  }
  .list .scroll {
    flex: 1;
    min-height: 300px;
  }
  tr {
    cursor: pointer;
  }
  tr.picked td {
    background: color-mix(in srgb, var(--tx-bg) 70%, transparent);
  }
  .ck {
    width: 56px;
    padding: 0 !important;
    text-align: center;
  }
  .hit {
    display: flex;
    justify-content: center;
    align-items: center;
    min-height: var(--hit);
    min-width: var(--hit);
    cursor: pointer;
  }
  .detail-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    justify-content: space-between;
  }
  .link {
    padding: 0;
    min-height: 0;
    font-weight: 400;
    gap: 6px;
  }
  .more {
    padding: 10px;
    text-align: center;
  }
  .detail {
    min-height: 0;
    overflow: auto;
  }
  .body {
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  audio {
    width: 100%;
  }
  dl {
    margin: 0;
    display: grid;
    grid-template-columns: max-content 1fr;
    gap: 5px 12px;
    font-size: var(--fs-sm);
  }
  dt {
    color: var(--muted);
  }
  dd {
    margin: 0;
    display: flex;
    gap: 6px;
    align-items: center;
    flex-wrap: wrap;
  }
  .tags {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
    align-items: center;
  }
  .x {
    min-height: 0;
    padding: 0 0 0 2px;
  }
  .addtag input {
    width: 110px;
    min-height: var(--hit-sm);
    padding: 2px 6px;
  }
  @media (max-width: 1100px) {
    .split {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
