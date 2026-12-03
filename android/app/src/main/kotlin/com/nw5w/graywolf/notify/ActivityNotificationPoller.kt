package com.nw5w.graywolf.notify

import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Context
import android.content.Intent
import android.os.Build
import android.util.Log
import androidx.core.app.NotificationCompat
import com.nw5w.graywolf.MainActivity
import com.nw5w.graywolf.R
import com.nw5w.graywolf.api.BulletinDto
import com.nw5w.graywolf.api.GraywolfLocalApi
import com.nw5w.graywolf.api.StationAlertDto
import com.nw5w.graywolf.api.StationHistoryFilter
import com.nw5w.graywolf.api.StationRosterDto
import org.json.JSONObject
import java.net.URLEncoder
import java.nio.charset.StandardCharsets
import java.util.Locale
import java.util.concurrent.atomic.AtomicBoolean

data class NativeAlert(
    val kind: String,
    val notifId: Int,
    val channelId: String,
    val title: String,
    val body: String,
    val hashRoute: String,
    val highPriority: Boolean = false,
)

/**
 * Pure diffing engine evaluating incoming APRS bulletins, emergency status assertions,
 * favorite stations, and newly-heard stations against user preferences and exclusions.
 */
class ActivityNotificationEngine(
    initialKnownStations: Map<String, Long> = emptyMap(),
) {
    private val knownStations = HashMap<String, Long>(initialKnownStations)
    private val seenBulletinIds = HashSet<Long>()
    private val activeEmergencyCalls = HashSet<String>()
    private var seededSession = false
    private val preloadedKnownStations = initialKnownStations.isNotEmpty()

    fun snapshotKnownStations(maxEntries: Int = MAX_KNOWN_STATIONS): Map<String, Long> {
        if (knownStations.size <= maxEntries) return HashMap(knownStations)
        return knownStations.entries
            .sortedByDescending { it.value }
            .take(maxEntries)
            .associate { it.key to it.value }
    }

    fun evaluate(
        bulletins: List<BulletinDto>,
        alerts: List<StationAlertDto>,
        roster: List<StationRosterDto>,
        favorites: Collection<String>,
        exclusions: Collection<String>,
        prefs: MainActivity.NotificationPrefs,
        rfOnly: Boolean,
        directRxOnly: Boolean,
        nowMs: Long = System.currentTimeMillis(),
    ): List<NativeAlert> {
        val initialPass = !seededSession
        if (!seededSession) {
            seededSession = true
            for (b in bulletins) {
                if (b.unread && b.id > 0L) seenBulletinIds.add(b.id)
            }
            for (a in alerts) {
                val cs = a.callsign.trim().uppercase(Locale.US)
                if (cs.isNotEmpty()) activeEmergencyCalls.add(cs)
            }
            if (!preloadedKnownStations) {
                for (r in roster) {
                    val cs = r.callsign.trim().uppercase(Locale.US)
                    if (cs.isEmpty()) continue
                    val heardMs = parseRosterTimestamp(r, nowMs)
                    val prev = knownStations[cs] ?: 0L
                    if (heardMs > prev) knownStations[cs] = heardMs
                }
                return emptyList()
            }
        }

        val out = ArrayList<NativeAlert>()

        // 1. Inbound unread bulletins
        val activeUnreadIds = HashSet<Long>(bulletins.size)
        for (b in bulletins) {
            if (b.unread && b.id > 0L) activeUnreadIds.add(b.id)
        }
        seenBulletinIds.retainAll(activeUnreadIds)
        if (!initialPass && prefs.bulletinEnabled) {
            for (b in bulletins) {
                if (!b.unread || b.id <= 0L) continue
                if (!seenBulletinIds.add(b.id)) continue
                val from = b.fromCall.ifBlank { "Station" }
                val slot = b.slot.ifBlank { "BLN" }
                out.add(
                    NativeAlert(
                        kind = KIND_BULLETIN,
                        notifId = 30_000 + ((b.id and 0x7FFF).toInt()),
                        channelId = CHANNEL_BULLETINS,
                        title = "Bulletin $slot ($from)",
                        body = b.text.ifBlank { "(empty bulletin)" },
                        hashRoute = "#/bulletins?focus=${b.id}",
                    ),
                )
            }
        }

        // 2. Emergency status assertions (transition into alerts)
        val currentAlertCalls = HashSet<String>(alerts.size)
        for (a in alerts) {
            val cs = a.callsign.trim().uppercase(Locale.US)
            if (cs.isNotEmpty()) currentAlertCalls.add(cs)
        }
        activeEmergencyCalls.retainAll(currentAlertCalls)
        if (!initialPass && prefs.stationEmergencyEnabled) {
            for (a in alerts) {
                val cs = a.callsign.trim().uppercase(Locale.US)
                if (cs.isEmpty()) continue
                if (!activeEmergencyCalls.add(cs)) continue
                if (StationHistoryFilter.isExcluded(a.callsign, exclusions)) continue
                out.add(
                    NativeAlert(
                        kind = KIND_EMERGENCY,
                        notifId = 40_000 + (cs.hashCode() and 0x7FFF),
                        channelId = CHANNEL_EMERGENCY,
                        title = "EMERGENCY: ${a.callsign}",
                        body = a.statusText.ifBlank { "Station asserting Emergency status" },
                        hashRoute = buildMapFocusRoute(a.callsign, a.lat, a.lon),
                        highPriority = true,
                    ),
                )
            }
        }

        // 3. Favorites & newly heard stations (staleness-based against knownStations)
        val thresholdMs = if (prefs.stationNewThresholdSecs <= 0) {
            Long.MAX_VALUE
        } else {
            prefs.stationNewThresholdSecs.toLong() * 1000L
        }
        for (r in roster) {
            val rawCall = r.callsign.trim()
            if (rawCall.isEmpty()) continue
            val upperCall = rawCall.uppercase(Locale.US)
            val heardMs = parseRosterTimestamp(r, nowMs)
            val prevMs = knownStations[upperCall]

            val crossed = prevMs == null ||
                (thresholdMs != Long.MAX_VALUE && (heardMs - prevMs) >= thresholdMs)
            if (prevMs == null || heardMs > prevMs) {
                knownStations[upperCall] = heardMs
            }

            if (StationHistoryFilter.isExcluded(rawCall, exclusions)) continue
            if (!crossed) continue

            val isFavorite = StationHistoryFilter.isExcluded(rawCall, favorites)
            if (isFavorite) {
                if (!prefs.stationFavoriteEnabled) continue
                out.add(
                    NativeAlert(
                        kind = KIND_FAVORITE,
                        notifId = 50_000 + (upperCall.hashCode() and 0x7FFF),
                        channelId = CHANNEL_STATIONS,
                        title = "Favorite station: $rawCall",
                        body = buildStationBody(r),
                        hashRoute = buildMapFocusRoute(rawCall, r.lat, r.lon),
                    ),
                )
                continue
            }

            if (!prefs.stationNewEnabled) continue
            if (r.isDigipeater || r.isRepeater) continue
            if (r.isWeatherStation && !prefs.stationNewIncludeWeather) continue
            if (directRxOnly) {
                if (StationHistoryFilter.parseTimestampMs(r.lastDirectHeard) <= 0L) continue
            } else if (rfOnly) {
                if (!r.direction.equals("RX", ignoreCase = true) || r.gated) continue
            }

            out.add(
                NativeAlert(
                    kind = KIND_STATION_NEW,
                    notifId = 60_000 + (upperCall.hashCode() and 0x7FFF),
                    channelId = CHANNEL_STATIONS,
                    title = "New station: $rawCall",
                    body = buildStationBody(r),
                    hashRoute = buildMapFocusRoute(rawCall, r.lat, r.lon),
                ),
            )
        }

        trimKnownStationsIfNeeded()
        return out
    }

    private fun trimKnownStationsIfNeeded() {
        if (knownStations.size <= MAX_KNOWN_STATIONS) return
        val keep = knownStations.entries
            .sortedByDescending { it.value }
            .take(MAX_KNOWN_STATIONS)
            .associate { it.key to it.value }
        knownStations.clear()
        knownStations.putAll(keep)
    }

    private fun parseRosterTimestamp(r: StationRosterDto, fallbackMs: Long): Long {
        val parsed = StationHistoryFilter.parseTimestampMs(r.lastHeard)
        return if (parsed > 0L) parsed else fallbackMs
    }

    private fun buildStationBody(r: StationRosterDto): String {
        val path = when {
            StationHistoryFilter.parseTimestampMs(r.lastDirectHeard) > 0L -> "Heard direct over RF"
            !r.gated && r.direction.equals("RX", ignoreCase = true) -> "Heard over RF"
            else -> "Heard via APRS-IS"
        }
        return "$path — tap to view on map"
    }

    companion object {
        const val KIND_BULLETIN = "bulletin"
        const val KIND_EMERGENCY = "emergency"
        const val KIND_FAVORITE = "favorite"
        const val KIND_STATION_NEW = "station_new"

        const val CHANNEL_BULLETINS = "graywolf_aprs_bulletins"
        const val CHANNEL_EMERGENCY = "graywolf_aprs_emergency"
        const val CHANNEL_STATIONS = "graywolf_aprs_stations"

        private const val MAX_KNOWN_STATIONS = 2000

        fun buildMapFocusRoute(callsign: String, lat: Double, lon: Double): String {
            val enc = URLEncoder.encode(callsign.trim(), StandardCharsets.UTF_8.name())
            return String.format(Locale.US, "#/map?focus=%s&lat=%.5f&lon=%.5f", enc, lat, lon)
        }
    }
}

