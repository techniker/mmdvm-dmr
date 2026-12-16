<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import type { Talkgroup } from '../../lib/types';
  import { api } from '../../lib/api';
  import { lists, toast } from '../../lib/state.svelte';

  let rows = $state<Talkgroup[]>(lists.talkgroups.map((t) => ({ ...t })));
  let saving = $state(false);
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
    <button class="small" onclick={() => rows.push({ id: 0, name: '', monitored: true })}><Icon name="plus" size={18} /> Add talkgroup</button>
    <button class="primary small" disabled={!dirty || saving} onclick={save}>{saving ? 'Saving' : 'Save list'}</button>
  </header>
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
</section>

<style>
  .id {
    width: 110px;
  }
</style>
