package io.github.ehzyil.connecthub.core

import org.json.JSONObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config

private fun viewJson(): JSONObject = JSONObject(
    """
    {"pairing":true,"paused":false,"enabled":true,"state":"running","operation":3,
     "pointId":"p1","pointName":"公司 VPN","interface":"wlan0","address":"192.168.1.24","port":8642,
     "clients":2,"startedAtMs":1700000000000,"certExpiryMs":1730000000000,"failure":"","failureCode":"",
     "cleanupPending":false,"secretDeletionPending":false,"discoveryEnabled":true,"discoveryName":"lab-share"}
    """.trimIndent(),
)

private fun shareJson(): JSONObject = JSONObject().put("view", viewJson())
    .put("lanInvalidated", false)
    .put("lanGeneration", 4)
    .put("lanAddresses", org.json.JSONArray().put(JSONObject()
        .put("interface", "wlan0").put("ipv4", "192.168.1.24").put("subnet", "192.168.1.0/24")))
    .put("discovery", JSONObject().put("state", "published").put("message", "").put("failure", "").put("suppressed", false))
    .put("startupPaused", false)

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class ShareStatusTest {
    @Test fun parsesACompleteRunningSnapshot() {
        val share = parseShare(shareJson())
        assertEquals("running", share.view.state)
        assertTrue(share.view.running)
        assertEquals("192.168.1.24", share.view.address)
        assertEquals(8642, share.view.port)
        assertEquals(2, share.view.clients)
        assertEquals("lab-share", share.view.discoveryName)
        assertEquals(1, share.addresses.size)
        assertEquals("192.168.1.0/24", share.addresses.single().subnet)
        assertEquals("published", share.discovery.state)
        assertEquals("正在分享", shareStateLabel(share))
    }

    @Test fun aPausedShareSaysSoEvenWhenItWasRunning() {
        val json = shareJson()
        val view = json.getJSONObject("view")
        view.put("paused", true).put("state", "waiting")
        val share = parseShare(json)
        assertEquals("分享已暂停", shareStateLabel(share))
        assertFalse(share.view.running)
    }

    @Test fun refusesUnknownFieldsAndStates() {
        val unknown = shareJson().put("extra", 1)
        assertFails { parseShare(unknown) }
        val state = shareJson()
        state.getJSONObject("view").put("state", "exploded")
        assertFails { parseShare(state) }
        val discovery = shareJson()
        discovery.getJSONObject("discovery").put("state", "advertising")
        assertFails { parseShare(discovery) }
    }

    @Test fun boundsAddressesAndStrings() {
        val tooMany = shareJson()
        val addresses = org.json.JSONArray()
        repeat(9) { index -> addresses.put(JSONObject().put("interface", "wlan$index").put("ipv4", "192.168.1.$index")) }
        tooMany.put("lanAddresses", addresses)
        assertFails { parseShare(tooMany) }
        val longName = shareJson()
        longName.getJSONObject("view").put("discoveryName", "x".repeat(257))
        assertFails { parseShare(longName) }
    }

    @Test fun parsesPairingWithAnOptionalPin() {
        val pair = parseSharePair(JSONObject()
            .put("invitation", JSONObject().put("id", "inv-1").put("expiresMs", 1700000300000L)
                .put("capacity", 5).put("approved", 1).put("cancelled", false))
            .put("pin", "12345678")
            .put("requests", org.json.JSONArray().put(JSONObject().put("id", "r1").put("deviceId", "d1")
                .put("name", "笔记本").put("source", "192.168.1.30").put("verification", "4821")
                .put("state", "pending").put("expiresMs", 1700000300000L)))
            .put("devices", org.json.JSONArray().put(JSONObject().put("id", "dev-1").put("name", "旧笔记本")
                .put("approvedMs", 1690000000000L))))
        assertEquals("12345678", pair.pin)
        assertEquals(5, pair.invitation?.capacity)
        assertEquals("pending", pair.requests.single().state)
        assertEquals("旧笔记本", pair.devices.single().name)
        // Without a PIN the field is absent, which must not fail the parse.
        val list = parseSharePair(JSONObject().put("requests", org.json.JSONArray()).put("devices", org.json.JSONArray()))
        assertEquals("", list.pin)
        assertNull(list.invitation)
    }

    @Test fun refusesMalformedPinsAndOversizedPairLists() {
        assertFails { parseSharePair(JSONObject().put("pin", "1234").put("requests", org.json.JSONArray()).put("devices", org.json.JSONArray())) }
        val requests = org.json.JSONArray()
        repeat(17) { index -> requests.put(JSONObject().put("id", "r$index").put("deviceId", "d$index").put("name", "n")
            .put("source", "").put("verification", "").put("state", "pending").put("expiresMs", 0)) }
        assertFails { parseSharePair(JSONObject().put("requests", requests).put("devices", org.json.JSONArray())) }
    }

    @Test fun aStaleSnapshotCannotOverwriteANewerShareOperation() {
        val fresh = ShareSnapshot(view = ShareView(enabled = true, operation = 4, state = "paused"))
        val stale = ShareSnapshot(view = ShareView(enabled = true, operation = 3, state = "running"))
        assertEquals(fresh, newerShare(fresh, stale))
        // The same operation keeps the newest read.
        val running = fresh.copy(view = fresh.view.copy(state = "running"))
        assertEquals(running, newerShare(fresh, running))
    }

    @Test fun theDiscoveryReasonExplainsAnUnbroadcastShare() {
        val json = shareJson()
        json.getJSONObject("view").put("state", "running")
        json.put("discovery", JSONObject().put("state", "idle").put("message", "").put("failure", "")
            .put("reason", "绑定的网卡不在当前局域网候选中（当前：wlan1 / 192.168.31.238）").put("suppressed", false))
        val share = parseShare(json)
        assertEquals("绑定的网卡不在当前局域网候选中（当前：wlan1 / 192.168.31.238）", share.discovery.reason)
        // Over-long reasons are refused like every other unbounded field.
        json.getJSONObject("discovery").put("reason", "x".repeat(513))
        assertFails { parseShare(json) }
    }

    @Test fun aBackgroundRefreshKeepsTheCodeOfTheSameInvitation() {
        val invitation = ShareInvitation("inv-1", 1700000300000L, 5, 0, false)
        val shown = SharePairSnapshot(invitation = invitation, pin = "12345678")
        val refreshed = SharePairSnapshot(invitation = invitation.copy(approved = 1), pin = "")
        assertEquals("12345678", mergePairPin(shown, refreshed).pin)
        assertEquals(1, mergePairPin(shown, refreshed).invitation?.approved)
        // A different or cancelled invitation drops the old code.
        assertEquals("", mergePairPin(shown, SharePairSnapshot(invitation = invitation.copy(id = "inv-2"), pin = "")).pin)
        assertEquals("", mergePairPin(shown, SharePairSnapshot(invitation = invitation.copy(canceled = true), pin = "")).pin)
        assertEquals("", mergePairPin(shown, SharePairSnapshot(invitation = null, pin = "")).pin)
    }

    @Test fun theMulticastLockFollowsPublishingAndBrowsing() {
        val running = ShareSnapshot(view = ShareView(enabled = true, state = "running", discoveryEnabled = true))
        assertTrue(multicastWanted(running, false))
        // Browsing alone (a receiver with no share of its own) also needs the lock.
        assertTrue(multicastWanted(ShareSnapshot(), true))
        assertFalse(multicastWanted(ShareSnapshot(), false))
        assertFalse(multicastWanted(running.copy(view = running.view.copy(paused = true)), false))
        assertFalse(multicastWanted(running.copy(view = running.view.copy(discoveryEnabled = false)), false))
        assertFalse(multicastWanted(running.copy(view = running.view.copy(state = "waiting")), false))
    }

    @Test fun discoveryAndStateLabelsDoNotLeakRawCodes() {
        assertEquals("正在广播，同网段设备可以发现",
            shareDiscoveryLabel(ShareDiscoveryState("published")))
        assertEquals("发现发布失败；分享本身不受影响",
            shareDiscoveryLabel(ShareDiscoveryState("failed", "x")))
        assertEquals("未开启局域网分享", shareStateLabel(ShareSnapshot()))
    }

    private fun assertFails(action: () -> Unit) {
        try {
            action()
            fail("value accepted")
        } catch (_: CoreFailure) {
        }
    }
}
