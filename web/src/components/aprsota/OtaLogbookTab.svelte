<script>
  import { Button, Input, Badge } from '@chrissnell/chonky-ui';
  import {
    exportAprsOtaADIF,
    getAprsOtaOperator,
    getAprsOtaOperatorScoreboard,
  } from '../../api/aprsota.js';
  import { adifFilename, formatOtaDistance } from '../../lib/aprsOtaHelpers.js';
  import { unitsState } from '../../lib/settings/units-store.svelte.js';
  import { toasts } from '../../lib/stores.js';

  let {
    ourCall = '',
    qsos = [],
    stats = { total: 0, chased: 0, hosted: 0, unique_stations: 0, today: 0, furthest: null },
    awards = [],
    hasToken = false,
  } = $props();

  let subView = $state('local'); // 'local' | 'profile'
  let exporting = $state(false);

  let lookupCall = $state('');
  let profileLoading = $state(false);
  let profileError = $state('');
  let profile = $state(null);
  let scoreboard = $state(null);

  $effect(() => {
    if (!lookupCall && ourCall) {
      lookupCall = ourCall.split('-')[0];
    }
  });

  async function downloadADIF(band = '') {
    exporting = true;
    try {
      const content = await exportAprsOtaADIF(band);
      const blob = new Blob([content], { type: 'text/plain;charset=us-ascii' });
      const url = URL.createObjectURL(blob);
      const a = document.createElement('a');
      a.href = url;
      a.download = adifFilename(ourCall);
      document.body.appendChild(a);
      a.click();
      a.remove();
      URL.revokeObjectURL(url);
      toasts.add({ kind: 'success', message: 'ADIF log exported.' });
    } catch (e) {
      toasts.add({ kind: 'error', message: e?.message || 'ADIF export failed.' });
    } finally {
      exporting = false;
    }
  }

  async function loadProfile() {
    const call = lookupCall.trim().toUpperCase();
    if (!call) return;
    profileLoading = true;
    profileError = '';
    try {
      const [p, sb] = await Promise.all([
        getAprsOtaOperator(call),
        getAprsOtaOperatorScoreboard(call).catch(() => null),
      ]);
      profile = p;
      scoreboard = sb;
    } catch (e) {
      profile = null;
      scoreboard = null;
      profileError = e?.message || 'Failed to load operator profile.';
    } finally {
      profileLoading = false;
    }
  }

  function fmtTime(iso) {
    if (!iso) return '—';
    return new Date(iso).toLocaleString();
  }
</script>

