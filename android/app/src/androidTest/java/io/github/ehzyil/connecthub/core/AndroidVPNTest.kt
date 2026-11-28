package io.github.ehzyil.connecthub.core

import android.app.Activity
import android.app.ActivityManager
import android.app.KeyguardManager
import android.content.Context
import android.content.Intent
import android.net.ConnectivityManager
import android.net.NetworkCapabilities
import android.net.VpnService
import android.os.SystemClock
import android.system.Os
import android.view.WindowManager
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.ehzyil.connecthub.VpnConsentTestActivity
import io.github.ehzyil.connecthub.network.UnderlayMonitor
import io.github.ehzyil.connecthub.recovery.RecoveryIntent
import io.github.ehzyil.connecthub.vpn.HubVpnService
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeFalse
import org.junit.Assume.assumeTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

// Explicit opt-in: this test creates a real system VPN on a documentation
// prefix. It must never replace an existing VPN or start a configured core.
@RunWith(AndroidJUnit4::class)
class AndroidVPNTest {
    private fun waitFor(label: String, timeout: Long = 10000, ready: () -> Boolean) {
        val deadline = SystemClock.elapsedRealtime() + timeout
        while (SystemClock.elapsedRealtime() < deadline) {
            if (ready()) return
            SystemClock.sleep(25)
        }
        assertTrue("timed out: $label", ready())
    }

    private fun nativeChildren(directory: String): Int = File("/proc").listFiles().orEmpty().count { entry ->
        entry.name.all { it.isDigit() } && runCatching {
            File(entry, "cmdline").readText().substringBefore('\u0000').let {
                it == "$directory/libandroid_probe.so" || it == "$directory/libconnect_hub_worker.so" || it == "$directory/libapp_core.so"
            }
        }.getOrDefault(false)
    }

    private fun openTUNs(): Int = File("/proc/self/fd").listFiles().orEmpty().count { entry ->
        runCatching { Os.readlink(entry.path).let { it == "/dev/tun" || it == "anon_inode:tun" } }.getOrDefault(false)
    }

    @Test fun platformProbeTransfersRealTUNAcrossTenCycles() {
        assumeTrue("pass -e platformVPN true to create the test VPN", InstrumentationRegistry.getArguments().getString("platformVPN") == "true")
        val instrumentation = InstrumentationRegistry.getInstrumentation()
        val context = instrumentation.targetContext
        waitFor("device unlock", 90000) { !context.getSystemService(KeyguardManager::class.java).isDeviceLocked }
        assumeFalse("keep the existing Hub session", CoreStatus.state.value.active || ProbeStatus.state.value.running)
        assumeFalse("keep saved recovery intent", RecoveryIntent(context).enabled)
        val connectivity = context.getSystemService(ConnectivityManager::class.java)
        fun hasVPN() = connectivity.allNetworks.any { connectivity.getNetworkCapabilities(it)?.hasTransport(NetworkCapabilities.TRANSPORT_VPN) == true }
        assumeFalse("keep the existing system VPN", hasVPN())
        val activity = instrumentation.startActivitySync(Intent(context, VpnConsentTestActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)) as Activity
        instrumentation.runOnMainSync { activity.window.addFlags(WindowManager.LayoutParams.FLAG_KEEP_SCREEN_ON) }
        var owned = false
        try {
            VpnService.prepare(context)?.let { consent ->
                waitFor("foreground activity") { activity.hasWindowFocus() }
                instrumentation.runOnMainSync { activity.startActivity(consent) }
                waitFor("Android VPN consent", 90000) { VpnService.prepare(context) == null }
            }
            // Recheck after the consent window, before establishing an interface.
            assumeFalse("a VPN became active during consent", hasVPN())
            val services = context.getSystemService(ActivityManager::class.java)
            @Suppress("DEPRECATION")
            fun serviceRunning() = services.getRunningServices(64).any { it.service.className == HubVpnService::class.java.name }
            val directory = context.applicationInfo.nativeLibraryDir
            assertEquals("unexpected existing native child", 0, nativeChildren(directory))
            assertEquals("unexpected existing TUN descriptor", 0, openTUNs())
            repeat(10) { round ->
                val results = ProbeStatus.state.value.results.size
                context.startForegroundService(Intent(context, HubVpnService::class.java).setAction(HubVpnService.START))
                owned = true
                waitFor("TUN transfer in round $round") {
                    ProbeStatus.state.value.let { it.running && it.results.size >= results + 4 && it.detail == "平台探针运行中；仅捕获测试网段" }
                }
                assertEquals("probe should retain one child", 1, nativeChildren(directory))
                assertEquals("Service should retain its original TUN descriptor", 1, openTUNs())
                if (round == 0) UnderlayMonitor(context).use { monitor ->
                    waitFor("physical underlay while own VPN is active") { monitor.state.value.policy != null }
                    val network = android.net.Network.fromNetworkHandle(monitor.state.value.policy!!.handle)
                    val capabilities = connectivity.getNetworkCapabilities(network)
                    assertTrue("underlay must exclude VPN transport", capabilities != null &&
                        capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN) &&
                        !capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN))
                }
                context.startService(Intent(context, HubVpnService::class.java).setAction(HubVpnService.STOP))
                waitFor("service and child cleanup in round $round") {
                    !ProbeStatus.state.value.running && !serviceRunning() && nativeChildren(directory) == 0 && openTUNs() == 0 && !hasVPN()
                }
                owned = false
            }
        } finally {
            if (owned) {
                context.startService(Intent(context, HubVpnService::class.java).setAction(HubVpnService.STOP))
            }
            instrumentation.runOnMainSync { activity.finish() }
        }
    }
}
