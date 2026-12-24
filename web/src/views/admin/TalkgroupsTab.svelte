<script lang="ts">
  import { untrack } from 'svelte';
  import Icon from '../../components/Icon.svelte';
  import type { Talkgroup } from '../../lib/types';
  import { api } from '../../lib/api';
  import { lists, toast } from '../../lib/state.svelte';

  let rows = $state<Talkgroup[]>(lists.talkgroups.map((t) => ({ ...t })));
  let saving = $state(false);
  let shown = JSON.stringify(lists.talkgroups);
  // After a page refresh this page is shown before the list has arrived. An
  // empty table must not be taken for the list and saved.
  let phase = $state<'loading' | 'ready' | 'failed'>('loading');
  function load() {
    phase = 'loading';
    api.get<Talkgroup[]>('/api/talkgroups').then(
      (l) => {
        lists.talkgroups = l;
        rows = l.map((t) => ({ ...t }));
        shown = JSON.stringify(l);
        phase = 'ready';
      },
      () => (phase = 'failed'),
    );
  }
  load();
  // Changed at another console: show it, unless something is being edited here.
  $effect(() => {
    const now = JSON.stringify(lists.talkgroups);
    if (now === shown) return;
    if (untrack(() => JSON.stringify(rows)) === shown) rows = JSON.parse(now);
    shown = now;
  });
  const dirty = $derived(JSON.stringify(rows) !== JSON.stringify(lists.talkgroups));

  async function save() {
    const ids = rows.map((r) => r.id);
    if (ids.some((id) => !id || id < 1)) return toast('Every talkgroup needs an ID above 0.', 'warn');
    if (new Set(ids).size !== ids.length) return toast('Talkgroup IDs must be unique.', 'warn');
    saving = true;
    try {
      const clean = rows.map((r) => ({ id: r.id, name: r.name, monitored: r.monitored, ...(r.slot ? { slot: r.slot } : {}) }));
      const res = await api.put<Talkgroup[] | undefined>('/api/talkgroups', clean);
      lists.talkgroups = Array.isArray(res) ? res : clean;
      rows = lists.talkgroups.map((t) => ({ ...t }));
      toast('Talkgroups saved', 'ok');
    } catch (e) {
      toast(`Not saved: ${(e as Error).message}`, 'error');
    } finally {
      saving = false;
    }
  }
</script>

<section class="panel">
  <header>
    <h2>Talkgroups</h2>
    <button class="small" disabled={phase !== 'ready'} onclick={() => rows.push({ id: 0, name: '', monitored: true })}><Icon name="plus" size={18} /> Add talkgroup</button>
    <button class="primary small" disabled={phase !== 'ready' || !dirty || saving} onclick={save}>{saving ? 'Saving' : 'Save list'}</button>
  </header>
  {#if phase === 'loading'}
    <div class="empty">Loading talkgroups</div>
  {:else if phase === 'failed'}
    <div class="empty">Talkgroups could not be loaded. <button onclick={load}>Retry</button></div>
  {:else}
  <table class="grid">
    <thead><tr><th>ID</th><th>Name</th><th>Timeslot</th><th>Monitored</th><th></th></tr></thead>
    <tbody>
      {#each rows as r, i (i)}
        <tr>
          <td><input type="number" bind:value={r.id} min="1" aria-label="Talkgroup ID" class="id" /></td>
          <td><input bind:value={r.name} aria-label="Talkgroup name" /></td>
          <td>
            <select value={r.slot ?? 0} onchange={(e) => (r.slot = Number((e.currentTarget as HTMLSelectElement).value) || undefined)} aria-label="Timeslot">
              <option value={0}>Any</option>
              <option value={1}>TS1</option>
              <option value={2}>TS2</option>
            </select>
          </td>
          <td><input type="checkbox" bind:checked={r.monitored} aria-label="Monitored" /></td>
          <td><button class="small ghost" onclick={() => rows.splice(i, 1)} aria-label="Remove talkgroup {r.id}"><Icon name="trash" size={18} /></button></td>
        </tr>
      {:else}
        <tr><td colspan="5" class="empty">No talkgroups. Add the groups dispatchers should see and call.</td></tr>
      {/each}
    </tbody>
  </table>
  {/if}
</section>

<style>
  .id {
    width: 110px;
  }
</style>