<div class="logbook-tab">
  {#if hasToken}
    <div class="sub-pills">
      <button class="pill-btn" class:active={subView === 'local'} onclick={() => { subView = 'local'; }}>
        Local Logbook ({qsos.length})
      </button>
      <button
        class="pill-btn"
        class:active={subView === 'profile'}
        onclick={() => {
          subView = 'profile';
          if (!profile && lookupCall) loadProfile();
        }}
      >
        aprsota.org Profile &amp; Scoreboard
      </button>
    </div>
  {/if}

  {#if subView === 'local'}
    <div class="stats-grid">
      <div class="stat-tile"><strong>{stats.total}</strong><span>Total QSOs</span></div>
      <div class="stat-tile"><strong>{stats.chased}</strong><span>Chased</span></div>
      <div class="stat-tile"><strong>{stats.hosted}</strong><span>Hosted</span></div>
      <div class="stat-tile"><strong>{stats.unique_stations}</strong><span>Stations</span></div>
      <div class="stat-tile"><strong>{stats.today}</strong><span>Today</span></div>
    </div>

    {#if stats.furthest}
      <div class="furthest-bar">
        Furthest QSO: <strong>{stats.furthest.station}</strong> ·
        {formatOtaDistance(stats.furthest.distance_km, unitsState.system)}
      </div>
    {/if}

    {#if awards.length > 0}
      <div class="awards-box">
        <span class="box-title">Awards Earned</span>
        <div class="awards-list">
          {#each awards as a}
            <Badge variant="success" title={fmtTime(a.earned_at)}>{a.name}</Badge>
          {/each}
        </div>
      </div>
    {/if}

    <div class="toolbar">
      <span class="box-title">QSO History</span>
      <div class="export-btns">
        <Button size="sm" disabled={exporting || qsos.length === 0} onclick={() => downloadADIF('')}>
          Export ADIF
        </Button>
        <Button size="sm" disabled={exporting || qsos.length === 0} onclick={() => downloadADIF('2m')}>
          Export ADIF (2m)
        </Button>
      </div>
    </div>

    {#if qsos.length === 0}
      <div class="empty-state">
        No APRS OTA QSOs logged yet. Chase an on-air op or host your own!
      </div>
    {:else}
      <div class="qso-list">
        {#each qsos as q}
          <div class="qso-row">
            <div class="qso-main">
              <Badge variant={q.role === 'chase' ? 'primary' : 'secondary'}>
                {q.role === 'chase' ? 'Chased' : 'Hosted'}
              </Badge>
              <strong class="qso-call">{q.station}</strong>
              {#if q.grid}<span class="qso-meta">{q.grid}</span>{/if}
              {#if q.distance_km != null}
                <span class="qso-meta">{formatOtaDistance(q.distance_km, unitsState.system)}</span>
              {/if}
              <span class="qso-time">{fmtTime(q.worked_at)}</span>
            </div>
            {#if q.text}
              <div class="qso-text">{q.text}</div>
            {/if}
          </div>
        {/each}
      </div>
    {/if}
  {:else}
    <div class="lookup-bar">
      <Input
        bind:value={lookupCall}
        placeholder="Callsign (e.g. K0TFU)"
        onkeydown={(e) => { if (e.key === 'Enter') loadProfile(); }}
      />
      <Button variant="primary" onclick={loadProfile} disabled={profileLoading || !lookupCall.trim()}>
        {profileLoading ? 'Loading…' : 'Lookup'}
      </Button>
    </div>

    {#if profileError}
      <p class="err">{profileError}</p>
    {:else if profile}
      <div class="profile-card">
        <div class="profile-hdr">
          <div>
            <h3>{profile.callsign}</h3>
            <span class="muted">Last heard: {fmtTime(profile.last_heard_at)}</span>
          </div>
          {#if profile.url}
            <a href={profile.url} target="_blank" rel="noopener">View on aprsota.org ↗</a>
          {/if}
        </div>
        <div class="stats-grid">
          <div class="stat-tile"><strong>{profile.totals?.points ?? 0}</strong><span>Points</span></div>
          <div class="stat-tile"><strong>{profile.totals?.qsos ?? 0}</strong><span>QSOs</span></div>
          <div class="stat-tile"><strong>{profile.totals?.ops_hosted ?? 0}</strong><span>Ops Hosted</span></div>
        </div>
      </div>

      {#if scoreboard && scoreboard.rows && scoreboard.rows.length > 0}
        <div class="scoreboard-box">
          <span class="box-title">Leaderboards</span>
          <table class="sb-table">
            <thead>
              <tr>
                <th>Board</th>
                {#each scoreboard.windows || [] as w}
                  <th>{w.kind.replace('_', ' ')}</th>
                {/each}
              </tr>
            </thead>
            <tbody>
              {#each scoreboard.rows as row}
                <tr>
                  <td>{row.board.name}</td>
                  {#each row.cells as cell}
                    <td>
                      {#if cell.value != null}
                        {cell.value} {row.board.unit}
                        {#if cell.rank != null}<span class="rank">#{cell.rank}</span>{/if}
                      {:else}
                        —
                      {/if}
                    </td>
                  {/each}
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    {/if}
  {/if}
</div>

<style>
  .logbook-tab { display: flex; flex-direction: column; gap: 14px; }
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
  .stats-grid {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(110px, 1fr));
    gap: 8px;
  }
  .stat-tile {
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    align-items: center;
    gap: 2px;
  }
  .stat-tile strong { font-size: 20px; color: var(--accent); }
  .stat-tile span { font-size: 11px; color: var(--text-secondary); }
  .furthest-bar {
    padding: 8px 12px;
    border-radius: 6px;
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    font-size: 12px;
  }
  .awards-box {
    padding: 10px 12px;
    border-radius: 8px;
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .awards-list { display: flex; flex-wrap: wrap; gap: 6px; }
  .toolbar { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; }
  .export-btns { display: flex; gap: 8px; }
  .box-title { font-size: 12px; font-weight: 600; text-transform: uppercase; letter-spacing: 0.05em; color: var(--text-secondary); }
  .qso-list { display: flex; flex-direction: column; gap: 8px; }
  .qso-row {
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    padding: 10px 12px;
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .qso-main { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .qso-call { font-size: 14px; }
  .qso-meta { font-size: 12px; color: var(--text-secondary); }
  .qso-time { margin-left: auto; font-size: 11px; color: var(--text-secondary); }
  .qso-text { font-size: 12px; color: var(--text-secondary); }
  .empty-state {
    padding: 24px;
    text-align: center;
    color: var(--text-secondary);
    background: var(--bg-secondary);
    border: 1px dashed var(--border-color);
    border-radius: 8px;
    font-size: 13px;
  }
  .lookup-bar { display: flex; gap: 8px; max-width: 420px; }
  .profile-card, .scoreboard-box {
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    padding: 12px;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  .profile-hdr { display: flex; align-items: center; justify-content: space-between; gap: 8px; }
  .profile-hdr h3 { margin: 0; font-size: 16px; }
  .sb-table { width: 100%; border-collapse: collapse; font-size: 12px; }
  .sb-table th, .sb-table td {
    text-align: left;
    padding: 6px 8px;
    border-bottom: 1px solid var(--border-color);
  }
  .sb-table th { color: var(--text-secondary); text-transform: capitalize; }
  .rank { color: var(--accent); font-weight: 700; margin-left: 4px; }
  .muted { font-size: 12px; color: var(--text-secondary); }
  .err { font-size: 12px; color: var(--error); }
</style>
