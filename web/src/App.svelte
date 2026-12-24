<script lang="ts">
  import { onMount } from 'svelte';
  import {
    app,
    can,
    loadInfo,
    loadAll,
    loadPublic,
    connectEvents,
    disconnectEvents,
    channels,
    openEmergencies,
  } from './lib/state.svelte';
  import { route, navigate } from './lib/router.svelte';
  import { connectAudio, disconnectAudio, observeChannel, setAlarm } from './lib/audio/engine.svelte';
  import EmergencyBanner from './components/EmergencyBanner.svelte';
  import TopBar from './components/TopBar.svelte';
  import Rail from './components/Rail.svelte';
  import Toasts from './components/Toasts.svelte';
  import Dashboard from './views/Dashboard.svelte';
  import Login from './views/Login.svelte';
  import Console from './views/Console.svelte';
  import Recordings from './views/Recordings.svelte';
  import Announce from './views/Announce.svelte';
  import Paging from './views/Paging.svelte';
  import MapView from './views/MapView.svelte';
  import Directory from './views/Directory.svelte';
  import Admin from './views/Admin.svelte';

  let booting = $state(true);

  async function boot() {
    booting = true;
    const info = await loadInfo();
    booting = false;
    if (!info) return;
    // The event socket's permissions are fixed at connect time: reconnect after any auth change.
    disconnectEvents();
    if (info.setupRequired) {
      navigate('/setup', true);
      return;
    }
    if (info.user?.mustChangePassword) {
      disconnectAudio();
      navigate('/password', true);
      return;
    }
    if (info.user) {
      await loadAll();
      connectEvents();
      connectAudio();
      if (route.path === '/login' || route.path === '/setup' || route.path === '/password') navigate('/', true);
    } else {
      disconnectAudio();
      if (info.publicDashboard) {
        await loadPublic();
        connectEvents();
        if (route.path !== '/' && route.path !== '/login') navigate('/', true);
      } else {
        disconnectEvents();
        navigate('/login', true);
      }
    }
  }

  onMount(() => {
    void boot();
  });

  // Session lost elsewhere (401) -> back to sign-in.
  $effect(() => {
    if (app.info && !app.info.user && !app.info.setupRequired && !app.info.publicDashboard && route.path !== '/login') {
      disconnectAudio();
      navigate('/login', true);
    }
  });

  // Let the PTT machine leave HANG as soon as the channel drops.
  $effect(() => {
    for (const c of channels.values()) observeChannel(c.id, c.state);
  });

  const emergencyOpen = $derived(openEmergencies());
  const alarmActive = $derived(emergencyOpen.some((e) => e.state === 'active'));
  $effect(() => {
    setAlarm(alarmActive && can('viewer'));
  });

  const view = $derived.by(() => {
    const p = route.parts[0] ?? '';
    const info = app.info;
    if (!info) return 'none';
    if (info.user?.mustChangePassword) return 'password';
    if (p === 'setup') return info.setupRequired ? 'setup' : 'dashboard';
    if (p === 'login') return 'login';
    if (!info.user) return info.publicDashboard ? 'dashboard' : 'login';
    switch (p) {
      case '':
        return 'dashboard';
      case 'console':
        return 'console';
      case 'recordings':
        return 'recordings';
      case 'map':
        return 'map';
      case 'announce':
        return 'announce';
      case 'paging':
        return 'paging';
      case 'directory':
        return 'directory';
      case 'admin':
        return can('admin') ? 'admin' : 'forbidden';
      default:
        return 'notfound';
    }
  });

  const chrome = $derived(view !== 'login' && view !== 'setup' && view !== 'password' && view !== 'none');
</script>

{#if booting && !app.info}
  <div class="splash" aria-busy="true">
    <div class="splash-mark" aria-hidden="true"></div>
    <p>Connecting to the dispatch server</p>
  </div>
{:else if !app.info}
  <div class="splash">
    <h1>Server unreachable</h1>
    <p class="muted">{app.infoError || 'The dispatch server did not answer.'} Check the network link to the node, then retry.</p>
    <button class="primary" onclick={boot}>Retry</button>
  </div>
{:else}
  <div class="shell" class:bare={!chrome}>
    {#if can('viewer') && emergencyOpen.length}
      <EmergencyBanner list={emergencyOpen} />
    {/if}
    {#if chrome}
      <Rail />
      <TopBar onLogout={boot} />
    {/if}
    <main id="main" tabindex="-1">
      {#if view === 'dashboard'}
        <Dashboard />
      {:else if view === 'login'}
        <Login mode="login" onDone={boot} />
      {:else if view === 'setup'}
        <Login mode="setup" onDone={boot} />
      {:else if view === 'password'}
        <Login mode="password" onDone={boot} />
      {:else if view === 'console'}
        <Console />
      {:else if view === 'recordings'}
        <Recordings />
      {:else if view === 'announce'}
        <Announce />
      {:else if view === 'paging'}
        <Paging />
      {:else if view === 'map'}
        <MapView />
      {:else if view === 'directory'}
        <Directory />
      {:else if view === 'admin'}
        <Admin />
      {:else if view === 'forbidden'}
        <div class="empty">This area is for administrators. Sign in with an admin account to change settings.</div>
      {:else}
        <div class="empty">Nothing here. <a href="#/">Go to the dashboard</a>.</div>
      {/if}
    </main>
  </div>
{/if}
<Toasts />

<style>
  .shell {
    display: grid;
    grid-template-columns: var(--rail) minmax(0, 1fr);
    grid-template-rows: auto var(--bar) minmax(0, 1fr);
    grid-template-areas:
      'banner banner'
      'rail bar'
      'rail main';
    height: 100vh;
    height: 100dvh;
  }
  .shell.bare {
    grid-template-columns: minmax(0, 1fr);
    grid-template-rows: auto minmax(0, 1fr);
    grid-template-areas: 'banner' 'main';
  }
  main {
    position: relative;
    grid-area: main;
    overflow: auto;
    min-width: 0;
    outline: none;
  }
  .splash {
    height: 100vh;
    display: grid;
    place-content: center;
    justify-items: center;
    gap: 14px;
    text-align: center;
    padding: 24px;
  }
  .splash p {
    max-width: 46ch;
    margin: 0;
  }
  .splash-mark {
    width: 44px;
    height: 44px;
    border-radius: 50%;
    border: 3px solid var(--line);
    border-top-color: var(--rx);
    animation: spin 0.9s linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
</style>
