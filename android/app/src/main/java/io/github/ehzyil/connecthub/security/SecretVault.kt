package io.github.ehzyil.connecthub.security

import android.app.KeyguardManager
import android.content.Context
import android.os.UserManager
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyPermanentlyInvalidatedException
import android.security.keystore.KeyProperties
import android.security.keystore.UserNotAuthenticatedException
import android.util.AtomicFile
import io.github.ehzyil.connecthub.core.CoreFailure
import io.github.ehzyil.connecthub.core.SessionKey
import io.github.ehzyil.connecthub.core.requireCore
import io.github.ehzyil.connecthub.core.sha256
import io.github.ehzyil.connecthub.core.parseJSON
import io.github.ehzyil.connecthub.core.fields
import org.json.JSONObject
import java.io.ByteArrayOutputStream
import java.io.DataOutputStream
import java.io.File
import java.io.IOException
import java.security.KeyStore
import java.security.SecureRandom
import java.security.UnrecoverableKeyException
import javax.crypto.AEADBadTagException
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

// The key remains in AndroidKeyStore. Go receives only requested plaintext
// over private IPC; it never receives key bytes, aliases or encrypted files.
internal interface VaultKeys {
    fun current(): SecretKey?
    fun create(): SecretKey
    fun delete()
}

private class AndroidVaultKeys(private val alias: String) : VaultKeys {
    private fun store() = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
    override fun current() = store().getKey(alias, null) as? SecretKey
    override fun delete() { store().deleteEntry(alias) }
    override fun create(): SecretKey {
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        generator.init(KeyGenParameterSpec.Builder(alias, KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT)
            .setKeySize(256).setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE).setRandomizedEncryptionRequired(true).build())
        return generator.generateKey()
    }
}

