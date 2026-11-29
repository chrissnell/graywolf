# APRS-IS peer identity in status

The iGate status object in `GET /api/status` and `GET /api/igate` keeps `server`
as the configured host:port, including DNS pool names. Two optional fields
identify the currently established session:

```json
{
  "connected": true,
  "server": "rotate.aprs2.net:14580",
  "server_name": "T2EXAMPLE",
  "remote_addr": "203.0.113.5:14580"
}
```

`server_name` is the bounded advertised identifier from a verified `# logresp`
response. It is omitted when absent or malformed; it is not inferred from DNS,
the banner's software version or another connection. `remote_addr` is the peer
IP:port of the authenticated TCP session and supports IPv6 bracket notation.
Both fields clear when the session ends and refresh after reconnecting. A failed
login does not publish a peer identity. The configured `server` remains available
while disconnected. No additional connection or reverse lookup is made.

Older clients can ignore these additive fields. Consumers should tolerate their
absence and use the configured address as a labeled fallback. Display untrusted
server-provided identifiers as text. Authentication and routing policies are
unchanged. CI covers parsing, absent/invalid identifiers, rejected login, active
peer address, disconnect/shutdown, reconnect replacement and HTTP serialization.
The iGate page displays the advertised server name prominently above explicitly
labeled Configured and Peer addresses and the current connection time. Missing
optional fields are omitted, leaving the configured address as a useful fallback.
Disconnected sessions show only the configured address; failed status requests
clear the entire peer detail. Text interpolation escapes all displayed values,
and long names or IPv6 addresses wrap without a fixed card height.

The operator confirmed that the c.14 API fields display correctly in PacketRover
on an installed station. Graywolf UI and real-session disconnect/reconnect
acceptance remain pending before upstream submission. Local tests use in-process
mock servers and request no radio traffic.
