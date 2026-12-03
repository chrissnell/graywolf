package com.nw5w.graywolf.notify

import com.nw5w.graywolf.MainActivity
import com.nw5w.graywolf.api.BulletinDto
import com.nw5w.graywolf.api.GraywolfLocalApi
import com.nw5w.graywolf.api.StationAlertDto
import com.nw5w.graywolf.api.StationRosterDto
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class ActivityNotificationTest {

    private fun rosterRow(
        callsign: String,
        direction: String = "RX",
        gated: Boolean = false,
        lastDirect: String = "",
        lastHeard: String = "2026-11-28T10:00:00Z",
        isDigi: Boolean = false,
        isWx: Boolean = false,
        isRepeater: Boolean = false,
    ) = StationRosterDto(
        callsign = callsign,
        symbolTable = "/",
        symbolCode = ">",
        lat = 34.73,
        lon = -86.58,
        direction = direction,
        gated = gated,
        lastDirectHeard = lastDirect,
        lastHeard = lastHeard,
        isDigipeater = isDigi,
        isWeatherStation = isWx,
        isRepeater = isRepeater,
    )

    @Test
    fun `first unseeded poll grandfathers existing items without notifying`() {
        val engine = ActivityNotificationEngine()
        val fired = engine.evaluate(
            bulletins = listOf(BulletinDto(1L, "in", "BLN0", "W1AW", "Old bln", false, true, "", "")),
            alerts = listOf(StationAlertDto("K4EMG", 0, "Help", 34.7, -86.5, "2026-11-28T10:00:00Z")),
            roster = listOf(rosterRow("FAV1")),
            favorites = listOf("FAV1"),
            exclusions = emptyList(),
            prefs = MainActivity.NotificationPrefs(stationNewEnabled = true),
            rfOnly = false,
            directRxOnly = false,
            nowMs = 1_000_000L,
        )
        assertTrue(fired.isEmpty())
    }

    @Test
    fun `new unread bulletins and emergency transitions emit notifications`() {
        val engine = ActivityNotificationEngine()
        engine.evaluate(
            bulletins = listOf(BulletinDto(1L, "in", "BLN0", "W1AW", "Old bln", false, true, "", "")),
            alerts = emptyList(),
            roster = emptyList(),
            favorites = emptyList(),
            exclusions = emptyList(),
            prefs = MainActivity.NotificationPrefs(),
            rfOnly = false,
            directRxOnly = false,
        )

        val fired = engine.evaluate(
            bulletins = listOf(
                BulletinDto(1L, "in", "BLN0", "W1AW", "Old bln", false, true, "", ""),
                BulletinDto(2L, "in", "BLN1", "N4WXI", "Net starting now", false, true, "", ""),
            ),
            alerts = listOf(
                StationAlertDto("K4EMG-9", 0, "Flat tire on I-65", 34.71, -86.59, "2026-11-28T10:01:00Z"),
            ),
            roster = emptyList(),
            favorites = emptyList(),
            exclusions = emptyList(),
            prefs = MainActivity.NotificationPrefs(),
            rfOnly = false,
            directRxOnly = false,
        )

        assertEquals(2, fired.size)
        val bln = fired.first { it.kind == ActivityNotificationEngine.KIND_BULLETIN }
        assertEquals("Bulletin BLN1 (N4WXI)", bln.title)
        assertEquals("#/bulletins?focus=2", bln.hashRoute)
        assertEquals(bln.hashRoute, MainActivity.sanitizeHashRoute(bln.hashRoute))

        val emg = fired.first { it.kind == ActivityNotificationEngine.KIND_EMERGENCY }
        assertTrue(emg.highPriority)
        assertEquals("EMERGENCY: K4EMG-9", emg.title)
        assertEquals(emg.hashRoute, MainActivity.sanitizeHashRoute(emg.hashRoute))
    }

    @Test
    fun `favorites bypass infra filters while exclusions suppress everything`() {
        val engine = ActivityNotificationEngine()
        val t0 = 1_700_000_000_000L
        engine.evaluate(
            bulletins = emptyList(),
            alerts = emptyList(),
            roster = emptyList(),
            favorites = emptyList(),
            exclusions = emptyList(),
            prefs = MainActivity.NotificationPrefs(stationNewEnabled = true),
            rfOnly = false,
            directRxOnly = false,
            nowMs = t0,
        )

        val fired = engine.evaluate(
            bulletins = emptyList(),
            alerts = emptyList(),
            roster = listOf(
                rosterRow("MYDIGI-2", isDigi = true, gated = true, direction = "IS", lastHeard = "2026-11-28T10:05:00Z"),
                rosterRow("EXCL-1", lastHeard = "2026-11-28T10:05:00Z"),
                rosterRow("W4DIGI-1", isDigi = true, lastHeard = "2026-11-28T10:05:00Z"),
                rosterRow("WX4STN-13", isWx = true, lastHeard = "2026-11-28T10:05:00Z"),
                rosterRow("GATED-1", gated = true, direction = "IS", lastHeard = "2026-11-28T10:05:00Z"),
                rosterRow("DIRECT-7", lastDirect = "2026-11-28T10:05:00Z", lastHeard = "2026-11-28T10:05:00Z"),
            ),
            favorites = listOf("MYDIGI*", "EXCL*"),
            exclusions = listOf("EXCL*"),
            prefs = MainActivity.NotificationPrefs(
                stationFavoriteEnabled = true,
                stationNewEnabled = true,
                stationNewIncludeWeather = false,
            ),
            rfOnly = true,
            directRxOnly = false,
        )

        // Expected: MYDIGI-2 (favorite bypasses digi+rf filter), DIRECT-7 (RF new station).
        // Excluded: EXCL-1 (excluded beats favorite), W4DIGI-1 (digi), WX4STN-13 (wx off), GATED-1 (rfOnly).
        assertEquals(listOf("Favorite station: MYDIGI-2", "New station: DIRECT-7"), fired.map { it.title })
    }

    @Test
    fun `json parsers decode bulletins alerts and roster and sanitize routes`() {
        val bln = GraywolfLocalApi.parseBulletinsJson(
            """[{"id":5,"direction":"in","slot":"BLN0","from_call":"K4ABC","text":"Test bln","is_announcement":false,"unread":true,"created_at":"t","updated_at":"t"}]""",
        )
        assertEquals(1, bln.size)
        assertEquals("BLN0", bln[0].slot)

        val alerts = GraywolfLocalApi.parseStationAlertsJson(
            """[{"callsign":"K4EMG","status_code":0,"status_text":"SOS","lat":34.7,"lon":-86.6,"last_heard":"t"}]""",
        )
        assertEquals(1, alerts.size)
        assertEquals("SOS", alerts[0].statusText)

        val roster = GraywolfLocalApi.parseStationRosterJson(
            """[{"callsign":"N4TEST","symbol_table":"/","symbol_code":">","lat":34.7,"lon":-86.6,"direction":"RX","gated":false,"last_direct_heard":"t","last_heard":"t","is_digipeater":false,"is_weather_station":false,"is_repeater":false}]""",
        )
        assertEquals(1, roster.size)
        assertEquals("N4TEST", roster[0].callsign)

        assertNull(MainActivity.sanitizeHashRoute("#/bulletins?focus=abc"))
        assertEquals("#/map?focus=K4ABC-9&lat=34.73000&lon=-86.58000", MainActivity.sanitizeHashRoute("#/map?focus=K4ABC-9&lat=34.73000&lon=-86.58000"))
    }
}
