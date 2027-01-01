<script lang="ts">
  import Icon from '../../components/Icon.svelte';
  import ConfigField from '../../components/ConfigField.svelte';
  import PairHotspot from '../../components/PairHotspot.svelte';
  import PairHub from '../../components/PairHub.svelte';
  import { api } from '../../lib/api';
  import { app, toast } from '../../lib/state.svelte';
  import { sectionsFor, type Field } from '../../lib/configSchema';
  import type { WifiNetwork, WifiStatus } from '../../lib/types';

  type Cfg = Record<string, Record<string, unknown>>;
  let cfg = $state<Cfg | null>(null);
  let original = $state('');
  let saving = $state(false);
  let restartRequired = $state(false);
  let error = $state('');
  let scan = $state<WifiNetwork[] | null>(null);
  let scanning = $state(false);
  let wifiStatus = $state<WifiStatus | null>(null);

  const sections = $derived(app.info ? sectionsFor(app.info.mode, app.info.features) : []);
  const dirty = $derived(!!cfg && JSON.stringify(cfg) !== original);

  async function load() {
    error = '';
    try {
      const c = await api.get<Cfg>('/api/config');
      if (c.wifi && !Array.isArray(c.wifi.networks)) c.wifi.networks = [];
      if (c.homebrew && !Array.isArray(c.homebrew.peers)) c.homebrew.peers = [];
      if (c.modem && !Array.isArray(c.modemProfiles)) (c as Record<string, unknown>).modemProfiles = [];
      cfg = c;
      original = JSON.stringify(c);
    } catch (e) {
      error = (e as Error).message;
    }
    if (app.info?.mode === 'edge' && app.info.features.wifi !== false) {
      api.get<WifiStatus>('/api/wifi/status').then((s) => (wifiStatus = s)).catch(() => {});
    }
  }
  void load();

  // Connection state of the saved MQTT settings.
  let broker = $state<{ enabled: boolean; connected: boolean; error?: string } | null>(null);
  $effect(() => {
    const poll = () => api.get<typeof broker>('/api/mqtt').then((s) => (broker = s)).catch(() => (broker = null));
    void poll();
    const t = setInterval(poll, 3000);
    return () => clearInterval(t);
  });

  // Talkgroups and announcements have their own pages: left out, so that
  // this copy does not overwrite what was changed there in the meantime.
  function outgoing(c: Cfg): Cfg {
    const { announce: _a, ...rest } = c;
    const { talkgroups: _t, ...dispatch } = rest.dispatch ?? {};
    const out: Cfg = { ...rest, dispatch };
    // The hotspot list changes when one is paired: sent only if edited here.
    if (rest.homebrew && JSON.stringify(rest.homebrew.peers) === JSON.stringify((JSON.parse(original) as Cfg).homebrew?.peers)) {
      const { peers: _p, ...homebrew } = rest.homebrew;
      out.homebrew = homebrew;
    }
    return out;
  }

  // Takes a hotspot that was just paired into the form and keeps other edits.
  async function hotspotPaired(id: number) {
    try {
      const fresh = (await api.get<Cfg>('/api/config')).homebrew.peers as ReturnType<typeof peersList>;
      const peer = fresh.find((p) => p.id === id);
      if (!cfg || !peer) return;
      const list = peersList();
      const i = list.findIndex((p) => p.id === id);
      if (i >= 0) list[i] = { ...peer };
      else list.push({ ...peer });
      const o = JSON.parse(original) as Cfg;
      o.homebrew.peers = fresh;
      original = JSON.stringify(o);
    } catch (e) {
      toast(`Reload the page to see the new hotspot: ${(e as Error).message}`, 'warn');
    }
  }

  function hubPaired(uplink: Record<string, unknown>) {
    if (!cfg) return;
    cfg.uplink = { ...uplink };
    original = JSON.stringify({ ...(JSON.parse(original) as Cfg), uplink });
  }

  async function save() {
    if (!cfg) return;
    saving = true;
    try {
      const r = await api.put<Cfg & { restartRequired?: boolean }>('/api/config', outgoing(cfg));
      const saved = unwrap(r);
      if (saved) cfg = saved;
      original = JSON.stringify(cfg);
      toast(restartRequired ? 'Settings saved. Some changes take effect after a restart.' : 'Settings saved and applied', 'ok');
    } catch (e) {
      toast(`Settings not saved: ${(e as Error).message}`, 'error');
    } finally {
      saving = false;
    }
  }

  // PUT /api/config answers with the saved config, or with
  // {config, restartRequired} when a change needs a restart.
  function unwrap(r: unknown): Cfg | null {
    if (!r || typeof r !== 'object') return null;
    const o = r as Cfg & { restartRequired?: boolean; config?: Cfg };
    if (o.restartRequired) restartRequired = true;
    if (o.config) return o.config;
    const { restartRequired: _rr, ...rest } = o;
    return Object.keys(rest).length ? (rest as Cfg) : null;
  }

  // Modem profiles: named RF settings. Port, baud rate and reset GPIOs belong
  // to the hardware and are not part of a profile.
  interface Profile {
    name: string;
    modem: Record<string, unknown>;
  }
  const HW_KEYS = new Set(['port', 'speed', 'resetPin', 'bootPin']);
  let newProfile = $state('');
  let profileBusy = $state(false);

  function profiles(): Profile[] {
    return (cfg as unknown as { modemProfiles: Profile[] }).modemProfiles;
  }
  function rfOf(m: Record<string, unknown>): Record<string, unknown> {
    return Object.fromEntries(Object.entries(m).filter(([k]) => !HW_KEYS.has(k)));
  }
  const savedModem = $derived(original ? rfOf((JSON.parse(original) as Cfg).modem ?? {}) : {});
  const modemDirty = $derived(!!cfg?.modem && JSON.stringify(rfOf(cfg.modem)) !== JSON.stringify(savedModem));
  function isActive(p: Profile): boolean {
    return JSON.stringify(rfOf({ ...savedModem, ...p.modem })) === JSON.stringify(savedModem);
  }
  function mhz(v: unknown): string {
    return (Number(v) / 1e6).toFixed(4).replace(/0{1,2}$/, '');
  }
  function summary(m: Record<string, unknown>): string {
    const parts = [m.rxFrequency === m.txFrequency ? `${mhz(m.rxFrequency)} MHz` : `RX ${mhz(m.rxFrequency)} / TX ${mhz(m.txFrequency)} MHz`];
    if (m.rxOffset || m.txOffset) parts.push(`offset ${m.rxOffset ?? 0}/${m.txOffset ?? 0} Hz`);
    parts.push(`CC ${m.colorCode}`, `RF ${m.rfLevel} %`, `sync ${m.txSync ?? 'auto'}`);
    if (m.duplex) parts.push('duplex');
    return parts.join(' · ');
  }

  // Writes a change to the profile list on top of the saved config, so other
  // unsaved edits on this page stay unsaved.
  async function commitProfiles(mutate: (list: Profile[]) => void, done: string) {
    profileBusy = true;
    try {
      const base = JSON.parse(original) as Cfg & { modemProfiles: Profile[] };
      base.modemProfiles = base.modemProfiles ?? [];
      mutate(base.modemProfiles);
      const saved = unwrap(await api.put('/api/config', outgoing(base))) as (Cfg & { modemProfiles: Profile[] }) | null;
      const list = saved?.modemProfiles ?? base.modemProfiles;
      original = JSON.stringify({ ...base, ...(saved ?? {}) });
      (cfg as unknown as { modemProfiles: Profile[] }).modemProfiles = structuredClone(list);
      toast(done, 'ok');
      return true;
    } catch (e) {
      toast(`Profile not saved: ${(e as Error).message}`, 'error');
      return false;
    } finally {
      profileBusy = false;
    }
  }

  async function saveProfile() {
    const name = newProfile.trim();
    if (!name || !cfg) return;
    const exists = profiles().some((p) => p.name.toLowerCase() === name.toLowerCase());
    if (exists && !confirm(`Replace profile "${name}" with the settings shown above?`)) return;
    const modem = rfOf($state.snapshot(cfg.modem) as Record<string, unknown>);
    const ok = await commitProfiles((list) => {
      const i = list.findIndex((p) => p.name.toLowerCase() === name.toLowerCase());
      if (i >= 0) list[i] = { name: list[i].name, modem };
      else list.push({ name, modem });
    }, exists ? `Profile "${name}" updated` : `Profile "${name}" saved`);
    if (ok) newProfile = '';
  }

  async function updateProfile(p: Profile) {
    if (!cfg || !confirm(`Overwrite profile "${p.name}" with the settings shown above?`)) return;
    const modem = rfOf($state.snapshot(cfg.modem) as Record<string, unknown>);
    await commitProfiles((list) => {
      const i = list.findIndex((x) => x.name === p.name);
      if (i >= 0) list[i] = { name: p.name, modem };
    }, `Profile "${p.name}" updated`);
  }

  async function renameProfile(p: Profile) {
    const name = prompt('New name for the profile', p.name)?.trim();
    if (!name || name === p.name) return;
    await commitProfiles((list) => {
      const i = list.findIndex((x) => x.name === p.name);
      if (i >= 0) list[i] = { ...list[i], name };
    }, `Profile renamed to "${name}"`);
  }

  async function deleteProfile(p: Profile) {
    if (!confirm(`Delete profile "${p.name}"? The current modem settings stay as they are.`)) return;
    await commitProfiles((list) => {
      const i = list.findIndex((x) => x.name === p.name);
      if (i >= 0) list.splice(i, 1);
    }, `Profile "${p.name}" deleted`);
  }

  async function applyProfile(p: Profile) {
    if (!cfg) return;
    if (modemDirty && !confirm('The modem settings have unsaved changes. Switch anyway and discard them?')) return;
    profileBusy = true;
    try {
      const saved = unwrap(await api.post('/api/modem/profile', { name: p.name }));
      if (saved) {
        const base = JSON.parse(original) as Cfg;
        base.modem = saved.modem;
        base.modemProfiles = saved.modemProfiles;
        original = JSON.stringify(base);
        cfg.modem = structuredClone(saved.modem);
        cfg.modemProfiles = structuredClone(saved.modemProfiles);
      }
      toast(`Switched to "${p.name}". The modem restarts.`, 'ok');
    } catch (e) {
      toast(`Switch failed: ${(e as Error).message}`, 'error');
    } finally {
      profileBusy = false;
    }
  }

  // Automatic RX tuning status (edge with modem).
  interface TuneStatus {
    enabled: boolean;
    followTx: boolean;
    state: string;
    bestOffset: number;
    liveOffset: number;
    step: number;
    offsets: { offset: number; ber: number; calls: number; frames: number }[];
    history: string[];
    error?: string;
    pending?: number;
    searchDone?: number;
    searchTotal?: number;
  }
  let tune = $state<TuneStatus | null>(null);

  // Hat firmware (edge): name and whether it receives direct-mode timeslot 1.
  let hat = $state<{ description?: string; slot1?: boolean; warning?: string } | null>(null);
  $effect(() => {
    if (!cfg?.modem) return;
    api
      .get<{ modem?: { description?: string; slot1?: boolean; warning?: string } }>('/api/system')
      .then((s) => (hat = s.modem ?? null))
      .catch(() => (hat = null));
  });

  async function pollTune() {
    if (!cfg?.modem) return;
    try {
      const t = await api.get<TuneStatus>('/api/modem/autotune');
      tune = t;
      // The tuner saved a better offset: show it, unless the modem fields
      // are being edited right now.
      const saved = JSON.parse(original) as Cfg;
      if (t.enabled && saved.modem && saved.modem.rxOffset !== t.bestOffset && !modemDirty) {
        const c = await api.get<Cfg>('/api/config');
        saved.modem = c.modem;
        original = JSON.stringify(saved);
        cfg.modem = structuredClone(c.modem);
      }
    } catch {
      tune = null;
    }
  }
  $effect(() => {
    if (!cfg?.modem) return;
    void pollTune();
    const id = setInterval(pollTune, 5000);
    return () => clearInterval(id);
  });

  async function resetTune() {
    if (!confirm('Forget the measurements and start tuning again from the saved RX offset?')) return;
    try {
      tune = await api.post<TuneStatus>('/api/modem/autotune/reset');
    } catch (e) {
      toast(`Reset failed: ${(e as Error).message}`, 'error');
    }
  }

  async function searchTune() {
    try {
      tune = await api.post<TuneStatus>('/api/modem/autotune/search');
    } catch (e) {
      toast(`Search failed: ${(e as Error).message}`, 'error');
    }
  }

  const TUNE_STATE: Record<string, string> = {
    search: 'Searching for the radio frequency',
    off: 'Off',
    waiting: 'Waiting for the first received call',
    measure: 'Measuring the current offset',
    probe: 'Trying a neighbouring offset',
    settled: 'Settled',
  };
  function hz(v: number): string {
    return `${v > 0 ? '+' : ''}${v} Hz`;
  }

  async function restart() {
    if (!confirm('Restart the dispatch service now? Ongoing calls will drop.')) return;
    try {
      await api.post('/api/system/restart');
      toast('Restarting. The page reconnects automatically.', 'info');
      restartRequired = false;
    } catch (e) {
      toast(`Restart failed: ${(e as Error).message}`, 'error');
    }
  }

  async function doScan() {
    scanning = true;
    try {
      scan = (await api.get<WifiNetwork[]>('/api/wifi/scan')).sort((a, b) => b.signal - a.signal);
    } catch (e) {
      toast(`Scan failed: ${(e as Error).message}`, 'error');
    } finally {
      scanning = false;
    }
  }

  function networks(): { ssid: string; psk: string; priority: number }[] {
    return (cfg!.wifi as { networks: { ssid: string; psk: string; priority: number }[] }).networks;
  }
  function addNetwork(ssid = '') {
    const n = networks();
    if (ssid && n.some((x) => x.ssid === ssid)) return;
    n.push({ ssid, psk: '', priority: n.length ? Math.max(...n.map((x) => x.priority)) + 1 : 0 });
  }

  // Enhanced Privacy keys (dispatch.privacyKeys). The server never sends a
  // key back: stored ones come as set=true with an empty key, which keeps
  // them on save; typing a new key replaces it.
  interface PrivKey {
    id: number;
    name: string;
    key: string;
    set: boolean;
  }
  function privKeys(): PrivKey[] {
    const d = cfg!.dispatch as { privacyKeys?: PrivKey[] };
    if (!Array.isArray(d.privacyKeys)) d.privacyKeys = [];
    return d.privacyKeys;
  }
  function addPrivKey() {
    const used = new Set(privKeys().map((k) => k.id));
    let id = 1;
    while (used.has(id) && id < 255) id++;
    privKeys().push({ id, name: '', key: '', set: false });
  }
  function keyHexOk(k: PrivKey): boolean {
    const h = k.key.replace(/[\s:-]/g, '').replace(/^0x/i, '');
    return (k.set && h === '') || /^[0-9a-fA-F]{10}$/.test(h);
  }

  // Paging frequencies and the pager address book (paging.*).
  interface PagingFreq {
    name: string;
    frequency: number;
  }
  interface PagerEntry {
    name: string;
    ric: number;
    kind: 'alpha' | 'numeric' | 'tone';
    function: number;
    frequency: number;
  }
  function paging(): { frequencies: PagingFreq[]; pagers: PagerEntry[] } {
    const p = cfg!.paging as { frequencies?: PagingFreq[]; pagers?: PagerEntry[] };
    if (!Array.isArray(p.frequencies)) p.frequencies = [];
    if (!Array.isArray(p.pagers)) p.pagers = [];
    return p as { frequencies: PagingFreq[]; pagers: PagerEntry[] };
  }
  function addPagingFreq() {
    const f = paging().frequencies;
    const tx = (cfg!.modem as { txFrequency?: number }).txFrequency ?? 0;
    f.push({ name: f.length ? '' : 'Paging', frequency: f.length ? 0 : tx });
  }
  function freqOk(f: PagingFreq): boolean {
    return f.frequency >= 100e6 && f.frequency <= 1000e6 && paging().frequencies.filter((x) => x.frequency === f.frequency).length === 1;
  }
  function pagerOk(p: PagerEntry): boolean {
    return p.name.trim() !== '' && Number.isInteger(p.ric) && p.ric >= 0 && p.ric <= 2097151;
  }
  function setPagerKind(p: PagerEntry, k: PagerEntry['kind']) {
    p.kind = k;
    if (k === 'alpha') p.function = 3;
    if (k === 'numeric') p.function = 0;
  }

  function peersList(): { id: number; password: string; name: string }[] {
    return (cfg!.homebrew as { peers: { id: number; password: string; name: string }[] }).peers;
  }

  // Fields present in the config but not described by the schema still get an editor.
  function extras(key: string, known: Field[]): Field[] {
    const obj = cfg?.[key];
    if (!obj || typeof obj !== 'object') return [];
    const skip = new Set([...known.map((f) => f.key), 'networks', 'peers', 'enhancedPrivacyTxKey', 'pocsagFrequency']);
    return Object.entries(obj)
      .filter(([k, v]) => !skip.has(k) && ['string', 'number', 'boolean'].includes(typeof v))
      .map(([k, v]) => ({
        key: k,
        label: k,
        type: typeof v === 'boolean' ? 'bool' : typeof v === 'number' ? 'number' : 'text',
      }));
  }
