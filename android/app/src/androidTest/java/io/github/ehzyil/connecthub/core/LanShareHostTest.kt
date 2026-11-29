package io.github.ehzyil.connecthub.core

import android.app.KeyguardManager
import android.system.Os
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.ehzyil.connecthub.network.LanCandidate
import io.github.ehzyil.connecthub.network.LanMonitor
import io.github.ehzyil.connecthub.security.SecretVault
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.json.JSONArray
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Assume.assumeFalse
import org.junit.Assume.assumeTrue
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File

// Real app-core, real LAN snapshot, no VPN: this exercises the Android host
// share policy that only the device can prove — file-backed share identity,
// startup pause across core restarts, LAN generation invalidation and the
// disable cleanup. A share that actually listens still needs a logged-in
// gateway and is covered by the manual cross-device check.
@RunWith(AndroidJUnit4::class)
class LanShareHostTest {
    private val context = InstrumentationRegistry.getInstrumentation().targetContext
    private lateinit var directory: File

    // The device vault is shared by the whole application. A second core inside
    // a test must never read or reconcile it: updateScopes drops the credentials
    // of every scope a configuration does not contain, which would erase the
    // user's saved gateway password. Every test here therefore gets its own
    // no-backup directory.
    private lateinit var vaultContext: android.content.Context

    @Before fun prepare() {
        directory = File(context.noBackupFilesDir, "lanshare-host-${newID()}").apply { check(mkdirs()) }
        val vaultDirectory = File(context.noBackupFilesDir, "lanshare-vault-${newID()}").apply { check(mkdirs()) }
        vaultContext = object : android.content.ContextWrapper(context) {
            override fun getNoBackupFilesDir(): File = vaultDirectory
            override fun getApplicationContext(): android.content.Context = this
        }
    }

    @After fun cleanup() {
        if (::directory.isInitialized) directory.deleteRecursively()
        if (::vaultContext.isInitialized) runCatching { File(vaultContext.noBackupFilesDir.path).deleteRecursively() }
    }

    private fun lanCandidate(): LanCandidate? = runBlocking {
        val monitor = LanMonitor(context)
        try {
            withTimeout(15_000) { monitor.state.first { it.candidates.isNotEmpty() } }
                .candidates.firstOrNull { it.interfaceName.startsWith("wlan") }
        } finally {
            monitor.close()
        }
    }

    private fun permission(path: String): String = "%o".format(Os.stat(path).st_mode and 0x1FF)

    private fun openCore(host: MemoryHost, onFailure: (String) -> Unit): CoreProcess =
        CoreProcess(NativeReceipt.verify(context), directory, 1, listOf("192.168.1.1"), host, onFailure)

    private fun reply(core: CoreProcess, operation: String, payload: JSONObject = JSONObject()): JSONObject =
        core.request(operation, payload).getJSONObject("payload")

    private fun fault(core: CoreProcess, operation: String, payload: JSONObject = JSONObject()): String {
        val failure = runCatching { core.request(operation, payload) }.exceptionOrNull()
        return (failure as? CoreFailure)?.code ?: "no-fault:${failure?.message}"
    }

    private fun candidatesPayload(runID: String, generation: Long, candidate: LanCandidate, ipv4: String = candidate.ipv4): JSONObject =
        JSONObject().put("runId", runID).put("generation", generation).put("candidates", JSONArray().put(
            JSONObject().put("handle", candidate.handle).put("interface", candidate.interfaceName)
                .put("ipv4", ipv4).put("prefix", candidate.prefix)))

