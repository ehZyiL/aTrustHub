package io.github.ehzyil.connecthub.core

import android.os.SystemClock
import android.util.Base64
import org.json.JSONObject
import java.io.Closeable
import java.util.Locale
import io.github.ehzyil.connecthub.security.SecretVault

// A transient command argument, never part of a snapshot, config or Bundle.
internal class CredentialUpdate(val password: String, val totp: String, val saveCredentials: Boolean, val saveSessions: Boolean,
                                val resetRequest: String = "")

internal data class SessionKey(
    val pointID: String,
    val protocol: String,
    val server: String,
    val port: Int,
    val username: String,
    val loginDomain: String,
) {
    fun fingerprint(): String {
        val bytes = java.io.ByteArrayOutputStream()
        java.io.DataOutputStream(bytes).use { output ->
            for (part in listOf(pointID, protocol, server, port.toString(), username, loginDomain)) {
                val encoded = part.toByteArray(Charsets.UTF_8)
                output.writeInt(encoded.size)
                output.write(encoded)
            }
        }
        return sha256(bytes.toByteArray())
    }

    companion object {
        fun from(json: JSONObject): SessionKey {
            json.fields(setOf("pointId", "protocol", "server", "port", "username", "loginDomain"))
            val port = json.integer("port")
            val server = json.text("server")
            // lan_relay nodes keep their v1 token or pairing credential in the
            // same vault, scoped by the imported point identity.
            requireCore(validID(json.text("pointId")) && json.text("protocol") in setOf("atrust", "easyconnect", "lan_relay"), "scope_mismatch")
            requireCore(port in 1..65535 && server.isNotEmpty() && server.toByteArray().size <= 253 &&
                server.none { it in "/\\?#@\r\n\u0000 " }, "scope_mismatch")
            requireCore(json.text("username").toByteArray().size <= 1024 && json.text("loginDomain").toByteArray().size <= 1024, "scope_mismatch")
            return SessionKey(json.text("pointId"), json.text("protocol"), server, port.toInt(), json.text("username"), json.text("loginDomain"))
        }

        fun point(json: JSONObject): SessionKey {
            val protocol = json.optString("protocol", "atrust").ifEmpty { "atrust" }
            return from(JSONObject().put("pointId", json.text("id")).put("protocol", protocol)
                .put("server", json.text("server").trim().removeSuffix(".").lowercase(Locale.ROOT))
                .put("port", json.integer("port", 443).let { if (it == 0L) 443 else it })
                .put("username", json.text("username", "")).put("loginDomain", json.text("loginDomain", "")))
        }
    }
}

// Service-owned memory front with explicit per-scope encrypted persistence.
// Activity recreation never creates a second store or changes save intent.
internal class MemoryHost(private val vault: SecretVault? = null) : Closeable {
    private data class RecordKey(val scope: SessionKey, val kind: String)
    private data class Transfer(
        val descriptor: ObjectDescriptor,
        val scope: SessionKey,
        val kind: String,
        val epoch: Long,
        val data: ByteArray,
        val expires: Long = SystemClock.elapsedRealtime() + 30000,
        var next: Int = 0,
        var ready: Boolean = false,
    )
    private var closed = false
    private var runID = ""
    private var epoch = 0L
    private val scopes = mutableMapOf<String, SessionKey>()
    private val epochs = mutableMapOf<String, Long>()
    private val secrets = mutableMapOf<RecordKey, ByteArray>()
    private val records = mutableMapOf<RecordKey, ByteArray>()
    private val transfers = mutableMapOf<String, Transfer>()
    private val failures = mutableMapOf<RecordKey, String>()
    private var completedReset = ""

    @Synchronized
    fun bind(id: String) {
        requireCore(!closed && validID(id), "core_stopped")
        runID = id
        dropTransfers { true }
        for (pointID in epochs.keys.toList()) epochs[pointID] = ++epoch
    }

    @Synchronized
    fun invalidate(id: String) { if (runID == id) { runID = ""; dropTransfers { true } } }

    @Synchronized
    fun storageFailure(pointID: String): String = failures.entries.firstOrNull { it.key.scope.pointID == pointID }?.value ?: ""

