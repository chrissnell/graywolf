# System topology

What runs where, what talks to what, what files persist. Authoritative
operator overview: [`../handbook/architecture.html`](../handbook/architecture.html).

## Processes

| Process | Language | Source | Notes |
|---|---|---|---|
| `graywolf` | Go | [`../../cmd/graywolf/`](../../cmd/graywolf/) | Main service. Embeds the web UI; spawns the modem child. |
| `graywolf-modem` | Rust | [`../../graywolf-modem/src/bin/graywolf_modem.rs`](../../graywolf-modem/src/bin/graywolf_modem.rs) | DSP / audio / PTT daemon. Crate is `graywolf-demod`; binary is `graywolf-modem`. |
| `smoke-kiss-tcp-client` | Go | [`../../cmd/smoke-kiss-tcp-client/`](../../cmd/smoke-kiss-tcp-client/) | Test harness, not shipped to operators. |

`graywolf` resolves the modem path in this order: `-modem` flag, `$GRAYWOLF_MODEM`,
sibling of the graywolf binary, `./target/release/graywolf-modem`, `$PATH`
([`../../pkg/app/modem.go`](../../pkg/app/modem.go)).

## Web surface

| Item | Value | Source |
|---|---|---|
| HTTP listen (flag default) | `127.0.0.1:8080` | [`../../pkg/app/flags.go`](../../pkg/app/flags.go) |
| HTTP listen (shipped systemd) | `0.0.0.0:8080` (overrides flag default) | [`../../packaging/systemd/graywolf.service`](../../packaging/systemd/graywolf.service) |
| Server entry | `pkg/webapi/server.go` | [`../../pkg/webapi/`](../../pkg/webapi/) |
| SPA fallback | `web/embed.go::SPAHandler` | [`../../web/embed.go`](../../web/embed.go) |
| Public (no-auth) endpoints | `/api/version`, `/api/auth/setup` | [`../../pkg/webapi/server.go`](../../pkg/webapi/server.go) |
| Auth for external clients | Desktop/Pi: `graywolf_session` cookie from `POST /api/auth/login`, enforced by `webauth.RequireAuth` on `/api/*` and `/tiles/*`. Android only: per-launch `Authorization: Bearer` gate (`wrapWithBearerIfSet`, token from env). **No CORS headers are emitted**, so a third-party browser app on another origin cannot call the API directly -- serve it same-origin behind a reverse proxy, or call graywolf from the app's own backend holding the session cookie. Non-browser integrations can skip HTTP entirely and use KISS TCP or AGWPE. | [`../../pkg/webauth/`](../../pkg/webauth/), [`../../pkg/app/wiring.go`](../../pkg/app/wiring.go) |
| WebSocket endpoint | `GET /api/ax25/terminal` (auth required, same-origin only). One WS per active LAPB session; multi-tab via multiple WS. JSON envelopes (`pkg/ax25termws/envelope.go`) carry connect/data/disconnect/abort and state/data_rx/link_stats/error in both directions. | [`../../pkg/webapi/ax25_terminal.go`](../../pkg/webapi/ax25_terminal.go) |
| OpenAPI reference | [`../handbook/api.html`](../handbook/api.html), [`../handbook/openapi.yaml`](../handbook/openapi.yaml) | (handbook copy of swag-generated spec) |
| Prometheus metrics | `GET /metrics` on the main HTTP listener (no auth, same bind as UI) | [`../../pkg/app/wiring.go`](../../pkg/app/wiring.go) |
| pprof debug listener (optional, off by default) | `-pprof <addr>` flag; e.g. `127.0.0.1:6060`. Dedicated listener + mux, **no auth**, exposes `/debug/pprof/{heap,goroutine,profile,trace,allocs,block,mutex,cmdline,symbol}`. Bind loopback only. Non-loopback bind logs a warning at startup. | [`../../pkg/app/wiring.go`](../../pkg/app/wiring.go) (`pprofComponent`) |
| Native APRS notifications (Android) | `MessageNotificationManager` streams `/api/messages/events` SSE with `Authorization: Bearer` (with reconnect catch-up) and posts `MessagingStyle` + `RemoteInput` reply / mark-read notifications for Phone, Wear OS, and Android Auto; `ActivityNotificationPoller` polls `/api/bulletins`, `/api/stations/alerts`, and `/api/stations/roster` in `GraywolfService` (honoring synced WebView notification preferences) so bulletins, emergencies, favorites, and new stations notify even when `MainActivity` is closed or backgrounded | [`../../android/app/src/main/kotlin/com/nw5w/graywolf/notify/`](../../android/app/src/main/kotlin/com/nw5w/graywolf/notify/) |
| Android Auto projection | `GraywolfCarAppService` + `GraywolfCarMapScreen` render split `MapWithContentTemplate` (or full-screen `NavigationTemplate`) via `AprsMapSurfaceRenderer`, reading `/api/stations`, `/api/stations/exclusions`, `/api/position`, and `POST /api/beacons/{id}/send` with phone `rfOnly`/`directRxOnly` sync via `WebAppInterface.setMapFilterPrefs` | [`../../android/app/src/main/kotlin/com/nw5w/graywolf/car/`](../../android/app/src/main/kotlin/com/nw5w/graywolf/car/) |
| Wear OS companion (`:wear`) | `WearBridgeService` serves Play Services Wearable Data Layer RPCs (`/graywolf/*_req`) directly from the local Go backend and pushes inbound messages (`/graywolf/inbound_msg`) to paired watches running `android/wear/` (station history, station detail, DM/tactical threads, voice/keyboard + quick-reply TX over RF) | [`../../android/app/src/main/kotlin/com/nw5w/graywolf/wear/`](../../android/app/src/main/kotlin/com/nw5w/graywolf/wear/), [`../../android/wear/`](../../android/wear/) |

