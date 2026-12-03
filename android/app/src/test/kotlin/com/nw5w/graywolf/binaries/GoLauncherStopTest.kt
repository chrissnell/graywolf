package com.nw5w.graywolf.binaries

import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.io.OutputStream
import java.util.concurrent.TimeUnit

class GoLauncherStopTest {
    private class FakeProcess(private val ignoreDestroy: Boolean) : Process() {
        var stdinClosed = false
        var destroyCalled = false
        var destroyForciblyCalled = false
        @Volatile var alive = true

        private val stdinStream = object : ByteArrayOutputStream() {
            override fun close() {
                stdinClosed = true
                super.close()
            }
        }
        private val emptyIn = ByteArrayInputStream(ByteArray(0))

        override fun getOutputStream(): OutputStream = stdinStream
        override fun getInputStream(): InputStream = emptyIn
        override fun getErrorStream(): InputStream = emptyIn
        override fun waitFor(): Int = 0
        override fun waitFor(timeout: Long, unit: TimeUnit): Boolean = !alive
        override fun exitValue(): Int = 0
        override fun isAlive(): Boolean = alive

        override fun destroy() {
            destroyCalled = true
            if (!ignoreDestroy) alive = false
        }

        override fun destroyForcibly(): Process {
            destroyForciblyCalled = true
            alive = false
            return this
        }
    }

    @Test
    fun stopProcess_closesStdinAndDestroysWithoutForceWhenProcessExitsPromptly() {
        val launcher = GoLauncher("/unused", emptyMap())
        val proc = FakeProcess(ignoreDestroy = false)

        launcher.stopProcess(proc, waitMs = 100, forceWaitMs = 50)

        assertTrue("stdin pipe must be closed", proc.stdinClosed)
        assertTrue("destroy() must be called", proc.destroyCalled)
        assertFalse("destroyForcibly() must not be called when SIGTERM exits", proc.destroyForciblyCalled)
    }

    @Test
    fun stopProcess_escalatesToDestroyForciblyWhenProcessIgnoresTerm() {
        val launcher = GoLauncher("/unused", emptyMap())
        val proc = FakeProcess(ignoreDestroy = true)

        launcher.stopProcess(proc, waitMs = 20, forceWaitMs = 50)

        assertTrue("stdin pipe must be closed", proc.stdinClosed)
        assertTrue("destroy() must be called", proc.destroyCalled)
        assertTrue("destroyForcibly() must be called when SIGTERM hangs", proc.destroyForciblyCalled)
        assertFalse("process must no longer be alive", proc.isAlive)
    }
}
