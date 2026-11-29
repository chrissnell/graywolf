/** Current-session display fields; never present a previous peer as connected. */
export function igateConnectionDetails(status) {
  const text = value => typeof value === 'string' ? value.trim() : '';
  const connected = status?.connected === true;
  const timestamp = text(status?.last_connected);
  const date = timestamp && !timestamp.startsWith('0001-') ? new Date(timestamp) : null;
  return {
    name: connected ? text(status?.server_name) : '',
    configured: text(status?.server),
    peer: connected ? text(status?.remote_addr) : '',
    since: connected && date && Number.isFinite(date.getTime()) ? date.toLocaleString() : '',
  };
}
