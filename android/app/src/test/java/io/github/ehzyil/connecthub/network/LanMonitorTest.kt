package io.github.ehzyil.connecthub.network

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.net.InetAddress

class LanMonitorTest {
    @Test fun oneAddressPerInterfaceIsChosenDeterministically() {
        val addresses = listOf(
            ObservedAddress(InetAddress.getByName("192.168.1.40"), 24),
            ObservedAddress(InetAddress.getByName("192.168.1.24"), 24),
            ObservedAddress(InetAddress.getByName("fe80::1"), 64),
        )
        assertEquals("192.168.1.24", selectLanAddress(addresses)?.address?.hostAddress)
        assertEquals(24, selectLanAddress(addresses)?.prefixLength)
        assertNull(selectLanAddress(listOf(ObservedAddress(InetAddress.getByName("8.8.8.8"), 24))))
    }

    @Test fun acceptsOnlyPrivateHostIPv4() {
        for (address in listOf("192.168.1.24", "10.1.2.3", "172.16.4.9", "172.31.255.254")) {
            assertTrue(address, isShareableLanAddress(InetAddress.getByName(address)))
        }
        for (address in listOf("127.0.0.1", "8.8.8.8", "172.32.0.1", "169.254.1.1", "224.0.0.251",
                "0.0.0.0", "192.169.1.1", "::1", "fe80::1")) {
            assertFalse(address, isShareableLanAddress(InetAddress.getByName(address)))
        }
    }
}