/**
 * Background poller running inside [GraywolfService] that raises native OS / Wear / Auto-compatible
 * notifications for APRS bulletins, emergency status assertions, favorites, and new stations even
 * when [MainActivity] is backgrounded or closed.
 */
class ActivityNotificationPoller(
    private val context: Context,
    private val api: GraywolfLocalApi,
    private val foregroundProvider: () -> Boolean = { MainActivity.isForeground },
    private val notificationPrefsProvider: () -> MainActivity.NotificationPrefs = { MainActivity.loadNotificationPrefs(context) },
    private val mapFilterPrefsProvider: () -> Pair<Boolean, Boolean> = { MainActivity.loadMapFilterPrefs(context) },
) {
    private val running = AtomicBoolean(false)
    private var pollThread: Thread? = null

    fun start() {
        if (!running.compareAndSet(false, true)) return
        ensureChannels()
        val engine = ActivityNotificationEngine(loadKnownStations())
        pollThread = Thread({
            // Give the Go HTTP listener a brief moment after readiness before first poll.
            try {
                Thread.sleep(2_000L)
            } catch (_: InterruptedException) {
                return@Thread
            }
            while (running.get()) {
                try {
                    val prefs = notificationPrefsProvider()
                    val (rfOnly, directRxOnly) = mapFilterPrefsProvider()
                    val bulletins = api.fetchUnreadBulletins()
                    val alerts = api.fetchStationAlerts()
                    val roster = if (prefs.stationFavoriteEnabled || prefs.stationNewEnabled) {
                        api.fetchStationRoster()
                    } else {
                        emptyList()
                    }
                    val favorites = if (prefs.stationFavoriteEnabled) api.fetchFavorites() else emptyList()
                    val exclusions = api.fetchExclusions()

                    val fired = engine.evaluate(
                        bulletins = bulletins,
                        alerts = alerts,
                        roster = roster,
                        favorites = favorites,
                        exclusions = exclusions,
                        prefs = prefs,
                        rfOnly = rfOnly,
                        directRxOnly = directRxOnly,
                    )
                    saveKnownStations(engine.snapshotKnownStations())

                    val inFg = foregroundProvider()
                    for (alert in fired) {
                        if (!inFg || alert.kind == ActivityNotificationEngine.KIND_EMERGENCY) {
                            postNativeNotification(alert)
                        }
                    }
                } catch (t: Throwable) {
                    if (running.get()) {
                        Log.w(TAG, "activity poll failed: $t")
                    }
                }
                if (!running.get()) break
                try {
                    Thread.sleep(POLL_INTERVAL_MS)
                } catch (_: InterruptedException) {
                    break
                }
            }
        }, "graywolf-activity-notify").apply {
            isDaemon = true
            start()
        }
    }

    fun stop() {
        running.set(false)
        pollThread?.interrupt()
        pollThread = null
    }

    private fun postNativeNotification(alert: NativeAlert) {
        ensureChannels()
        val tapIntent = Intent(context, MainActivity::class.java).apply {
            putExtra(MainActivity.EXTRA_HASH_ROUTE, alert.hashRoute)
            flags = Intent.FLAG_ACTIVITY_SINGLE_TOP or Intent.FLAG_ACTIVITY_CLEAR_TOP
        }
        val tapPending = PendingIntent.getActivity(
            context,
            alert.notifId,
            tapIntent,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val priority = if (alert.highPriority) {
            NotificationCompat.PRIORITY_MAX
        } else {
            NotificationCompat.PRIORITY_HIGH
        }
        val notif = NotificationCompat.Builder(context, alert.channelId)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(alert.title)
            .setContentText(alert.body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(alert.body))
            .setPriority(priority)
            .setCategory(
                if (alert.highPriority) NotificationCompat.CATEGORY_ALARM else NotificationCompat.CATEGORY_SOCIAL,
            )
            .setAutoCancel(true)
            .setContentIntent(tapPending)
            .extend(
                NotificationCompat.WearableExtender()
                    .setContentIntentAvailableOffline(true),
            )
            .build()

        val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
        nm.notify(alert.notifId, notif)
    }

    private fun ensureChannels() {
        if (Build.VERSION.SDK_INT < Build.VERSION_CODES.O) return
        val nm = context.getSystemService(Context.NOTIFICATION_SERVICE) as? NotificationManager ?: return
        val specs = listOf(
            Triple(ActivityNotificationEngine.CHANNEL_BULLETINS, "APRS Bulletins", "Incoming unread APRS bulletins"),
            Triple(ActivityNotificationEngine.CHANNEL_EMERGENCY, "Station Emergencies", "Mic-E Emergency station alerts"),
            Triple(ActivityNotificationEngine.CHANNEL_STATIONS, "Heard Stations & Favorites", "Favorite and newly heard APRS stations"),
        )
        for ((id, name, desc) in specs) {
            if (nm.getNotificationChannel(id) == null) {
                nm.createNotificationChannel(
                    NotificationChannel(id, name, NotificationManager.IMPORTANCE_HIGH).apply {
                        description = desc
                    },
                )
            }
        }
    }

    private fun loadKnownStations(): Map<String, Long> {
        return try {
            val raw = context.getSharedPreferences(PREFS_KNOWN_STATIONS, Context.MODE_PRIVATE)
                .getString(KEY_KNOWN_JSON, null)
                ?: return emptyMap()
            val obj = JSONObject(raw)
            val map = HashMap<String, Long>(obj.length())
            val keys = obj.keys()
            while (keys.hasNext()) {
                val k = keys.next()
                val v = obj.optLong(k, 0L)
                if (v > 0L) map[k] = v
            }
            map
        } catch (_: Throwable) {
            emptyMap()
        }
    }

    private fun saveKnownStations(map: Map<String, Long>) {
        try {
            val obj = JSONObject()
            for ((k, v) in map) {
                obj.put(k, v)
            }
            context.getSharedPreferences(PREFS_KNOWN_STATIONS, Context.MODE_PRIVATE)
                .edit()
                .putString(KEY_KNOWN_JSON, obj.toString())
                .apply()
        } catch (_: Throwable) {
        }
    }

    companion object {
        private const val TAG = "ActivityNotifyPoller"
        private const val POLL_INTERVAL_MS = 30_000L
        private const val PREFS_KNOWN_STATIONS = "graywolf-known-stations"
        private const val KEY_KNOWN_JSON = "known_map_v1"
    }
}
