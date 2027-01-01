<script lang="ts">
  import { api } from '../lib/api';
  import { app } from '../lib/state.svelte';
  import { navigate } from '../lib/router.svelte';

  let { mode, onDone }: { mode: 'login' | 'setup' | 'password'; onDone: () => void } = $props();

  let username = $state('');
  let password = $state('');
  let confirm = $state('');
  let code = $state('');
  let error = $state('');
  let busy = $state(false);

  const setup = $derived(mode === 'setup');
  const change = $derived(mode === 'password');
  const needCode = $derived(setup && !!app.info?.setupCode);
  const fresh = $derived(setup || change); // a new password is being chosen

  async function submit(ev: SubmitEvent) {
    ev.preventDefault();
    error = '';
    if (fresh) {
      if (password.length < 8) {
        error = 'Use at least 8 characters for the admin password.';
        return;
      }
      if (password !== confirm) {
        error = 'The two passwords do not match.';
        return;
      }
    }
    busy = true;
    try {
      if (change) await api.post('/api/password', { password });
      else await api.post(setup ? '/api/setup' : '/api/login', { username: username.trim(), password, ...(needCode ? { code: code.trim() } : {}) });
      const info = await api.get<{ user: unknown }>('/api/info');
      if (!info.user) {
        error = 'The password is correct, but the browser did not keep the session. Allow cookies for this address or delete its website data, then sign in again.';
        return;
      }
      password = confirm = '';
      navigate('/console', true);
      onDone();
    } catch (e) {
      error = (e as Error).message || 'Sign-in failed';
      if (!fresh) password = '';
    } finally {
      busy = false;
    }
  }
</script>

<div class="wrap">
  <form class="card panel" onsubmit={submit} aria-labelledby="login-title">
    <div class="mark" aria-hidden="true">
      <svg viewBox="0 0 32 32" width="40" height="40">
        <path d="M9 22V10M14 25V7M19 21V11M24 18v-4" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
      </svg>
    </div>
    <h1 id="login-title">{change ? 'Choose a new password' : setup ? 'Create the first administrator' : app.info?.name || 'Sign in'}</h1>
    <p class="muted">
      {#if change}
        This device still has its default password. Set your own password to finish the setup of the
        <strong>{app.info?.user?.username}</strong> account.
      {:else if setup}
        This node has no accounts yet. The account you create here manages users, radio settings and the network.
      {:else}
        Sign in to dispatch, listen and manage this {app.info?.mode === 'hub' ? 'hub' : 'hotspot'}.
      {/if}
    </p>
    {#if needCode}
      <label class="field">
        <span>Setup code</span>
        <input bind:value={code} required autocomplete="off" autocapitalize="characters" spellcheck="false" placeholder="XXXX-XXXX" maxlength="12" />
        <small class="muted">The hub writes it to its log when it starts.</small>
      </label>
    {/if}
    {#if !change}
      <label class="field">
        <span>Username</span>
        <input bind:value={username} autocomplete="username" required autocapitalize="none" spellcheck="false" />
      </label>
    {/if}
    <label class="field">
      <span>{change ? 'New password' : 'Password'}</span>
      <input type="password" bind:value={password} autocomplete={fresh ? 'new-password' : 'current-password'} required />
    </label>
    {#if fresh}
      <label class="field">
        <span>Repeat password</span>
        <input type="password" bind:value={confirm} autocomplete="new-password" required />
      </label>
    {/if}
    {#if error}<p class="error" role="alert">{error}</p>{/if}
    <button class="primary big" type="submit" disabled={busy || (!change && !username) || !password || (needCode && !code)}>
      {busy ? 'Please wait' : change ? 'Save password' : setup ? 'Create account and sign in' : 'Sign in'}
    </button>
    {#if mode === 'login' && app.info?.publicDashboard}
      <a href="#/" class="back">View the public status page</a>
    {/if}
    <p class="ver muted">{app.info?.mode === 'hub' ? 'dmr-hub' : 'dmr-edge'} {app.info?.version}</p>
  </form>
</div>

<style>
  .wrap {
    min-height: 100%;
    display: grid;
    place-items: center;
    padding: 24px;
    background:
      repeating-linear-gradient(90deg, transparent 0 39px, var(--line-soft) 39px 40px),
      var(--bg);
  }
  .card {
    width: min(400px, 100%);
    padding: 28px;
    display: flex;
    flex-direction: column;
    gap: 14px;
    box-shadow: var(--shadow);
  }
  .mark {
    color: var(--rx);
  }
  p {
    margin: 0;
    font-size: var(--fs-sm);
  }
  .error {
    color: var(--bad);
    font-weight: 600;
  }
  .big {
    min-height: 42px;
    font-size: var(--fs-md);
  }
  .back {
    font-size: var(--fs-sm);
    text-align: center;
  }
  .ver {
    font-size: var(--fs-xs);
    text-align: center;
  }
</style>
