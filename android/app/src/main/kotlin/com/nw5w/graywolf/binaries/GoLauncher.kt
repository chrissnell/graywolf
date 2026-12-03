package com.nw5w.graywolf.binaries

import android.util.Log
import java.io.BufferedReader
import java.io.InputStreamReader
import java.util.concurrent.TimeUnit

class GoLauncher(
    private val executablePath: String,
    private val env: Map<String, String>,
) {
    @Volatile var process: Process? = null
        private set

    /**
     * Exec the binary. Blocks up to [readinessTimeoutMs] for the child to
     * write a single `\n` to stdout. Returns true if the readiness byte
     * arrived, false on timeout.
     */
    fun startAndAwaitReady(readinessTimeoutMs: Long): Boolean {
        val pb = ProcessBuilder(executablePath)
        pb.environment().putAll(env)
        pb.redirectErrorStream(false)
        val p = pb.start()
        process = p

        Thread({
            try {
                BufferedReader(InputStreamReader(p.errorStream)).useLines { lines ->
                    lines.forEach { Log.w(TAG_STDERR, it) }
                }
            } catch (t: Throwable) {
                Log.w(TAG_STDERR, "stderr drain ended: $t")
            }
        }, "go-stderr").apply { isDaemon = true; start() }

        val ready = java.util.concurrent.atomic.AtomicBoolean(false)
        val gate = Object()
        Thread({
            try {
                val r = p.inputStream
                val first = try { r.read() } catch (_: Throwable) { -1 }
                if (first == '\n'.code) {
                    synchronized(gate) {
                        ready.set(true)
                        gate.notifyAll()
                    }
                }
                BufferedReader(InputStreamReader(r)).useLines { lines ->
                    lines.forEach { Log.i(TAG_STDOUT, it) }
                }
            } catch (t: Throwable) {
                Log.i(TAG_STDOUT, "stdout drain ended: $t")
            }
        }, "go-stdout").apply { isDaemon = true; start() }

        synchronized(gate) {
            if (!ready.get()) {
                try {
                    gate.wait(readinessTimeoutMs)
                } catch (ie: InterruptedException) {
                    Thread.currentThread().interrupt() // preserve interrupt status for the caller
                }
            }
        }
        if (!ready.get()) {
            stop()            // destroy the child we forked; never leak it on timeout/interrupt
            return false
        }
        return true
    }

    fun stop() {
        val p = synchronized(this) {
            val current = process
            process = null
            current
        } ?: return
        stopProcess(p)
    }

    internal fun stopProcess(
        p: Process,
        waitMs: Long = STOP_WAIT_MS,
        forceWaitMs: Long = FORCE_WAIT_MS,
    ) {
        // Close stdin first so watchParentDeath triggers stdin_eof even if
        // Android keeps the app JVM cached after Service.stopSelf().
        try {
            p.outputStream.close()
        } catch (_: Throwable) {
        }
        try {
            p.destroy()
        } catch (_: Throwable) {
        }
        val exited = try {
            p.waitFor(waitMs, TimeUnit.MILLISECONDS)
        } catch (_: InterruptedException) {
            Thread.currentThread().interrupt()
            false
        }
        if (!exited && p.isAlive) {
            Log.w(TAG_STDERR, "go child did not exit after ${waitMs}ms; escalating to destroyForcibly")
            try {
                p.destroyForcibly()
            } catch (_: Throwable) {
            }
            try {
                p.waitFor(forceWaitMs, TimeUnit.MILLISECONDS)
            } catch (_: InterruptedException) {
                Thread.currentThread().interrupt()
            }
        }
    }

    companion object {
        private const val TAG_STDOUT = "GraywolfGo"
        private const val TAG_STDERR = "GraywolfGoErr"
        private const val STOP_WAIT_MS = 1_500L
        private const val FORCE_WAIT_MS = 500L
    }
}
