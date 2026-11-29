package io.github.ehzyil.connecthub.network

import android.content.Context
import android.net.wifi.WifiManager
import java.io.Closeable

// LanMulticast holds the Wi-Fi multicast lock the DNS-SD publisher needs. The
// lock exists exactly while a share is announced: a stopped, paused or failed
// share must not keep the radio awake.
internal class LanMulticast(context: Context) : Closeable {
    private val wifi = context.applicationContext.getSystemService(WifiManager::class.java)
    private var lock: WifiManager.MulticastLock? = null
    private var held = false
    private var closed = false
    // failure is a stable code, never a platform exception message.
    var failure: String = ""
        private set

    // sync acquires or releases the lock. It returns true when the requested
    // state is in force. A missing permission or an unavailable radio is
    // reported as a code so the UI can explain that discovery may not work.
    @Synchronized
    fun sync(wanted: Boolean): Boolean {
        if (closed) return false
        if (!wanted) {
            release()
            failure = ""
            return true
        }
        if (held) return true
        return try {
            val created = (lock ?: wifi?.createMulticastLock("connect-hub-lan-share")?.apply {
                setReferenceCounted(false)
                lock = this
            }) ?: run {
                failure = "multicast_unavailable"
                return false
            }
            created.acquire()
            held = true
            failure = ""
            true
        } catch (_: SecurityException) {
            failure = "multicast_permission"
            false
        } catch (_: Throwable) {
            failure = "multicast_unavailable"
            false
        }
    }

    @Synchronized
    private fun release() {
        if (!held) return
        held = false
        runCatching { lock?.release() }
    }

    @Synchronized
    override fun close() {
        if (closed) return
        closed = true
        release()
        lock = null
    }
}
