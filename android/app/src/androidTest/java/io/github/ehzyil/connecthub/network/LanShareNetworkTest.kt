package io.github.ehzyil.connecthub.network

import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import java.net.DatagramPacket
import java.net.InetAddress
import java.net.InetSocketAddress
import java.net.MulticastSocket
import java.net.NetworkInterface

// Device-only evidence for the Android half of LAN sharing: which networks are
// reported, and whether the multicast lock plus a group socket on the real
// Wi-Fi interface can carry a datagram. It never starts a VPN and never touches
// user data.
@RunWith(AndroidJUnit4::class)
class LanShareNetworkTest {
    private val context = InstrumentationRegistry.getInstrumentation().targetContext

    private fun wlanCandidate(): LanCandidate? = runBlocking {
        val monitor = LanMonitor(context)
        try {
            val snapshot = withTimeout(15_000) { monitor.state.first { it.candidates.isNotEmpty() } }
            snapshot.candidates.firstOrNull { it.interfaceName.startsWith("wlan") }
        } finally {
            monitor.close()
        }
    }

    @Test fun lanMonitorReportsOnlyPrivateWiFiAddresses() = runBlocking {
        val monitor = LanMonitor(context)
        try {
            val snapshot = withTimeout(15_000) { monitor.state.first { it.candidates.isNotEmpty() } }
            assertTrue("generation must start above zero", snapshot.generation > 0)
            assertTrue("snapshot must be bounded", snapshot.candidates.size <= 8)
            assertEquals("one candidate per interface", snapshot.candidates.size,
                snapshot.candidates.map { it.interfaceName }.distinct().size)
            val wifi = snapshot.candidates.firstOrNull { it.interfaceName.startsWith("wlan") }
            assertNotNull("no wlan candidate: connect Wi-Fi before running this test", wifi)
            assertTrue("handle must identify the network", wifi!!.handle > 0)
            assertTrue("prefix must be a real mask", wifi.prefix in 1..32)
            assertTrue(wifi.ipv4, isShareableLanAddress(InetAddress.getByName(wifi.ipv4)))
            // Cellular and the VPN tunnel are never shareable LAN candidates.
            snapshot.candidates.forEach { candidate ->
                assertFalse(candidate.interfaceName, candidate.interfaceName.startsWith("rmnet"))
                assertFalse(candidate.interfaceName, candidate.interfaceName.startsWith("tun"))
                assertFalse(candidate.interfaceName, candidate.interfaceName.startsWith("lo"))
                assertFalse(candidate.interfaceName, candidate.interfaceName.length > 32)
                assertTrue(candidate.ipv4, isShareableLanAddress(InetAddress.getByName(candidate.ipv4)))
            }
        } finally {
            monitor.close()
        }
    }

    @Test fun multicastLockCarriesAGroupDatagramOnTheWiFiInterface() = runBlocking {
        val candidate = wlanCandidate()
        assertNotNull("no Wi-Fi LAN candidate: connect Wi-Fi before running this test", candidate)
        val iface = NetworkInterface.getByName(candidate!!.interfaceName)
        assertNotNull("interface ${candidate.interfaceName} is not visible to the runtime", iface)
        val lock = LanMulticast(context)
        try {
            assertTrue("the multicast lock was refused: ${lock.failure}", lock.sync(true))
            assertEquals("", lock.failure)
            val group = InetAddress.getByName("224.0.0.251")
            val port = 5353
            val endpoint = InetSocketAddress(group, port)
            val receiver = MulticastSocket(null).apply {
                reuseAddress = true
                bind(InetSocketAddress(port))
                soTimeout = 5000
                joinGroup(endpoint, iface)
            }
            val sender = MulticastSocket(null).apply {
                reuseAddress = true
                bind(InetSocketAddress(0))
                networkInterface = iface
                timeToLive = 255
            }
            try {
                val marker = "connect-hub-lan-test-${System.nanoTime()}".toByteArray()
                sender.send(DatagramPacket(marker, marker.size, endpoint))
                val buffer = ByteArray(512)
                val packet = DatagramPacket(buffer, buffer.size)
                receiver.receive(packet)
                assertTrue("group datagram did not arrive on ${candidate.interfaceName}",
                    String(buffer, 0, packet.length).startsWith("connect-hub-lan-test-"))
                // A multicast datagram keeps the interface address as its source;
                // that also proves it left through the intended link.
                assertEquals(candidate.ipv4, packet.address.hostAddress)
            } finally {
                receiver.close()
                sender.close()
            }
        } finally {
            lock.sync(false)
            lock.close()
        }
    }
}
