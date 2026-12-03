// Reactive store for the GitHub update-check feature. Mirrors the IIFE
// + getter pattern of releaseNotesStore.svelte.js — state lives in
// $state runes, exposed via getters so components get fine-grained
// reactivity when they read updates.status etc.
//
// The server is the source of truth for status / enabled. Dismissal
// lives in localStorage (single key, stores the dismissed version
// string) because it's a per-browser display preference and not
// worth a server-side per-user column. The `dismissedVersion` $state
// mirror is what lets hasUnseenUpdate react to dismiss() instantly —
// localStorage itself isn't reactive.
//
// No pure-JS core / test split: this store is four thin fetches +
// a localStorage pass-through. Backend /pkg/updatescheck has the
// logic coverage.

import { toasts } from './stores.js';

const DISMISS_KEY = 'dismissed-update';

export const updates = (() => {
  let enabled = $state(true);        // from GET /api/updates/config
  let status = $state('pending');    // from GET /api/updates/status; default matches the backend's "no checker yet" fallback
  let current = $state('');
  let latest = $state('');
  let url = $state('');
  let assetName = $state('');
  let downloadUrl = $state('');
  let canInstallServer = $state(false);
  let checkedAt = $state('');
  let loading = $state(false);
  let checking = $state(false);
  let installing = $state(false);
  let installProgress = $state(null);
  let installError = $state('');
  let error = $state(null);
  // Initialize from localStorage. Any exception on access (Safari
  // private mode, SSR-like environment) falls back to empty string.
  let dismissedVersion = $state((() => {
    try { return localStorage.getItem(DISMISS_KEY) ?? ''; }
    catch { return ''; }
  })());

  function applyStatusData(data) {
    status = String(data?.status ?? 'pending');
    current = String(data?.current ?? '');
    latest = String(data?.latest ?? '');
    url = String(data?.url ?? '');
    assetName = String(data?.asset_name ?? '');
    downloadUrl = String(data?.download_url ?? '');
    canInstallServer = Boolean(data?.can_install);
    checkedAt = String(data?.checked_at ?? '');
  }

  async function fetchJSON(path, options = {}) {
    const res = await fetch(path, { credentials: 'same-origin', ...options });
    if (res.status === 401) throw new Error('unauthorized');
    if (!res.ok) throw new Error(`HTTP ${res.status}`);
    return res.json();
  }

  async function fetchStatus() {
    loading = true;
    error = null;
    try {
      const data = await fetchJSON('/api/updates/status');
      applyStatusData(data);
    } catch (e) {
      error = e?.message || String(e);
      // Don't clobber prior-good values on transient failure — mirror
      // the backend checker's retain-last-success policy.
    } finally {
      loading = false;
    }
  }

  async function checkNow() {
    if (checking) return;
    checking = true;
    error = null;
    try {
      const data = await fetchJSON('/api/updates/check', { method: 'POST' });
      applyStatusData(data);
      if (status === 'available' && latest) {
        toasts.info(`Graywolf v${latest} is available!`);
      } else if (status === 'current') {
        toasts.success("You're on the latest version.");
      } else if (status === 'disabled') {
        toasts.info('Update checks are disabled.');
      }
    } catch (e) {
      error = e?.message || String(e);
      toasts.error("Couldn't check for updates.");
    } finally {
      checking = false;
    }
  }

  function makeUpdateCallbackId() {
    if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
      return `upd-${crypto.randomUUID().replace(/[^A-Za-z0-9_-]/g, '')}`;
    }
    return `upd-${Date.now()}-${Math.floor(Math.random() * 1e6)}`;
  }

  async function installUpdate() {
    if (installing || !downloadUrl) return;
    installing = true;
    installProgress = null;
    installError = '';
    const bridge = globalThis.GraywolfWebInterface;
    if (bridge && typeof bridge.installUpdate === 'function') {
      try {
        await new Promise((resolve, reject) => {
          const cbId = makeUpdateCallbackId();
          const prevProg = globalThis.__updateProgress;
          const progMap = prevProg?._pending ?? new Map();
          if (!prevProg || !prevProg._pending) {
            const onProg = (id, pct) => {
              const fn = progMap.get(id);
              if (fn) fn(pct);
            };
            onProg._pending = progMap;
            globalThis.__updateProgress = onProg;
          }

          const prevRes = globalThis.__updateResult;
          const resMap = prevRes?._pending ?? new Map();
          if (!prevRes || !prevRes._pending) {
            const onRes = (id, ok, errMsg) => {
              progMap.delete(id);
              const entry = resMap.get(id);
              if (!entry) return;
              resMap.delete(id);
              if (ok) entry.resolve();
              else entry.reject(new Error(errMsg || 'Update install failed'));
            };
            onRes._pending = resMap;
            globalThis.__updateResult = onRes;
          }

          progMap.set(cbId, (pct) => {
            installProgress = typeof pct === 'number' ? pct : null;
          });
          resMap.set(cbId, { resolve, reject });
          try {
            bridge.installUpdate(downloadUrl, latest || 'latest', cbId);
          } catch (e) {
            progMap.delete(cbId);
            resMap.delete(cbId);
            reject(e);
          }
        });
      } catch (e) {
        installError = e?.message || String(e);
        toasts.error(installError);
      } finally {
        installing = false;
        installProgress = null;
      }
      return;
    }

    try {
      const res = await fetch('/api/updates/install', {
        method: 'POST',
        credentials: 'same-origin',
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) {
        throw new Error(body?.error || `Install failed (HTTP ${res.status})`);
      }
      toasts.success('Update installer launched.');
    } catch (e) {
      installError = e?.message || String(e);
      toasts.error(installError);
    } finally {
      installing = false;
      installProgress = null;
    }
  }

  async function fetchConfig() {
    try {
      const data = await fetchJSON('/api/updates/config');
      enabled = Boolean(data?.enabled);
    } catch (e) {
      error = e?.message || String(e);
    }
  }

  // Optimistic: flip local enabled, PUT, rollback on failure. Toast
  // on both success and failure — matches the voice used elsewhere
  // (brief, non-modal).
  async function setEnabled(next) {
    const prev = enabled;
    enabled = Boolean(next);
    try {
      const res = await fetch('/api/updates/config', {
        method: 'PUT',
        credentials: 'same-origin',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ enabled: Boolean(next) }),
      });
      if (!res.ok) throw new Error(`HTTP ${res.status}`);
      const data = await res.json();
      enabled = Boolean(data?.enabled);
      toasts.success('Saved');
    } catch (e) {
      enabled = prev;
      error = e?.message || String(e);
      toasts.error("Couldn't save — try again.");
    }
  }

  // Writes the dismissed version to localStorage AND the reactive
  // mirror. hasUnseenUpdate flips to false, which causes the About
  // banner and the sidebar badge to un-render in the same tick.
  function dismiss() {
    if (!latest) return;
    try { localStorage.setItem(DISMISS_KEY, latest); } catch {}
    dismissedVersion = latest;
  }

  return {
    get enabled()           { return enabled; },
    get status()            { return status; },
    get current()           { return current; },
    get latest()            { return latest; },
    get url()               { return url; },
    get assetName()         { return assetName; },
    get downloadUrl()       { return downloadUrl; },
    get canInstall() {
      return status === 'available' && downloadUrl !== '' &&
        (typeof globalThis.GraywolfWebInterface?.installUpdate === 'function' || canInstallServer);
    },
    get checkedAt()         { return checkedAt; },
    get loading()           { return loading; },
    get checking()          { return checking; },
    get installing()        { return installing; },
    get installProgress()   { return installProgress; },
    get installError()      { return installError; },
    get error()             { return error; },
    get dismissedVersion()  { return dismissedVersion; },
    // Single source of truth for "does anything about updates
    // deserve the operator's attention right now." Banner + sidebar
    // badge both read this.
    get hasUnseenUpdate() {
      return status === 'available' && latest !== '' && latest !== dismissedVersion;
    },
    fetchStatus,
    checkNow,
    installUpdate,
    fetchConfig,
    setEnabled,
    dismiss,
  };
})();
