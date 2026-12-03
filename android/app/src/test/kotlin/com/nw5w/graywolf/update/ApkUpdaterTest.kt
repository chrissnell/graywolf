package com.nw5w.graywolf.update

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.rules.TemporaryFolder
import java.io.File

class ApkUpdaterTest {
    @get:Rule
    val tempFolder = TemporaryFolder()

    @Test
    fun isAllowedDownloadUrl_acceptsGitHubHttpsAndRejectsUntrusted() {
        assertTrue(ApkUpdater.isAllowedDownloadUrl("https://github.com/chrissnell/graywolf/releases/download/v0.14.16/graywolf-0.14.16.apk"))
        assertTrue(ApkUpdater.isAllowedDownloadUrl("https://objects.githubusercontent.com/github-production-release-asset-2e65be/app.apk"))
        assertTrue(ApkUpdater.isAllowedDownloadUrl("https://release-assets.githubusercontent.com/assets/app.apk"))

        assertFalse(ApkUpdater.isAllowedDownloadUrl("http://github.com/chrissnell/graywolf/releases/download/v0.14.16/graywolf-0.14.16.apk"))
        assertFalse(ApkUpdater.isAllowedDownloadUrl("https://evil.example.com/graywolf-0.14.16.apk"))
        assertFalse(ApkUpdater.isAllowedDownloadUrl("javascript:alert(1)"))
        assertFalse(ApkUpdater.isAllowedDownloadUrl("file:///sdcard/app.apk"))
    }

    @Test
    fun sanitizeVersion_stripsUnsafeCharacters() {
        assertEquals("0.14.16", ApkUpdater.sanitizeVersion("0.14.16"))
        assertEquals("0.14.16-beta.1", ApkUpdater.sanitizeVersion("../0.14.16-beta.1/.."))
        assertEquals("latest", ApkUpdater.sanitizeVersion("///"))
    }

    @Test
    fun hasApkMagic_validatesZipHeader() {
        val valid = File(tempFolder.root, "good.apk").apply {
            writeBytes(byteArrayOf(0x50, 0x4B, 0x03, 0x04, 0x14, 0x00))
        }
        assertTrue(ApkUpdater.hasApkMagic(valid))

        val html = File(tempFolder.root, "error.apk").apply {
            writeText("<html>404</html>")
        }
        assertFalse(ApkUpdater.hasApkMagic(html))

        val tiny = File(tempFolder.root, "tiny.apk").apply {
            writeBytes(byteArrayOf(0x50, 0x4B))
        }
        assertFalse(ApkUpdater.hasApkMagic(tiny))
    }
}
