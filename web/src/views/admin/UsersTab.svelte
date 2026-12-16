<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import type { Role, UserRecord } from '../../lib/types';
  import { api } from '../../lib/api';
  import { app, toast } from '../../lib/state.svelte';

  let users = $state<UserRecord[]>([]);
  let nu = $state({ username: '', password: '', role: 'dispatcher' as Role });
  let pwFor = $state<string | null>(null);
  let pw = $state('');

  async function load() {
    try {
      users = await api.get<UserRecord[]>('/api/users');
    } catch (e) {
      toast(`Users not loaded: ${(e as Error).message}`, 'error');
    }
  }
  void load();

  async function add(ev: Event) {
    ev.preventDefault();
    if (nu.password.length < 8) return toast('Passwords need at least 8 characters.', 'warn');
    try {
      await api.post('/api/users', { ...nu, username: nu.username.trim() });
      toast(`Added ${nu.username}`, 'ok');
      nu = { username: '', password: '', role: 'dispatcher' };
      await load();
    } catch (e) {
      toast(`Not added: ${(e as Error).message}`, 'error');
    }
  }

  async function setRole(u: UserRecord, role: Role) {
    try {
      await api.put(`/api/users/${encodeURIComponent(u.username)}`, { username: u.username, role });
      u.role = role;
      toast(`${u.username} is now ${role}`, 'ok');
    } catch (e) {
      toast(`Role not changed: ${(e as Error).message}`, 'error');
      await load();
    }
  }

  async function setPassword(ev: Event, u: UserRecord) {
    ev.preventDefault();
    if (pw.length < 8) return toast('Passwords need at least 8 characters.', 'warn');
    try {
      await api.put(`/api/users/${encodeURIComponent(u.username)}`, { username: u.username, role: u.role, password: pw });
      toast(`Password for ${u.username} changed`, 'ok');
      pwFor = null;
      pw = '';
    } catch (e) {
      toast(`Password not changed: ${(e as Error).message}`, 'error');
    }
  }

  async function remove(u: UserRecord) {
    if (!confirm(`Delete the account ${u.username}?`)) return;
    try {
      await api.del(`/api/users/${encodeURIComponent(u.username)}`);
      users = users.filter((x) => x.username !== u.username);
      toast(`Deleted ${u.username}`, 'ok');
    } catch (e) {
      toast(`Not deleted: ${(e as Error).message}`, 'error');
    }
  }
  const me = $derived(app.info?.user?.username);
</script>

<div class="wrap">
  <section class="panel">
    <header><h2>Accounts</h2></header>
    <table class="grid">
      <thead><tr><th>Username</th><th>Role</th><th><span class="sr-only">Actions</span></th></tr></thead>
      <tbody>
        {#each users as u (u.username)}
          <tr>
            <td><strong>{u.username}</strong>{#if u.username === me} <span class="chip">you</span>{/if}</td>
            <td>
              <select value={u.role} onchange={(e) => setRole(u, (e.currentTarget as HTMLSelectElement).value as Role)} disabled={u.username === me} aria-label="Role of {u.username}">
                <option value="viewer">Viewer</option>
                <option value="dispatcher">Dispatcher</option>
                <option value="admin">Admin</option>
              </select>
            </td>
            <td class="act">
              {#if pwFor === u.username}
                <form onsubmit={(e) => setPassword(e, u)} class="pw">
                  <input type="password" bind:value={pw} placeholder="New password" autocomplete="new-password" aria-label="New password" />
                  <button class="small primary" type="submit">Set</button>
                  <button class="small ghost" type="button" onclick={() => (pwFor = null)}>Cancel</button>
                </form>
              {:else}
                <button class="small" onclick={() => { pwFor = u.username; pw = ''; }}>Change password</button>
                <button class="small danger" onclick={() => remove(u)} disabled={u.username === me} aria-label="Delete {u.username}"><Icon name="trash" size={18} /></button>
              {/if}
            </td>
          </tr>
        {/each}
      </tbody>
    </table>
  </section>
  <form class="panel add" onsubmit={add}>
    <header><h2>Add account</h2></header>
    <div class="f">
      <label class="field"><span>Username</span><input bind:value={nu.username} required autocomplete="off" /></label>
      <label class="field"><span>Password</span><input type="password" bind:value={nu.password} required autocomplete="new-password" /></label>
      <label class="field"><span>Role</span>
        <select bind:value={nu.role}>
          <option value="viewer">Viewer: watch and listen</option>
          <option value="dispatcher">Dispatcher: talk, message, locate</option>
          <option value="admin">Admin: everything, including settings</option>
        </select>
      </label>
      <button class="primary" type="submit" disabled={!nu.username || !nu.password}>Add account</button>
    </div>
  </form>
</div>

<style>
  .wrap {
    display: grid;
    grid-template-columns: minmax(0, 1fr) 320px;
    gap: var(--gap);
    align-items: start;
  }
  .act {
    text-align: right;
    white-space: nowrap;
  }
  .act button {
    margin-left: 4px;
  }
  .pw {
    display: inline-flex;
    gap: 4px;
  }
  .f {
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  @media (max-width: 900px) {
    .wrap {
      grid-template-columns: 1fr;
    }
  }
</style>