</script>

{#if error}
  <div class="empty">Settings could not be loaded: {error}. <button onclick={load}>Retry</button></div>
{:else if !cfg}
  <div class="empty">Loading settings</div>
{:else}
  {#if restartRequired}
    <div class="restart">
      <Icon name="alert" /> Some saved changes need a service restart.
      <button onclick={restart}>Restart now</button>
    </div>
  {/if}
  <div class="savebar" class:dirty>
    <span>{dirty ? 'Unsaved changes' : 'All changes saved'}</span>
    <button class="ghost" disabled={!dirty || saving} onclick={() => (cfg = JSON.parse(original))}>Discard</button>
    <button class="primary" disabled={!dirty || saving} onclick={save}>{saving ? 'Saving' : 'Save and apply'}</button>
  </div>
  <div class="sections">
    {#each sections as s (s.key)}
      {#if cfg[s.key]}
        <section class="panel">
          <header><h2>{s.title}</h2></header>
          {#if s.intro}<p class="intro muted">{s.intro}</p>{/if}
          {#if s.custom === 'profiles'}
            <div class="sub prof">
              <h3>Profiles</h3>
              <p class="muted small">
                Saved RF settings (frequencies, offsets, levels, color code, sync). Switching applies a profile at once and
                restarts the modem. Serial port, baud rate and reset GPIOs are not part of a profile.
              </p>
              {#if profiles().length}
                <ul class="profiles">
                  {#each profiles() as p (p.name)}
                    {@const active = isActive(p)}
                    <li class:active>
                      <div class="pinfo">
                        <strong>{p.name}</strong>
                        {#if active}<span class="chip ok">Active</span>{/if}
                        <span class="muted psum">{summary(p.modem)}</span>
                      </div>
                      <div class="pact">
                        <button class="primary" disabled={profileBusy || (active && !modemDirty)} onclick={() => applyProfile(p)}>
                          <Icon name="radio" size={18} /> {active && !modemDirty ? 'In use' : 'Switch'}
                        </button>
                        <button class="ghost" disabled={profileBusy} onclick={() => updateProfile(p)} title="Overwrite with the settings shown above">Update</button>
                        <button class="ghost" disabled={profileBusy} onclick={() => renameProfile(p)}>Rename</button>
                        <button class="ghost" disabled={profileBusy} onclick={() => deleteProfile(p)} aria-label="Delete profile {p.name}"><Icon name="trash" size={18} /></button>
                      </div>
                    </li>
                  {/each}
                </ul>
              {:else}
                <p class="muted small">No profiles yet.</p>
              {/if}
              <form class="row" onsubmit={(e) => { e.preventDefault(); void saveProfile(); }}>
                <input bind:value={newProfile} placeholder="Profile name, e.g. Site A 450.850" aria-label="New profile name" maxlength="60" />
                <button type="submit" disabled={!newProfile.trim() || profileBusy}><Icon name="plus" size={18} /> Save current as profile</button>
              </form>
            </div>
          {/if}
          {#if s.custom === 'mqtt' && broker?.enabled}
            <p class="intro" role="status">
              {#if broker.connected}<span class="chip ok">Connected</span>{:else}<span class="chip warn">Not connected</span> {broker.error ?? 'Connecting'}{/if}
            </p>
          {/if}
          {#if s.custom === 'profiles' && hat?.description}
            <p class="muted small fwline">
              Hat firmware: {hat.description}{hat.slot1 ? ' (receives timeslot 1 and 2)' : ' (receives timeslot 2 only in direct mode)'}
            </p>
            {#if hat.warning}<p class="warnline"><Icon name="alert" size={18} /> {hat.warning}</p>{/if}
          {/if}
          {#if s.custom === 'profiles' && tune?.enabled}
            <div class="sub prof tune">
              <h3>Automatic tuning</h3>
              <p class="tstate">
                <strong>{TUNE_STATE[tune.state] ?? tune.state}</strong>
                <span class="muted">Best {hz(tune.bestOffset)} · live {hz(tune.liveOffset)}{tune.pending !== undefined && tune.pending !== null ? ` · switching to ${hz(tune.pending)} when the channel is quiet` : ''}</span>
              </p>
              {#if tune.error}<p class="warnline"><Icon name="alert" size={18} /> {tune.error}</p>{/if}
              {#if tune.state === 'search'}
                <p class="searchline">
                  <progress max={tune.searchTotal ?? 1} value={tune.searchDone ?? 0}></progress>
                  <span>Key the radio for 1–2 s every few seconds until a clean call is received. Offset {(tune.searchDone ?? 0) + 1} of {tune.searchTotal}.</span>
                </p>
              {/if}
              {#if tune.offsets.length}
                <table class="grid tgrid">
                  <thead><tr><th>RX offset</th><th>BER</th><th>Calls</th></tr></thead>
                  <tbody>
                    {#each tune.offsets as o (o.offset)}
                      <tr class:best={o.offset === tune.bestOffset}>
                        <td>{hz(o.offset)}{o.offset === tune.bestOffset ? ' (best)' : ''}</td>
                        <td>{o.ber.toFixed(2)} %</td>
                        <td>{o.calls}</td>
                      </tr>
                    {/each}
                  </tbody>
                </table>
              {:else}
                <p class="muted small">Measurements come from received voice calls of at least 0.6 s. About 20–40 calls are needed to settle.</p>
              {/if}
              {#if tune.history.length}
                <ul class="thist muted">
                  {#each tune.history.slice(-5).reverse() as h, i (i)}<li>{h}</li>{/each}
                </ul>
              {/if}
              <div class="row">
                <button class="ghost" onclick={searchTune} disabled={tune.state === 'search'} title="For a radio that is not heard, or only garbled: tries offsets up to ±3.2 kHz">Search wider</button>
                <button class="ghost" onclick={resetTune}>Start over</button>
              </div>
            </div>
          {/if}
          <div class="fields">
            {#each [...s.fields, ...extras(s.key, s.fields)] as f (f.key)}
              <ConfigField field={f} obj={cfg[s.key]} />
            {/each}
          </div>

          {#if s.custom === 'wifi'}
            <div class="sub">
              <h3>Known networks</h3>
              {#if wifiStatus}
                <p class="muted small">
                  <Icon name="wifi" size={18} />
                  {wifiStatus.mode === 'lan' ? 'Connected by LAN cable' : wifiStatus.mode === 'ap' ? `Access point mode (${wifiStatus.ssid})` : `Connected to ${wifiStatus.ssid}`}, {wifiStatus.ip}{wifiStatus.mode !== 'lan' && wifiStatus.signal !== undefined ? `, signal ${wifiStatus.signal} %` : ''}
                </p>
              {/if}
              <table class="grid">
                <thead><tr><th>Network name</th><th>Password</th><th>Priority</th><th></th></tr></thead>
                <tbody>
                  {#each networks() as n, i (i)}
                    <tr>
                      <td><input bind:value={n.ssid} aria-label="Network name" /></td>
                      <td><input type="password" bind:value={n.psk} aria-label="Password for {n.ssid}" autocomplete="new-password" /></td>
                      <td><input type="number" bind:value={n.priority} aria-label="Priority" class="pri" /></td>
                      <td><button class="small ghost" onclick={() => networks().splice(i, 1)} aria-label="Remove {n.ssid}"><Icon name="trash" size={18} /></button></td>
                    </tr>
                  {/each}
                </tbody>
              </table>
              <div class="row">
                <button class="small" onclick={() => addNetwork()}><Icon name="plus" size={18} /> Add network</button>
                <button class="small" onclick={doScan} disabled={scanning}><Icon name="search" size={18} /> {scanning ? 'Scanning' : 'Scan for networks'}</button>
              </div>
              {#if scan}
                <ul class="scan">
                  {#each scan as n (n.ssid)}
                    <li>
                      <span class="bar" style="--s:{n.signal}%" aria-hidden="true"></span>
                      <strong>{n.ssid || '(hidden)'}</strong>
                      <span class="muted">{n.security || 'open'}, {n.signal} %</span>
                      <button class="small" onclick={() => addNetwork(n.ssid)} disabled={!n.ssid}>Use</button>
                    </li>
                  {:else}
                    <li class="muted">No networks found.</li>
                  {/each}
                </ul>
              {/if}
            </div>
          {:else if s.custom === 'privacy'}
            <div class="sub">
              <h3>Enhanced Privacy keys</h3>
              <p class="muted small">
                Motorola Enhanced Privacy (ARC4) keys as programmed in the radios: key ID and the 40-bit key (10 hex digits). Calls
                with a known key ID are decrypted. Stored keys are never shown again; type a new key to replace one.
              </p>
              <table class="grid">
                <thead><tr><th>Key ID</th><th>Name</th><th>Key</th><th></th></tr></thead>
                <tbody>
                  {#each privKeys() as k, i (i)}
                    <tr>
                      <td><input type="number" min="1" max="255" bind:value={k.id} aria-label="Key ID" class="pri" /></td>
                      <td><input bind:value={k.name} aria-label="Key name" placeholder="e.g. Operations" /></td>
                      <td>
                        <input type="password" bind:value={k.key} aria-label="Key for ID {k.id}" autocomplete="new-password" spellcheck="false"
                          placeholder={k.set ? '•••••••••• stored' : '10 hex digits'} class:bad={!keyHexOk(k)} />
                      </td>
                      <td><button class="small ghost" onclick={() => privKeys().splice(i, 1)} aria-label="Remove key {k.id}"><Icon name="trash" size={18} /></button></td>
                    </tr>
                  {/each}
                </tbody>
              </table>
              <div class="row">
                <button class="small" onclick={addPrivKey}><Icon name="plus" size={18} /> Add key</button>
              </div>
              <label class="field txkey">
                <span>Send console and announcement voice</span>
                <select bind:value={(cfg.dispatch as { enhancedPrivacyTxKey: number }).enhancedPrivacyTxKey}>
                  <option value={0}>Clear, or Basic Privacy if enabled above</option>
                  {#each privKeys().filter((k) => k.id >= 1 && k.id <= 255) as k (k.id)}
                    <option value={k.id}>Enhanced Privacy, key ID {k.id}{k.name ? ` (${k.name})` : ''}</option>
                  {/each}
                </select>
              </label>
            </div>
          {:else if s.custom === 'paging'}
            <div class="sub">
              <h3>Paging frequencies</h3>
              <p class="muted small">The first one is the default. Without any, pages go out on the TX frequency. The TX offset is applied.</p>
              <table class="grid ptab">
                <thead><tr><th>Name</th><th>Frequency (MHz)</th><th></th></tr></thead>
                <tbody>
                  {#each paging().frequencies as f, i (i)}
                    <tr>
                      <td><input bind:value={f.name} aria-label="Frequency name" placeholder="e.g. Fire brigade" /></td>
                      <td>
                        <input type="number" step="0.0000125" aria-label="Frequency {f.name} in MHz" class:bad={!freqOk(f)}
                          value={f.frequency ? f.frequency / 1e6 : ''} oninput={(e) => (f.frequency = Math.round(Number((e.currentTarget as HTMLInputElement).value) * 1e6))} />
                      </td>
                      <td>
                        <span class="acts">
                          {#if i === 0}<span class="muted small dflt">Default</span>{:else}<button class="small ghost" onclick={() => { const l = paging().frequencies; l.unshift(...l.splice(i, 1)); }}>Make default</button>{/if}
                          <button class="small ghost" onclick={() => paging().frequencies.splice(i, 1)} aria-label="Remove frequency {f.name}"><Icon name="trash" size={18} /></button>
                        </span>
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
              <div class="row">
                <button class="small" onclick={addPagingFreq}><Icon name="plus" size={18} /> Add frequency</button>
              </div>

              <h3>Pagers</h3>
              <p class="muted small">Pagers operators can pick by name. Operators can still page any other address (RIC).</p>
              <ul class="pagers">
                {#each paging().pagers as p, i (i)}
                  <li>
                    <label class="pf pname"><span>Name</span><input bind:value={p.name} aria-label="Pager name" placeholder="e.g. Duty officer" class:bad={!p.name.trim()} /></label>
                    <label class="pf"><span>RIC</span><input type="number" min="0" max="2097151" bind:value={p.ric} aria-label="RIC of {p.name}" class:bad={!pagerOk(p) && p.name.trim() !== ''} /></label>
                    <button class="small ghost del" onclick={() => paging().pagers.splice(i, 1)} aria-label="Remove pager {p.name}"><Icon name="trash" size={18} /></button>
                    <label class="pf">
                      <span>Type</span>
                      <select value={p.kind} onchange={(e) => setPagerKind(p, (e.currentTarget as HTMLSelectElement).value as PagerEntry['kind'])} aria-label="Type of {p.name}">
                        <option value="alpha">Text</option>
                        <option value="numeric">Numeric</option>
                        <option value="tone">Tone only</option>
                      </select>
                    </label>
                    <label class="pf">
                      <span>Function</span>
                      <select bind:value={p.function} aria-label="Function of {p.name}">
                        {#each [0, 1, 2, 3] as fn (fn)}<option value={fn}>{fn}</option>{/each}
                      </select>
                    </label>
                    <label class="pf pfreq">
                      <span>Frequency</span>
                      <select bind:value={p.frequency} aria-label="Frequency of {p.name}">
                        <option value={0}>Default</option>
                        {#each paging().frequencies.filter((f) => f.frequency) as f (f.frequency)}
                          <option value={f.frequency}>{f.name || (f.frequency / 1e6).toFixed(4) + ' MHz'}</option>
                        {/each}
                      </select>
                    </label>
                  </li>
                {/each}
              </ul>
              <div class="row">
                <button class="small" onclick={() => paging().pagers.push({ name: '', ric: 0, kind: 'alpha', function: 3, frequency: 0 })}><Icon name="plus" size={18} /> Add pager</button>
              </div>
            </div>
          {:else if s.custom === 'uplink'}
            <div class="sub"><PairHub onPaired={hubPaired} /></div>
          {:else if s.custom === 'peers'}
            <div class="sub">
              <h3>Allowed hotspots</h3>
              <PairHotspot onPaired={hotspotPaired} />
              <table class="grid">
                <thead><tr><th>DMR ID</th><th>Name</th><th>Password</th><th></th></tr></thead>
                <tbody>
                  {#each peersList() as p, i (i)}
                    <tr>
                      <td><input type="number" bind:value={p.id} aria-label="Peer ID" /></td>
                      <td><input bind:value={p.name} aria-label="Peer name" /></td>
                      <td><input type="password" bind:value={p.password} aria-label="Peer password" autocomplete="new-password" /></td>
                      <td><button class="small ghost" onclick={() => peersList().splice(i, 1)} aria-label="Remove peer"><Icon name="trash" size={18} /></button></td>
                    </tr>
                  {/each}
                </tbody>
              </table>
              <div class="row">
                <button class="small" onclick={() => peersList().push({ id: 0, name: '', password: '' })}><Icon name="plus" size={18} /> Add by hand</button>
              </div>
            </div>
          {/if}
        </section>
      {/if}
    {/each}
  </div>
{/if}

<style>
  .ptab input {
    width: 100%;
    min-width: 12ch;
  }
  .pagers {
    list-style: none;
    margin: 0 0 4px;
    padding: 0;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .pagers li {
    display: grid;
    grid-template-columns: minmax(0, 1.4fr) minmax(0, 1fr) minmax(0, 1.2fr);
    gap: 8px 10px;
    align-items: end;
    padding: 10px 12px;
    border: 1px solid var(--line-soft);
    border-radius: var(--r-md);
  }
  .pf {
    display: flex;
    flex-direction: column;
    gap: 3px;
    font-size: var(--fs-xs);
    color: var(--muted);
    min-width: 0;
  }
  .pf input,
  .pf select {
    width: 100%;
  }
  .pname {
    grid-column: 1;
  }
  .del {
    justify-self: end;
  }
  .acts {
    display: flex;
    align-items: center;
    gap: 4px;
    white-space: nowrap;
  }
  .dflt {
    padding: 0 10px;
  }
  .savebar {
    position: sticky;
    top: 0;
    z-index: 5;
    display: flex;
    gap: 10px;
    align-items: center;
    justify-content: flex-end;
    padding: 8px 12px;
    background: var(--bg);
    border-bottom: 1px solid var(--line-soft);
    font-size: var(--fs-sm);
    color: var(--muted);
  }
  .savebar.dirty span {
    color: var(--warn);
    font-weight: 600;
  }
  .savebar span {
    margin-right: auto;
  }
  .restart {
    display: flex;
    gap: 10px;
    align-items: center;
    padding: 10px 12px;
    border: 1px solid var(--warn);
    color: var(--warn);
    border-radius: var(--r-md);
    margin-bottom: 10px;
  }
  .sections {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(min(520px, 100%), 1fr));
    gap: var(--gap);
    margin-top: var(--gap);
  }
  .intro {
    margin: 10px 12px 0;
    font-size: var(--fs-sm);
    max-width: 70ch;
  }
  .fields {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(200px, 1fr));
    gap: 12px 16px;
    padding: 12px;
  }
  .sub {
    padding: 0 12px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .sub td input {
    width: 100%;
  }
  .pri {
    width: 70px !important;
  }
  .row {
    display: flex;
    gap: 8px;
  }
  .small {
    font-size: var(--fs-xs);
    display: flex;
    gap: 6px;
    align-items: center;
    margin: 0;
  }
  .prof {
    padding-top: 12px;
    border-bottom: 1px solid var(--line-soft);
  }
  .prof h3 {
    margin: 0;
  }
  .tstate {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
    margin: 0;
  }
  .tgrid td,
  .tgrid th {
    font-variant-numeric: tabular-nums;
  }
  .tgrid tr.best td {
    color: var(--ok);
    font-weight: 600;
  }
  input.bad {
    border-color: var(--bad);
  }
  .txkey {
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-top: 12px;
    max-width: 420px;
    font-size: var(--fs-sm);
  }
  .fwline {
    margin: 0 0 8px;
  }
  .searchline {
    display: flex;
    align-items: center;
    gap: 10px;
    margin: 0;
    font-size: var(--fs-sm);
  }
  .searchline progress {
    flex: 0 0 120px;
    accent-color: var(--tx);
  }
  .thist {
    margin: 0;
    padding-left: 18px;
    font-size: var(--fs-sm);
  }
  .warnline {
    display: flex;
    gap: 8px;
    align-items: center;
    color: var(--warn);
    margin: 0;
  }
  .profiles {
    list-style: none;
    margin: 0;
    padding: 0;
    border: 1px solid var(--line-soft);
    border-radius: var(--r-md);
  }
  .profiles li {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px 12px;
    padding: 10px 12px;
    border-bottom: 1px solid var(--line-soft);
  }
  .profiles li:last-child {
    border-bottom: 0;
  }
  .profiles li.active {
    background: color-mix(in srgb, var(--ok) 8%, transparent);
  }
  .pinfo {
    flex: 1 1 240px;
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px 10px;
  }
  .psum {
    flex-basis: 100%;
    font-size: var(--fs-sm);
    font-variant-numeric: tabular-nums;
  }
  .pact {
    display: flex;
    flex-wrap: wrap;
    gap: 6px;
  }
  .pact button {
    display: flex;
    gap: 6px;
    align-items: center;
  }
  form.row input {
    flex: 1 1 200px;
  }
  form.row {
    flex-wrap: wrap;
  }
  .scan {
    list-style: none;
    margin: 0;
    padding: 0;
    border: 1px solid var(--line-soft);
    border-radius: var(--r-md);
  }
  .scan li {
    display: flex;
    align-items: center;
    gap: 10px;
    padding: 6px 10px;
    border-bottom: 1px solid var(--line-soft);
    font-size: var(--fs-sm);
  }
  .scan li button {
    margin-left: auto;
  }
  .bar {
    width: 40px;
    height: 6px;
    border-radius: 3px;
    background: linear-gradient(90deg, var(--ok) var(--s), var(--line) var(--s));
  }
</style>
