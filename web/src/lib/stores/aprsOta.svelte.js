import { getAprsOtaState } from '../../api/aprsota.js';

export const aprsOtaStore = (() => {
  let unreadCount = $state(0);
  let hosting = $state(false);
  let timer = null;

  function setFromSnapshot(snap) {
    if (!snap) return;
    unreadCount = Number(snap.unread_count || 0);
    hosting = Boolean(snap.state?.hosting);
  }

  async function refreshSummary() {
    try {
      const snap = await getAprsOtaState();
      setFromSnapshot(snap);
    } catch {
      // Non-fatal: sidebar dot is best-effort.
    }
  }

  function startPolling(intervalMs = 30_000) {
    if (timer !== null) return;
    refreshSummary();
    timer = setInterval(refreshSummary, intervalMs);
  }

  return {
    get unreadCount() { return unreadCount; },
    get hosting() { return hosting; },
    setFromSnapshot,
    refreshSummary,
    startPolling,
  };
})();
