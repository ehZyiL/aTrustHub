package io.github.ehzyil.connecthub.core

import android.content.Context
import android.content.ContextWrapper
import androidx.test.core.app.ApplicationProvider
import io.github.ehzyil.connecthub.security.SecretVault
import io.github.ehzyil.connecthub.security.VaultKeys
import org.json.JSONArray
import org.json.JSONObject
import org.junit.After
import org.junit.Assert.*
import org.junit.Before
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RobolectricTestRunner
import org.robolectric.annotation.Config
import java.io.File
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey

@RunWith(RobolectricTestRunner::class)
@Config(sdk = [34])
class SecretVaultTest {
    private class TestKeys : VaultKeys {
        var value: SecretKey? = null
        var failCreation = false
        override fun current() = value
        override fun create(): SecretKey {
            value = KeyGenerator.getInstance("AES").apply { init(256) }.generateKey()
            if (failCreation) { failCreation = false; throw java.io.IOException("fixture") }
            return value!!
        }
        override fun delete() { value = null }
    }
    private lateinit var directory: File
    private lateinit var context: Context
    private val keys = TestKeys()
    private val config = JSONObject().put("points", JSONArray().also { list ->
        for (id in listOf("one", "two")) list.put(JSONObject().put("id", id).put("protocol", "easyconnect")
            .put("server", "vpn.example").put("port", 443).put("username", id))
    })

    @Before fun prepare() {
        val app = ApplicationProvider.getApplicationContext<Context>()
        directory = File(app.cacheDir, "vault-${newID()}").apply { check(mkdirs()) }
        context = object : ContextWrapper(app) {
            override fun getNoBackupFilesDir() = directory
            override fun getApplicationContext(): Context = this
        }
    }
    @After fun cleanup() { directory.deleteRecursively() }
    private fun failure(code: String, action: () -> Unit) {
        try { action(); fail("expected $code") } catch (failure: CoreFailure) { assertEquals(code, failure.code) }
    }
    private fun scope(index: Int) = SessionKey.point(config.getJSONArray("points").getJSONObject(index))

    @Test fun missingKeyPreservesCiphertextUntilExplicitResetAndThenBothScopesCanSaveAgain() {
        val vault = SecretVault(context, keys = keys)
        MemoryHost(vault).use { host ->
            host.updateScopes(config)
            host.updateCredentials("one", CredentialUpdate("old-one", "old-totp", true, true))
            host.updateCredentials("two", CredentialUpdate("old-two", "", true, true))
        }
        keys.delete()
        val ciphertext = File(directory, "secret-vault").listFiles()!!.filter { it.name.endsWith(".password.bin") }.associate { it.name to it.readBytes() }
        MemoryHost(vault).use { host ->
            host.updateScopes(config)
            assertFalse(host.passwordAvailable("one"))
            failure("storage_key_invalidated") { host.updateCredentials("one", CredentialUpdate("new-one", "", true, true)) }
            for ((name, bytes) in ciphertext) assertArrayEquals(bytes, File(directory, "secret-vault/$name").readBytes())
            host.updateCredentials("one", CredentialUpdate("new-one", "", true, true, resetRequest = "confirmed-reset"))
            assertArrayEquals("new-one".toByteArray(), vault.load(scope(0), "password"))
            assertFalse(host.passwordAvailable("two"))
            assertEquals(false to false, host.policy("two"))
            host.updateCredentials("two", CredentialUpdate("new-two", "", true, false))
            assertArrayEquals("new-two".toByteArray(), vault.load(scope(1), "password"))
            failure("not_found") { vault.load(scope(0), "totp") }
        }
    }

    @Test fun resetRefusesToDeleteHealthyCredentials() {
        val vault = SecretVault(context, keys = keys)
        vault.policy(scope(0), true, true)
        vault.save(scope(0), "password", "healthy".toByteArray())
        failure("invalid_request") { vault.resetInvalidated() }
        assertArrayEquals("healthy".toByteArray(), vault.load(scope(0), "password"))
    }

    @Test fun completedResetIsNotRepeatedWhenFirstWriteFailsAndTheEditorRetries() {
        val vault = SecretVault(context, keys = keys)
        vault.policy(scope(0), true, true)
        vault.save(scope(0), "password", "old".toByteArray())
        keys.delete()
        MemoryHost(vault).use { host ->
            host.updateScopes(config)
            keys.failCreation = true
            val update = CredentialUpdate("replacement", "", true, true, resetRequest = "confirmed-reset")
            failure("not_persisted") { host.updateCredentials("one", update) }
            host.updateCredentials("one", update)
            assertArrayEquals("replacement".toByteArray(), vault.load(scope(0), "password"))
        }
    }

    @Test fun blankEditorFieldsPreserveEncryptedPasswordAndTotp() {
        val vault = SecretVault(context, keys = keys)
        MemoryHost(vault).use { host ->
            host.updateScopes(config)
            host.updateCredentials("one", CredentialUpdate("password", "totp", true, true))
            host.updateCredentials("one", CredentialUpdate("", "", true, true))
            assertArrayEquals("password".toByteArray(), vault.load(scope(0), "password"))
            assertArrayEquals("totp".toByteArray(), vault.load(scope(0), "totp"))
        }
    }

    @Test fun choosingMemoryOnlyCanLoginWithoutDeletingAnotherScopesUnreadableCiphertext() {
        val vault = SecretVault(context, keys = keys)
        vault.policy(scope(1), true, true)
        vault.save(scope(1), "password", "old-two".toByteArray())
        keys.delete()
        MemoryHost(vault).use { host ->
            host.updateScopes(config)
            host.updateCredentials("one", CredentialUpdate("memory-only", "", false, false))
            assertTrue(host.passwordAvailable("one"))
            assertTrue(vault.allows(scope(1), "password"))
            failure("storage_key_invalidated") { vault.load(scope(1), "password") }
        }
    }
}
