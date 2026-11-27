package io.github.ehzyil.connecthub.core

import android.content.Context
import android.util.AtomicFile
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

// Attribution only: this file never contains cookies, credentials or grants.
// Active pools have no expiry until a NEW host retires them. A hard process
// death cannot leave a long-lived mapping with an already-expired disk lease.
internal class GuardManifest(context: Context) {
    private val file = AtomicFile(File(context.noBackupFilesDir, "vpn-guards.json"))
    private var state: JSONObject

    init {
        state = if (file.baseFile.exists()) {
            val bytes = file.openRead().use { input ->
                val out = java.io.ByteArrayOutputStream()
                val buffer = ByteArray(4096)
                while (true) {
                    val count = input.read(buffer)
                    if (count < 0) break
                    requireCore(out.size() + count <= MAX_OBJECT, "guard_manifest_corrupt")
                    out.write(buffer, 0, count)
                }
                out.toByteArray()
            }
            parseJSON(bytes, MAX_OBJECT) as JSONObject
        } else JSONObject().put("schema", 1).put("ranges", JSONArray()).put("domains", JSONArray()).put("pools", JSONArray())
        state.fields(setOf("schema", "ranges", "domains", "pools"))
        requireCore(state.integer("schema") == 1L && state.getJSONArray("ranges").length() <= 512 &&
            state.getJSONArray("domains").length() <= 4096 && state.getJSONArray("pools").length() <= 256, "guard_manifest_corrupt")
        retire()
    }

    @Synchronized
    fun prepare(physicalPrefixes: List<String>, applications: ApplicationSelection): JSONObject {
        val now = System.currentTimeMillis()
        val pools = state.getJSONArray("pools")
        val retired = JSONArray()
        for (index in 0 until pools.length()) {
            val pool = pools.getJSONObject(index)
            val expiry = pool.integer("expiresAt")
            if (expiry == 0L || expiry > now) retired.put(pool.text("prefix"))
        }
        return JSONObject().put("physicalPrefixes", JSONArray(physicalPrefixes)).put("history", state.getJSONArray("ranges"))
            .put("guardDomains", state.getJSONArray("domains")).put("retiredPools", retired)
            .put("applicationMode", applications.mode).put("packages", JSONArray(applications.packages))
    }

    @Synchronized
    fun record(plan: JSONObject) {
        val previous = state
        val now = System.currentTimeMillis()
        val mappings = plan.getJSONArray("mappings")
        val active = (0 until mappings.length()).map { mappings.getJSONObject(it).text("prefix") }.toSet()
        val pools = linkedMapOf<String, Long>()
        val existing = state.getJSONArray("pools")
        for (index in 0 until existing.length()) {
            val pool = existing.getJSONObject(index)
            val expiry = pool.integer("expiresAt")
            if (expiry == 0L || expiry > now) pools[pool.text("prefix")] = if (expiry == 0L) now + 120000 else expiry
        }
        for (prefix in active) pools[prefix] = 0
        requireCore(pools.size <= 256, "guard_manifest_full")
        val entries = JSONArray()
        pools.forEach { (prefix, expires) -> entries.put(JSONObject().put("prefix", prefix).put("expiresAt", expires)) }
        state = JSONObject().put("schema", 1).put("ranges", plan.getJSONArray("guardRanges"))
            .put("domains", plan.getJSONArray("guardDomains")).put("pools", entries)
        try { persist() } catch (failure: Throwable) { state = previous; throw failure }
    }

    @Synchronized
    fun retire() {
        val now = System.currentTimeMillis()
        val pools = state.getJSONArray("pools")
        val entries = JSONArray()
        for (index in 0 until pools.length()) {
            val pool = pools.getJSONObject(index)
            pool.fields(setOf("prefix", "expiresAt"))
            val expires = pool.integer("expiresAt")
            if (expires == 0L || expires > now) entries.put(JSONObject().put("prefix", pool.text("prefix"))
                .put("expiresAt", if (expires == 0L) now + 120000 else expires))
        }
        state.put("pools", entries)
        persist()
    }

    private fun persist() {
        val data = state.toString().toByteArray(Charsets.UTF_8)
        requireCore(data.size <= MAX_OBJECT, "guard_manifest_full")
        val output = file.startWrite()
        try {
            output.write(data)
            file.finishWrite(output)
        } catch (failure: Throwable) {
            file.failWrite(output)
            throw failure
        }
    }
}

internal data class ApplicationSelection(val mode: String = "all", val packages: List<String> = emptyList()) {
    fun validate(self: String): ApplicationSelection {
        requireCore(mode in setOf("all", "include", "exclude") && packages.size <= 256, "invalid_applications")
        val values = packages.map { it.trim() }.filter { it.isNotEmpty() && it != self }.distinct().sorted()
        requireCore(values.all { it.length <= 255 && it.matches(Regex("[A-Za-z][A-Za-z0-9_]*(\\.[A-Za-z][A-Za-z0-9_]*)+")) }, "invalid_applications")
        requireCore(mode != "include" || values.isNotEmpty(), "empty_applications")
        requireCore(mode != "all" || values.isEmpty(), "invalid_applications")
        return ApplicationSelection(mode, values)
    }
}
