<script>
  import { onMount } from 'svelte';
  import { Box, Button, Toggle } from '@chrissnell/chonky-ui';
  import PageHeader from '../components/PageHeader.svelte';
  import { toasts } from '../lib/stores.js';

  let loading = $state(true);
  let saving = $state(false);
  let testing = $state(false);
  let syncing = $state(false);

  let enabled = $state(false);
  let relayUrl = $state('');
  let authToken = $state('');
  let passphrase = $state('');
  let passphraseConfirm = $state('');
  let deviceName = $state('');
  let deviceId = $state('');
  let hasToken = $state(false);
  let hasPassphrase = $state(false);
  let lastPulledSeq = $state(0);
  let lastSyncAt = $state('');
  let lastError = $state('');
  let lastSummary = $state(null);

  // The passphrase has to be typed twice: a typo can't be detected later,
  // it just leaves this device unable to read the others' data.
  let passphraseMismatch = $derived(passphrase !== passphraseConfirm);

  function applyConfig(d) {
    enabled = Boolean(d?.enabled);
    relayUrl = d?.relay_url ?? '';
    deviceName = d?.device_name ?? '';
    deviceId = d?.device_id ?? '';
    hasToken = Boolean(d?.has_token);
    hasPassphrase = Boolean(d?.has_passphrase);
    lastPulledSeq = Number(d?.last_pulled_seq ?? 0);
    lastSyncAt = d?.last_sync_at ?? '';
    lastError = d?.last_error ?? '';
  }

  async function loadConfig() {
    loading = true;
    try {
      const res = await fetch('/api/sync/config', { credentials: 'same-origin' });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      applyConfig(await res.json());
    } catch (e) {
      toasts.error(e?.message || 'Unable to load sync settings');
    } finally {
      loading = false;
    }
  }

  onMount(loadConfig);

  async function saveConfig() {
    if (saving) return;
    if (passphraseMismatch) {
      toasts.error('The two passphrase entries do not match');
      return false;
    }
    saving = true;
    try {
      const res = await fetch('/api/sync/config', {
        method: 'PUT',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          enabled,
          relay_url: relayUrl.trim(),
          auth_token: authToken.trim(),
          passphrase,
          device_name: deviceName.trim(),
        }),
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) throw new Error(body?.error || `Save failed (HTTP ${res.status})`);
      applyConfig(body);
      authToken = '';
      passphrase = '';
      passphraseConfirm = '';
      toasts.success('Sync settings saved');
      return true;
    } catch (e) {
      toasts.error(e?.message || 'Save failed');
      return false;
    } finally {
      saving = false;
    }
  }

  async function testConnection() {
    if (testing) return;
    testing = true;
    try {
      const res = await fetch('/api/sync/test', {
        method: 'POST',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({
          relay_url: relayUrl.trim(),
          auth_token: authToken.trim(),
        }),
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) throw new Error(body?.error || `Test failed (HTTP ${res.status})`);
      toasts.success(`Connected (vault: ${body?.vault || 'ok'}, blobs: ${body?.blob_count ?? 0})`);
    } catch (e) {
      toasts.error(e?.message || 'Connection test failed');
    } finally {
      testing = false;
    }
  }

  async function syncNow() {
    if (syncing) return;
    if (authToken.trim() !== '' || passphrase !== '' || passphraseConfirm !== '') {
      const ok = await saveConfig();
      if (!ok) return;
    }
    syncing = true;
    try {
      const res = await fetch('/api/sync/now', {
        method: 'POST',
        credentials: 'same-origin',
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) throw new Error(body?.error || `Sync failed (HTTP ${res.status})`);
      if (body?.config) applyConfig(body.config);
      lastSummary = body?.summary ?? null;
      toasts.success('Sync complete');
    } catch (e) {
      toasts.error(e?.message || 'Sync failed');
      await loadConfig();
    } finally {
      syncing = false;
    }
  }
</script>

<PageHeader title="Sync" subtitle="Encrypted cross-device sync for messages, 24h RX history, and settings" />

<Box title="Relay & Encryption">
  {#if loading}
    <p class="sync-muted">Loading…</p>
  {:else}
    <div class="sync-form">
      <div class="sync-toggle">
        <Toggle
          checked={enabled}
          onCheckedChange={(v) => { enabled = v; }}
          label="Enable encrypted sync"
        />
      </div>

      <label class="sync-field">
        <span class="sync-label">Relay URL</span>
        <input
          type="url"
          class="sync-input"
          placeholder="https://example.org/graywolf-sync"
          bind:value={relayUrl}
          autocomplete="off"
        />
      </label>

      <label class="sync-field">
        <span class="sync-label">Vault Auth Token {hasToken ? '(saved — leave blank to keep)' : ''}</span>
        <input
          type="text"
          class="sync-input"
          placeholder={hasToken ? '••••••••••••••••' : 'Paste vault token'}
          bind:value={authToken}
          autocomplete="off"
          autocapitalize="off"
          autocorrect="off"
          spellcheck="false"
        />
      </label>

      <label class="sync-field">
        <span class="sync-label">Shared Encryption Passphrase {hasPassphrase ? '(saved — leave blank to keep)' : ''}</span>
        <input
          type="text"
          class="sync-input"
          placeholder={hasPassphrase ? '••••••••••••••••' : 'Same passphrase on all your devices'}
          bind:value={passphrase}
          autocomplete="off"
          autocapitalize="off"
          autocorrect="off"
          spellcheck="false"
        />
      </label>

      <label class="sync-field">
        <span class="sync-label">Confirm Passphrase</span>
        <input
          type="text"
          class="sync-input"
          placeholder={hasPassphrase ? '••••••••••••••••' : 'Type the passphrase again'}
          bind:value={passphraseConfirm}
          autocomplete="off"
          autocapitalize="off"
          autocorrect="off"
          spellcheck="false"
          aria-invalid={passphraseConfirm !== '' && passphraseMismatch}
        />
        {#if passphraseConfirm !== '' && passphraseMismatch}
          <span class="sync-err">Passphrases do not match</span>
        {/if}
      </label>

      <label class="sync-field">
        <span class="sync-label">Device Name</span>
        <input
          type="text"
          class="sync-input"
          placeholder="Phone or Home PC"
          bind:value={deviceName}
          maxlength="64"
        />
      </label>

      <div class="sync-actions">
        <Button variant="primary" disabled={saving || passphraseMismatch} onclick={saveConfig}>
          {saving ? 'Saving…' : 'Save'}
        </Button>
        <Button variant="secondary" disabled={testing || (!relayUrl.trim() && !hasToken)} onclick={testConnection}>
          {testing ? 'Testing…' : 'Test Connection'}
        </Button>
        <Button variant="secondary" disabled={syncing || passphraseMismatch} onclick={syncNow}>
          {syncing ? 'Syncing…' : 'Sync Now'}
        </Button>
      </div>
    </div>
  {/if}
</Box>

<Box title="Status">
  <div class="sync-status-grid">
    <div><span class="sync-k">Device ID:</span> <code>{deviceId || '—'}</code></div>
    <div><span class="sync-k">Cursor:</span> <span>#{lastPulledSeq}</span></div>
    <div><span class="sync-k">Last sync:</span> <span>{lastSyncAt ? new Date(lastSyncAt).toLocaleString() : 'Never'}</span></div>
    {#if lastError}
      <div class="sync-err">Last error: {lastError}</div>
    {/if}
    {#if lastSummary}
      <div class="sync-summary">
        Pulled {lastSummary.pulled_blobs} blob(s) ({lastSummary.merged_messages} msgs, {lastSummary.merged_stations} stations{lastSummary.settings_applied ? ', settings' : ''})
        &middot; Pushed {lastSummary.pushed_messages} msgs, {lastSummary.pushed_stations} stations{lastSummary.pushed_settings ? ', settings' : ''}.
      </div>
    {/if}
  </div>
</Box>

<Box title="What Syncs">
  <ul class="sync-list">
    <li><strong>Synced (E2E encrypted):</strong> DMs &amp; tactical threads (with ACK &amp; read state), last 24h RX map stations/trails/weather, tactical callsigns, blocklist, conversation routing prefs, units, theme, and messaging prefs.</li>
    <li><strong>Kept per device:</strong> Station callsign/SSID, audio devices, KISS TNCs, PTT, GPS, beacons, iGate enablement, and direct-RF coverage heatmaps.</li>
  </ul>
</Box>

<style>
  .sync-form {
    display: flex;
    flex-direction: column;
    gap: 14px;
    max-width: 520px;
  }
  .sync-field {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .sync-label {
    font-size: 13px;
    font-weight: 600;
    color: var(--text-secondary);
  }
  .sync-input {
    width: 100%;
    padding: 8px 10px;
    border-radius: var(--radius);
    border: 1px solid var(--border-color);
    background: var(--bg-primary);
    color: var(--text-primary);
    font: inherit;
    font-size: 14px;
    user-select: text;
    -webkit-user-select: text;
  }
  .sync-actions {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 4px;
  }
  .sync-status-grid {
    display: flex;
    flex-direction: column;
    gap: 6px;
    font-size: 13px;
  }
  .sync-k {
    color: var(--text-secondary);
    font-weight: 600;
  }
  .sync-err {
    color: var(--color-danger, #f87171);
    font-size: 13px;
  }
  .sync-summary,
  .sync-muted {
    font-size: 13px;
    color: var(--text-muted);
  }
  .sync-list {
    margin: 0;
    padding-left: 18px;
    display: flex;
    flex-direction: column;
    gap: 8px;
    font-size: 13px;
    color: var(--text-secondary);
    line-height: 1.5;
  }
</style>
