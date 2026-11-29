package io.github.ehzyil.connecthub.core

import org.json.JSONArray
import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class RelayImportTest {
    private val shareID = "UvQt9Exo17lFKpXsxeDLnQ"
    private val fingerprint = "6775e567e314ec1b1d77e5a1105b5c118624d9661c5f92ef3afdbe21b43c24c4"

    private fun payload() = JSONObject()
        .put("server", "192.168.1.101").put("port", 34355L).put("shareId", shareID)
        .put("fingerprint", fingerprint).put("name", "测试安卓").put("version", 1L)
        .put("token", "A".repeat(43))

    @Test fun aParsedCodeBecomesALanRelayPoint() {
        val imported = parseRelayImport(payload())
        val point = relayPoint(imported, "relay-1", null)
        assertEquals("lan_relay", point.text("protocol"))
        assertEquals("192.168.1.101", point.text("server"))
        assertEquals(34355L, point.integer("port"))
        assertEquals("relay-1", point.text("id"))
        assertEquals("测试安卓", point.text("name"))
        assertEquals(0L, point.integer("socksPort"))
        val relay = point.getJSONObject("relay")
        assertEquals(1L, relay.integer("version"))
        assertEquals(shareID, relay.text("shareId"))
        assertEquals(fingerprint, relay.text("certificateSHA256"))
        // The token is never part of the configuration.
        assertEquals(false, point.toString().contains("A".repeat(43)))
    }

    @Test fun anEmptyNameFallsBackToTheHostOnly() {
        val imported = parseRelayImport(payload().put("name", ""))
        assertEquals("分享 192.168.1.101", relayPoint(imported, "relay-1", null).text("name"))
    }

    @Test fun reimportingTheSameShareUpdatesTheExistingNode() {
        val points = JSONArray()
            .put(JSONObject().put("id", "old").put("name", "旧名字").put("protocol", "lan_relay")
                .put("server", "192.168.1.101").put("port", 1).put("username", "").put("inPool", false).put("socksPort", 0)
                .put("relay", JSONObject().put("version", 1).put("shareId", shareID).put("certificateSHA256", fingerprint)))
            .put(JSONObject().put("id", "other").put("protocol", "easyconnect").put("relay",
                JSONObject().put("shareId", shareID)))
        assertEquals("old", relayPointID(points, shareID))
        assertNull(relayPointID(JSONArray(), shareID))
        val existing = points.getJSONObject(0)
        val updated = relayPoint(parseRelayImport(payload().put("name", "新名字")), "old", existing)
        assertEquals("新名字", updated.text("name"))
        assertEquals(34355L, updated.integer("port"))
        // Existing unrelated settings survive a re-import.
        assertEquals(false, updated.getBoolean("inPool"))
        assertEquals("", updated.text("username"))
    }

    @Test fun aV2PairingCredentialBecomesAConfirmedCandidateNode() {
        val imported = parseRelayImport(payload().put("version", 2L))
        assertEquals(2, imported.version)
        val point = relayPoint(imported, "relay-2", null)
        assertEquals(2L, point.getJSONObject("relay").integer("version"))
        assertEquals(true, point.getJSONObject("relay").getBoolean("pairingUnconfirmed"))
        // A later re-import keeps the node, its flags and its settings.
        val updated = relayPoint(imported, "relay-2", point)
        assertEquals(true, updated.getJSONObject("relay").getBoolean("pairingUnconfirmed"))
        assertEquals(34355L, updated.integer("port"))
        // A confirmed node stays confirmed across a re-import.
        val confirmed = JSONObject(point.toString())
        confirmed.getJSONObject("relay").put("pairingUnconfirmed", false).put("historyInitialized", true)
        val again = relayPoint(imported, "relay-2", confirmed)
        assertEquals(false, again.getJSONObject("relay").getBoolean("pairingUnconfirmed"))
        assertEquals(true, again.getJSONObject("relay").getBoolean("historyInitialized"))
    }

    @Test fun aV1ImportCannotDowngradeAPairedNode() {
        val paired = JSONObject().put("id", "paired").put("protocol", "lan_relay")
            .put("relay", JSONObject().put("version", 2).put("shareId", shareID).put("certificateSHA256", fingerprint))
        val v1 = JSONObject().put("id", "legacy").put("protocol", "lan_relay")
            .put("relay", JSONObject().put("version", 1).put("shareId", shareID).put("certificateSHA256", fingerprint))
        // v1 onto v2 is a credential downgrade and is refused.
        assertEquals(true, relayImportDowngrades(1, paired))
        // v1 onto v1 updates the existing node; pairing (v2) may upgrade either.
        assertEquals(false, relayImportDowngrades(1, v1))
        assertEquals(false, relayImportDowngrades(2, paired))
        assertEquals(false, relayImportDowngrades(2, v1))
        assertEquals(false, relayImportDowngrades(1, null))
    }

    @Test fun malformedCoreAnswersAreRefused() {
        for (broken in listOf(
            payload().put("server", "8.8.8.8"),
            payload().put("port", 0L),
            payload().put("version", 3L),
            payload().put("token", ""),
            payload().put("shareId", "s1"),
            payload().put("fingerprint", "abc"),
            payload().put("unknown", 1),
        )) {
            try {
                parseRelayImport(broken)
                throw AssertionError("malformed import accepted: $broken")
            } catch (_: CoreFailure) {
            }
        }
    }

    @Test fun aLanRelayCredentialScopeIsAccepted() {
        val key = SessionKey.from(JSONObject().put("pointId", "relay-1").put("protocol", "lan_relay")
            .put("server", "192.168.1.101").put("port", 34355L).put("username", "").put("loginDomain", ""))
        assertEquals("lan_relay", key.protocol)
    }
}
