<script>
  import { onMount } from 'svelte';
  import { Button, Input, Badge } from '@chrissnell/chonky-ui';
  import {
    updateAprsOtaConfig,
    validateAprsOtaToken,
  } from '../../api/aprsota.js';
  import { api } from '../../lib/api.js';
  import { sendableBeacons } from '../../lib/messagesBeacon.js';
  import { toasts } from '../../lib/stores.js';

  let {
    ourCall = '',
    config = {
      has_token: false,
      ota_user_id: '',
      api_base_url: 'https://aprsota.org',
      default_via: 'is_fallback',
      auto_beacon: true,
      beacon_id: 0,
    },
    onupdated,
  } = $props();

  let tokenInput = $state('');
  let defaultVia = $state('is_fallback');
  let autoBeacon = $state(true);
  let beaconId = $state(0);
  let beacons = $state([]);
  let saving = $state(false);
  let testing = $state(false);
  let testResult = $state('');

  $effect(() => {
    defaultVia = config.default_via || 'is_fallback';
    autoBeacon = Boolean(config.auto_beacon);
    beaconId = Number(config.beacon_id || 0);
  });

  onMount(async () => {
    try {
      const rows = await api.get('/beacons');
      beacons = sendableBeacons(rows, ourCall);
    } catch {
      beacons = [];
    }
  });

  async function saveSettings() {
    saving = true;
    try {
      const payload = {
        default_via: defaultVia,
        auto_beacon: autoBeacon,
        beacon_id: Number(beaconId || 0),
      };
      if (tokenInput.trim()) {
        payload.api_token = tokenInput.trim();
      }
      const next = await updateAprsOtaConfig(payload);
      tokenInput = '';
      testResult = '';
      toasts.success('APRS OTA settings saved.');
      onupdated?.(next);
    } catch (e) {
      toasts.error(e?.message || 'Failed to save settings.');
    } finally {
      saving = false;
    }
  }

  async function clearToken() {
    saving = true;
    try {
      const next = await updateAprsOtaConfig({ clear_token: true });
      tokenInput = '';
      testResult = '';
      toasts.success('API token cleared.');
      onupdated?.(next);
    } catch (e) {
      toasts.error(e?.message || 'Failed to clear token.');
    } finally {
      saving = false;
    }
  }

  async function testToken() {
    testing = true;
    testResult = '';
    try {
      const info = await validateAprsOtaToken(tokenInput.trim());
      testResult = `Valid token · Client: ${info.name}`;
      toasts.success(testResult);
    } catch (e) {
      testResult = e?.message || 'Token validation failed.';
      toasts.error(testResult);
    } finally {
      testing = false;
    }
  }
</script>

<div class="settings-tab">
  <section class="card">
    <div class="card-hdr">
      <div>
        <h3>Optional HTTP API (aprsota.org)</h3>
        <p class="muted">
          Core APRS OTA works 100% over APRS messages without a token. The aprsota.org HTTP API
          needs an API token, which is free but not self-serve: email the aprsota.org operator as
          described in the
          <a href="https://aprsota.org/handbook/api" target="_blank" rel="noopener">API handbook</a>
          to get one. It unlocks live map-rich ops, upcoming plans, recent ops, and operator scoreboards.
          Keep the token private; it is stored on this Graywolf install only.
        </p>
      </div>
      <Badge variant={config.has_token ? 'success' : 'secondary'}>
        {config.has_token ? 'Token Configured' : 'RF-Only Mode'}
      </Badge>
    </div>

    <label class="field">
      <span class="label">Bearer Token</span>
      <Input
        type="password"
        bind:value={tokenInput}
        placeholder={config.has_token ? '•••••••••••••••• (configured — enter new token to replace)' : 'aprsota_...'}
      />
    </label>

    <div class="row-actions">
      <Button size="sm" onclick={testToken} disabled={testing || (!tokenInput.trim() && !config.has_token)}>
        {testing ? 'Testing…' : 'Test Token'}
      </Button>
      {#if config.has_token}
        <Button size="sm" onclick={clearToken} disabled={saving}>Clear Token</Button>
      {/if}
      {#if testResult}
        <span class="muted">{testResult}</span>
      {/if}
    </div>

    <div class="meta-kv muted">
      <span>Anonymous <code>OTA-User</code> ID:</span>
      <code>{config.ota_user_id || '—'}</code>
    </div>
    <p class="hint">A random ID sent with API requests. It holds no callsign or other personal data.</p>
  </section>

  <section class="card">
    <h3>Operating Defaults</h3>

    <label class="field">
      <span class="label">Default Bot Command Transport</span>
      <select class="select" bind:value={defaultVia}>
        <option value="is_fallback">Auto (RF, APRS-IS fallback)</option>
        <option value="rf_only">RF only</option>
        <option value="is_only">APRS-IS only</option>
        <option value="both">Both RF &amp; APRS-IS</option>
      </select>
      <span class="hint">
        Note: <code>HOST</code> and <code>QSL</code> always transmit over RF regardless of this setting (aprsota.org rule #3).
      </span>
    </label>

    <label class="check-row">
      <input type="checkbox" bind:checked={autoBeacon} />
      <span>Automatically send confirming position beacon when the OTA bot prompts for one</span>
    </label>

    <label class="field">
      <span class="label">Confirming Beacon</span>
      <select class="select" bind:value={beaconId}>
        <option value={0}>Auto-select first enabled position beacon</option>
        {#each beacons as b}
          <option value={b.id}>{b.label}</option>
        {/each}
      </select>
    </label>

    <div class="row-actions">
      <Button variant="primary" onclick={saveSettings} disabled={saving}>
        {saving ? 'Saving…' : 'Save Settings'}
      </Button>
    </div>
  </section>
</div>

<style>
  .settings-tab { display: flex; flex-direction: column; gap: 16px; max-width: 720px; }
  .card {
    background: var(--bg-secondary);
    border: 1px solid var(--border-color);
    border-radius: 8px;
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .card-hdr { display: flex; justify-content: space-between; align-items: flex-start; gap: 12px; }
  .card h3 { margin: 0 0 4px; font-size: 15px; }
  .field { display: flex; flex-direction: column; gap: 4px; }
  .label { font-size: 12px; color: var(--text-secondary); }
  .select {
    background: var(--bg-tertiary);
    color: var(--text-primary);
    border: 1px solid var(--border-color);
    border-radius: 6px;
    padding: 8px 10px;
    font-size: 13px;
  }
  .check-row {
    display: flex;
    align-items: center;
    gap: 8px;
    font-size: 13px;
    cursor: pointer;
  }
  .row-actions { display: flex; align-items: center; gap: 8px; flex-wrap: wrap; }
  .meta-kv { display: flex; align-items: center; gap: 8px; font-size: 12px; flex-wrap: wrap; }
  .muted, .hint { font-size: 12px; color: var(--text-secondary); line-height: 1.4; }
</style>