## Modem IPC boundary

| Item | Value | Source |
|---|---|---|
| Wire format | `[4 BE bytes length][IpcMessage]` | [`../../proto/graywolf.proto`](../../proto/graywolf.proto), [`../../graywolf-modem/src/ipc/framing.rs`](../../graywolf-modem/src/ipc/framing.rs) |
| Unix transport | UDS at `${SocketDir}/<name>.sock` (default `os.TempDir()`) | [`../../pkg/modembridge/config.go`](../../pkg/modembridge/config.go) |
| Windows transport | TCP loopback, OS-chosen port; modem prints `<port>\n` on stdout | [`../../graywolf-modem/src/ipc/server.rs`](../../graywolf-modem/src/ipc/server.rs), [`../../pkg/modembridge/ipc_windows.go`](../../pkg/modembridge/ipc_windows.go) |
| Readiness signal | Modem writes `\n` (Unix) or `<port>\n` (Windows) to stdout before parent dials | [`../../graywolf-modem/src/ipc/server.rs`](../../graywolf-modem/src/ipc/server.rs) |
| Go bindings | [`../../pkg/ipcproto/`](../../pkg/ipcproto/) | Regenerated by `make proto` |
| Rust bindings | `OUT_DIR/graywolf.rs` via prost-build | [`../../graywolf-modem/build.rs`](../../graywolf-modem/build.rs) |

## TNC interfaces (network)

