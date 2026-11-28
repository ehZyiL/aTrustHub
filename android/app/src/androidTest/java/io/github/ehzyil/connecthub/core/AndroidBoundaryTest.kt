package io.github.ehzyil.connecthub.core

import android.app.KeyguardManager
import android.content.Context
import android.content.ContextWrapper
import androidx.test.ext.junit.runners.AndroidJUnit4
import androidx.test.platform.app.InstrumentationRegistry
import io.github.ehzyil.connecthub.security.SecretVault
import org.json.JSONArray
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.*
import org.junit.Assume.assumeFalse
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import java.io.File
import java.security.KeyStore

@RunWith(AndroidJUnit4::class)
class AndroidBoundaryTest {
    private lateinit var directory: File
    private lateinit var context: Context
    private lateinit var alias: String

    @Before fun prepare() {
        val target = InstrumentationRegistry.getInstrumentation().targetContext
        directory = File(target.noBackupFilesDir, "boundary-test-${newID()}").apply { check(mkdirs()) }
        context = object : ContextWrapper(target) {
            override fun getNoBackupFilesDir() = directory
            override fun getApplicationContext(): Context = this
        }
        alias = "connect-hub.test.${newID()}"
    }

    @After fun cleanup() {
        if (::directory.isInitialized) directory.deleteRecursively()
        if (::alias.isInitialized) KeyStore.getInstance("AndroidKeyStore").apply { load(null); deleteEntry(alias) }
    }

    private fun scope() = SessionKey("point", "atrust", "vpn.example", 443, "test", "domain")
    private fun failure(code: String, block: () -> Unit) {
        try { block(); fail("expected $code") } catch (failure: CoreFailure) { assertEquals(code, failure.code) }
    }

    @Test fun encryptedShortSecretsHaveFreshNonceAndNoPlaintext() {
        assumeFalse("unlock the device to exercise Keystore", context.getSystemService(KeyguardManager::class.java).isDeviceLocked)
        val vault = SecretVault(context, alias)
        val key = scope()
        vault.policy(key, credentials = true, sessions = true)
        vault.save(key, "password", byteArrayOf(65))
        assertArrayEquals(byteArrayOf(65), vault.load(key, "password"))
        val file = File(directory, "secret-vault").listFiles()!!.single { it.name.endsWith(".password.bin") }
        val first = file.readBytes()
        vault.save(key, "password", byteArrayOf(65))
        val second = file.readBytes()
        assertFalse(first.copyOfRange(1, 13).contentEquals(second.copyOfRange(1, 13)))
        val marker = "unique-test-plaintext-${newID()}"
        vault.save(key, "password", marker.toByteArray())
        File(directory, "secret-vault").listFiles()!!.filter { it.isFile }.forEach {
            assertFalse("plaintext leaked in ${it.name}", it.readBytes().toString(Charsets.ISO_8859_1).contains(marker))
        }
    }

    @Test fun movedScopeCiphertextAndMissingKeyFailWithoutOverwriting() {
        assumeFalse("unlock the device to exercise Keystore", context.getSystemService(KeyguardManager::class.java).isDeviceLocked)
        val vault = SecretVault(context, alias)
        val key = scope()
        vault.policy(key, true, true)
        vault.save(key, "password", "original".toByteArray())
        val changed = key.copy(username = "other")
        vault.policy(changed, true, true)
        vault.save(changed, "password", "other".toByteArray())
        val files = File(directory, "secret-vault").listFiles()!!.filter { it.name.endsWith(".password.bin") }
        val target = files.single { it.name.startsWith(changed.fingerprint()) }
        val original = files.single { it != target }.readBytes()
        target.writeBytes(original)
        failure("storage_corrupt") { vault.load(changed, "password") }
        assertArrayEquals(original, target.readBytes())
        KeyStore.getInstance("AndroidKeyStore").apply { load(null); deleteEntry(alias) }
        failure("storage_key_invalidated") { vault.load(key, "password") }
        assertArrayEquals(original, target.readBytes())
    }

    @Test fun strictParserRejectsDuplicateNestedFieldsAndBadUtf8() {
        for (data in listOf("{\"x\":1,\"x\":2}".toByteArray(), "{\"x\":{\"s\":1,\"s\":2}}".toByteArray(), byteArrayOf(123,34,0xc3.toByte(),34,58,49,125))) {
            assertTrue(runCatching { parseJSON(data) }.isFailure)
        }
    }

    @Test fun emptyIncludeAndSelfOnlySelectionCannotBecomeAllApps() {
        failure("empty_applications") { ApplicationSelection("include", emptyList()).validate(context.packageName) }
        failure("empty_applications") { ApplicationSelection("include", listOf(context.packageName)).validate(context.packageName) }
        failure("invalid_applications") { ApplicationSelection("all", listOf("example.app")).validate(context.packageName) }
    }

    @Test fun oldRunCannotReadNewHostSecrets() {
        val host = MemoryHost()
        host.updateScopes(JSONObject().put("points", JSONArray().put(JSONObject().put("id", "point").put("server", "vpn.example").put("username", "test"))))
        host.setSecret("point", "password", "private")
        host.bind("run_old")
        host.invalidate("run_old")
        host.bind("run_new")
        val payload = JSONObject().put("key", JSONObject().put("pointId", "point").put("protocol", "atrust").put("server", "vpn.example").put("port", 443).put("username", "test").put("loginDomain", "")).put("kind", "password")
        val message = CoreMessage(JSONObject().put("protocolVersion", 1).put("instanceId", "instance").put("runId", "run_old")
            .put("sequence", 1).put("type", "request").put("operation", "secret.get").put("requestId", "request").put("pointId", "point").put("payload", payload), 100)
        failure("stale") { host.handle(message, "run_old") }
        assertEquals("private", (host.handle(message, "run_new") as JSONObject).getString("value"))
        host.close()
    }

    @Test fun installedNativeReceiptsAndWorkerExitAreReal() {
        NativeReceipt.verify(context)
        ProbeProcess(context.applicationInfo.nativeLibraryDir).use { probe ->
            probe.command("ping")
        }
        probeWorkerEOF(context.applicationInfo.nativeLibraryDir)
    }

    @Test fun realCoreCanPollAndStopAcrossTenRunsWithoutVPN() {
        val receipt = NativeReceipt.verify(context)
        MemoryHost().use { host ->
            repeat(10) { round ->
                val failures = java.util.concurrent.ConcurrentLinkedQueue<String>()
                CoreProcess(receipt, File(directory, "core"), round + 1L, listOf("192.0.2.53"), host) { failures.add(it) }.use { core ->
                    fun read(operation: String): JSONObject {
                        val descriptor = core.request(operation).getJSONObject("payload").getJSONObject("object")
                        return parseJSON(core.readObject(ObjectDescriptor.from(descriptor)), MAX_OBJECT) as JSONObject
                    }
                    val config = read("config.get")
                    assertTrue(config.getLong("revision") > 0)
                    val points = config.getJSONObject("config").optJSONArray("points")
                    assertTrue(points == null || points.length() == 0)
                    val snapshot = read("snapshot.get")
                    assertEquals("running", snapshot.getString("state"))
                    assertEquals("applied", snapshot.getJSONObject("config").getString("state"))
                    failure("unsupported") { core.request("test.unsupported") }
                    assertEquals("running", read("snapshot.get").getString("state"))
                }
                assertTrue("unexpected core failure in round $round: $failures", failures.isEmpty())
            }
        }
    }
}