internal class SecretVault(context: Context, keyAlias: String = "connect-hub.vault.aes-gcm.v1",
                           private val keys: VaultKeys = AndroidVaultKeys(keyAlias)) {
    private val context = context.applicationContext
    private val directory = File(context.noBackupFilesDir, "secret-vault")
    private val identity = AtomicFile(File(directory, "installation.bin"))
    private val policies = AtomicFile(File(directory, "policy.json"))
    private var policy = JSONObject()

    init {
        requireCore(directory.isDirectory || directory.mkdirs(), "storage_locked")
        if (exists(policies)) {
            val bytes = readBounded(policies, 64 * 1024)
            policy = try {
                (parseJSON(bytes, 64 * 1024) as JSONObject).also { value ->
                    requireCore(value.length() <= 64, "storage_corrupt")
                    for (id in value.keys()) {
                        requireCore(id.matches(Regex("[a-f0-9]{64}")), "storage_corrupt")
                        val flags = value.getJSONObject(id)
                        flags.fields(setOf("credentials", "sessions"))
                        requireCore(flags.opt("credentials") is Boolean && flags.opt("sessions") is Boolean, "storage_corrupt")
                    }
                }
            } catch (_: Exception) { throw CoreFailure("storage_corrupt") }
        }
    }

    private fun unlocked() {
        requireCore(context.getSystemService(UserManager::class.java).isUserUnlocked &&
            !context.getSystemService(KeyguardManager::class.java).isDeviceLocked, "storage_locked")
    }

    private fun key(): SecretKey {
        keys.current()?.let { return it }
        // Never rotate a missing key over ciphertext and call it an empty store.
        requireCore(directory.listFiles()?.none { it.name.matches(Regex("[a-f0-9]{64}\\.(password|totp|auth|resource)\\.bin(\\.(bak|new))?")) } == true, "storage_key_invalidated")
        return keys.create()
    }

    // Called only after the editor explicitly confirms the device-wide reset.
    // A healthy key must never be removed as a way to repair unrelated errors.
    @Synchronized
    fun resetInvalidated() = operation {
        val invalidated = try {
            val current = keys.current()
            if (current == null) true else {
                Cipher.getInstance("AES/GCM/NoPadding").init(Cipher.ENCRYPT_MODE, current)
                false
            }
        } catch (_: KeyPermanentlyInvalidatedException) { true
        } catch (_: UnrecoverableKeyException) { true }
        requireCore(invalidated, "invalid_request")
        val files = directory.listFiles() ?: throw CoreFailure("storage_unavailable")
        for (file in files) {
            if (file.name.matches(Regex("[a-f0-9]{64}\\.(password|totp|auth|resource)\\.bin(\\.(bak|new))?"))) {
                requireCore(file.delete(), "not_persisted")
            }
        }
        writeAtomic(policies, "{}".toByteArray(Charsets.UTF_8))
        policy = JSONObject()
        keys.delete()
    }

    private fun scopeBytes(scope: SessionKey): ByteArray {
        val bytes = ByteArrayOutputStream()
        DataOutputStream(bytes).use { output ->
            for (part in listOf(scope.pointID, scope.protocol, scope.server, scope.port.toString(), scope.username, scope.loginDomain)) {
                val encoded = part.toByteArray(Charsets.UTF_8)
                output.writeInt(encoded.size)
                output.write(encoded)
            }
        }
        return bytes.toByteArray()
    }

    private fun scopeID(scope: SessionKey) = sha256(scopeBytes(scope))
    private fun record(scope: SessionKey, kind: String): AtomicFile {
        requireCore(kind in setOf("password", "totp", "auth", "resource"), "scope_mismatch")
        return AtomicFile(File(directory, "${scopeID(scope)}.$kind.bin"))
    }

    private fun installation(): ByteArray {
        if (exists(identity)) return readBounded(identity, 32).also { requireCore(it.size == 32, "storage_corrupt") }
        requireCore(directory.listFiles()?.none { ".bin" in it.name } == true, "storage_corrupt")
        val value = ByteArray(32).also { SecureRandom().nextBytes(it) }
        writeAtomic(identity, value)
        return value
    }

    private fun aad(scope: SessionKey, kind: String): ByteArray {
        val output = ByteArrayOutputStream()
        output.write("connect-hub/vault/schema1/$kind/".toByteArray(Charsets.UTF_8))
        output.write(installation())
        output.write(scopeBytes(scope))
        return output.toByteArray()
    }

    private fun <T> operation(ioFailure: String = "not_persisted", action: () -> T): T {
        unlocked()
        return try {
            action()
        } catch (failure: CoreFailure) {
            throw failure
        } catch (_: KeyPermanentlyInvalidatedException) {
            throw CoreFailure("storage_key_invalidated")
        } catch (_: UnrecoverableKeyException) {
            throw CoreFailure("storage_key_invalidated")
        } catch (_: UserNotAuthenticatedException) {
            throw CoreFailure("storage_locked")
        } catch (_: AEADBadTagException) {
            throw CoreFailure("storage_corrupt")
        } catch (_: IOException) {
            throw CoreFailure(ioFailure)
        } catch (_: Exception) {
            throw CoreFailure("storage_unavailable")
        }
    }

    @Synchronized
    fun allows(scope: SessionKey, kind: String): Boolean {
        val flags = policy.optJSONObject(scopeID(scope)) ?: return false
        return flags.optBoolean(if (kind == "password" || kind == "totp") "credentials" else "sessions", false)
    }

    @Synchronized
    fun policy(scope: SessionKey, credentials: Boolean, sessions: Boolean) {
        if (!credentials && !sessions && !policy.has(scopeID(scope))) return
        operation {
            val id = scopeID(scope)
            requireCore(policy.has(id) || policy.length() < 64, "busy")
            val next = JSONObject(policy.toString()).put(id, JSONObject().put("credentials", credentials).put("sessions", sessions))
            writeAtomic(policies, next.toString().toByteArray(Charsets.UTF_8))
            policy = next
            if (!credentials) for (kind in listOf("password", "totp")) remove(record(scope, kind))
            if (!sessions) for (kind in listOf("auth", "resource")) remove(record(scope, kind))
        }
    }

    @Synchronized
    fun load(scope: SessionKey, kind: String): ByteArray = operation("storage_unavailable") {
        requireCore(allows(scope, kind), "not_found")
        val file = record(scope, kind)
        requireCore(exists(file), "not_found")
        val maximum = if (kind == "password" || kind == "totp") 16384 else 2 * 1024 * 1024
        val encoded = readBounded(file, maximum + 64)
        requireCore(encoded.size >= 30 && encoded[0] == 1.toByte(), "storage_corrupt")
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key(), GCMParameterSpec(128, encoded.copyOfRange(1, 13)))
        cipher.updateAAD(aad(scope, kind))
        cipher.doFinal(encoded, 13, encoded.size - 13).also { requireCore(it.isNotEmpty() && it.size <= maximum, "storage_corrupt") }
    }

    @Synchronized
    fun save(scope: SessionKey, kind: String, data: ByteArray) = operation {
        requireCore(allows(scope, kind), "not_persisted")
        val maximum = if (kind == "password" || kind == "totp") 16384 else 2 * 1024 * 1024
        requireCore(data.size in 1..maximum, "storage_corrupt")
        val file = record(scope, kind)
        val used = directory.listFiles()?.filter { it.name.endsWith(".bin") }?.sumOf { it.length() }
            ?: throw CoreFailure("not_persisted")
        requireCore(used - file.baseFile.length() + data.size + 64 <= 32L * 1024 * 1024, "not_persisted")
        // Create installation identity BEFORE first ciphertext is committed.
        val associated = aad(scope, kind)
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.ENCRYPT_MODE, key())
        requireCore(cipher.iv.size == 12, "storage_locked")
        cipher.updateAAD(associated)
        writeAtomic(file, byteArrayOf(1) + cipher.iv + cipher.doFinal(data))
        val verified = load(scope, kind)
        try { requireCore(verified.contentEquals(data), "storage_corrupt") } finally { verified.fill(0) }
    }

    @Synchronized
    fun deleteSessions(scope: SessionKey) {
        if (listOf("auth", "resource").none { exists(record(scope, it)) }) return
        operation { for (kind in listOf("auth", "resource")) remove(record(scope, kind)) }
    }

    @Synchronized
    fun deleteScope(scope: SessionKey) {
        if (!policy.has(scopeID(scope)) && listOf("password", "totp", "auth", "resource").none { exists(record(scope, it)) }) return
        operation {
            for (kind in listOf("password", "totp", "auth", "resource")) remove(record(scope, kind))
            val next = JSONObject(policy.toString()).also { it.remove(scopeID(scope)) }
            writeAtomic(policies, next.toString().toByteArray(Charsets.UTF_8))
            policy = next
        }
    }

    @Synchronized
    fun reconcile(scopes: Set<SessionKey>) {
        val active = scopes.map { scopeID(it) }.toSet()
        if (policy.keys().asSequence().all { it in active }) return
        operation {
            val next = JSONObject(policy.toString())
            for (id in policy.keys().asSequence().toList()) {
                if (id in active) continue
                for (kind in listOf("password", "totp", "auth", "resource")) remove(AtomicFile(File(directory, "$id.$kind.bin")))
                next.remove(id)
            }
            if (next.toString() != policy.toString()) {
                writeAtomic(policies, next.toString().toByteArray(Charsets.UTF_8))
                policy = next
            }
        }
    }

    private fun exists(file: AtomicFile): Boolean = file.baseFile.exists() ||
        File(file.baseFile.path + ".bak").exists() || File(file.baseFile.path + ".new").exists()

    private fun remove(file: AtomicFile) {
        file.delete()
        requireCore(!file.baseFile.exists() && !File(file.baseFile.path + ".bak").exists() && !File(file.baseFile.path + ".new").exists(), "not_persisted")
    }

    private fun readBounded(file: AtomicFile, limit: Int): ByteArray = file.openRead().use { input ->
        val output = ByteArrayOutputStream()
        val chunk = ByteArray(4096)
        while (true) {
            val count = input.read(chunk)
            if (count < 0) break
            requireCore(output.size() + count <= limit, "storage_corrupt")
            output.write(chunk, 0, count)
        }
        output.toByteArray()
    }

    private fun writeAtomic(file: AtomicFile, data: ByteArray) {
        val output = file.startWrite()
        try {
            output.write(data)
            file.finishWrite(output)
            requireCore(readBounded(file, data.size).contentEquals(data), "not_persisted")
        } catch (failure: Throwable) {
            file.failWrite(output)
            throw failure
        }
    }
}
