<script>
  import { onMount } from 'svelte';
  import { Button, Input, Badge } from '@chrissnell/chonky-ui';
  import PageHeader from '../components/PageHeader.svelte';
  import OtaActionModal from '../components/aprsota/OtaActionModal.svelte';
  import OtaOpDetailModal from '../components/aprsota/OtaOpDetailModal.svelte';
  import OtaLogbookTab from '../components/aprsota/OtaLogbookTab.svelte';
  import OtaSettingsTab from '../components/aprsota/OtaSettingsTab.svelte';
  import {
    getAprsOtaState,
    sendAprsOtaCommand,
    sendAprsOtaBeacon,
    markAprsOtaRead,
    listAprsOtaQSOs,
    refreshAprsOtaNow,
    listAprsOtaPlans,
    listAprsOtaRecentOps,
    getAprsOtaOpDetail,
  } from '../api/aprsota.js';
  import {
    MAX_APRS_TEXT,
    COMMAND_HELP,
    isRFOnlyCommand,
    sortOps,
    formatMinutesLeft,
    formatOtaDistance,
  } from '../lib/aprsOtaHelpers.js';
  import { aprsOtaStore } from '../lib/stores/aprsOta.svelte.js';
  import { unitsState } from '../lib/settings/units-store.svelte.js';
  import { toasts } from '../lib/stores.js';

  let snap = $state(null);
  let qsos = $state([]);
  let loading = $state(true);
  let sending = $state(false);
  let refreshing = $state(false);
  let beaconing = $state(false);

  // Main tabs: 'on_air' | 'console' | 'logbook' | 'settings'
  let tab = $state('on_air');
  // Sub-views inside On Air when HTTP API token is configured: 'live' | 'plans' | 'recent'
  let onAirSub = $state('live');
  let search = $state('');

  // Plans & Recent ops (HTTP API)
  let plans = $state([]);
  let plansLoaded = $state(false);
  let recentOps = $state([]);
  let recentLoaded = $state(false);

  // Bot console compose
  let cmdText = $state('');
  let cmdVia = $state('is_fallback');
  let viaInitialized = false;

  // Action modal
  let actionOpen = $state(false);
  let actionMode = $state('HOST');
  let actionTarget = $state('');

  // Op detail modal (HTTP API)
  let detailOpen = $state(false);
  let detailLoading = $state(false);
  let detailError = $state('');
  let detailData = $state(null);

  const st = $derived(snap?.state || {
    hosting: false,
    host_description: '',
    chasing: '',
    awaiting_beacon: '',
    chasers: [],
  });
  const cfg = $derived(snap?.config || {
    has_token: false,
    ota_user_id: '',
    api_base_url: 'https://aprsota.org',
    default_via: 'is_fallback',
    auto_beacon: true,
    beacon_id: 0,
  });
  const cooldowns = $derived(snap?.cooldowns || {});
  const feed = $derived(snap?.feed || []);
  const awards = $derived(snap?.awards || []);
  const stats = $derived(snap?.stats || { total: 0, chased: 0, hosted: 0, unique_stations: 0, today: 0 });
  const unreadCount = $derived(snap?.unread_count || 0);

  const filteredOps = $derived.by(() => {
    const sorted = sortOps(snap?.ops || []);
    const q = search.trim().toLowerCase();
    if (!q) return sorted;
    return sorted.filter((op) =>
      String(op.station || '').toLowerCase().includes(q) ||
      String(op.grid || '').toLowerCase().includes(q) ||
      String(op.description || '').toLowerCase().includes(q) ||
      String(op.reference?.code || '').toLowerCase().includes(q)
    );
  });

  const hostRemainingText = $derived.by(() => {
    if (!st.hosting || !st.host_until) return '';
    const mins = Math.max(0, Math.floor((new Date(st.host_until).getTime() - Date.now()) / 60000));
    return formatMinutesLeft(mins);
  });

  const cmdRFOnly = $derived(isRFOnlyCommand(cmdText));
  const cmdLen = $derived(cmdText.trim().length);
  const cmdOver = $derived(cmdLen > MAX_APRS_TEXT);

  async function loadAll(silent = false) {
    try {
      const [s, qResp] = await Promise.all([
        getAprsOtaState(),
        listAprsOtaQSOs().catch(() => null),
      ]);
      snap = s;
      aprsOtaStore.setFromSnapshot(s);
      await markConsoleRead();
      if (!viaInitialized && s?.config?.default_via) {
        cmdVia = s.config.default_via;
        viaInitialized = true;
      }
      if (qResp && Array.isArray(qResp.qsos)) {
        qsos = qResp.qsos;
      }
    } catch (e) {
      if (!silent) {
        toasts.error(e?.message || 'Failed to load APRS OTA state.');
      }
    } finally {
      loading = false;
    }
  }

  // With an API token, ask aprsota.org who is live while the page is on screen.
  // The server answers from cache inside 60 s, so wait a little longer than that.
  const LIVE_REFRESH_MS = 65_000;
  let lastLiveRefresh = 0;

  async function autoRefreshLive() {
    if (!cfg.has_token || document.visibilityState !== 'visible') return;
    if (Date.now() - lastLiveRefresh < LIVE_REFRESH_MS) return;
    lastLiveRefresh = Date.now();
    try {
      const next = await refreshAprsOtaNow();
      if (next) {
        snap = next;
        aprsOtaStore.setFromSnapshot(next);
      }
    } catch {
      // Stay quiet; the next round tries again and Refresh reports errors.
    }
  }

  onMount(() => {
    loadAll().then(autoRefreshLive);
    const timer = setInterval(() => loadAll(true).then(autoRefreshLive), 10_000);
    // Replies that arrived while the window was hidden are read on return.
    const onVisible = () => { markConsoleRead(); autoRefreshLive(); };
    document.addEventListener('visibilitychange', onVisible);
    return () => {
      clearInterval(timer);
      document.removeEventListener('visibilitychange', onVisible);
    };
  });

  // Bot replies count as read whenever the Bot Console is on screen, including
  // ones that arrive while it is already open.
  async function markConsoleRead() {
    if (tab !== 'console' || document.visibilityState !== 'visible') return;
    if (!snap?.unread_count) return;
    try {
      await markAprsOtaRead();
      if (snap) snap = { ...snap, unread_count: 0 };
      aprsOtaStore.setFromSnapshot(snap);
    } catch {
      // Ignore read-mark errors; the next reload tries again.
    }
  }

  function openConsoleTab() {
    tab = 'console';
    return markConsoleRead();
  }

  function openAction(mode, target = '') {
    actionMode = mode;
    actionTarget = target;
    actionOpen = true;
  }

  async function sendBotCommand(text, via = '') {
    if (sending) return false;
    sending = true;
    try {
      await sendAprsOtaCommand({
        text,
        via: via || cfg.default_via || 'is_fallback',
      });
      toasts.success(`Sent to OTA: ${text}`);
      await loadAll(true);
      return true;
    } catch (e) {
      toasts.error(e?.message || 'Failed to send OTA command.');
      return false;
    } finally {
      sending = false;
    }
  }

  async function handleModalSubmit({ text, via }) {
    const ok = await sendBotCommand(text, via);
    if (ok) actionOpen = false;
  }

  async function handleConsoleSend() {
    const text = cmdText.trim();
    if (!text || cmdOver || sending) return;
    const ok = await sendBotCommand(text, cmdRFOnly ? 'rf_only' : cmdVia);
    if (ok) cmdText = '';
  }

  async function handleBeacon(beaconId = 0) {
    beaconing = true;
    try {
      await sendAprsOtaBeacon(beaconId);
      toasts.success('Confirming position beacon transmitted.');
      await loadAll(true);
    } catch (e) {
      toasts.error(e?.message || 'Beacon failed.');
    } finally {
      beaconing = false;
    }
  }

  async function handleRefreshLive() {
    if (cfg.has_token) {
      refreshing = true;
      try {
        const next = await refreshAprsOtaNow();
        snap = next;
        aprsOtaStore.setFromSnapshot(next);
        toasts.success('Live ops refreshed from aprsota.org.');
      } catch (e) {
        toasts.error(e?.message || 'HTTP API refresh failed.');
      } finally {
        refreshing = false;
      }
    } else {
      await sendBotCommand('CQ!');
    }
  }

  async function loadPlans() {
    try {
      const res = await listAprsOtaPlans();
      plans = res?.data || [];
      plansLoaded = true;
    } catch (e) {
      toasts.error(e?.message || 'Failed to load plans.');
    }
  }

  async function loadRecent() {
    try {
      const res = await listAprsOtaRecentOps();
      recentOps = res?.data || [];
      recentLoaded = true;
    } catch (e) {
      toasts.error(e?.message || 'Failed to load recent ops.');
    }
  }

  async function inspectOp(op) {
    if (cfg.has_token && op.number) {
      detailOpen = true;
      detailLoading = true;
      detailError = '';
      detailData = null;
      try {
        detailData = await getAprsOtaOpDetail(op.callsign || op.station, op.number);
      } catch (e) {
        detailError = e?.message || 'Failed to load op detail.';
      } finally {
        detailLoading = false;
      }
    } else {
      await sendBotCommand(`INFO! ${op.station}`);
      await openConsoleTab();
    }
  }

  // Keeps the Bot Console on its newest entry: jumps there when the tab is
  // opened, then follows new entries unless the operator has scrolled up to
  // read. Their own outbound command always jumps down.
  function stickToBottom(node, initial) {
    let atBottom = true;
    let lastId = initial?.id;
    const toBottom = () => { node.scrollTop = node.scrollHeight; };
    const onScroll = () => {
      atBottom = node.scrollHeight - node.scrollTop - node.clientHeight < 40;
    };
    node.addEventListener('scroll', onScroll, { passive: true });
    toBottom();
    return {
      update(latest) {
        // Each snapshot reload passes a new object; only a new entry scrolls.
        if (latest?.id === lastId) return;
        lastId = latest?.id;
        if (atBottom || latest?.kind === 'out') toBottom();
      },
      destroy() { node.removeEventListener('scroll', onScroll); },
    };
  }

  function focusOnMap(op) {
    if (op.lat == null || op.lon == null) return;
    window.location.hash = `#/map?focus=${encodeURIComponent(op.station)}&lat=${op.lat}&lon=${op.lon}`;
  }

  function fmtTime(iso) {
    if (!iso) return '';
    return new Date(iso).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  }

  function fmtDateTime(iso) {
    if (!iso) return '—';
    return new Date(iso).toLocaleString();
  }
