import { api } from '../lib/api.js';
import { getBearerToken } from '../lib/androidBridge.js';

export function getAprsOtaState() {
  return api.get('/aprsota/state');
}

export function sendAprsOtaCommand(req) {
  return api.post('/aprsota/command', req);
}

export function sendAprsOtaBeacon(beaconId = 0) {
  return api.post('/aprsota/beacon', beaconId ? { beacon_id: beaconId } : {});
}

export function markAprsOtaRead() {
  return api.post('/aprsota/read', {});
}

export function listAprsOtaQSOs() {
  return api.get('/aprsota/qsos');
}

export async function exportAprsOtaADIF(band = '') {
  const qs = band ? `?band=${encodeURIComponent(band)}` : '';
  const headers = {};
  const token = getBearerToken();
  if (token) headers.Authorization = `Bearer ${token}`;
  const res = await fetch(`/api/aprsota/qsos/adif${qs}`, {
    credentials: 'same-origin',
    headers,
  });
  if (!res.ok) {
    throw new Error(`HTTP ${res.status}`);
  }
  return res.text();
}

export function getAprsOtaConfig() {
  return api.get('/aprsota/config');
}

export function updateAprsOtaConfig(req) {
  return api.put('/aprsota/config', req);
}

export function validateAprsOtaToken(apiToken = '') {
  return api.post('/aprsota/api/validate', apiToken ? { api_token: apiToken } : {});
}

export function refreshAprsOtaNow() {
  return api.post('/aprsota/api/refresh', {});
}

export function listAprsOtaPlans(page = 1, perPage = 25) {
  return api.get(`/aprsota/api/plans?page=${page}&per_page=${perPage}`);
}

export function listAprsOtaRecentOps(page = 1, perPage = 25) {
  return api.get(`/aprsota/api/recent?page=${page}&per_page=${perPage}`);
}

export function getAprsOtaOperator(callsign) {
  return api.get(`/aprsota/api/operators/${encodeURIComponent(callsign)}`);
}

export function getAprsOtaOperatorScoreboard(callsign) {
  return api.get(`/aprsota/api/operators/${encodeURIComponent(callsign)}/scoreboard`);
}

export function getAprsOtaOpDetail(callsign, number) {
  return api.get(`/aprsota/api/operators/${encodeURIComponent(callsign)}/ops/${number}`);
}