    @Synchronized
    fun passwordAvailable(pointID: String): Boolean {
        val scope = scopes[pointID] ?: return false
        val key = RecordKey(scope, "password")
        if (secrets[key]?.isNotEmpty() == true) return true
        return try {
            val bytes = load(scope, "password", secrets)
            if (secrets.values.sumOf { it.size } + bytes.size > 1024 * 1024) { bytes.fill(0); false }
            else { secrets[key] = bytes; bytes.isNotEmpty() }
        } catch (_: CoreFailure) { false }
    }

    private fun persist(scope: SessionKey, kind: String, bytes: ByteArray): String? {
        if (vault?.allows(scope, kind) != true) return null
        return try {
            vault.save(scope, kind, bytes)
            failures.remove(RecordKey(scope, kind))
            null
        } catch (failure: CoreFailure) {
            failures[RecordKey(scope, kind)] = failure.code
            failure.code
        }
    }

    @Synchronized
    fun updateScopes(config: JSONObject) {
        requireCore(!closed, "storage_locked")
        val points = config.getJSONArray("points")
        requireCore(points.length() <= 64, "scope_mismatch")
        val next = (0 until points.length()).map { SessionKey.point(points.getJSONObject(it)) }.associateBy { it.pointID }
        requireCore(next.size == points.length(), "scope_mismatch")
        vault?.reconcile(next.values.toSet())
        for ((id, old) in scopes) {
            if (next[id] != old) {
                eraseWhere(secrets) { it.scope == old }
                eraseWhere(records) { it.scope == old }
                dropTransfers { it.scope == old }
            }
        }
        val oldScopes = scopes.toMap()
        scopes.clear()
        scopes.putAll(next)
        epochs.keys.retainAll(next.keys)
        failures.keys.removeAll { it.scope !in next.values }
        for ((id, scope) in next) if (oldScopes[id] != scope) epochs[id] = ++epoch
    }

    @Synchronized
    fun setSecret(pointID: String, kind: String, value: String) {
        requireCore(!closed, "storage_locked")
        requireCore(kind in setOf("password", "totp"), "invalid_request")
        val scope = scopes[pointID] ?: throw CoreFailure("scope_mismatch")
        val bytes = value.toByteArray(Charsets.UTF_8)
        requireCore(bytes.size <= 16384, "secret_too_large")
        val key = RecordKey(scope, kind)
        requireCore(secrets.values.sumOf { it.size } - (secrets[key]?.size ?: 0) + bytes.size <= 1024 * 1024, "busy")
        if (bytes.isNotEmpty()) persist(scope, kind, bytes)
        secrets.remove(key)?.fill(0)
        if (bytes.isNotEmpty()) secrets[key] = bytes
    }

    @Synchronized
    fun policy(pointID: String): Pair<Boolean, Boolean> {
        val scope = scopes[pointID] ?: return false to false
        return (vault?.allows(scope, "password") == true) to (vault?.allows(scope, "auth") == true)
    }

    @Synchronized
    fun policy(pointID: String, credentials: Boolean, sessions: Boolean) {
        val scope = scopes[pointID] ?: throw CoreFailure("scope_mismatch")
        if (vault == null) { requireCore(!credentials && !sessions, "not_persisted"); return }
        vault.policy(scope, credentials, sessions)
        failures.keys.removeAll { it.scope == scope && if (it.kind in setOf("password", "totp")) !credentials else !sessions }
        // Enabling persistence explicitly saves existing in-memory material.
        for ((key, value) in secrets) if (key.scope == scope && credentials) persist(scope, key.kind, value)
        for ((key, value) in records) if (key.scope == scope && sessions) persist(scope, key.kind, value)
    }

    @Synchronized
    fun updateCredentials(pointID: String, update: CredentialUpdate) {
        requireCore(update.password.toByteArray(Charsets.UTF_8).size <= 16384 && update.totp.toByteArray(Charsets.UTF_8).size <= 16384, "secret_too_large")
        if (update.resetRequest.isNotEmpty() && update.resetRequest != completedReset) {
            requireCore(validID(update.resetRequest), "invalid_request")
            requireCore(scopes.containsKey(pointID), "scope_mismatch")
            vault?.resetInvalidated() ?: throw CoreFailure("storage_unavailable")
            completedReset = update.resetRequest
            eraseWhere(secrets) { true }
            eraseWhere(records) { true }
            dropTransfers { true }
            for (id in epochs.keys.toList()) epochs[id] = ++epoch
            failures.clear()
        }
        policy(pointID, update.saveCredentials, update.saveSessions)
        // Blank editor inputs preserve material for the current scope.
        if (update.password.isNotEmpty()) setSecret(pointID, "password", update.password)
        if (update.totp.isNotEmpty()) setSecret(pointID, "totp", update.totp)
        val failure = storageFailure(pointID)
        requireCore(failure.isEmpty(), failure)
    }

