package io.github.ehzyil.connecthub.core

import android.content.Context
import android.os.SystemClock
import android.os.ParcelFileDescriptor
import android.util.Base64
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.Closeable
import java.io.File
import java.security.MessageDigest
import java.util.concurrent.ArrayBlockingQueue
import java.util.concurrent.CompletableFuture
import java.util.concurrent.ExecutionException
import java.util.concurrent.Executors
import java.util.concurrent.ScheduledThreadPoolExecutor
import java.util.concurrent.ThreadPoolExecutor
import java.util.concurrent.TimeUnit
import java.util.concurrent.TimeoutException
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicReference

internal data class NativeReceipt(val core: File, val worker: File, val workerDigest: String) {
    companion object {
        fun verify(context: Context): NativeReceipt {
            val receiptStream = try { context.assets.open("build-manifest.json") }
                catch (_: java.io.FileNotFoundException) { throw CoreFailure("receipt_missing") }
            val receiptBytes = receiptStream.use {
                val result = ByteArrayOutputStream()
                val buffer = ByteArray(4096)
                while (true) {
                    val count = it.read(buffer)
                    if (count < 0) break
                    requireCore(result.size() + count <= MAX_MESSAGE, "receipt_invalid")
                    result.write(buffer, 0, count)
                }
                result.toByteArray()
            }
            val receipt = parseJSON(receiptBytes) as JSONObject
            requireCore(receipt.integer("schema") == 2L && receipt.text("target") == "android/arm64", "receipt_invalid")
            val hashes = receipt.getJSONObject("sha256")
            val directory = File(context.applicationInfo.nativeLibraryDir).canonicalFile
            fun verifyFile(name: String): Pair<File, String> {
                val file = File(directory, name).canonicalFile
                requireCore(file.parentFile == directory && file.isFile && file.canExecute() && file.length() in 1..(128L shl 20), "native_missing")
                val expected = hashes.text("jniLibs/arm64-v8a/$name")
                requireCore(expected.matches(Regex("[a-f0-9]{64}")), "receipt_invalid")
                val digest = MessageDigest.getInstance("SHA-256")
                file.inputStream().buffered().use { input ->
                    val chunk = ByteArray(64 * 1024)
                    while (true) {
                        val count = input.read(chunk)
                        if (count < 0) break
                        digest.update(chunk, 0, count)
                    }
                }
                val actual = digest.digest().joinToString("") { "%02x".format(it.toInt() and 255) }
                requireCore(actual == expected, "native_checksum")
                return file to expected
            }
            verifyFile("libandroid_probe.so")
            val core = verifyFile("libapp_core.so")
            val worker = verifyFile("libconnect_hub_worker.so")
            return NativeReceipt(core.first, worker.first, worker.second)
        }
    }
}

