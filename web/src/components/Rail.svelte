<script lang="ts">
  import Icon from './Icon.svelte';
  import { app, can, openEmergencies } from '../lib/state.svelte';
  import { route } from '../lib/router.svelte';

  const items = $derived(
    [
      { path: '/', key: '', label: 'Status', icon: 'dashboard', show: true },
      { path: '/console', key: 'console', label: 'Console', icon: 'console', show: can('viewer') },
      { path: '/paging', key: 'paging', label: 'POCSAG', icon: 'bell', show: can('viewer') && (!!app.info?.features.pocsag || app.info?.features.rf === true) },
      { path: '/map', key: 'map', label: 'Map', icon: 'map', show: can('viewer') },
      { path: '/recordings', key: 'recordings', label: 'Calls', icon: 'recordings', show: can('viewer') },
      { path: '/directory', key: 'directory', label: 'Radios', icon: 'directory', show: can('viewer') },
      { path: '/announce', key: 'announce', label: 'Announce', icon: 'speaker', show: can('viewer') },
      { path: '/admin', key: 'admin', label: 'Settings', icon: 'admin', show: can('admin') },
    ].filter((i) => i.show),
  );
  const current = $derived(route.parts[0] ?? '');
  const alarm = $derived(openEmergencies().some((e) => e.state === 'active'));
</script>

<nav class="rail" aria-label="Main">
  <a class="brand" href="#/" title={app.info?.name}>
    <svg viewBox="0 0 32 32" width="30" height="30" aria-hidden="true">
      <path d="M9 22V10M14 25V7M19 21V11M24 18v-4" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
    </svg>
    <span class="sr-only">{app.info?.name}</span>
  </a>
  {#each items as it (it.path)}
    <a href={'#' + it.path} class:active={current === it.key} aria-current={current === it.key ? 'page' : undefined}>
      <Icon name={it.icon} size={26} />
      <span>{it.label}</span>
      {#if it.key === 'map' && alarm}<i class="alarm-dot" aria-label="Active emergency"></i>{/if}
    </a>
  {/each}
</nav>

<style>
  .rail {
    grid-area: rail;
    background: var(--bg-deep);
    border-right: 1px solid var(--line-soft);
    display: flex;
    flex-direction: column;
    align-items: stretch;
    gap: 2px;
    padding: 6px 6px 12px;
    overflow-y: auto;
  }
  .brand {
    color: var(--rx);
    display: grid;
    place-items: center;
    height: 44px;
    margin-bottom: 8px;
  }
  a:not(.brand) {
    position: relative;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 4px;
    padding: 12px 2px 10px;
    min-height: 64px;
    border-radius: var(--r-md);
    color: var(--muted);
    text-decoration: none;
    touch-action: manipulation;
    font-size: var(--fs-sm);
    font-weight: 600;
  }
  a:not(.brand):hover {
    color: var(--text);
    background: var(--hover);
  }
  a.active {
    color: var(--text);
    background: var(--raised);
    box-shadow: inset 3px 0 0 var(--rx);
  }
  .alarm-dot {
    position: absolute;
    top: 6px;
    right: 14px;
    width: 9px;
    height: 9px;
    border-radius: 50%;
    background: var(--emerg);
    animation: blink 1s steps(2) infinite;
  }
  @keyframes blink {
    50% {
      opacity: 0.2;
    }
  }
</style>