    private fun load(scope: SessionKey, kind: String, memory: Map<RecordKey, ByteArray>): ByteArray {
        memory[RecordKey(scope, kind)]?.let { return it.copyOf() }
        if (vault?.allows(scope, kind) != true) throw CoreFailure("not_found")
        return try { vault.load(scope, kind) } catch (failure: CoreFailure) {
            if (failure.code != "not_found") failures[RecordKey(scope, kind)] = failure.code
            throw failure
        }
    }

    @Synchronized
    fun forget(pointID: String) {
        val scope = scopes[pointID] ?: throw CoreFailure("scope_mismatch")
        eraseWhere(secrets) { it.scope == scope }
        eraseWhere(records) { it.scope == scope }
        dropTransfers { it.scope == scope }
        epochs[pointID] = ++epoch
        vault?.deleteScope(scope)
        failures.keys.removeAll { it.scope == scope }
    }

    private fun checkScope(message: CoreMessage, json: JSONObject): SessionKey {
        val key = SessionKey.from(json)
        requireCore(key.pointID == message.scope.pointID, "scope_mismatch")
        return key
    }

    private fun active(key: SessionKey) {
        requireCore(scopes[key.pointID] == key, "scope_mismatch")
    }

    @Synchronized
    fun handle(message: CoreMessage, run: String): Any {
        requireCore(!closed, "storage_locked")
        requireCore(run.isNotEmpty() && runID == run, "stale")
        expire()
        val payload = message.json.getJSONObject("payload")
        return when (message.operation) {
            "secret.get" -> {
                payload.fields(setOf("key", "kind"))
                val key = checkScope(message, payload.getJSONObject("key"))
                active(key)
                val kind = payload.text("kind")
                requireCore(kind in setOf("password", "totp"), "invalid_request")
                val value = load(key, kind, secrets)
                JSONObject().put("value", value.toString(Charsets.UTF_8)).also { value.fill(0) }
            }
            "session.load" -> {
                payload.fields(setOf("key", "kind"))
                val key = checkScope(message, payload.getJSONObject("key"))
                active(key)
                val kind = sessionKind(payload)
                val data = load(key, kind, records)
                requireCore(transfers.size < 2, "busy")
                val descriptor = ObjectDescriptor.describe(data)
                transfers[descriptor.id] = Transfer(descriptor, key, kind, epochs.getValue(key.pointID), data, ready = true)
                JSONObject().put("object", descriptor.json())
            }
            "session.begin" -> {
                payload.fields(setOf("key", "kind", "object"))
                val key = checkScope(message, payload.getJSONObject("key"))
                active(key)
                val kind = sessionKind(payload)
                val descriptor = ObjectDescriptor.from(payload.getJSONObject("object"))
                requireCore(transfers.size < 2, "busy")
                requireCore(!transfers.containsKey(descriptor.id), "stale")
                transfers[descriptor.id] = Transfer(descriptor, key, kind, epochs.getValue(key.pointID), ByteArray(descriptor.bytes))
                JSONObject().put("id", descriptor.id)
            }
            "object.put" -> {
                payload.fields(setOf("id", "index", "data"))
                val transfer = transfer(message, payload)
                val index = payload.integer("index")
                val bytes = Base64.decode(payload.text("data"), Base64.NO_WRAP)
                requireCore(!transfer.ready && index == transfer.next.toLong() && transfer.next < transfer.descriptor.chunks, "invalid_request")
                val start = transfer.next * MAX_CHUNK
                requireCore(bytes.size == minOf(MAX_CHUNK, transfer.descriptor.bytes - start), "invalid_request")
                bytes.copyInto(transfer.data, start)
                bytes.fill(0)
                transfer.next++
                if (transfer.next == transfer.descriptor.chunks) {
                    if (sha256(transfer.data) != transfer.descriptor.digest) {
                        drop(transfer.descriptor.id)
                        throw CoreFailure("storage_corrupt")
                    }
                    transfer.ready = true
                }
                JSONObject().put("id", transfer.descriptor.id).put("index", index)
            }
            "object.read" -> {
                payload.fields(setOf("id", "index"))
                val transfer = transfer(message, payload)
                val index = payload.integer("index")
                requireCore(transfer.ready && index >= 0 && index < transfer.descriptor.chunks, "invalid_request")
                val start = index.toInt() * MAX_CHUNK
                val data = transfer.data.copyOfRange(start, minOf(start + MAX_CHUNK, transfer.data.size))
                JSONObject().put("id", transfer.descriptor.id).put("index", index)
                    .put("data", Base64.encodeToString(data, Base64.NO_WRAP)).also { data.fill(0) }
            }
            "session.commit" -> {
                payload.fields(setOf("id"))
                val transfer = transfer(message, payload)
                active(transfer.scope)
                requireCore(transfer.ready && epochs[transfer.scope.pointID] == transfer.epoch, "stale")
                try { parseJSON(transfer.data, MAX_OBJECT) } catch (_: Exception) {
                    drop(transfer.descriptor.id)
                    throw CoreFailure("storage_corrupt")
                }
                val key = RecordKey(transfer.scope, transfer.kind)
                requireCore(records.values.sumOf { it.size } - (records[key]?.size ?: 0) + transfer.data.size <= 16 * 1024 * 1024, "not_persisted")
                val persistenceFailure = persist(transfer.scope, transfer.kind, transfer.data)
                records.remove(key)?.fill(0)
                records[key] = transfer.data.copyOf()
                drop(transfer.descriptor.id)
                if (persistenceFailure != null) throw CoreFailure("not_persisted")
                JSONObject.NULL
            }
            "session.delete" -> {
                payload.fields(setOf("key"))
                val key = checkScope(message, payload.getJSONObject("key"))
                dropTransfers { it.scope == key }
                if (scopes[key.pointID] == key) epochs[key.pointID] = ++epoch
                eraseWhere(records) { it.scope == key }
                vault?.deleteSessions(key)
                JSONObject.NULL
            }
            "object.release" -> {
                payload.fields(setOf("id"))
                val id = payload.text("id")
                requireCore(validID(id), "invalid_request")
                val transfer = transfers[id]
                if (transfer != null) {
                    requireCore(transfer.scope.pointID == message.scope.pointID, "scope_mismatch")
                    drop(id)
                }
                JSONObject.NULL
            }
            else -> throw CoreFailure("unsupported")
        }
    }

