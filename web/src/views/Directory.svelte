<script lang="ts">
  import Icon from '../components/Icon.svelte';
  import RadioActions from '../components/RadioActions.svelte';
  import SelectionBar from '../components/SelectionBar.svelte';
  import { SvelteSet } from 'svelte/reactivity';
  import type { Subscriber } from '../lib/types';
  import { api } from '../lib/api';
  import { app, can, chanName, subscribers, toast } from '../lib/state.svelte';
  import { fmtAge } from '../lib/format';
  import { navigate } from '../lib/router.svelte';

  let filter = $state('');
  let onlyOnline = $state(false);
  let editing = $state<number | null>(null);
  let draft = $state({ callsign: '', name: '', unit: '', notes: '' });
  let saving = $state(false);
  let sortKey = $state<'callsign' | 'id' | 'lastSeen' | 'battery'>('lastSeen');
  const picked = new SvelteSet<number>();
  let deleting = $state(false);
  const canEdit = $derived(can('dispatcher'));

  // Add a radio by hand: one that has not been heard yet (new radio, or one
  // the node cannot receive) can then be named and messaged.
  let adding = $state(false);
  let addDraft = $state({ id: '', callsign: '', name: '', unit: '', notes: '' });
  const addId = $derived(Number(addDraft.id));
  const addIdOk = $derived(Number.isInteger(addId) && addId >= 1 && addId <= 16777215);

  async function addRadio(e: SubmitEvent) {
    e.preventDefault();
    if (!addIdOk) return;
    const known = subscribers.get(addId);
    if (known) {
      toast(`Radio ${addId} is already in the directory`, 'info');
      adding = false;
      filter = String(addId);
      edit(known);
      return;
    }
    saving = true;
    try {
      const body = {
        callsign: addDraft.callsign.trim().toUpperCase(),
        name: addDraft.name.trim(),
        unit: addDraft.unit.trim(),
        notes: addDraft.notes.trim(),
      };
      const r = await api.put<Subscriber | undefined>(`/api/subscribers/${addId}`, body);
      subscribers.set(addId, r && r.id ? r : { id: addId, online: false, ...body });
      toast(`Added ${body.callsign || addId}`, 'ok');
      addDraft = { id: '', callsign: '', name: '', unit: '', notes: '' };
      adding = false;
    } catch (err) {
      toast(`Not added: ${(err as Error).message}`, 'error');
    } finally {
      saving = false;
    }
  }

  const rows = $derived.by(() => {
    const q = filter.trim().toLowerCase();
    const list = [...subscribers.values()].filter(
      (s) =>
        (!onlyOnline || s.online) &&
        (!q || `${s.id} ${s.callsign ?? ''} ${s.name ?? ''} ${s.unit ?? ''} ${s.notes ?? ''}`.toLowerCase().includes(q)),
    );
    const cmp: Record<typeof sortKey, (a: Subscriber, b: Subscriber) => number> = {
      callsign: (a, b) => (a.callsign ?? '~').localeCompare(b.callsign ?? '~'),
      id: (a, b) => a.id - b.id,
      lastSeen: (a, b) => (b.lastSeen ?? '').localeCompare(a.lastSeen ?? ''),
      battery: (a, b) => (a.battery?.percent ?? 999) - (b.battery?.percent ?? 999),
    };
    return list.sort(cmp[sortKey]);
  });
  const onlineCount = $derived([...subscribers.values()].filter((s) => s.online).length);

  function edit(s: Subscriber) {
    editing = s.id;
    draft = { callsign: s.callsign ?? '', name: s.name ?? '', unit: s.unit ?? '', notes: s.notes ?? '' };
  }

  async function save(s: Subscriber) {
    saving = true;
    try {
      const body = {
        callsign: draft.callsign.trim().toUpperCase(),
        name: draft.name.trim(),
        unit: draft.unit.trim(),
        notes: draft.notes.trim(),
      };
      const r = await api.put<Subscriber | undefined>(`/api/subscribers/${s.id}`, body);
      subscribers.set(s.id, r && r.id ? r : { ...s, ...body });
      editing = null;
      toast(`Saved ${body.callsign || s.id}`, 'ok');
    } catch (e) {
      toast(`Not saved: ${(e as Error).message}`, 'error');
    } finally {
      saving = false;
    }
  }

  // Selection only counts radios that still exist (deleted elsewhere, filtered).
  $effect(() => {
    for (const id of picked) if (!subscribers.has(id)) picked.delete(id);
  });
  const allPicked = $derived(rows.length > 0 && rows.every((s) => picked.has(s.id)));

  function toggle(id: number, on: boolean) {
    if (on) picked.add(id);
    else picked.delete(id);
  }

  async function remove(ids: number[]) {
    if (!ids.length) return;
    const what = ids.length === 1 ? `radio ${subscribers.get(ids[0])?.callsign || ids[0]}` : `${ids.length} radios`;
    if (!confirm(`Remove ${what} from the directory, with name, notes and position history? Calls and messages stay. A radio that is heard again reappears.`)) return;
    deleting = true;
    try {
      const r = await api.post<{ deleted: number[] }>('/api/subscribers/delete', { ids });
      for (const id of r.deleted) {
        subscribers.delete(id);
        picked.delete(id);
      }
      if (editing !== null && r.deleted.includes(editing)) editing = null;
      toast(`${r.deleted.length} radio${r.deleted.length === 1 ? '' : 's'} removed`, 'ok');
    } catch (e) {
      toast(`Not removed: ${(e as Error).message}`, 'error');
    } finally {
      deleting = false;
    }
  }

  function batt(s: Subscriber) {
    const b = s.battery;
    if (!b) return '–';
    const parts = [];
    if (b.percent !== undefined) parts.push(`${b.percent} %`);
    if (b.voltage !== undefined) parts.push(`${b.voltage.toFixed(2)} V`);
    if (b.status && b.status !== 'ok') parts.push(b.status);
    return parts.join(' ') || '–';
  }
