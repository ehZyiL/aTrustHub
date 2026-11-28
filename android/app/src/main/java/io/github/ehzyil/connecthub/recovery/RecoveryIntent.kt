package io.github.ehzyil.connecthub.recovery

import android.content.Context
import android.util.AtomicFile
import io.github.ehzyil.connecthub.core.ApplicationSelection
import io.github.ehzyil.connecthub.core.CoreFailure
import io.github.ehzyil.connecthub.core.SessionKey
import io.github.ehzyil.connecthub.core.fields
import io.github.ehzyil.connecthub.core.integer
import io.github.ehzyil.connecthub.core.parseJSON
import io.github.ehzyil.connecthub.core.requireCore
import io.github.ehzyil.connecthub.core.readBoundedBytes
import io.github.ehzyil.connecthub.core.text
import io.github.ehzyil.connecthub.core.validID
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

// User intent only. These scope hashes and package names never grant access.
internal class RecoveryIntent(context: Context) {
    private val file = AtomicFile(File(context.noBackupFilesDir, "recovery-intent.json"))
    private val self = context.packageName
    var enabled = false
        private set
    private var points = emptyMap<String, String>()
    var applications: ApplicationSelection? = null
        private set
    private var frozen = false

    init {
        if (file.baseFile.exists() || File(file.baseFile.path + ".bak").exists() || File(file.baseFile.path + ".new").exists()) {
            try {
                val data = file.openRead().use { readBoundedBytes(it, 65536) }
                val json = parseJSON(data, 65536) as JSONObject
                json.fields(setOf("schema", "enabled", "points", "applications"))
                requireCore(json.integer("schema") == 1L && json.opt("enabled") is Boolean)
                enabled = json.getBoolean("enabled")
                val saved = json.getJSONObject("points")
                requireCore(saved.length() <= 64)
                points = saved.keys().asSequence().associateWith { id ->
                    requireCore(validID(id))
                    saved.text(id).also { requireCore(it.matches(Regex("[a-f0-9]{64}"))) }
                }
                applications = json.optJSONObject("applications")?.let { selection ->
                    selection.fields(setOf("mode", "packages"))
                    val packages = selection.getJSONArray("packages")
                    requireCore(packages.length() <= 256)
                    ApplicationSelection(selection.text("mode"), (0 until packages.length()).map { packages.getString(it) }).validate(self)
                }
            } catch (_: Exception) { throw CoreFailure("recovery_intent_corrupt") }
        }
    }

    @Synchronized
    fun desired(scopes: Collection<SessionKey>): List<String> = scopes.filter { points[it.pointID] == it.fingerprint() }.map { it.pointID }

    @Synchronized
    fun point(scope: SessionKey, connect: Boolean) = edit {
        points = points.toMutableMap().apply { if (connect) put(scope.pointID, scope.fingerprint()) else remove(scope.pointID) }
    }

    @Synchronized
    fun reconcile(scopes: Collection<SessionKey>) {
        val allowed = scopes.associate { it.pointID to it.fingerprint() }
        val next = points.filter { (id, scope) -> allowed[id] == scope }
        if (next != points) edit { points = next }
    }

    @Synchronized
    fun capture(selection: ApplicationSelection) = edit { applications = selection.validate(self) }

    @Synchronized
    fun enable(value: Boolean) = edit { enabled = value }

    // Manual stop and revoked permission revoke future system restoration too.
    @Synchronized
    fun freeze() { frozen = true; enabled = false; points = emptyMap() }

    @Synchronized
    fun stop() { freeze(); persist() }

    private fun edit(change: () -> Unit) {
        requireCore(!frozen, "core_stopped")
        val previous = Triple(enabled, points, applications)
        try { change(); persist() } catch (failure: Throwable) {
            enabled = previous.first
            points = previous.second
            applications = previous.third
            throw failure
        }
    }

    private fun persist() {
        val saved = JSONObject()
        if (enabled) points.forEach { (id, hash) -> saved.put(id, hash) }
        // App scope is a saved user preference independent of permission to
        // restore connections. System entry still requires enabled=true.
        val selection = applications?.let { JSONObject().put("mode", it.mode).put("packages", JSONArray(it.packages)) }
        val data = JSONObject().put("schema", 1).put("enabled", enabled).put("points", saved)
            .put("applications", selection ?: JSONObject.NULL).toString().toByteArray(Charsets.UTF_8)
        requireCore(data.size <= 65536, "recovery_intent_full")
        val output = file.startWrite()
        try {
            output.write(data)
            file.finishWrite(output)
            val actual = file.openRead().use { readBoundedBytes(it, data.size) }
            requireCore(actual.contentEquals(data), "not_persisted")
        } catch (failure: Throwable) { file.failWrite(output); throw failure }
    }
}
