package io.github.ehzyil.connecthub.core

import android.net.LocalServerSocket
import android.net.LocalSocket
import android.os.ParcelFileDescriptor
import android.os.Process
import android.system.Os
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.Closeable
import java.security.SecureRandom
import java.util.UUID
import java.util.concurrent.ScheduledThreadPoolExecutor
import java.util.concurrent.TimeUnit

// One server, one authenticated connection, one descriptor. The service keeps
// its ParcelFileDescriptor; SCM_RIGHTS delivers a separate descriptor to Go.
class FdBroker : Closeable {
    val name = "connect-hub.fd.${UUID.randomUUID()}"
    val token = ByteArray(32).also { SecureRandom().nextBytes(it) }.joinToString("") { "%02x".format(it) }
    private val server = LocalServerSocket(name)
    private val lock = Any()
    private var connection: LocalSocket? = null
    private var closed = false
    private val timer = ScheduledThreadPoolExecutor(1).apply { removeOnCancelPolicy = true }
    private val timeout = timer.schedule({ close() }, 30, TimeUnit.SECONDS)

    fun send(file: ParcelFileDescriptor, expected: JSONObject) {
        server.accept().use { socket ->
            synchronized(lock) {
                check(!closed) { "fd 传递已过期" }
                connection = socket
            }
            socket.soTimeout = 30_000
            check(socket.peerCredentials.uid == Process.myUid()) { "fd 通道 UID 不匹配" }
            val bytes = ByteArrayOutputStream()
            while (true) {
                val next = socket.inputStream.read()
                socket.ancillaryFileDescriptors?.let { unexpected ->
                    unexpected.forEach { runCatching { Os.close(it) } }
                    error("fd 请求不允许附带描述符")
                }
                check(next >= 0 && bytes.size() < 4096) { "fd 请求格式无效" }
                if (next == '\n'.code) break
                bytes.write(next)
            }
            val actual = JSONObject(bytes.toString(Charsets.UTF_8.name()))
            for (key in listOf("socket", "instanceId", "requestId", "planHash")) {
                check(actual.getString(key) == expected.getString(key)) { "fd 请求身份不匹配" }
            }
            check(actual.getLong("epoch") == expected.getLong("epoch")) { "fd 请求代次不匹配" }
            check(java.security.MessageDigest.isEqual(actual.getString("token").toByteArray(), token.toByteArray())) { "fd 令牌不匹配" }
            socket.setFileDescriptorsForSend(arrayOf(file.fileDescriptor))
            try {
                socket.outputStream.write((expected.toString() + "\n").toByteArray(Charsets.UTF_8))
                socket.outputStream.flush()
            } finally {
                socket.setFileDescriptorsForSend(null)
            }
        }
    }

    override fun close() {
        synchronized(lock) {
            closed = true
            runCatching { connection?.close() }
            connection = null
            runCatching { server.close() }
        }
        timeout.cancel(false)
        timer.shutdownNow()
    }
}
