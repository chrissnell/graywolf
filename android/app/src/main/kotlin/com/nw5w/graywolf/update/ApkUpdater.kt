package com.nw5w.graywolf.update

import android.app.Activity
import android.content.Intent
import android.net.Uri
import android.provider.Settings
import android.util.Log
import androidx.core.content.FileProvider
import java.io.File
import java.io.FileOutputStream
import java.net.HttpURLConnection
import java.net.URL
import java.util.Locale
import kotlin.concurrent.thread

/**
 * Downloads a release APK from GitHub Releases into cache/updates/ and hands
 * it to Android's package installer via FileProvider.
 */
object ApkUpdater {
    private const val TAG = "ApkUpdater"
    private const val MAX_REDIRECTS = 5
    private const val CONNECT_TIMEOUT_MS = 15_000
    private const val READ_TIMEOUT_MS = 60_000

    private val ALLOWED_HOSTS = setOf(
        "github.com",
        "objects.githubusercontent.com",
        "release-assets.githubusercontent.com",
    )

    internal fun isAllowedDownloadUrl(rawUrl: String): Boolean {
        return try {
            val uri = URL(rawUrl)
            if (!uri.protocol.equals("https", ignoreCase = true)) return false
            val host = uri.host.lowercase(Locale.US)
            host in ALLOWED_HOSTS
        } catch (_: Throwable) {
            false
        }
    }

    internal fun sanitizeVersion(raw: String): String {
        var cleaned = raw.filter { it.isLetterOrDigit() || it == '.' || it == '_' || it == '-' }
        while (cleaned.contains("..")) {
            cleaned = cleaned.replace("..", ".")
        }
        return cleaned.trim('.').ifEmpty { "latest" }
    }

    internal fun hasApkMagic(file: File): Boolean {
        if (!file.isFile || file.length() < 4L) return false
        return try {
            file.inputStream().use { inp ->
                val hdr = ByteArray(4)
                inp.read(hdr) == 4 &&
                    hdr[0] == 0x50.toByte() &&
                    hdr[1] == 0x4B.toByte() &&
                    hdr[2] == 0x03.toByte() &&
                    hdr[3] == 0x04.toByte()
            }
        } catch (_: Throwable) {
            false
        }
    }

    fun downloadAndInstall(
        activity: Activity,
        downloadUrl: String,
        version: String,
        onProgress: (Int) -> Unit,
        onResult: (Boolean, String) -> Unit,
    ) {
        if (!isAllowedDownloadUrl(downloadUrl)) {
            onResult(false, "Blocked disallowed update URL.")
            return
        }
        if (!activity.packageManager.canRequestPackageInstalls()) {
            activity.runOnUiThread {
                try {
                    val settingsIntent = Intent(
                        Settings.ACTION_MANAGE_UNKNOWN_APP_SOURCES,
                        Uri.parse("package:${activity.packageName}"),
                    )
                    activity.startActivity(settingsIntent)
                } catch (t: Throwable) {
                    Log.w(TAG, "unable to open unknown-sources settings: $t")
                }
            }
            onResult(false, "Enable 'Install unknown apps' for Graywolf, then tap Install update again.")
            return
        }

        thread(name = "graywolf-apk-update", isDaemon = true) {
            var conn: HttpURLConnection? = null
            val updatesDir = File(activity.cacheDir, "updates").apply { mkdirs() }
            updatesDir.listFiles()?.forEach { old ->
                if (old.name.endsWith(".apk") || old.name.endsWith(".part")) {
                    old.delete()
                }
            }
            val safeVer = sanitizeVersion(version)
            val partFile = File(updatesDir, "graywolf-$safeVer.apk.part")
            val apkFile = File(updatesDir, "graywolf-$safeVer.apk")

            try {
                conn = openFollowingAllowedRedirects(downloadUrl)
                val code = conn.responseCode
                if (code !in 200..299) {
                    throw IllegalStateException("Download failed (HTTP $code)")
                }
                val totalBytes = conn.contentLengthLong
                var downloaded = 0L
                var lastReportedPct = -2

                conn.inputStream.use { inp ->
                    FileOutputStream(partFile).use { out ->
                        val buf = ByteArray(16 * 1024)
                        while (true) {
                            val n = inp.read(buf)
                            if (n < 0) break
                            out.write(buf, 0, n)
                            downloaded += n
                            if (totalBytes > 0L) {
                                val pct = ((downloaded * 100L) / totalBytes).toInt().coerceIn(0, 100)
                                if (pct >= lastReportedPct + 2 || pct == 100) {
                                    lastReportedPct = pct
                                    onProgress(pct)
                                }
                            }
                        }
                    }
                }

                if (!hasApkMagic(partFile)) {
                    partFile.delete()
                    throw IllegalStateException("Downloaded file is not a valid APK package.")
                }
                if (apkFile.exists()) apkFile.delete()
                if (!partFile.renameTo(apkFile)) {
                    partFile.delete()
                    throw IllegalStateException("Unable to stage downloaded APK.")
                }

                onProgress(100)
                val uri = FileProvider.getUriForFile(
                    activity,
                    "${activity.packageName}.fileprovider",
                    apkFile,
                )
                activity.runOnUiThread {
                    try {
                        val installIntent = Intent(Intent.ACTION_VIEW)
                            .setDataAndType(uri, "application/vnd.android.package-archive")
                            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_GRANT_READ_URI_PERMISSION)
                        activity.startActivity(installIntent)
                        onResult(true, "")
                    } catch (t: Throwable) {
                        Log.e(TAG, "launch installer failed: $t")
                        onResult(false, t.message ?: "Unable to launch package installer.")
                    }
                }
            } catch (t: Throwable) {
                Log.w(TAG, "APK update failed: $t")
                partFile.delete()
                onResult(false, t.message ?: "Update download failed.")
            } finally {
                conn?.disconnect()
            }
        }
    }

    private fun openFollowingAllowedRedirects(initialUrl: String): HttpURLConnection {
        var current = initialUrl
        for (hop in 0..MAX_REDIRECTS) {
            if (!isAllowedDownloadUrl(current)) {
                throw SecurityException("Blocked redirect outside GitHub releases.")
            }
            val c = (URL(current).openConnection() as HttpURLConnection).apply {
                instanceFollowRedirects = false
                connectTimeout = CONNECT_TIMEOUT_MS
                readTimeout = READ_TIMEOUT_MS
                setRequestProperty("User-Agent", "graywolf-android-updater")
            }
            val code = c.responseCode
            if (code in 300..399) {
                val loc = c.getHeaderField("Location") ?: ""
                c.disconnect()
                if (loc.isBlank()) {
                    throw IllegalStateException("Redirect missing Location header.")
                }
                current = URL(URL(current), loc).toString()
                continue
            }
            return c
        }
        throw IllegalStateException("Too many redirects while downloading update.")
    }
}