</script>

<div class="view">
  <div class="view-head">
    <h1>Radio directory</h1>
    <span class="muted num">{onlineCount} of {subscribers.size} registered</span>
    {#if canEdit}
      <button class="small addbtn" onclick={() => (adding = !adding)} aria-expanded={adding}>
        <Icon name="plus" size={18} /> Add radio
      </button>
    {/if}
  </div>
  {#if adding && canEdit}
    <form class="panel addform" onsubmit={addRadio}>
      <label class="field"><span>Radio ID</span>
        <input bind:value={addDraft.id} inputmode="numeric" pattern="[0-9]*" maxlength="8" required placeholder="e.g. 234222" />
      </label>
      <label class="field"><span>Callsign</span><input bind:value={addDraft.callsign} maxlength="16" size="8" /></label>
      <label class="field"><span>Name</span><input bind:value={addDraft.name} maxlength="80" /></label>
      <label class="field"><span>Unit</span><input bind:value={addDraft.unit} maxlength="80" size="10" /></label>
      <label class="field grow"><span>Notes</span><input bind:value={addDraft.notes} maxlength="2000" placeholder="e.g. R7, vehicle 3" /></label>
      <div class="addact">
        <button class="primary" type="submit" disabled={!addIdOk || saving}>Add</button>
        <button class="ghost" type="button" onclick={() => (adding = false)}>Cancel</button>
      </div>
      {#if addDraft.id && !addIdOk}<p class="muted small bad">A DMR radio ID is a number from 1 to 16777215.</p>{/if}
    </form>
  {/if}
  <div class="tools">
    <input type="search" placeholder="Filter by ID, callsign, name, unit, notes" bind:value={filter} aria-label="Filter radios" />
    <label class="chk"><input type="checkbox" bind:checked={onlyOnline} /> Registered only</label>
    <label class="chk">Sort
      <select bind:value={sortKey}>
        <option value="lastSeen">Last seen</option>
        <option value="callsign">Callsign</option>
        <option value="id">Radio ID</option>
        <option value="battery">Battery (lowest first)</option>
      </select>
    </label>
  </div>
  <section class="panel scroll">
    {#if picked.size && canEdit}
      <SelectionBar count={picked.size} total={rows.length} noun="radio" busy={deleting}
        onall={() => rows.forEach((s) => picked.add(s.id))} onclear={() => picked.clear()} ondelete={() => remove([...picked])} />
    {/if}
    <table class="grid dir">
      <colgroup>
        {#if canEdit}<col style="width: 56px" />{/if}
        <col style="width: 36px" />
        <col style="width: 96px" />
        <col style="width: 110px" />
        <col style="width: 16%" />
        <col style="width: 12%" />
        <col />
        <col style="width: 150px" />
        <col style="width: 110px" />
        <col style="width: 80px" />
        <col style="width: 190px" />
      </colgroup>
      <thead>
        <tr>
          {#if canEdit}
            <th class="ck"><input type="checkbox" checked={allPicked} aria-label="Select all listed radios"
              onchange={(e) => { const on = (e.currentTarget as HTMLInputElement).checked; rows.forEach((s) => toggle(s.id, on)); }} /></th>
          {/if}
          <th><span class="sr-only">Presence</span></th>
          <th>Radio ID</th>
          <th>Callsign</th>
          <th>Name</th>
          <th>Unit</th>
          <th>Notes</th>
          <th>Battery</th>
          <th>Last seen</th>
          <th>Position</th>
          <th><span class="sr-only">Actions</span></th>
        </tr>
      </thead>
      <tbody>
        {#each rows as s (s.id)}
          {#if editing === s.id}
            <tr class="selected">
              {#if canEdit}<td class="ck"></td>{/if}
              <td><i class="dot" class:on={s.online}></i></td>
              <td class="num">{s.id}</td>
              <td><input bind:value={draft.callsign} aria-label="Callsign" size="8" /></td>
              <td><input bind:value={draft.name} aria-label="Name" /></td>
              <td><input bind:value={draft.unit} aria-label="Unit" size="10" /></td>
              <td colspan="4"><input bind:value={draft.notes} aria-label="Notes" class="wide" /></td>
              <td class="act">
                <button class="primary small" disabled={saving} onclick={() => save(s)}>Save</button>
                <button class="small ghost" onclick={() => (editing = null)}>Cancel</button>
              </td>
            </tr>
            {#if can('dispatcher')}
              <tr><td colspan="11"><RadioActions radio={s.id} /></td></tr>
            {/if}
          {:else}
            <tr class:picked={picked.has(s.id)}>
              {#if canEdit}
                <td class="ck">
                  <label class="hit"><input type="checkbox" checked={picked.has(s.id)} aria-label="Select radio {s.callsign ?? s.id}"
                    onchange={(e) => toggle(s.id, (e.currentTarget as HTMLInputElement).checked)} /></label>
                </td>
              {/if}
              <td><i class="dot" class:on={s.online} title={s.online ? 'Registered (ARS)' : 'Not registered'}></i></td>
              <td class="num">{s.id}</td>
              <td><strong>{s.callsign ?? '–'}</strong>{#if s.inhibited}<div class="sub q-poor">disabled</div>{/if}</td>
              <td>{s.name ?? ''}</td>
              <td>{s.unit ?? ''}</td>
              <td class="muted notes">{s.notes ?? ''}</td>
              <td class="num" class:q-poor={(s.battery?.percent ?? 100) < 20}>{batt(s)}</td>
              <td class="num">{s.lastSeen ? `${fmtAge(s.lastSeen, app.now)} ago` : '–'}<div class="muted sub">{s.lastChannel ? chanName(s.lastChannel) : ''}</div></td>
              <td>
                {#if s.position}
                  <button class="small ghost" onclick={() => navigate(`/map?focus=${s.id}`)}>
                    <Icon name="pin" size={18} /> {fmtAge(s.position.ts, app.now)}
                  </button>
                {:else}–{/if}
              </td>
              <td class="act">
                {#if canEdit}
                  <button class="small" onclick={() => edit(s)} aria-label="Edit {s.callsign ?? s.id}">Edit</button>
                  <button class="small danger" disabled={deleting} onclick={() => remove([s.id])} aria-label="Remove {s.callsign ?? s.id}" title="Remove from directory"><Icon name="trash" size={18} /></button>
                {/if}
              </td>
            </tr>
          {/if}
        {:else}
          <tr><td colspan="11" class="empty">No radios match. Radios appear here when they register or call.</td></tr>
        {/each}
      </tbody>
    </table>
  </section>
</div>

<style>
  .addbtn {
    margin-left: auto;
  }
  .addform {
    display: flex;
    flex-wrap: wrap;
    align-items: end;
    gap: 10px;
    padding: 12px;
    margin-bottom: 12px;
  }
  .addform .field {
    display: flex;
    flex-direction: column;
    gap: 4px;
    font-size: var(--fs-sm);
  }
  .addform .grow {
    flex: 1 1 200px;
  }
  .addact {
    display: flex;
    gap: 8px;
  }
  .addform .bad {
    flex-basis: 100%;
    margin: 0;
    color: var(--bad);
  }
  .tools {
    display: flex;
    gap: 12px;
    align-items: center;
    flex-wrap: wrap;
  }
  .tools input[type='search'] {
    width: min(420px, 100%);
  }
  .chk {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  .notes {
    max-width: 260px;
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .sub {
    font-size: var(--fs-xs);
  }
  tr.picked td {
    background: color-mix(in srgb, var(--tx-bg) 70%, transparent);
  }
  .ck {
    padding: 0 !important;
    text-align: center;
  }
  .hit {
    display: flex;
    justify-content: center;
    align-items: center;
    min-height: var(--hit);
    cursor: pointer;
  }
  .act button + button {
    margin-left: 6px;
  }
  .act {
    white-space: nowrap;
    text-align: right;
  }
  /* Fixed layout: columns keep their width when a row switches to editing. */
  table.dir {
    table-layout: fixed;
    min-width: 900px;
  }
  table.dir td {
    overflow: hidden;
    text-overflow: ellipsis;
  }
  td input:not([type='checkbox']) {
    width: 100%;
    min-width: 0;
    box-sizing: border-box;
    min-height: var(--hit-sm);
  }
</style>