| Interface | Listen | Source | Handbook |
|---|---|---|---|
| KISS over TCP (server) | configurable via UI | [`../../pkg/kiss/server.go`](../../pkg/kiss/server.go) | [`../handbook/kiss.html`](../handbook/kiss.html) |
| KISS over TCP (client, dial-out) | configurable | [`../../pkg/kiss/client.go`](../../pkg/kiss/client.go) | [`../handbook/remote-kiss-tnc.html`](../handbook/remote-kiss-tnc.html) |
| KISS over Serial | configurable via UI | [`../../pkg/kiss/serial.go`](../../pkg/kiss/serial.go) | [`../handbook/kiss-serial.html`](../handbook/kiss-serial.html) |
| KISS over USB Serial (Android) | configurable via UI (Android tablet build only); type `usbserial`; vid:pid stored in `serial_device`; baud in `baud_rate`; bytes flow over the platform UDS to `UsbSerialAdapter`, then through `SerialSupervisor` into `pkg/kiss` (same data path as KISS over Bluetooth) | [`../../pkg/kiss/serial.go`](../../pkg/kiss/serial.go) (shared supervisor) + [`../../android/app/src/main/kotlin/com/nw5w/graywolf/platformsvc/UsbSerialAdapter.kt`](../../android/app/src/main/kotlin/com/nw5w/graywolf/platformsvc/UsbSerialAdapter.kt) (USB serial byte relay) | [`../handbook/kiss-usb-serial.html`](../handbook/kiss-usb-serial.html) |
| KISS over Bluetooth (Android) | configurable via UI (Android tablet build only) | [`../../pkg/kiss/serial.go`](../../pkg/kiss/serial.go) (shared supervisor) + [`../../android/app/src/main/kotlin/com/nw5w/graywolf/platformsvc/BtSerialAdapter.kt`](../../android/app/src/main/kotlin/com/nw5w/graywolf/platformsvc/BtSerialAdapter.kt) (RFCOMM byte relay) | [`../handbook/kiss-bluetooth.html`](../handbook/kiss-bluetooth.html) |
| AGWPE over TCP | `0.0.0.0:8000` (default when unset) | [`../../pkg/agw/`](../../pkg/agw/), [`../../pkg/webapi/dto/agw.go`](../../pkg/webapi/dto/agw.go) | [`../handbook/agwpe.html`](../handbook/agwpe.html) |

Adding a KISS InterfaceType requires updating dispatch in two independent places -- see [invariant 34](invariants.md).

## RX fanout

Inbound APRS frames (RF or IS) flow through `pkg/app/rxfanout.go`
(`dispatchRxFrame`) and `pkg/app/wiring.go` (`onIGateIsRxPacket`). The
Actions classifier inserts itself **ahead of** `aprsSubmit` (RF) and
**ahead of** `Router.SendPacket` (IS) for messages whose addressee
matches the trigger surface (station call + tactical aliases +
operator-defined listener addressees) AND whose info-field begins with
`@@`. Consumed packets do not produce `messages.in` rows. Because the
auto-ACK is emitted from inside the messages router and the classifier
short-circuits before it runs, the standard auto-ACK is NOT sent for
consumed Actions packets — the on-air reply text is what the sender's
client sees. See [invariant 26](invariants.md) and
[`actions.md`](actions.md) for the full hot path.

## Hardware / local resources

| Resource | Owner | Code | Handbook |
|---|---|---|---|
| Audio I/O | Rust (CPAL) | [`../../graywolf-modem/src/audio/`](../../graywolf-modem/src/audio/), [`../../graywolf-modem/src/sdr/`](../../graywolf-modem/src/sdr/) | [`../handbook/audio.html`](../handbook/audio.html) |
| PTT (drive) | Rust | [`../../graywolf-modem/src/tx/`](../../graywolf-modem/src/tx/) (`ptt_*.rs`) | [`../handbook/ptt.html`](../handbook/ptt.html) |
| PTT (enumerate) | Go | [`../../pkg/pttdevice/`](../../pkg/pttdevice/) | [`../handbook/ptt.html`](../handbook/ptt.html) |
| GPS (gpsd + serial NMEA) | Go | [`../../pkg/gps/`](../../pkg/gps/) | [`../handbook/gps.html`](../handbook/gps.html) |

PTT method/file mapping is in [`code-map.md`](code-map.md). The Go/Rust PTT split
is enforced by [invariant 9](invariants.md).

## Persistence

| File | Purpose | Code | Default path |
|---|---|---|---|
| `graywolf.db` (+`-shm`,`-wal`) | Config DB (SQLite, GORM, glebarez/sqlite, no cgo) | [`../../pkg/configstore/`](../../pkg/configstore/) | `./graywolf.db` (Unix); `%PROGRAMDATA%\Graywolf\graywolf.db` (Windows) |
| `graywolf-history.db` | Position-history SQLite (separate DB) | [`../../pkg/historydb/`](../../pkg/historydb/) | `./graywolf-history.db` (Unix); same dir on Windows |
| `graywolf-logs.db` (+`-shm`,`-wal`) | Circular slog-record ring (separate SQLite DB) | [`../../pkg/logbuffer/`](../../pkg/logbuffer/) | tmpfs (`/run/graywolf/` then `/dev/shm/graywolf/`) on Raspberry Pi / SD-card hosts and when `--logbuffer-ramdisk` is set; otherwise alongside `graywolf.db` |
| Tile cache dir | Offline PMTiles cache | [`../../pkg/mapscache/`](../../pkg/mapscache/) | flag `-tile-cache-dir`; derived from `dirname(-config) + /tiles` |
| `notes.yaml` | In-app release notes (embedded in binary) | [`../../pkg/releasenotes/`](../../pkg/releasenotes/) | n/a (`go:embed`) |

