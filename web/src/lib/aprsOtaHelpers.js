export const MAX_APRS_TEXT = 67;

const SYNONYMS = {
  QRV: 'HOST',
  QRT: 'DONE',
  'QRT?': 'TIME',
  QRX: 'PLAN',
  QST: 'BLAST',
  CANCEL: 'UNPLAN',
};

// Hover text for the command buttons, keyed by commandOf() names.
export const COMMAND_HELP = {
  HOST: 'Start hosting an op. Sent over RF only; a position beacon must follow within 5 minutes.',
  PING: 'Check that the bot hears you, and whether your message arrived by RF.',
  CQ: 'Ask the bot who is on the air right now.',
  TIME: 'While hosting: how long until your op goes off the air.',
  PLAN: 'Announce a future op. Opens a form for the start time and description.',
  BLAST: 'Send one message to everyone on an op. Opens a form for the message.',
  STAY: 'Add 30 minutes to your op (2 hours maximum).',
  CHASERS: 'List the chasers still waiting for your QSL.',
  DONE: 'End your op. Opens a form for an optional signoff.',
};

// Operator's saved default message per command dialog, kept in this browser.
const SAVED_PREFIX = 'graywolf.aprsota.message.';

// Returns the saved text, or null when nothing is saved for this command.
export function loadSavedMessage(mode, storage = globalThis.localStorage) {
  try { return storage.getItem(SAVED_PREFIX + mode) ?? null; }
  catch { return null; }
}

// Saves text as the default for this command; blank text removes it.
// Returns what is saved afterwards.
export function saveMessage(mode, text, storage = globalThis.localStorage) {
  const body = String(text || '').trim();
  try {
    if (body) storage.setItem(SAVED_PREFIX + mode, body);
    else storage.removeItem(SAVED_PREFIX + mode);
  } catch {
    return loadSavedMessage(mode, storage);
  }
  return body || null;
}

export function baseCall(call) {
  return String(call || '').trim().toUpperCase().split('-')[0];
}

export function commandOf(text) {
  const words = String(text || '').trim().toUpperCase().split(/\s+/).filter(Boolean);
  if (words.length === 0) return '';
  let word = words[0];
  if (word.startsWith('@')) {
    return words.length > 1 && words[1] === 'QSL' ? 'QSL' : 'CHASE';
  }
  if (word !== 'QRT?') {
    word = word.replace(/!+$/, '');
  }
  return SYNONYMS[word] || word;
}

export function isRFOnlyCommand(textOrCmd) {
  const cmd = commandOf(textOrCmd);
  return cmd === 'HOST' || cmd === 'QSL';
}

export function buildHostCommand(description) {
  const desc = String(description || '').trim();
  return desc ? `HOST ${desc}` : 'HOST';
}

export function buildChaseCommand(station, text) {
  const call = String(station || '').trim().toUpperCase();
  const body = String(text || '').trim();
  return body ? `CHASE ${call} ${body}` : `CHASE ${call}`;
}

export function buildQslCommand(chaser, text) {
  const call = String(chaser || '').trim().toUpperCase();
  const body = String(text || '').trim();
  return body ? `QSL ${call} ${body}` : `QSL ${call}`;
}

export function buildDoneCommand(signoff) {
  const body = String(signoff || '').trim();
  return body ? `DONE ${body}` : 'DONE';
}

export function buildPlanCommand(when, description) {
  const w = String(when || '').trim();
  const d = String(description || '').trim();
  return ['PLAN', w, d].filter(Boolean).join(' ');
}

export function buildBlastCommand(text, target = '') {
  const t = String(target || '').trim().toUpperCase();
  const body = String(text || '').trim();
  return t ? `BLAST ${t} ${body}`.trim() : `BLAST ${body}`.trim();
}

export function sortOps(ops) {
  if (!Array.isArray(ops)) return [];
  return [...ops].sort((a, b) => {
    if (Boolean(a.worked) !== Boolean(b.worked)) {
      return a.worked ? 1 : -1;
    }
    const ma = a.minutes_left;
    const mb = b.minutes_left;
    if ((ma == null) !== (mb == null)) {
      return ma != null ? -1 : 1;
    }
    if (ma != null && mb != null && ma !== mb) {
      return ma - mb;
    }
    return String(a.station || '').localeCompare(String(b.station || ''));
  });
}

export function formatMinutesLeft(minutes) {
  if (minutes == null) return '—';
  const m = Number(minutes);
  if (!Number.isFinite(m) || m <= 0) return 'expiring';
  if (m >= 60) {
    const h = Math.floor(m / 60);
    const rem = m % 60;
    return rem ? `${h}h ${rem}m left` : `${h}h left`;
  }
  return `${m}m left`;
}

export function formatOtaDistance(km, unitSystem = 'imperial') {
  if (km == null || !Number.isFinite(Number(km))) return '';
  const val = Number(km);
  if (unitSystem === 'metric') {
    return `${val < 10 ? val.toFixed(1) : Math.round(val)} km`;
  }
  const mi = val * 0.621371;
  return `${mi < 10 ? mi.toFixed(1) : Math.round(mi)} mi`;
}

export function adifFilename(callsign, date = new Date()) {
  const base = baseCall(callsign) || 'APRS';
  const yyyy = date.getUTCFullYear();
  const mm = String(date.getUTCMonth() + 1).padStart(2, '0');
  const dd = String(date.getUTCDate()).padStart(2, '0');
  return `${base}_APRSOTA_${yyyy}-${mm}-${dd}.adi`;
}
