<script lang="ts">
  import Icon from './Icon.svelte';
  import { app, setTheme, can } from '../lib/state.svelte';
  import { audio, startAudio } from '../lib/audio/engine.svelte';
  import { api } from '../lib/api';
  import { pad2 } from '../lib/format';
  import { navigate } from '../lib/router.svelte';

  let { onLogout }: { onLogout: () => void } = $props();

  // Shown on every page: audio for this browser is being dropped or the
  // browser stopped playback after it was on.
  const audioLost = $derived(
    can('viewer') && audio.supported && !audio.running && (audio.stopped || app.now - audio.missedAt < 15000),
  );
  const missing = $derived(app.now - audio.missedAt < 15000);

  const clock = $derived.by(() => {
    const d = new Date(app.now);
    return {
      local: `${pad2(d.getHours())}:${pad2(d.getMinutes())}:${pad2(d.getSeconds())}`,
      utc: `${pad2(d.getUTCHours())}:${pad2(d.getUTCMinutes())}`,
    };
  });

  async function logout() {
    try {
      await api.post('/api/logout');
    } catch {
      /* already gone */
    }
    navigate('/', true);
    onLogout();
  }
</script>

<header class="bar">
  <div class="ident">
    <strong>{app.info?.name}</strong>
    <span class="chip">{app.info?.mode === 'hub' ? 'Hub' : 'Hotspot'}</span>
  </div>
  <div class="links" aria-label="Connection status">
    <span class="link" title="Live event feed">
      <i class="dot" class:on={app.events === 'online'} class:wait={app.events === 'connecting'}></i>
      Events {app.events === 'online' ? 'live' : app.events === 'connecting' ? 'connecting' : 'down'}
    </span>
    {#if can('viewer')}
      <span class="link" title="Audio stream">
        <i class="dot" class:on={audio.link === 'online'} class:wait={audio.link === 'connecting'}></i>
        Audio {audio.link === 'online' ? (audio.running ? 'on' : 'ready') : audio.link === 'connecting' ? 'connecting' : 'down'}
      </span>
    {/if}
  </div>
  <span role="status" aria-live="assertive">
    {#if audioLost}
      <button class="audiolost" class:missing onclick={() => void startAudio()} title="The browser is not playing audio. Click to resume.">
        <Icon name="speaker" size={18} /> {missing ? 'Missing a call' : 'Audio off'} · resume
      </button>
    {/if}
  </span>
  <div class="clock num" aria-label="Local time">
    {clock.local}<small>UTC {clock.utc}</small>
  </div>
  <button
    class="ghost"
    onclick={() => setTheme(app.theme === 'dark' ? 'light' : 'dark')}
    aria-label={app.theme === 'dark' ? 'Switch to light theme' : 'Switch to dark theme'}
    title="Theme"
  >
    <Icon name={app.theme === 'dark' ? 'sun' : 'moon'} />
  </button>
  {#if app.info?.user}
    <span class="who" title="Signed in">{app.info.user.username}<small>{app.info.user.role}</small></span>
    <button class="ghost" onclick={logout} aria-label="Sign out" title="Sign out"><Icon name="logout" /></button>
  {:else}
    <a class="btn" href="#/login"><Icon name="login" /> Sign in</a>
  {/if}
</header>

<style>
  .bar {
    grid-area: bar;
    display: flex;
    align-items: center;
    gap: 14px;
    padding: 0 10px 0 14px;
    border-bottom: 1px solid var(--line-soft);
    background: var(--bg-deep);
    min-width: 0;
  }
  .ident {
    display: flex;
    align-items: center;
    gap: 8px;
    min-width: 0;
    flex: 1;
  }
  .ident strong {
    font-family: var(--font-din);
    font-size: var(--fs-lg);
    white-space: nowrap;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .links {
    display: flex;
    gap: 14px;
    font-size: var(--fs-xs);
    color: var(--muted);
  }
  .link {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }
  .dot.wait {
    background: var(--warn);
  }
  .dot:not(.on):not(.wait) {
    background: var(--bad);
  }
  .audiolost {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    min-height: 32px;
    padding: 4px 12px;
    border-radius: 999px;
    border: 1px solid var(--bad);
    background: color-mix(in srgb, var(--bad) 18%, transparent);
    color: var(--bad);
    font-weight: 700;
    font-size: var(--fs-sm);
    white-space: nowrap;
  }
  .audiolost.missing {
    background: var(--bad);
    color: #fff;
    animation: lostpulse 1s ease-in-out infinite;
  }
  @keyframes lostpulse {
    50% {
      opacity: 0.6;
    }
  }
  @media (prefers-reduced-motion: reduce) {
    .audiolost.missing {
      animation: none;
    }
  }
  .clock {
    font-size: var(--fs-lg);
    display: flex;
    align-items: baseline;
    gap: 6px;
  }
  .clock small {
    font-size: var(--fs-xs);
    color: var(--muted);
  }
  .who {
    display: flex;
    flex-direction: column;
    line-height: 1.1;
    font-size: var(--fs-sm);
    font-weight: 600;
    text-align: right;
  }
  .who small {
    color: var(--muted);
    font-weight: 400;
    font-size: var(--fs-xs);
  }
  @media (max-width: 900px) {
    .links,
    .clock small {
      display: none;
    }
  }
</style>