Operator handbook page for the history DB: [`../handbook/history-database.html`](../handbook/history-database.html).

## Logging

[`cmd/graywolf/main.go`](../../cmd/graywolf/main.go) builds the process logger by wrapping the console `slog.TextHandler` with [`logbuffer.Handler`](../../pkg/logbuffer/handler.go). The console handler keeps its operator-chosen level; the `logbuffer` wrapper captures every record at DEBUG and tees it into `graywolf-logs.db` -- a standalone SQLite file, not the main config DB. Records carry a `component` column derived from the slog group chain (e.g. `ptt.serial` from `slog.WithGroup("ptt").WithGroup("serial")`).

Path policy (resolved in [`pkg/logbuffer/path.go`](../../pkg/logbuffer/path.go)): on Raspberry Pi or SD-card-rooted hosts, and when the operator passes `--logbuffer-ramdisk`, the ring lives on tmpfs (`/run/graywolf/` preferred, `/dev/shm/graywolf/` fallback) so we don't burn flash. Everywhere else it sits next to `graywolf.db`. Ring size defaults to 2000 rows on tmpfs and 5000 on disk; the `LogBufferConfig.MaxRows` configstore singleton overrides that, with `0` disabling persistence entirely. The buffer feeds the future `graywolf flare` diagnostic submission CLI.

## Wire schema (flare submission contract)

The `graywolf flare` CLI (Plan 2b) and `graywolf-flare-server` (Plan 2c)
exchange a schema-versioned JSON document. The canonical struct tree
lives in graywolf at [`../../pkg/flareschema/`](../../pkg/flareschema/);
the JSON Schema generated from it commits to
[`../../docs/flareschema/v1.json`](../../docs/flareschema/v1.json) and is
regenerated via `make flareschema`.

graywolf-flare-server lives in its own repo and depends on this package
through go.mod — locally via a `replace` directive pointing at this
worktree, and in CI pinned to a tagged graywolf version. Bumping
`SchemaVersion` is therefore a coordinated change across both repos plus
a new committed `docs/flareschema/v<N>.json`.

`graywolf-modem` participates in the contract through its `--list-audio`
and `--list-usb` flags ([`../../graywolf-modem/src/list_audio.rs`](../../graywolf-modem/src/list_audio.rs),
[`../../graywolf-modem/src/list_usb.rs`](../../graywolf-modem/src/list_usb.rs)),
whose stdout JSON unmarshals directly into `flareschema.AudioDevices`
and `flareschema.USBTopology`. The cross-language guard is the
convergence test in [`../../pkg/flareschema/convergence_test.go`](../../pkg/flareschema/convergence_test.go),
which runs the modem binary at test time and parses its stdout into the
schema types.

## External services