</script>

<div class="ota-page">
  <PageHeader title="APRS OTA">
    {#snippet actions()}
      <div class="hdr-right">
        {#if st.hosting}
          <Badge variant="success">On Air · {hostRemainingText}</Badge>
        {:else if st.chasing}
          <Badge variant="primary">Chasing {st.chasing}</Badge>
        {:else}
          <Badge variant="secondary">Standby</Badge>
        {/if}
        <a class="handbook-link" href="https://aprsota.org/handbook" target="_blank" rel="noopener">
          Handbook ↗
        </a>
      </div>
    {/snippet}
  </PageHeader>

  {#if st.awaiting_beacon}
    <div class="beacon-banner">
      <div class="beacon-copy">
        <strong>Confirming beacon requested ({st.awaiting_beacon})</strong>
        <span>
          {#if st.awaiting_beacon === 'HOST'}
            The OTA bot is waiting for your RF position report within 5 minutes to go on the air.
          {:else}
            The OTA bot is waiting for your position report within 5 minutes to relay your chase.
          {/if}
        </span>
      </div>
      <Button variant="primary" size="sm" disabled={beaconing} onclick={() => handleBeacon(0)}>
        {beaconing ? 'Sending…' : 'Send Confirming Beacon'}
      </Button>
    </div>
  {/if}

  <div class="hero-strip">
    {#if !st.hosting}
      <Button variant="primary" title={COMMAND_HELP.HOST} onclick={() => openAction('HOST')} disabled={sending}>
        Host an Op
      </Button>
      <Button onclick={() => handleBeacon(0)} disabled={beaconing}>
        {beaconing ? 'Beaconing…' : 'Send Beacon'}
      </Button>
      <Button
        title={COMMAND_HELP.PING}
        onclick={() => sendBotCommand('PING')}
        disabled={sending || Boolean(cooldowns.PING)}
      >
        {cooldowns.PING ? `Ping (${cooldowns.PING}s)` : 'Ping Bot'}
      </Button>
      <Button
        title={COMMAND_HELP.CQ}
        onclick={() => sendBotCommand('CQ!')}
        disabled={sending || Boolean(cooldowns.CQ)}
      >
        {cooldowns.CQ ? `CQ! (${cooldowns.CQ}s)` : 'CQ! (RF)'}
      </Button>
    {:else}
      <div class="hosting-summary">
        <strong>Hosting {snap?.our_call || ''}</strong>
        {#if st.host_description}
          <span class="muted">· {st.host_description}</span>
        {/if}
      </div>
      <Button
        size="sm"
        title={COMMAND_HELP.STAY}
        onclick={() => sendBotCommand('STAY')}
        disabled={sending || Boolean(cooldowns.STAY)}
      >
        {cooldowns.STAY ? `+30m (${cooldowns.STAY}s)` : '+30m (STAY)'}
      </Button>
      <Button
        size="sm"
        title={COMMAND_HELP.CHASERS}
        onclick={() => sendBotCommand('CHASERS!')}
        disabled={sending || Boolean(cooldowns.CHASERS)}
      >
        {cooldowns.CHASERS ? `Chasers (${cooldowns.CHASERS}s)` : 'Refresh Chasers'}
      </Button>
      <Button size="sm" title={COMMAND_HELP.BLAST} onclick={() => openAction('BLAST')} disabled={sending}>
        Blast
      </Button>
      <Button size="sm" variant="danger" title={COMMAND_HELP.DONE} onclick={() => openAction('DONE')} disabled={sending}>
        End Op
      </Button>
    {/if}
  </div>

  {#if st.hosting && st.chasers && st.chasers.length > 0}
    <div class="chasers-card">
      <div class="chasers-hdr">
        <strong>Waiting on Your QSL ({st.chasers.length})</strong>
        <span class="muted">Longest waiting first</span>
      </div>
      <div class="chasers-list">
        {#each st.chasers as chaser}
          <div class="chaser-chip">
            <span class="chaser-call">{chaser}</span>
            <Button size="sm" variant="primary" onclick={() => openAction('QSL', chaser)}>
              QSL
            </Button>
          </div>
        {/each}
      </div>
    </div>
  {/if}

  <div class="tab-bar" role="tablist">
    <button class="tab-btn" class:active={tab === 'on_air'} onclick={() => { tab = 'on_air'; }}>
      On Air ({filteredOps.length})
    </button>
    <button class="tab-btn" class:active={tab === 'console'} onclick={openConsoleTab}>
      Bot Console
      {#if unreadCount > 0}
        <span class="unread-pill">{unreadCount}</span>
      {/if}
    </button>
    <button class="tab-btn" class:active={tab === 'logbook'} onclick={() => { tab = 'logbook'; }}>
      Logbook ({qsos.length})
    </button>
    <button class="tab-btn" class:active={tab === 'settings'} onclick={() => { tab = 'settings'; }}>
      Settings
    </button>
  </div>

  {#if tab === 'on_air'}
    <div class="on-air-tab">
      {#if cfg.has_token}
        <div class="sub-pills">
          <button class="pill-btn" class:active={onAirSub === 'live'} onclick={() => { onAirSub = 'live'; }}>
            Live Now ({filteredOps.length})
          </button>
          <button
            class="pill-btn"
            class:active={onAirSub === 'plans'}
            onclick={() => { onAirSub = 'plans'; if (!plansLoaded) loadPlans(); }}
          >
            Upcoming Plans
          </button>
          <button
            class="pill-btn"
            class:active={onAirSub === 'recent'}
            onclick={() => { onAirSub = 'recent'; if (!recentLoaded) loadRecent(); }}
          >
            Recently Completed
          </button>
        </div>
      {/if}

      {#if onAirSub === 'live'}
        <div class="toolbar">
          <div class="search-wrap">
            <Input bind:value={search} placeholder="Filter callsign, grid, description, POTA/SOTA…" />
          </div>
          <div class="toolbar-right">
            {#if snap?.ops_updated_at}
              <span class="muted">
                Updated {fmtTime(snap.ops_updated_at)} ({snap.ops_source})
              </span>
            {/if}
            <Button
              size="sm"
              variant="primary"
              onclick={handleRefreshLive}
              disabled={refreshing || sending || (!cfg.has_token && Boolean(cooldowns.CQ))}
            >
              {refreshing ? 'Refreshing…' : cfg.has_token ? 'Refresh' : (cooldowns.CQ ? `CQ! (${cooldowns.CQ}s)` : 'CQ!')}
            </Button>
            {#if cfg.has_token}
              <Button
                size="sm"
                onclick={() => sendBotCommand('CQ!')}
                disabled={sending || Boolean(cooldowns.CQ)}
              >
                {cooldowns.CQ ? `CQ! (${cooldowns.CQ}s)` : 'CQ! (RF)'}
              </Button>
            {/if}
          </div>
        </div>

        {#if loading && !snap}
          <div class="empty-state">Loading APRS OTA…</div>
        {:else if filteredOps.length === 0}
          <div class="empty-state">
            <p>No ops on the air right now.</p>
            <p class="muted">
              Click <strong>{cfg.has_token ? 'Refresh' : 'CQ!'}</strong> to query
              {cfg.has_token ? 'aprsota.org' : 'the OTA bot over APRS'}, or start your own op with <strong>Host an Op</strong>.
            </p>
          </div>
        {:else}
          <div class="ops-grid">
            {#each filteredOps as op}
              <article class="op-card" class:chasing={op.chasing_this} class:worked={op.worked}>
                <div class="op-top">
                  <div class="op-title-row">
                    <strong class="op-station">{op.station}</strong>
                    {#if op.worked}
                      <Badge variant="success">Worked</Badge>
                    {:else if op.chasing_this}
                      <Badge variant="primary">Chasing</Badge>
                    {/if}
                  </div>
                  <span class="time-pill">{formatMinutesLeft(op.minutes_left)}</span>
                </div>

                <div class="op-meta">
                  {#if op.grid}<span class="tag">{op.grid}</span>{/if}
                  {#if op.distance_km != null}
                    <span class="tag">{formatOtaDistance(op.distance_km, unitsState.system)}</span>
                  {/if}
                  {#if op.reference}
                    <span class="tag accent">{op.reference.kind.toUpperCase()} {op.reference.code}</span>
                  {/if}
                  {#if op.water}<span class="tag">{op.water.name}</span>{/if}
                  {#if op.country}<span class="tag">{op.country.code}</span>{/if}
                  {#if op.qsos != null}
                    <span class="tag">{op.qsos} QSOs</span>
                  {/if}
                  {#if op.points != null}
                    <span class="tag">{op.points} pts</span>
                  {/if}
                </div>

                {#if op.description}
                  <p class="op-desc">{op.description}</p>
                {/if}

                <div class="op-actions">
                  <Button
                    size="sm"
                    variant={op.worked ? 'secondary' : 'primary'}
                    onclick={() => openAction('CHASE', op.station)}
                  >
                    {op.worked ? 'Chase Again' : 'Chase'}
                  </Button>
                  <Button size="sm" onclick={() => inspectOp(op)}>Info</Button>
                  {#if op.lat != null && op.lon != null}
                    <Button size="sm" onclick={() => focusOnMap(op)}>Map</Button>
                  {/if}
                  <a
                    class="ext-link"
                    href={op.url || `https://aprsota.org/${op.callsign}`}
                    target="_blank"
                    rel="noopener"
                  >
                    Web ↗
                  </a>
                </div>
              </article>
            {/each}
          </div>
        {/if}
      {:else if onAirSub === 'plans'}
        <div class="toolbar">
          <span class="muted">Upcoming planned activations</span>
          <Button size="sm" onclick={loadPlans}>Refresh Plans</Button>
        </div>
        {#if plans.length === 0}
          <div class="empty-state">No upcoming planned ops found.</div>
        {:else}
          <div class="ops-grid">
            {#each plans as p}
              <article class="op-card">
                <div class="op-top">
                  <strong class="op-station">{p.station || p.callsign}</strong>
                  <span class="time-pill">{fmtDateTime(p.starts_at)}</span>
                </div>
                {#if p.description}<p class="op-desc">{p.description}</p>{/if}
                <div class="op-actions">
                  <a class="ext-link" href={p.url} target="_blank" rel="noopener">View on aprsota.org ↗</a>
                </div>
              </article>
            {/each}
          </div>
        {/if}
      {:else}
        <div class="toolbar">
          <span class="muted">Recently completed activations</span>
          <Button size="sm" onclick={loadRecent}>Refresh Recent</Button>
        </div>
        {#if recentOps.length === 0}
          <div class="empty-state">No recently completed ops found.</div>
        {:else}
          <div class="ops-grid">
            {#each recentOps as op}
              <article class="op-card">
                <div class="op-top">
                  <strong class="op-station">{op.station}</strong>
                  <span class="time-pill">{fmtDateTime(op.ended_at)}</span>
                </div>
                <div class="op-meta">
                  {#if op.grid}<span class="tag">{op.grid}</span>{/if}
                  {#if op.qsos != null}<span class="tag">{op.qsos} QSOs</span>{/if}
                  {#if op.points != null}<span class="tag">{op.points} pts</span>{/if}
                </div>
                {#if op.description}<p class="op-desc">{op.description}</p>{/if}
                <div class="op-actions">
                  <Button size="sm" onclick={() => inspectOp(op)}>Details</Button>
                  {#if op.url}
                    <a class="ext-link" href={op.url} target="_blank" rel="noopener">Web ↗</a>
                  {/if}
                </div>
              </article>
            {/each}
          </div>
        {/if}
      {/if}
    </div>
  {:else if tab === 'console'}
    <div class="console-tab">
      <div class="quick-cmds">
        {#each ['PING', 'CQ!', 'TIME!'] as qcmd}
          {@const base = qcmd.replace('!', '')}
          <Button
            size="sm"
            title={COMMAND_HELP[base]}
            disabled={sending || Boolean(cooldowns[base])}
            onclick={() => sendBotCommand(qcmd)}
          >
            {cooldowns[base] ? `${qcmd} (${cooldowns[base]}s)` : qcmd}
          </Button>
        {/each}
        <Button size="sm" title={COMMAND_HELP.PLAN} disabled={sending} onclick={() => openAction('PLAN')}>PLAN</Button>
        <Button size="sm" title={COMMAND_HELP.BLAST} disabled={sending} onclick={() => openAction('BLAST')}>BLAST</Button>
      </div>

      <div class="feed-box" use:stickToBottom={feed.at(-1)}>
        {#if feed.length === 0}
          <div class="empty-state">
            No messages with the OTA bot yet. Try sending <code>PING</code> or <code>CQ!</code>.
          </div>
        {:else}
          {#each feed as entry}
            {#if entry.kind === 'note'}
              <div class="feed-note">
                <span>{entry.text}</span>
                <span class="feed-time">{fmtTime(entry.created_at)}</span>
              </div>
            {:else if entry.kind === 'data'}
              <div class="feed-data">
                <code>{entry.text}</code>
                <span class="feed-time">{fmtTime(entry.created_at)}</span>
              </div>
            {:else}
              <div class="feed-row" class:out={entry.kind === 'out'}>
                <div class="bubble" class:out={entry.kind === 'out'}>
                  <div class="bubble-text">{entry.text}</div>
                  <div class="bubble-meta">
                    <span>{fmtTime(entry.created_at)}</span>
                    {#if entry.via}<span>· {entry.via}</span>{/if}
                  </div>
                </div>
              </div>
            {/if}
          {/each}
        {/if}
      </div>

      <div class="compose-bar">
        <div class="compose-input">
          <Input
            bind:value={cmdText}
            placeholder="Command to OTA (e.g. CQ!, INFO K0TFU, CHASE K0TFU-6 hello)"
            onkeydown={(e) => { if (e.key === 'Enter') handleConsoleSend(); }}
          />
          <span class="char-count" class:over={cmdOver}>{cmdLen}/{MAX_APRS_TEXT}</span>
        </div>
        <select
          class="via-select"
          value={cmdRFOnly ? 'rf_only' : cmdVia}
          disabled={cmdRFOnly}
          onchange={(e) => { cmdVia = e.currentTarget.value; }}
          title={cmdRFOnly ? 'HOST and QSL require RF' : 'Outbound transport'}
        >
          <option value="is_fallback">Auto (RF→IS)</option>
          <option value="rf_only">RF only</option>
          <option value="is_only">IS only</option>
          <option value="both">Both</option>
        </select>
        <Button
          variant="primary"
          disabled={sending || !cmdText.trim() || cmdOver}
          onclick={handleConsoleSend}
        >
          {sending ? 'Sending…' : 'Send'}
        </Button>
      </div>
    </div>
  {:else if tab === 'logbook'}
    <OtaLogbookTab
      ourCall={snap?.our_call || ''}
      {qsos}
      {stats}
      {awards}
      hasToken={cfg.has_token}
    />
  {:else}
    <OtaSettingsTab
      ourCall={snap?.our_call || ''}
      config={cfg}
      onupdated={() => loadAll(true)}
    />
  {/if}
</div>

<OtaActionModal
  bind:open={actionOpen}
  mode={actionMode}
  target={actionTarget}
  defaultVia={cfg.default_via}
  {sending}
  onsubmit={handleModalSubmit}
/>

<OtaOpDetailModal
  bind:open={detailOpen}
  loading={detailLoading}
  error={detailError}
  detail={detailData}
  onchase={(station) => openAction('CHASE', station)}
/>

<style>
  .ota-page { display: flex; flex-direction: column; gap: 14px; }
  .hdr-right { display: flex; align-items: center; gap: 10px; }
  .handbook-link { font-size: 12px; }

  .beacon-banner {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    padding: 12px 14px;
    border-radius: 8px;
    background: var(--accent-bg);
    border: 1px solid var(--accent);
  }
  .beacon-copy { display: flex; flex-direction: column; gap: 2px; font-size: 13px; }

  .hero-strip {
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
    padding: 10px 12px;
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
  }
  .hosting-summary { margin-right: auto; font-size: 13px; }

  .chasers-card {
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .chasers-hdr { display: flex; justify-content: space-between; align-items: center; font-size: 13px; }
  .chasers-list { display: flex; flex-wrap: wrap; gap: 8px; }
  .chaser-chip {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    padding: 4px 6px 4px 10px;
    border-radius: 8px;
    background: var(--bg-tertiary);
    border: 1px solid var(--border-color);
  }
  .chaser-call { font-weight: 700; font-size: 13px; }

  .tab-bar {
    display: flex;
    gap: 4px;
    border-bottom: 1px solid var(--border-color);
    overflow-x: auto;
  }
  .tab-btn {
    background: transparent;
    border: none;
    border-bottom: 2px solid transparent;
    color: var(--text-secondary);
    padding: 8px 14px;
    cursor: pointer;
    font-size: 13px;
    font-weight: 500;
    display: inline-flex;
    align-items: center;
    gap: 6px;
    white-space: nowrap;
  }
  .tab-btn:hover { color: var(--text-primary); }
  .tab-btn.active {
    color: var(--accent);
    border-bottom-color: var(--accent);
    font-weight: 600;
  }
  .unread-pill {
    font-size: 11px;
    padding: 0 6px;
    border-radius: 999px;
    background: var(--accent);
    color: var(--bg-primary);
    font-weight: 700;
  }

  .on-air-tab { display: flex; flex-direction: column; gap: 12px; }
  .sub-pills { display: flex; gap: 8px; flex-wrap: wrap; }
  .pill-btn {
    padding: 5px 12px;
    border-radius: 999px;
    border: 1px solid var(--border-color);
    background: var(--bg-secondary);
    color: var(--text-secondary);
    cursor: pointer;
    font-size: 12px;
  }
  .pill-btn.active {
    background: var(--accent-bg);
    color: var(--accent);
    border-color: var(--accent);
    font-weight: 600;
  }

  .toolbar {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 10px;
    flex-wrap: wrap;
  }
  .search-wrap { flex: 1; min-width: 220px; max-width: 380px; }
  .toolbar-right { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }

  .ops-grid {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(290px, 1fr));
    gap: 10px;
  }
  .op-card {
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .op-card.chasing { border-color: var(--accent); }
  .op-card.worked { opacity: 0.85; }
  .op-top { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
  .op-title-row { display: flex; align-items: center; gap: 6px; flex-wrap: wrap; }
  .op-station { font-size: 15px; }
  .time-pill {
    font-size: 11px;
    color: var(--text-secondary);
    white-space: nowrap;
  }
  .op-meta { display: flex; flex-wrap: wrap; gap: 5px; }
  .tag {
    font-size: 11px;
    padding: 2px 6px;
    border-radius: 4px;
    background: var(--bg-tertiary);
    border: 1px solid var(--border-color);
    color: var(--text-secondary);
  }
  .tag.accent { color: var(--accent); border-color: var(--accent); }
  .op-desc { font-size: 13px; color: var(--text-primary); line-height: 1.4; }
  .op-actions { display: flex; align-items: center; gap: 6px; margin-top: auto; flex-wrap: wrap; }
  .ext-link { margin-left: auto; font-size: 12px; }

  .console-tab { display: flex; flex-direction: column; gap: 10px; }
  .quick-cmds { display: flex; flex-wrap: wrap; gap: 6px; }
  .feed-box {
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    padding: 12px;
    min-height: 260px;
    max-height: 440px;
    overflow-y: auto;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .feed-note {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-size: 12px;
    font-style: italic;
    color: var(--text-secondary);
  }
  .feed-data {
    display: flex;
    justify-content: space-between;
    gap: 8px;
    font-size: 11px;
    color: var(--text-secondary);
    background: var(--bg-tertiary);
    padding: 5px 8px;
    border-radius: 4px;
  }
  .feed-data code { word-break: break-all; }
  .feed-row { display: flex; }
  .feed-row.out { justify-content: flex-end; }
  .bubble {
    max-width: 82%;
    padding: 8px 12px;
    border-radius: 10px;
    background: var(--bg-tertiary);
    border: 1px solid var(--border-color);
    display: flex;
    flex-direction: column;
    gap: 3px;
  }
  .bubble.out {
    background: var(--accent-bg);
    border-color: var(--accent);
  }
  .bubble-text { font-size: 13px; word-break: break-word; }
  .bubble-meta { font-size: 11px; color: var(--text-secondary); display: flex; gap: 6px; }
  .feed-time { font-size: 11px; color: var(--text-secondary); white-space: nowrap; }

  .compose-bar { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .compose-input { flex: 1; min-width: 220px; display: flex; align-items: center; gap: 8px; }
  .compose-input :global(.input-wrapper) { flex: 1; }
  .compose-input :global(input) { width: 100%; }
  .char-count { font-size: 12px; color: var(--text-secondary); white-space: nowrap; }
  .char-count.over { color: var(--error); font-weight: 700; }
  .via-select {
    flex: 0 0 auto;
    width: auto;
    background: var(--bg-secondary);
    color: var(--text-primary);
    border: 1px solid var(--border-color);
    border-radius: 6px;
    padding: 8px 10px;
    font-size: 12px;
  }

  .empty-state {
    padding: 24px;
    text-align: center;
    color: var(--text-secondary);
    background: var(--bg-secondary);
    border: 1px dashed var(--border-color);
    border-radius: 8px;
    font-size: 13px;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .muted { font-size: 12px; color: var(--text-secondary); }
</style>
