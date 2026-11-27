package io.github.ehzyil.connecthub.core

import org.json.JSONObject
import android.os.ParcelFileDescriptor
import java.io.Closeable
import java.io.ByteArrayOutputStream
import java.io.File
import java.util.UUID
import java.util.concurrent.TimeUnit
import java.util.concurrent.ScheduledThreadPoolExecutor

class ProbeProcess(nativeDirectory: String) : Closeable {
    private val process = ProcessBuilder(File(nativeDirectory, "libandroid_probe.so").absolutePath)
        .redirectError(File("/dev/null"))
        .start()
    private val input = process.inputStream.buffered()
    private val output = process.outputStream.bufferedWriter(Charsets.UTF_8)
    private val hello: JSONObject
    private val instance: String

    init {
        try {
            hello = deadline { readMessage() }
            instance = hello.getString("instanceId")
            require(hello.getInt("version") == 1 && hello.getString("operation") == "hello")
            require(hello.getString("goos") == "android" && hello.getString("goarch") == "arm64")
        } catch (failure: Throwable) {
            process.destroyForcibly()
            process.waitFor(3, TimeUnit.SECONDS)
            runCatching { output.close() }
            runCatching { input.close() }
            throw failure
        }
    }

    fun describe(): String = "Go ${hello.getString("go")}，${hello.getString("goos")}/${hello.getString("goarch")}"

    fun command(operation: String, descriptor: JSONObject? = null, seconds: Long = 10, request: String = UUID.randomUUID().toString()) = deadline(seconds) {
        val message = JSONObject().put("version", 1).put("instanceId", instance)
            .put("requestId", request).put("operation", operation)
        if (descriptor != null) {
            descriptor.put("instanceId", instance).put("requestId", request)
            message.put("fd", descriptor)
        }
        output.write(message.toString())
        output.newLine()
        output.flush()
        val reply = readMessage()
        check(reply.getString("instanceId") == instance && reply.getString("requestId") == request)
        check(reply.getString("operation") == "completed") { "探针命令失败" }
    }

    private fun readMessage(): JSONObject {
        val text = ByteArrayOutputStream()
        while (true) {
            val value = input.read()
            check(value >= 0) { "探针控制通道提前关闭" }
            if (value == '\n'.code) return JSONObject(text.toString(Charsets.UTF_8.name()))
            check(text.size() < 64 * 1024 - 1) { "探针消息超过上限" }
            text.write(value)
        }
    }

    fun probeTUN(file: ParcelFileDescriptor, epoch: Long) {
        FdBroker().use { broker ->
            val request = UUID.randomUUID().toString()
            val descriptor = JSONObject().put("socket", broker.name).put("token", broker.token)
                .put("epoch", epoch).put("planHash", "android-platform-probe-v1")
                .put("instanceId", instance).put("requestId", request)
            val sender = java.util.concurrent.Executors.newSingleThreadExecutor()
            val delivery = sender.submit { broker.send(file, descriptor) }
            try {
                command("tun", descriptor, 35, request)
                delivery.get(1, TimeUnit.SECONDS)
            } finally {
                broker.close()
                sender.shutdownNow()
            }
        }
    }

    private fun <T> deadline(seconds: Long = 10, action: () -> T): T {
        val timeout = watchdog.schedule({ process.destroyForcibly() }, seconds, TimeUnit.SECONDS)
        return try { action() } finally { timeout.cancel(false) }
    }

    fun abort() { process.destroyForcibly() }

    override fun close() {
        runCatching { output.close() }
        if (!process.waitFor(3, TimeUnit.SECONDS)) {
            process.destroyForcibly()
            check(process.waitFor(3, TimeUnit.SECONDS)) { "探针未退出" }
        }
        input.close()
        process.errorStream.close()
    }

    companion object {
        private val watchdog = ScheduledThreadPoolExecutor(1) { task ->
            Thread(task, "probe-deadline").apply { isDaemon = true }
        }.apply { removeOnCancelPolicy = true }
    }
}

fun probeWorkerEOF(nativeDirectory: String) {
    val worker = ProcessBuilder(File(nativeDirectory, "libconnect_hub_worker.so").absolutePath)
        .redirectOutput(File("/dev/null"))
        .redirectError(File("/dev/null"))
        .start()
    try {
        worker.outputStream.close()
        check(worker.waitFor(5, TimeUnit.SECONDS)) { "Worker EOF 后未退出" }
        // No start/login message was supplied, so the Worker rejects EOF with 1.
        check(worker.exitValue() == 1) { "Worker 未按约定拒绝空输入" }
    } finally {
        if (worker.isAlive) {
            worker.destroyForcibly()
            check(worker.waitFor(3, TimeUnit.SECONDS)) { "Worker 无法回收" }
        }
        worker.inputStream.close()
        worker.errorStream.close()
    }
}