    // addPoint installs one offline EasyConnect point through the same
    // config.update path the UI uses, so the share has a real point to bind.
    private fun addPoint(core: CoreProcess): String {
        val payload = reply(core, "config.get")
        val descriptor = ObjectDescriptor.from(payload.getJSONObject("object"))
        val document = parseJSON(core.readObject(descriptor), MAX_OBJECT) as JSONObject
        val config = document.getJSONObject("config")
        val revision = document.integer("revision")
        val id = "lanshare-test-point"
        val points = config.optJSONArray("points") ?: JSONArray().also { config.put("points", it) }
        points.put(JSONObject()
            .put("id", id).put("name", "LAN 测试").put("protocol", "easyconnect")
            .put("server", "vpn.example.edu.cn").put("port", 443).put("username", "tester")
            .put("authMode", "psw").put("inPool", true).put("socksPort", 0))
        val objectID = core.upload(config.toString().toByteArray())
        try {
            core.request("config.update", JSONObject().put("objectId", objectID.id)
                .put("expectedRevision", revision), CoreScope(revision = revision))
        } finally {
            runCatching { core.request("object.release", JSONObject().put("id", objectID.id), timeoutMS = 1000) }
        }
        return id
    }

    private fun configShare(): JSONObject {
        val config = parseJSON(File(directory, "config.json").readBytes(), MAX_OBJECT) as JSONObject
        return config.getJSONObject("settings").optJSONObject("lanShare") ?: JSONObject()
    }

    @Test fun hostSharePolicySurvivesCoreRestartWithFileIdentity() {
        assumeFalse("unlock the device", context.getSystemService(KeyguardManager::class.java).isDeviceLocked)
        val candidate = lanCandidate()
        assumeTrue("connect Wi-Fi before running this test", candidate != null)

        val host = MemoryHost(SecretVault(vaultContext))
        var failure = ""
        val core = openCore(host) { code -> failure = code }
        var pointID = ""
        var shareID = ""
        var port = 0
        try {
            pointID = addPoint(core)
            val applied = reply(core, "share.candidates", candidatesPayload(core.runID, 1, candidate!!))
            val share = applied.getJSONObject("share")
            assertFalse(share.getBoolean("lanInvalidated"))
            val addresses = share.getJSONArray("lanAddresses")
            assertEquals(1, addresses.length())
            assertEquals(candidate.ipv4, addresses.getJSONObject(0).getString("ipv4"))
            assertEquals(candidate.interfaceName, addresses.getJSONObject(0).getString("interface"))

            val enabled = reply(core, "share.enable", JSONObject().put("pointId", pointID)
                .put("preferredIpv4", candidate.ipv4).put("discovery", true))
            val view = enabled.getJSONObject("share").getJSONObject("view")
            assertTrue(view.getBoolean("enabled"))
            assertFalse(view.getBoolean("paused"))
            // The access point is offline: the share waits, and no code exists.
            assertEquals("waiting", view.getString("state"))
            assertEquals("not_running", fault(core, "share.code"))

            // The identity lives in a 0600 file inside a 0700 directory.
            val shareDir = File(directory, "lan-share")
            assertEquals("700", permission(shareDir.path))
            val secrets = File(shareDir, "secrets.json")
            assertTrue(secrets.isFile)
            assertEquals("600", permission(secrets.path))
            assertEquals("600", permission(File(directory, "config.json").path))
            val first = configShare()
            assertTrue(first.getBoolean("enabled"))
            assertFalse(first.optBoolean("paused", false))
            shareID = first.getString("shareId")
            assertTrue(shareID.isNotEmpty())
            port = first.optInt("port", 0)

            // A LAN generation change invalidates the instance and pauses it.
            val changed = reply(core, "share.candidates", candidatesPayload(core.runID, 2, candidate, "192.168.1.199"))
            val changedShare = changed.getJSONObject("share")
            assertTrue(changedShare.getBoolean("lanInvalidated"))
            assertTrue(changedShare.getJSONObject("view").getBoolean("paused"))
            assertEquals("lan_changed", fault(core, "share.resume"))
            assertTrue("the paused share kept its identity", configShare().getString("shareId") == shareID)
        } finally {
            core.close()
            host.close()
        }
        assertFalse("core failed: $failure", failure.isNotEmpty())

        // A new core must stay paused until the user resumes it.
        val secondHost = MemoryHost(SecretVault(context))
        val second = openCore(secondHost) { code -> failure = code }
        try {
            val persisted = configShare()
            assertTrue("restart lost the intent", persisted.getBoolean("enabled"))
            assertTrue("restart did not persist the pause", persisted.optBoolean("paused", false))
            assertEquals("restart changed the identity", shareID, persisted.getString("shareId"))
            assertEquals("restart changed the port", port, persisted.optInt("port", 0))
            assertEquals(shareID, persisted.getString("shareId"))

            reply(second, "share.candidates", candidatesPayload(second.runID, 3, candidate))
            val snapshotObject = ObjectDescriptor.from(reply(second, "snapshot.get").getJSONObject("object"))
            val snapshot = parseJSON(second.readObject(snapshotObject), MAX_OBJECT) as JSONObject
            val view = snapshot.getJSONObject("share").getJSONObject("view")
            assertTrue(view.getBoolean("enabled"))
            assertTrue("a new core must not listen before the user resumes", view.getBoolean("paused"))
            assertEquals("waiting", view.getString("state"))
            val resumed = reply(second, "share.resume")
            val resumedView = resumed.getJSONObject("share").getJSONObject("view")
            assertFalse(resumedView.getBoolean("paused"))
            assertEquals("waiting", resumedView.getString("state"))

            // A candidate from another core run is refused.
            assertEquals("stale", fault(second, "share.candidates",
                candidatesPayload("run-from-another-core", 4, candidate)))

            // Closing deletes the identity again.
            val disabled = reply(second, "share.disable")
            val disabledView = disabled.getJSONObject("share").getJSONObject("view")
            assertFalse(disabledView.getBoolean("enabled"))
            val closed = configShare()
            assertFalse(closed.getBoolean("enabled"))
            assertFalse(closed.optBoolean("paused", false))
            assertFalse(closed.has("shareId"))
            val remaining = File(directory, "lan-share/secrets.json").readText()
            assertFalse("share identity survived disable: $remaining", remaining.contains("lan-share:"))
        } finally {
            second.close()
            secondHost.close()
        }
    }

