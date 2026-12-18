<script>
  import { Modal, Button, Badge } from '@chrissnell/chonky-ui';

  let {
    open = $bindable(false),
    loading = false,
    error = '',
    detail = null,
    onchase,
  } = $props();

  function fmtTime(iso) {
    if (!iso) return '—';
    return new Date(iso).toLocaleString();
  }
</script>

<Modal bind:open onClose={() => { open = false; }}>
  <Modal.Header>
    <h3 class="op-modal-title">{detail ? `${detail.station} · Op #${detail.number}` : 'Op Details'}</h3>
  </Modal.Header>
  <Modal.Body>
  <div class="op-detail">
    {#if loading}
      <p class="muted">Loading op details from aprsota.org…</p>
    {:else if error}
      <p class="err">{error}</p>
    {:else if detail}
      <div class="summary-grid">
        <div>
          <div class="meta-line">
            <Badge variant={detail.state === 'on_air' ? 'success' : 'secondary'}>
              {detail.state === 'on_air' ? 'On Air' : 'Ended'}
            </Badge>
            {#if detail.grid}<span class="pill">{detail.grid}</span>{/if}
            {#if detail.reference}
              <span class="pill">{detail.reference.kind.toUpperCase()} {detail.reference.code}</span>
            {/if}
            {#if detail.water}<span class="pill">{detail.water.name}</span>{/if}
            {#if detail.country}<span class="pill">{detail.country.code}</span>{/if}
          </div>
          {#if detail.description}
            <p class="desc">{detail.description}</p>
          {/if}
          {#if detail.signoff}
            <p class="muted">Signoff: “{detail.signoff}”</p>
          {/if}
        </div>
        <div class="stats-mini">
          <div><strong>{detail.qsos ?? 0}</strong><span>QSOs</span></div>
          <div><strong>{detail.incomplete ?? 0}</strong><span>Chasing</span></div>
          <div><strong>{detail.points ?? 0}</strong><span>Pts</span></div>
        </div>
      </div>

      <div class="times muted">
        <span>Started: {fmtTime(detail.on_air_at)}</span>
        {#if detail.ended_at}
          <span>Ended: {fmtTime(detail.ended_at)} ({detail.end_reason || 'ended'})</span>
        {:else if detail.expires_at}
          <span>Expires: {fmtTime(detail.expires_at)}</span>
        {/if}
      </div>

      {#if detail.entries && detail.entries.length > 0}
        <h4 class="section-hdr">Logbook ({detail.entries.length})</h4>
        <div class="entries">
          {#each detail.entries as q}
            <div class="entry-row">
              <div class="entry-top">
                <span class="call">{q.chaser_station || q.chaser}</span>
                <span class="muted">{q.grid || ''}</span>
                <Badge variant={q.state === 'confirmed' ? 'success' : 'secondary'}>{q.state}</Badge>
                <span class="pts">+{q.points} pts</span>
              </div>
              {#if q.chase_text || q.qsl_text}
                <div class="entry-msgs muted">
                  {#if q.chase_text}<span>Chase: {q.chase_text}</span>{/if}
                  {#if q.qsl_text}<span>QSL: {q.qsl_text}</span>{/if}
                </div>
              {/if}
              {#if (q.stamps && q.stamps.length) || (q.combos && q.combos.length)}
                <div class="stamps">
                  {#each q.stamps || [] as st}
                    <span class="stamp">{st.label || st.title} (+{st.points})</span>
                  {/each}
                  {#each q.combos || [] as cb}
                    <span class="combo">{cb.title}</span>
                  {/each}
                </div>
              {/if}
            </div>
          {/each}
        </div>
      {:else}
        <p class="muted">No logbook entries yet.</p>
      {/if}

      <div class="actions">
        {#if detail.url}
          <a class="ext-link" href={detail.url} target="_blank" rel="noopener">Open on aprsota.org ↗</a>
        {/if}
        <div class="spacer"></div>
        {#if detail.state === 'on_air' && onchase}
          <Button variant="primary" onclick={() => { open = false; onchase(detail.station); }}>
            Chase {detail.station}
          </Button>
        {/if}
        <Button onclick={() => { open = false; }}>Close</Button>
      </div>
    {/if}
  </div>
  </Modal.Body>
</Modal>

<style>
  .op-modal-title {
    margin: 0;
    font-size: 14px;
    font-weight: 600;
  }
  .op-detail { display: flex; flex-direction: column; gap: 12px; }
  .summary-grid { display: flex; justify-content: space-between; gap: 12px; flex-wrap: wrap; }
  .meta-line { display: flex; flex-wrap: wrap; gap: 6px; align-items: center; }
  .pill {
    font-size: 11px;
    padding: 2px 7px;
    border-radius: 4px;
    background: var(--bg-tertiary);
    border: 1px solid var(--border-color);
  }
  .desc { margin-top: 8px; font-size: 13px; color: var(--text-primary); }
  .stats-mini { display: flex; gap: 12px; }
  .stats-mini > div {
    display: flex;
    flex-direction: column;
    align-items: center;
    padding: 6px 10px;
    border-radius: 6px;
    background: var(--bg-tertiary);
    border: 1px solid var(--border-color);
    min-width: 56px;
  }
  .stats-mini strong { font-size: 16px; color: var(--accent); }
  .stats-mini span { font-size: 11px; color: var(--text-secondary); }
  .times { display: flex; flex-wrap: wrap; gap: 12px; font-size: 12px; }
  .section-hdr { font-size: 12px; text-transform: uppercase; letter-spacing: 0.05em; color: var(--text-secondary); }
  .entries { display: flex; flex-direction: column; gap: 8px; max-height: 280px; overflow-y: auto; }
  .entry-row {
    padding: 8px 10px;
    border-radius: 6px;
    background: var(--bg-tertiary);
    border: 1px solid var(--border-color);
    display: flex;
    flex-direction: column;
    gap: 4px;
  }
  .entry-top { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .call { font-weight: 700; }
  .pts { margin-left: auto; font-size: 12px; color: var(--accent); font-weight: 600; }
  .entry-msgs { display: flex; flex-direction: column; gap: 2px; font-size: 12px; }
  .stamps { display: flex; flex-wrap: wrap; gap: 4px; }
  .stamp, .combo {
    font-size: 11px;
    padding: 1px 6px;
    border-radius: 4px;
    background: var(--accent-bg);
    color: var(--accent);
  }
  .actions { display: flex; align-items: center; gap: 8px; margin-top: 4px; }
  .spacer { flex: 1; }
  .ext-link { font-size: 12px; }
  .muted { color: var(--text-secondary); font-size: 12px; }
  .err { color: var(--error); font-size: 13px; }
</style>