// Owned by VpnService. The reader never waits for host work or UI requests.
internal class CoreProcess(
    receipt: NativeReceipt,
    directory: File,
    networkEpoch: Long,
    physicalDNS: List<String>,
    private val host: MemoryHost,
    private val onFailure: (String) -> Unit,
) : Closeable {
    private data class Pending(val operation: String, val scope: CoreScope, val result: CompletableFuture<CoreMessage>)
    private data class Late(val operation: String, val scope: CoreScope)
    val runID = newID()
    private val process: Process
    private val closed = AtomicBoolean()
    private val stopping = AtomicBoolean()
    private val hello = CompletableFuture<CoreMessage>()
    private var instance = ""
    // LAN sharing is an optional capability: an older core simply does not
    // advertise it, and the UI hides the entry instead of refusing to start.
    var shareCapable: Boolean = false
        private set
    // The receiver side is an optional capability too: an older core can share
    // but cannot import a colleague's code.
    var relayCapable: Boolean = false
        private set
    var libraryCapable: Boolean = false
        private set

    var accessCapable: Boolean = false
        private set
    private val pendingLock = Any()
    private val pending = mutableMapOf<String, Pending>()
    private val late = linkedMapOf<String, Late>()
    private val incoming = mutableSetOf<String>()
    private var hostBytes = 0
    private val sendLock = Any()
    private var sequence = 0L
    private var outputBytes = 0
    private val outbox = ArrayBlockingQueue<ByteArray>(32)
    private val hosts = ThreadPoolExecutor(2, 2, 0, TimeUnit.SECONDS, ArrayBlockingQueue(32)) { task ->
        Thread(task, "core-host").apply { isDaemon = true }
    }
    private val reader: Thread
    private val writer: Thread

    init {
        requireCore(networkEpoch > 0 && physicalDNS.isNotEmpty(), "network_unavailable")
        requireCore(directory.isAbsolute && (directory.isDirectory || directory.mkdirs()), "config_unavailable")
        requireCore(processSlot.compareAndSet(null, runID), "previous_core_stopping")
        try {
            host.bind(runID)
            process = ProcessBuilder(receipt.core.absolutePath,
                "-data-dir", directory.absolutePath, "-run-id", runID,
                "-worker", receipt.worker.absolutePath, "-worker-sha256", receipt.workerDigest,
                "-uid-excluded", "-network-epoch", networkEpoch.toString(), "-physical-dns", physicalDNS.joinToString(","))
                .redirectError(File("/dev/null")).start()
        } catch (failure: Throwable) {
            processSlot.compareAndSet(runID, null)
            throw failure
        }
        writer = Thread({ writeLoop() }, "core-writer").apply { isDaemon = true }
        reader = Thread({ readLoop() }, "core-reader").apply { isDaemon = true }
        writer.start()
        reader.start()
        val deadline = watchdog.schedule({ terminate("startup_timeout") }, 20, TimeUnit.SECONDS)
        try {
            val greeting = await(hello, 20000)
            val payload = greeting.json.getJSONObject("payload")
            payload.fields(setOf("capabilities", "workerVersion", "workerSha256", "maxMessage"))
            requireCore(payload.integer("workerVersion") == 7L && payload.text("workerSha256") == receipt.workerDigest &&
                payload.integer("maxMessage") == MAX_MESSAGE.toLong(), "incompatible")
            val capabilities = payload.getJSONArray("capabilities")
            val supported = (0 until capabilities.length()).map { capabilities.getString(it) }.toSet()
            requireCore(supported.containsAll(setOf("application_control", "config_revision", "session_host", "auth_host", "object_chunks", "state_poll")), "incompatible")
            shareCapable = supported.contains("lan_share")
            relayCapable = supported.contains("lan_relay")
            libraryCapable = supported.contains("user_library_v1")
            accessCapable = supported.contains("business_events_v1")
            val accepted = request("hello", JSONObject().put("workerVersion", 7).put("workerSha256", receipt.workerDigest), timeoutMS = 5000)
            requireCore(accepted.getJSONObject("payload").text("state") == "ready", "incompatible")
        } catch (failure: Throwable) {
            terminate((failure as? CoreFailure)?.code ?: "startup_failed")
            throw failure
        } finally {
            deadline.cancel(false)
        }
    }

    private fun <T> await(future: CompletableFuture<T>, timeoutMS: Long): T = try {
        future.get(timeoutMS, TimeUnit.MILLISECONDS)
    } catch (_: TimeoutException) {
        throw CoreFailure("timeout")
    } catch (failure: ExecutionException) {
        throw (failure.cause as? CoreFailure ?: CoreFailure("core_closed"))
    }

    fun request(operation: String, payload: Any = JSONObject(), scope: CoreScope = CoreScope(), timeoutMS: Long = 15000, requestID: String = newID()): JSONObject {
        requireCore(timeoutMS in 1..300000)
        val id = requestID
        requireCore(validID(id))
        val waiter = Pending(operation, scope, CompletableFuture())
        synchronized(pendingLock) {
            requireCore(!closed.get(), "core_closed")
            requireCore(pending.size < 32, "busy")
            requireCore(!pending.containsKey(id) && !late.containsKey(id), "stale")
            pending[id] = waiter
        }
        try {
            val message = JSONObject().put("type", "request").put("operation", operation).put("requestId", id)
                .put("timeoutMs", timeoutMS).put("payload", payload)
            scope.write(message)
            send(message)
            val reply = await(waiter.result, timeoutMS)
            val fault = reply.json.optJSONObject("error")
            if (fault != null) throw CoreFailure(fault.text("code"))
            return reply.json
        } finally {
            synchronized(pendingLock) {
                pending.remove(id)
                late[id] = Late(waiter.operation, waiter.scope)
                while (late.size > 128) late.remove(late.keys.first())
            }
        }
    }

    fun attach(plan: TunPlan, file: ParcelFileDescriptor) {
        FdBroker().use { broker ->
            val requestID = newID()
            val descriptor = JSONObject().put("socket", broker.name).put("token", broker.token)
                .put("instanceId", instance).put("requestId", requestID).put("epoch", plan.tunEpoch).put("planHash", plan.hash)
            val sender = Executors.newSingleThreadExecutor()
            val sent = sender.submit { broker.send(file, descriptor) }
            try {
                val result = request("vpn.commit", JSONObject().put("planId", plan.id).put("fd", descriptor),
                    CoreScope(revision = plan.revision, networkEpoch = plan.networkEpoch, tunEpoch = plan.tunEpoch), 30000, requestID)
                requireCore(result.getJSONObject("payload").text("state") == "running", "attach_failed")
                sent.get(1, TimeUnit.SECONDS)
            } finally {
                broker.close()
                sender.shutdownNow()
            }
        }
    }

    fun readObject(descriptor: ObjectDescriptor, scope: CoreScope = CoreScope()): ByteArray {
        val expires = SystemClock.elapsedRealtime() + 30000
        val data = ByteArrayOutputStream(descriptor.bytes)
        try {
            for (index in 0 until descriptor.chunks) {
                val remaining = expires - SystemClock.elapsedRealtime()
                requireCore(remaining > 0, "timeout")
                val reply = request("object.read", JSONObject().put("id", descriptor.id).put("index", index), scope, minOf(15000, remaining))
                    .getJSONObject("payload")
                reply.fields(setOf("id", "index", "data"))
                requireCore(reply.text("id") == descriptor.id && reply.integer("index") == index.toLong(), "stale")
                val bytes = Base64.decode(reply.text("data"), Base64.NO_WRAP)
                requireCore(bytes.size == minOf(MAX_CHUNK, descriptor.bytes - data.size()))
                data.write(bytes)
            }
            return data.toByteArray().also { requireCore(sha256(it) == descriptor.digest, "object_checksum") }
        } finally {
            runCatching { request("object.release", JSONObject().put("id", descriptor.id), scope, 1000) }
        }
    }

    fun upload(data: ByteArray, scope: CoreScope = CoreScope()): ObjectDescriptor {
        val objectID = ObjectDescriptor.describe(data)
        val expires = SystemClock.elapsedRealtime() + 30000
        try {
            val accepted = request("object.begin", objectID.json(), scope).getJSONObject("payload")
            requireCore(accepted.text("id") == objectID.id, "stale")
            for (index in 0 until objectID.chunks) {
                val remaining = expires - SystemClock.elapsedRealtime()
                requireCore(remaining > 0, "timeout")
                val bytes = data.copyOfRange(index * MAX_CHUNK, minOf(data.size, (index + 1) * MAX_CHUNK))
                val reply = request("object.put", JSONObject().put("id", objectID.id).put("index", index)
                    .put("data", Base64.encodeToString(bytes, Base64.NO_WRAP)), scope, minOf(15000, remaining)).getJSONObject("payload")
                requireCore(reply.text("id") == objectID.id && reply.integer("index") == index.toLong(), "stale")
            }
            return objectID
        } catch (failure: Throwable) {
            runCatching { request("object.release", JSONObject().put("id", objectID.id), scope, 1000) }
            throw failure
        }
    }

    private fun send(message: JSONObject) {
        synchronized(sendLock) {
            requireCore(!closed.get(), "core_closed")
            message.put("protocolVersion", 1).put("instanceId", instance).put("runId", runID).put("sequence", sequence + 1)
            val data = (message.toString() + "\n").toByteArray(Charsets.UTF_8)
            requireCore(data.size <= MAX_MESSAGE, "message_too_large")
            if (outputBytes + data.size > MAX_QUEUE_BYTES || !outbox.offer(data)) {
                terminate("queue_full")
                throw CoreFailure("queue_full")
            }
            outputBytes += data.size
            sequence++
        }
    }

    private fun writeLoop() {
        try {
            val output = process.outputStream.buffered()
            while (!closed.get()) {
                val bytes = outbox.take()
                output.write(bytes)
                output.flush()
                synchronized(sendLock) { outputBytes -= bytes.size }
            }
        } catch (_: Throwable) {
            terminate("core_write_failed")
        }
    }

    private fun readLoop() {
        try {
            val input = process.inputStream.buffered()
            var sequence = 0L
            while (!closed.get()) {
                val (json, bytes) = readFrame(input)
                val message = CoreMessage(json, bytes)
                requireCore(json.text("runId") == runID && json.integer("sequence") == sequence + 1, "stale")
                sequence++
                if (sequence == 1L) {
                    requireCore(message.type == "hello" && message.operation == "hello", "incompatible")
                    instance = json.text("instanceId")
                    hello.complete(message)
                    continue
                }
                requireCore(json.text("instanceId") == instance, "stale")
                when (message.type) {
                    "response" -> synchronized(pendingLock) {
                        val waiter = pending[message.requestID]
                        val previous = late[message.requestID]
                        val operation = waiter?.operation ?: previous?.operation ?: throw CoreFailure("stale")
                        val scope = waiter?.scope ?: previous!!.scope
                        requireCore(operation == message.operation && scope.sameReply(message.scope), "stale")
                        if (waiter != null) requireCore(waiter.result.complete(message), "duplicate_response")
                    }
                    "request" -> dispatchHost(message)
                    else -> throw CoreFailure("unsupported_message")
                }
            }
        } catch (failure: Throwable) {
            terminate((failure as? CoreFailure)?.code ?: "core_read_failed")
        }
    }

    private fun dispatchHost(message: CoreMessage) {
        val expires = SystemClock.elapsedRealtime() + if (message.timeoutMS > 0) message.timeoutMS else 15000
        synchronized(pendingLock) {
            requireCore(incoming.size < 32 && hostBytes + message.bytes <= MAX_QUEUE_BYTES, "queue_full")
            requireCore(incoming.add(message.requestID), "duplicate_request")
            hostBytes += message.bytes
        }
        hosts.execute {
            try {
                var result: Any = JSONObject.NULL
                var code: String? = null
                try {
                    requireCore(SystemClock.elapsedRealtime() < expires, "timeout")
                    result = host.handle(message, runID)
                    requireCore(SystemClock.elapsedRealtime() < expires, "timeout")
                } catch (failure: Throwable) {
                    code = (failure as? CoreFailure)?.code ?: "invalid_request"
                }
                val reply = JSONObject().put("type", "response").put("requestId", message.requestID)
                    .put("operation", message.operation).put("payload", result)
                message.scope.copy(revision = 0, resourceVersion = "").write(reply)
                if (code != null) reply.put("error", JSONObject().put("code", code).put("retryable", code == "busy"))
                send(reply)
            } catch (_: Throwable) {
                terminate("host_reply_failed")
            } finally {
                synchronized(pendingLock) {
                    incoming.remove(message.requestID)
                    hostBytes -= message.bytes
                }
            }
        }
    }

    private fun terminate(code: String) {
        if (!closed.compareAndSet(false, true)) return
        host.invalidate(runID)
        val failure = CoreFailure(code)
        hello.completeExceptionally(failure)
        synchronized(pendingLock) { pending.values.forEach { it.result.completeExceptionally(failure) } }
        hosts.shutdownNow()
        process.destroyForcibly()
        writer.interrupt()
        runCatching { process.outputStream.close() }
        runCatching { process.inputStream.close() }
        runCatching { process.errorStream.close() }
        outbox.clear()
        Thread({
            if (process.waitFor(3, TimeUnit.SECONDS)) processSlot.compareAndSet(runID, null)
        }, "core-reaper").apply { isDaemon = true; start() }
        if (!stopping.get()) onFailure(code)
    }

    fun abort() { stopping.set(true); terminate("core_stopped") }

    override fun close() {
        stopping.set(true)
        if (!closed.get()) {
            runCatching { request("core.stop", timeoutMS = 12000) }
            if (!process.waitFor(2, TimeUnit.SECONDS)) process.destroyForcibly()
        }
        terminate("core_stopped")
        requireCore(process.waitFor(1, TimeUnit.SECONDS), "core_not_reaped")
        processSlot.compareAndSet(runID, null)
        hosts.awaitTermination(1, TimeUnit.SECONDS)
        reader.join(500)
        writer.join(500)
    }

    companion object {
        private val processSlot = AtomicReference<String?>()
        private val watchdog = ScheduledThreadPoolExecutor(1) { task ->
            Thread(task, "core-startup-deadline").apply { isDaemon = true }
        }.apply { removeOnCancelPolicy = true }
    }
}
