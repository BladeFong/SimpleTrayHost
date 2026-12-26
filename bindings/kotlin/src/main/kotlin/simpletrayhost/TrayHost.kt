package simpletrayhost

import java.io.BufferedWriter
import java.io.IOException
import java.io.OutputStreamWriter
import java.nio.charset.StandardCharsets
import java.nio.file.Path
import java.util.concurrent.CountDownLatch
import java.util.concurrent.TimeUnit

/**
 * A running `simple-tray-host` child process.
 *
 * Instances are created with [start]. Incoming protocol events are delivered on a dedicated
 * daemon thread, so callbacks must not block it. Outgoing calls are thread-safe.
 */
class TrayHost private constructor(
    private val process: Process,
    private val writer: BufferedWriter,
    private val readerThread: Thread,
    private val readyLatch: CountDownLatch,
    private val readyHolder: ReadyHolder,
) : AutoCloseable {

    /** Protocol event emitted by the host on stdout. */
    sealed interface Event {
        data class Ready(val pid: Long, val protocol: Int) : Event

        data class Click(val id: String, val checked: Boolean?) : Event

        data class Ack(val ref: String, val id: String?) : Event

        data class TrayError(val code: String, val message: String, val fatal: Boolean) : Event

        data class Unknown(val raw: String) : Event
    }

    private class ReadyHolder {
        @Volatile
        var value: Event.Ready? = null
    }

    private val writeLock = Any()

    /**
     * Blocks until the host sends `ready` or the timeout expires.
     *
     * @throws IllegalStateException if the host exits first or does not answer in time.
     */
    fun awaitReady(timeoutMillis: Long = 5_000L): Event.Ready {
        check(readyLatch.await(timeoutMillis, TimeUnit.MILLISECONDS)) {
            "tray host did not become ready within ${timeoutMillis}ms"
        }
        return readyHolder.value
            ?: throw IllegalStateException("tray host exited before sending ready")
    }

    /**
     * Sends a `notify` request. The host replies with `ack` after dispatching it.
     *
     * @param expireAfterMillis optional Windows WinRT Toast retention in Action Center (ms);
     * omitted or 0 leaves the system default
     */
    fun notify(
        id: String,
        title: String,
        body: String,
        urgency: String = "normal",
        icon: Path? = null,
        timeoutMillis: Int? = null,
        expireAfterMillis: Int? = null,
    ) {
        require(timeoutMillis == null || timeoutMillis >= 0) { "timeoutMillis must be >= 0" }
        require(expireAfterMillis == null || expireAfterMillis >= 0) { "expireAfterMillis must be >= 0" }
        send(
            linkedMapOf(
                "type" to "notify",
                "id" to id,
                "title" to title,
                "body" to body,
                "urgency" to urgency,
                "icon" to icon?.toAbsolutePath()?.toString(),
                "timeout" to timeoutMillis,
                "expireAfter" to expireAfterMillis,
            ),
        )
    }

    /**
     * Updates an existing menu item. At least one of [text], [checked], or [disabled] is required.
     *
     * The host replies with `ack` on success or a non-fatal `error` (for example `ITEM_NOT_FOUND`).
     */
    fun updateItem(
        id: String,
        text: String? = null,
        checked: Boolean? = null,
        disabled: Boolean? = null,
    ) {
        require(text != null || checked != null || disabled != null) {
            "updateItem requires at least one of text, checked, or disabled"
        }
        send(
            linkedMapOf(
                "type" to "update",
                "id" to id,
                "text" to text,
                "checked" to checked,
                "disabled" to disabled,
            ),
        )
    }

    /** Requests a runtime locale switch (protocol v2). The host replies with `ack` or an error. */
    fun setLocale(requestId: String, locale: String) {
        send(linkedMapOf("type" to "setLocale", "id" to requestId, "locale" to locale))
    }

    /** Sends `shutdown` if the process is still alive. */
    fun shutdown() {
        if (!process.isAlive) return
        runCatching { send(mapOf("type" to "shutdown")) }
    }

    /** Sends `shutdown`, waits briefly, then destroys the process if necessary. */
    override fun close() {
        if (!process.isAlive) return
        shutdown()
        runCatching { writer.close() }
        try {
            if (!process.waitFor(2, TimeUnit.SECONDS)) {
                process.destroy()
                if (!process.waitFor(1, TimeUnit.SECONDS)) process.destroyForcibly()
            }
            readerThread.join(500)
        } catch (_: InterruptedException) {
            process.destroyForcibly()
            Thread.currentThread().interrupt()
        }
    }

    private fun send(fields: Map<String, Any?>) {
        synchronized(writeLock) {
            check(process.isAlive) { "tray host process has exited" }
            try {
                writer.write(Wire.encode(fields))
                writer.newLine()
                writer.flush()
            } catch (e: IOException) {
                throw IllegalStateException("failed to write to tray host", e)
            }
        }
    }

    companion object {
        /**
         * Starts the host process.
         *
         * @param hostBinary path to the `simple-tray-host` executable
         * @param config path to the tray `config.json`
         * @param locale optional BCP47 tag passed as `--locale`
         * @param onEvent callback invoked for every line emitted on stdout
         */
        @JvmStatic
        @JvmOverloads
        fun start(
            hostBinary: Path,
            config: Path,
            locale: String? = null,
            onEvent: (Event) -> Unit = {},
        ): TrayHost {
            val command = mutableListOf(
                hostBinary.toAbsolutePath().toString(),
                "--config",
                config.toAbsolutePath().toString(),
            )
            locale?.takeIf { it.isNotBlank() }?.let {
                command += "--locale"
                command += it
            }

            val process = ProcessBuilder(command)
                .redirectError(ProcessBuilder.Redirect.INHERIT)
                .start()
            val writer = BufferedWriter(OutputStreamWriter(process.outputStream, StandardCharsets.UTF_8))
            val readyLatch = CountDownLatch(1)
            val readyHolder = ReadyHolder()

            val readerThread = Thread({
                try {
                    process.inputStream.bufferedReader(StandardCharsets.UTF_8).useLines { lines ->
                        for (line in lines) {
                            if (line.isBlank()) continue
                            val event = runCatching { Wire.decode(line) }
                                .getOrElse { Event.Unknown(line) }
                            if (event is Event.Ready) {
                                readyHolder.value = event
                                readyLatch.countDown()
                            }
                            try {
                                onEvent(event)
                            } catch (t: Throwable) {
                                t.printStackTrace()
                            }
                        }
                    }
                } catch (_: IOException) {
                    // The host exited or the pipe closed; there is nothing left to read.
                } finally {
                    // Unblock awaitReady if the process died before sending ready.
                    readyLatch.countDown()
                }
            }, "simple-tray-host-stdout").apply {
                isDaemon = true
                start()
            }

            return TrayHost(process, writer, readerThread, readyLatch, readyHolder)
        }
    }
}