| Service | Purpose | Code | Handbook |
|---|---|---|---|
| APRS-IS (`rotate.aprs2.net` etc.) | iGate session, login, filter, RF<->IS gating | [`../../pkg/igate/`](../../pkg/igate/) | [`../handbook/igate.html`](../handbook/igate.html) |
| `auth.nw5w.com` | graywolf-maps registration; per-device bearer token | [`../../pkg/mapsauth/`](../../pkg/mapsauth/) | [`../handbook/livemap.html`](../handbook/livemap.html) |
| `maps.nw5w.com` | tile fetch + offline PMTiles downloads (states, countries, provinces) | [`../../pkg/mapscache/`](../../pkg/mapscache/) | [`../handbook/livemap.html`](../handbook/livemap.html) |
| `maps.nw5w.com` (style assets) | proxied via `/api/maps/style/{path}` from a disk cache; pull-through on first browser request | [`../../pkg/mapsstyle/`](../../pkg/mapsstyle/) | [`../handbook/livemap.html`](../handbook/livemap.html) |
| GitHub Releases | Daily update poll | [`../../pkg/updatescheck/`](../../pkg/updatescheck/) | (no dedicated page) |
| `flare.nw5w.com` | graywolf flare submission receiver (graywolf-flare-server, see https://github.com/chrissnell/graywolf-flare-server) | [`../../pkg/diagcollect/submit/`](../../pkg/diagcollect/submit/) | (no dedicated handbook page yet) |

PMTiles infra (manifest gen, R2 sync, origin Worker) lives in `~/dev/graywolf-maps`,
not here. Integration spec: `~/dev/graywolf-maps/.context/graywolf-client-integration.md`.
See [invariant 7](invariants.md).

### IS-only station

A graywolf station can send and receive APRS Messages over APRS-IS
without any RF channel configured. The minimum setup:

1. Set the station callsign on the Callsign page.
2. Enable the iGate on the iGate page (TX channel = none / `0`, RF
   channel = none / `0` — the form defaults to those when no channels
   exist, and [`pkg/webapi/dto/channel_refs.go`](../../pkg/webapi/dto/channel_refs.go)
   short-circuits validation on `0`).
3. (Optional) On the Preferences page, set the Messages send path to
   `is_only` to skip the RF-first attempt. The default `is_fallback`
   already degrades to APRS-IS when no modem is running, but the
   explicit setting silences the "RF unavailable" log line on every
   send.

The APRS-IS passcode is auto-derived from the callsign by
[`pkg/callsign/passcode.go`](../../pkg/callsign/passcode.go); operators
do not enter it. A station with callsign `N0CALL` (the unset sentinel)
gets passcode `-1` and the sender's `readOnlyIS` gate at
[`pkg/messages/sender.go`](../../pkg/messages/sender.go) refuses IS
transmits, which is what makes "set a real callsign" the meaningful
gate on outbound IS messages.

Beacons can also run on an IS-only station: set a beacon's destination to
`is_only` and it is gated directly to APRS-IS with no RF channel. See
[`pkg/beacon/scheduler.go`](../../pkg/beacon/scheduler.go) (`sendBeaconWith`).

### Offline maps catalog

The Worker exposes `GET /manifest.json` (auth-gated) returning the
public download catalog: `{ schemaVersion: 1, generatedAt, countries[],
provinces[], states[], world? }`. Internal R2 paths and build
provenance are stripped before the response leaves the Worker. The
optional top-level `world` object (`{ name, sizeBytes, sha256, bbox,
maxZoom }`) is the single global low-detail basemap (z0-7, ~300 MB);
unlike the regional entries it carries a `maxZoom` cap.

Graywolf proxies that catalog at `GET /api/maps/catalog`. The
in-process [`pkg/mapscatalog/`](../../pkg/mapscatalog/) cache holds the
catalog for one hour with stale-on-error fallback, so the UI's picker
and the slug validator never block on a fresh fetch beyond first use.

Download slugs are namespaced. The grammar lives in
[`pkg/webapi/slug.go`](../../pkg/webapi/slug.go) and a parallel copy in
[`pkg/mapscache/manager.go`](../../pkg/mapscache/manager.go) (kept in
lockstep to dodge an import cycle):

- `state/<slug>` -- e.g. `state/colorado`
- `country/<iso2>` -- e.g. `country/de` (cn and ru are forbidden at
  parse time, not just catalog membership)
- `province/<iso2>/<slug>` -- e.g. `province/ca/british-columbia`
- `world` -- the single global archive (no sub-segments), served from
  `/download/world.pmtiles`

On disk the slashes become subdirectory separators:
`<TileCacheDir>/state/colorado.pmtiles`,
`<TileCacheDir>/country/de.pmtiles`,
`<TileCacheDir>/province/ca/british-columbia.pmtiles`,
`<TileCacheDir>/world.pmtiles`. Pre-namespaced
installs (where every archive sat directly in `<TileCacheDir>/`) are
migrated on startup by `mapsCache.MigrateLegacyArchives` (file move)
and `store.MigrateMapsDownloadSlugs` (DB row update); both idempotent.

The `/tiles/{multi-segment}.pmtiles` route on the outer mux strips the
prefix and `.pmtiles` suffix, sets the rest as the slug, and delegates
to `webapi.Server.ServeTilesPMTiles`. Tile serving checks slug
*grammar* only (`validSlugGrammar`), not catalog membership, so a Worker
outage never bricks an already-downloaded archive; catalog lookups
(`resolveSlug`) are reserved for start/delete/status handlers.

The offline-safe render-bounds source `GET /api/maps/local-bounds`
returns, per completed slug, `{ bbox, maxZoom }` snapshotted into
`maps_downloads` at download time (`maxZoom` is 0 for regional
archives, >0 for the capped world archive). The browser-side federated
tile dispatcher (`web/.../gw-federated-protocol.js`) ranks every
archive whose bbox covers a tile by ascending bbox area, so a regional
download is always tried before the globe-spanning `world` archive and
never shadowed by it. The world archive's `maxZoom` lets the dispatcher
skip zooms it cannot hold; when `world` is the *only* download, the
MapLibre vector source is registered with that `maxzoom` so the client
overzooms the top tile instead of requesting (and missing) higher zooms
offline.

### Offline maps style assets

The MapLibre style depends on a set of resources hosted by the graywolf-maps
Worker: `style.json`, `shields.json`, sprite (JSON + PNG + 2x PNG), per-fontstack
glyph PBFs, and `tiles.json`. Graywolf proxies all of these at
`GET /api/maps/style/{path}` from a disk-backed pull-through cache rooted at
`<TileCacheDir>/style/`. There is no startup network access: graywolf boots
fine offline. The first online browser request for any style asset hydrates
that asset to disk; every subsequent request (online or offline, same
browser or LAN guest) serves from disk.

`POST /api/maps/downloads/{slug}` piggybacks a background glyph pre-warm:
the operator is provably online when starting a region download, so this
is the right moment to top up the long tail of glyph ranges that MapLibre
may never request before the user goes offline. The pre-warm reads the
cached style.json (which the download path also seeds), discovers
fontstacks via `text-font` layer keys, and fetches each glyph range
0-255 through 65280-65535 per fontstack with a "stop after 4 consecutive
404s" bail-out per fontstack. Best-effort; failures are logged at DEBUG.

The `style.json` body is rewritten on every serve so its `glyphs`,
`sprite`, and `sources.*.url` fields point at the local proxy instead
of `maps.nw5w.com`. The terrarium elevation source on `s3.amazonaws.com`
is left untouched — DEM/hillshading is out of scope for the offline
path.

Failure modes:
- Graywolf host can't reach upstream + no cache: 502 from the proxy.
  This also happens when the *browser* is online but the graywolf host
  isn't (DNS, firewall, Pi-hole). `Cache.Get` logs a WARN
  (`mapsstyle: upstream fetch failed and no usable cached copy`), throttled
  globally to one line per minute with a `suppressed` count; canceled
  browser requests aren't logged. The browser falls back to the OSM
  raster style with a toast (`web/src/lib/map/basemap-style.js`), and
  every later style rebuild retries the graywolf style. Upstream errors
  have the `*url.Error` wrapper removed in `fetchUpstream` because its
  URL carries the `?t=` bearer token.
- Online + no cache: first request hydrates upstream-to-disk in a few
  hundred ms, then renders normally. Concurrent first requests for the
  same asset are coalesced (one upstream call, all callers share).
- Corrupt cache: a cached `.json` asset that isn't valid JSON is
  treated as a miss (WARN `mapsstyle: cached copy is corrupt,
  refetching`) and overwritten by the upstream copy; with upstream down
  it 502s rather than serving the bad copy. An upstream 200 whose
  `.json` body isn't valid JSON (captive portal) is rejected and never
  written to disk. Binary assets (PNG, PBF) aren't validated.
- Unwritable style dir: startup calls `styleCache.CheckWritable()`
  (`pkg/app/wiring.go`) and logs a WARN naming
  `<TileCacheDir>/style` if it can't create the dir or write a probe
  file. Not fatal: the map works online (every request re-fetches
  upstream and logs `mapsstyle: write disk failed`), but nothing is
  cached, so there's no style offline.
- Online + stale cache: cache copies survive across restarts; refresh
  happens implicitly on the next map download via the prewarm hook,
  which re-fetches the eagerly-needed assets.

## Off-repo, operator-managed (Linux service install)

| Path | Source |
|---|---|
| `/usr/bin/graywolf`, `/usr/bin/graywolf-modem` | nfpm via `.goreleaser.yml` |
| `/usr/lib/systemd/system/graywolf.service` | [`../../packaging/systemd/graywolf.service`](../../packaging/systemd/graywolf.service) |
| `/etc/udev/rules.d/99-graywolf-cm108.rules` | [`../../packaging/udev/99-graywolf-cm108.rules`](../../packaging/udev/99-graywolf-cm108.rules) |
| `/var/lib/graywolf/{graywolf.db,graywolf-history.db,tiles/}` | systemd `StateDirectory=graywolf` |
| `graywolf` user; groups `audio`, `dialout`, `plugdev`, `gpio` | [`../../packaging/scripts/postinstall.sh`](../../packaging/scripts/postinstall.sh) |

## graywolf flare CLI (diagnostic submission)

Path through the system on `graywolf flare` invocation:

1. **Discovery** — `pkg/diagcollect/dbpath.go` resolves `graywolf.db` (flag -> env -> service-install -> user-config -> CWD); `pkg/diagcollect/modem.go` resolves `graywolf-modem` (mirroring `pkg/app/modem.go` lookup order).
2. **Collection** — `pkg/diagcollect/Collect` walks every domain (configstore, system, service, PTT, GPS, audio, USB, CM108, logs). Each collector emits a typed `flareschema.<Section>` plus `[]CollectorIssue` so a domain failure never aborts the whole flare. Audio/USB/CM108 shell out to `graywolf-modem --list-audio` / `--list-usb` / `--list-cm108` (see [`../../graywolf-modem/src/list_audio.rs`](../../graywolf-modem/src/list_audio.rs), [`list_usb.rs`](../../graywolf-modem/src/list_usb.rs)).
3. **Redaction** — `pkg/diagcollect/redact` runs a single regex-table scrub plus a per-submission hostname hash. APRS callsigns are deliberately NOT redacted (see invariants).
4. **Review** — `pkg/diagcollect/review` paginates the scrubbed payload and accepts one keystroke at a time (s/c/e/r). The user can stack ad-hoc redactions through `r`.
5. **Submission** — `pkg/diagcollect/submit` POSTs `application/json` to `<server>/api/v1/submit`. 5xx responses save the body to `~/.local/state/graywolf/pending-flare-<unix-ts>.json` (mode 0600) so the operator can retry. The CLI does not persist any per-flare state on success; if a follow-up submission is needed the operator just runs `graywolf flare` again.

The wire contract (`flareschema.Flare` -> `flareschema.SubmitResponse`) is the only surface graywolf-flare-server (Plan 2c) sees.

**Plan 2d superseded the wiki-bundle CI plan.** The flare-server keeps the upload endpoint compiled but unused; graywolf release CI does not sign or POST a bundle. The wiki lives in this repo and is consumed in-session by Claude agents, not by an LLM-API call.

## Deployment targets

| Target | Path / source |
|---|---|
| Tarball / zip | goreleaser archives (linux/darwin/windows × amd64/arm64; no win-arm64) |
| `.deb`, `.rpm` | goreleaser nfpm |
| Arch AUR (`graywolf-aprs`) | [`../../packaging/aur/`](../../packaging/aur/) |
| Windows installer | [`../../packaging/nsis/graywolf.nsi`](../../packaging/nsis/graywolf.nsi) (NSIS, hand-driven outside goreleaser) |
| OCI image | `ghcr.io/chrissnell/graywolf:<tag>` (linux amd64/arm64 manifest list) |

Build details and triggers live in [`build-pipelines.md`](build-pipelines.md).