    // Receiver smoke test on one device: a second app-core imports this phone's
    // running share by its v1 code and reaches Online through the real connector.
    // The running share, the credential scope and the history file are the
    // production ones; the imported node lives in a temp configuration only.
    @Test fun receiverConnectsToTheRunningShareOfThisDevice() {
        assumeFalse("unlock the device", context.getSystemService(KeyguardManager::class.java).isDeviceLocked)
        val realConfig = File(context.noBackupFilesDir, "app-core/config.json")
        val secretsFile = File(context.noBackupFilesDir, "app-core/lan-share/secrets.json")
        assumeTrue("no configured share on this device", realConfig.isFile && secretsFile.isFile)
        val config = parseJSON(realConfig.readBytes(), MAX_OBJECT) as JSONObject
        val lanShare = config.getJSONObject("settings").optJSONObject("lanShare")
        assumeTrue("no enabled share", lanShare != null && lanShare!!.optBoolean("enabled", false))
        assumeTrue("the share is paused", !lanShare.optBoolean("paused", false))
        val port = lanShare.optInt("boundPort", 0)
        assumeTrue("the share is not listening", port in 1..65535)
        val shareID = lanShare.getString("shareId")
        val fingerprint = lanShare.getString("certificateSHA256")
        val token = (parseJSON(secretsFile.readBytes(), 65536) as JSONObject).getString("lan-share:" + shareID + ":token")
        val candidate = lanCandidate()
        assumeTrue("connect Wi-Fi before running this test", candidate != null)
        // Starting instrumentation may recreate this application's process, and
        // the startup policy then pauses the share. Without a live listener the
        // receiver has no host to import; a second device must provide one.
        val reachable = runCatching {
            java.net.Socket().use { it.connect(java.net.InetSocketAddress(candidate!!.ipv4, port), 1500) }
            true
        }.getOrDefault(false)
        assumeTrue("the share is not listening; host it from another device", reachable)
        val payload = JSONObject().put("v", 1).put("h", candidate!!.ipv4).put("p", port)
            .put("sid", shareID).put("token", token).put("fp", fingerprint).put("name", "本机回环")
        val encoded = android.util.Base64.encodeToString(payload.toString().toByteArray(),
            android.util.Base64.URL_SAFE or android.util.Base64.NO_WRAP or android.util.Base64.NO_PADDING)
        val code = "connect-hub://relay/v1#" + encoded

        val host = MemoryHost(SecretVault(vaultContext))
        val core = openCore(host) {}
        try {
            val imported = parseRelayImport(reply(core, "relay.parse", JSONObject().put("code", code)))
            assertEquals(shareID, imported.shareID)
            assertEquals(port, imported.port)
            assertEquals(fingerprint, imported.fingerprint)

            val configReply = reply(core, "config.get")
            val document = parseJSON(core.readObject(ObjectDescriptor.from(configReply.getJSONObject("object"))), MAX_OBJECT) as JSONObject
            val revision = document.integer("revision")
            val configWithPoint = document.getJSONObject("config")
            val points = configWithPoint.optJSONArray("points") ?: JSONArray().also { configWithPoint.put("points", it) }
            val pointID = "receiver-test-point"
            points.put(relayPoint(imported, pointID, null))
            val objectID = core.upload(configWithPoint.toString().toByteArray())
            try {
                core.request("config.update", JSONObject().put("objectId", objectID.id).put("expectedRevision", revision),
                    CoreScope(revision = revision))
            } finally {
                runCatching { core.request("object.release", JSONObject().put("id", objectID.id), timeoutMS = 1000) }
            }
            val applied = reply(core, "config.get")
            val appliedDocument = parseJSON(core.readObject(ObjectDescriptor.from(applied.getJSONObject("object"))), MAX_OBJECT) as JSONObject
            val appliedRevision = appliedDocument.integer("revision")
            // The production path: the host scope table must accept a lan_relay
            // node before its credential can be stored under that scope.
            host.updateScopes(appliedDocument.getJSONObject("config"))
            host.updateCredentials(pointID, CredentialUpdate(token, "", saveCredentials = true, saveSessions = false))
            assertEquals(true, host.passwordAvailable(pointID))
            core.request("point.connect", JSONObject(), CoreScope(pointID = pointID, revision = appliedRevision))

            var generation = 0L
            val deadline = System.currentTimeMillis() + 40_000
            while (System.currentTimeMillis() < deadline) {
                val snapshot = parseJSON(core.readObject(ObjectDescriptor.from(reply(core, "snapshot.get").getJSONObject("object"))), MAX_OBJECT) as JSONObject
                val point = (0 until snapshot.getJSONArray("points").length())
                    .map { snapshot.getJSONArray("points").getJSONObject(it) }
                    .firstOrNull { it.text("id") == pointID }
                if (point != null && point.text("state") == "online") {
                    generation = point.integer("generation")
                    assertTrue("receiver synced no resources", point.text("resourceVersion", "").isNotEmpty())
                    break
                }
                if (point != null && point.text("failureCode", "").isNotEmpty()) {
                    throw AssertionError("receiver failed: " + point.text("failureCode"))
                }
                Thread.sleep(250)
            }
            assertTrue("receiver never reached online", generation > 0)
            assertTrue("history was not persisted", File(directory, "relay-known/" + pointID + ".json").isFile)
            core.request("point.disconnect", JSONObject(), CoreScope(pointID = pointID, generation = generation, revision = appliedRevision))
        } finally {
            core.close()
            host.close()
        }
    }

    @Test fun aForeignRunSnapshotNeverPopulatesCandidates() {
        assumeFalse("unlock the device", context.getSystemService(KeyguardManager::class.java).isDeviceLocked)
        val candidate = lanCandidate()
        assumeTrue("connect Wi-Fi before running this test", candidate != null)
        val host = MemoryHost(SecretVault(vaultContext))
        val core = openCore(host) {}
        try {
            assertEquals("stale", fault(core, "share.candidates", candidatesPayload("other-run", 1, candidate!!)))
            val snapshotObject = ObjectDescriptor.from(reply(core, "snapshot.get").getJSONObject("object"))
            val snapshot = parseJSON(core.readObject(snapshotObject), MAX_OBJECT) as JSONObject
            assertEquals(0, snapshot.getJSONObject("share").getJSONArray("lanAddresses").length())
        } finally {
            core.close()
            host.close()
        }
    }
}
