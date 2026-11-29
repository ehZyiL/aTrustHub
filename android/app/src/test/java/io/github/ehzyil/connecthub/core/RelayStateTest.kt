package io.github.ehzyil.connecthub.core

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class RelayStateTest {
    private val shareID = "UvQt9Exo17lFKpXsxeDLnQ"

    private fun state(): JSONObject = JSONObject()
        .put("supported", true)
        .put("discovery", JSONObject().put("browsing", true).put("error", "")
            .put("candidates", JSONArray().put(JSONObject()
                .put("name", "同事的分享").put("instance", "CH-x._connecthub._tcp.local.")
                .put("address", "192.168.1.24").put("port", 8642L).put("interface", "wlan0")
                .put("pairing", true).put("shareId", shareID).put("protocolVersion", 1L))))
        .put("pair", JSONObject().put("state", "pending").put("verification", "4821")
            .put("deviceId", "device-1").put("expiresAtMs", 1700000300000L)
            .put("target", "192.168.1.24").put("error", ""))

    @Test fun aBrowsingSessionExposesVerifiedCandidates() {
        val relay = parseRelayState(state())
        assertTrue(relay.supported)
        assertTrue(relay.discovery.browsing)
        val candidate = relay.discovery.candidates.single()
        assertEquals("192.168.1.24", candidate.address)
        assertEquals(8642, candidate.port)
        assertTrue(candidate.pairing)
        assertEquals(shareID, candidate.shareID)
        assertEquals("pending", relay.pair.state)
        assertTrue(relay.pair.active)
        assertEquals("4821", relay.pair.verification)
    }

    @Test fun malformedStatesAreRefused() {
        val unknownPair = state()
        unknownPair.getJSONObject("pair").put("state", "approved-by-telepathy")
        assertFails { parseRelayState(unknownPair) }
        val publicCandidate = state()
        publicCandidate.getJSONObject("discovery").getJSONArray("candidates").getJSONObject(0).put("address", "8.8.8.8")
        assertFails { parseRelayState(publicCandidate) }
        val shortID = state()
        shortID.getJSONObject("discovery").getJSONArray("candidates").getJSONObject(0).put("shareId", "s1")
        assertFails { parseRelayState(shortID) }
        val tooMany = state()
        val list = JSONArray()
        repeat(17) { list.put(state().getJSONObject("discovery").getJSONArray("candidates").getJSONObject(0)) }
        tooMany.getJSONObject("discovery").put("candidates", list)
        assertFails { parseRelayState(tooMany) }
        val unknownField = state().put("extra", 1)
        assertFails { parseRelayState(unknownField) }
    }

    @Test fun anEmptyDiscoverySessionIsValid() {
        val json = JSONObject().put("supported", true)
            .put("discovery", JSONObject().put("browsing", false).put("error", "").put("candidates", JSONArray()))
            .put("pair", JSONObject().put("state", "idle").put("verification", "").put("deviceId", "")
                .put("expiresAtMs", 0L).put("target", "").put("error", ""))
        val relay = parseRelayState(json)
        assertFalse(relay.discovery.browsing)
        assertTrue(relay.discovery.candidates.isEmpty())
        assertFalse(relay.pair.active)
    }

    private fun assertFails(action: () -> Unit) {
        try {
            action()
            throw AssertionError("malformed state accepted")
        } catch (_: CoreFailure) {
        }
    }
}