    private fun sessionKind(payload: JSONObject): String = payload.text("kind").also {
        requireCore(it in setOf("auth", "resource"), "scope_mismatch")
    }

    private fun transfer(message: CoreMessage, payload: JSONObject): Transfer {
        val transfer = transfers[payload.text("id")] ?: throw CoreFailure("stale")
        requireCore(transfer.scope.pointID == message.scope.pointID, "scope_mismatch")
        active(transfer.scope)
        requireCore(epochs[transfer.scope.pointID] == transfer.epoch, "stale")
        return transfer
    }

    private fun drop(id: String) { transfers.remove(id)?.data?.fill(0) }
    private fun dropTransfers(predicate: (Transfer) -> Boolean) {
        transfers.filterValues(predicate).keys.toList().forEach { drop(it) }
    }
    private fun expire() { dropTransfers { SystemClock.elapsedRealtime() >= it.expires } }
    private fun eraseWhere(map: MutableMap<RecordKey, ByteArray>, predicate: (RecordKey) -> Boolean) {
        map.keys.filter(predicate).forEach { map.remove(it)?.fill(0) }
    }

    @Synchronized
    override fun close() {
        closed = true
        secrets.values.forEach { it.fill(0) }
        records.values.forEach { it.fill(0) }
        transfers.values.forEach { it.data.fill(0) }
        secrets.clear()
        records.clear()
        transfers.clear()
        scopes.clear()
        epochs.clear()
        failures.clear()
    }
}
