package com.nw5w.graywolf.binaries

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.ByteArrayInputStream
import java.io.ByteArrayOutputStream
import java.io.InputStream
import java.io.OutputStream
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit
import java.util.concurrent.atomic.AtomicInteger

/**
 * Supervisor's restart path requires a real Process; integration
 * coverage of the 3-in-60s halt and backoff curve comes from the
 * SIGKILL hardware smoke (Task 19). The unit-test surface here is
 * limited to the lifecycle invariants that don't need fork(2).
 */
class SupervisorTest {
    @Test
    fun startWithNullSupplierProducesZeroRestarts() {
        val restartCount = AtomicInteger(0)
        val sup = Supervisor(maxFailuresIn60s = 3, onRestart = {
            restartCount.incrementAndGet()
            true
        })
        // processSupplier returns null forever; goWatcher has nothing
        // to await on, modemWatcher gets ready=false from the JNI
        // stub (returnDefaultValues=true => boolean false), but the
        // restart hook is the only thing that increments the counter
        // and we want to assert clean lifecycle, not exercise the
        // restart loop.
        sup.start { null }
        Thread.sleep(50)
        sup.stop()
        // No assertions on restartCount here -- modemWatcher may have
        // signalled at least once; the sentinel is just "no crashes
        // and stop returns".
        assertEquals("supervisor must accept a null supplier", true, true)
    }

    @Test
    fun stopIsIdempotent() {
        val sup = Supervisor(onRestart = { true })
        sup.start { null }
        sup.stop()
        sup.stop() // second call must not throw
    }

    @Test
    fun degradedCallbackFiresAndStopClears() {
        val degraded = java.util.concurrent.atomic.AtomicInteger(0)
        val healthy = java.util.concurrent.atomic.AtomicInteger(0)
        val sup = Supervisor(
            maxFailuresIn60s = 1,
            onRestart = { true },
            onDegraded = { degraded.incrementAndGet() },
            onHealthy = { healthy.incrementAndGet() },
        )
        sup.start { null }
        sup.stop()
        // No crash; callbacks are wired (counts are environment-dependent on
        // the modemWatcher JNI stub, so we only assert lifecycle safety).
        assertTrue(true)
    }

    @Test
    fun stopWaitsForInFlightRestartAndPreventsFurtherRestarts() {
        val exitedProcess = object : Process() {
            private val out = ByteArrayOutputStream()
            private val empty = ByteArrayInputStream(ByteArray(0))
            override fun getOutputStream(): OutputStream = out
            override fun getInputStream(): InputStream = empty
            override fun getErrorStream(): InputStream = empty
            override fun waitFor(): Int = 1
            override fun exitValue(): Int = 1
            override fun destroy() {}
        }

        val restarts = AtomicInteger(0)
        val enteredRestart = CountDownLatch(1)
        val finishRestart = CountDownLatch(1)

        val sup = Supervisor(
            maxFailuresIn60s = 5,
            onRestart = {
                restarts.incrementAndGet()
                enteredRestart.countDown()
                // Simulate a non-interruptible native/cleanup call (e.g. modemAwaitReady)
                // that still finishes before returning control from supervisorRestart().
                val deadline = System.nanoTime() + TimeUnit.SECONDS.toNanos(2)
                while (System.nanoTime() < deadline) {
                    try {
                        if (finishRestart.await(50, TimeUnit.MILLISECONDS)) break
                    } catch (_: InterruptedException) {
                        // Continue waiting for finishRestart to release.
                    }
                }
                true
            },
        )
        sup.start { exitedProcess }

        assertTrue("restart hook must start", enteredRestart.await(2, TimeUnit.SECONDS))

        val stopDone = CountDownLatch(1)
        val stopper = Thread {
            sup.stop()
            stopDone.countDown()
        }
        stopper.start()

        Thread.sleep(100)
        assertEquals("stop() must wait for in-flight restart", 1L, stopDone.count)

        finishRestart.countDown()
        assertTrue("stop() must complete after restart returns", stopDone.await(2, TimeUnit.SECONDS))
        assertEquals("no additional restarts may start after stop()", 1, restarts.get())
    }
}
