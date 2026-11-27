package io.github.ehzyil.connecthub.core

import android.content.Context
import android.os.SystemClock
import android.provider.Settings
import android.util.AtomicFile
import org.json.JSONArray
import org.json.JSONObject
import java.io.File

// Attribution and rejection only. Protection is restored before login, and
// pool retirement uses elapsed time; a reboot starts a fresh conservative TTL.
internal class GuardManifest(context: Context) {
    private val file = AtomicFile(File(context.noBackupFilesDir, "vpn-guards.json"))
    private val self = context.packageName
    private val boot = Settings.Global.getInt(context.contentResolver, Settings.Global.BOOT_COUNT, -1)
    private var state: JSONObject
    private var deadlines = linkedMapOf<String, Long>()

    init {
        state = if (file.baseFile.exists() || File(file.baseFile.path + ".bak").exists() || File(file.baseFile.path + ".new").exists()) {
            try { parseJSON(file.openRead().use { readBoundedBytes(it, MAX_OBJECT) }, MAX_OBJECT) as JSONObject }
            catch (_: Exception) { throw CoreFailure("guard_manifest_corrupt") }
        } else JSONObject().put("schema", 2).put("ranges", JSONArray()).put("domains", JSONArray()).put("pools", JSONArray())
        state.fields(setOf("schema", "ranges", "domains", "pools", "clock", "protection"))
        requireCore(state.integer("schema") in 1..2 && state.getJSONArray("ranges").length() <= 512 &&
            state.getJSONArray("domains").length() <= 4096 && state.getJSONArray("pools").length() <= 256, "guard_manifest_corrupt")
        val now = SystemClock.elapsedRealtime()
        val clock = state.optJSONObject("clock")
        val sameBoot = boot >= 0 && clock != null && clock.integer("boot") == boot.toLong() && now >= clock.integer("elapsed")
        val pools = state.getJSONArray("pools")
        for (index in 0 until pools.length()) {
            val pool = pools.getJSONObject(index)
            pool.fields(setOf("prefix", "expiresAt"))
            val expires = pool.integer("expiresAt")
            requireCore(expires >= 0, "guard_manifest_corrupt")
            val prefix = pool.text("prefix")
            requireCore(prefix.matches(Regex("198\\.19\\.[0-9]{1,3}\\.[0-9]{1,3}/(20|21|22|23|24)")), "guard_manifest_corrupt")
            val remaining = if (expires == 0L || !sameBoot) 120000L else {
                (expires - clock!!.integer("wall") - (now - clock.integer("elapsed"))).coerceIn(0, 120000)
            }
            if (remaining > 0) deadlines[prefix] = now + remaining
        }
        state.put("schema", 2)
        protection() // Validate saved builder parameters before any recovery.
        persist()
    }

    @Synchronized
    fun protection(): ProtectedInterface? {
        state.optJSONObject("protection")?.let { return ProtectedInterface.from(it, self) }
        requireCore(state.getJSONArray("ranges").length() == 0 && state.getJSONArray("domains").length() == 0 && deadlines.isEmpty(), "guard_migration_required")
        return null
    }

    @Synchronized
    fun prepare(physicalPrefixes: List<String>, applications: ApplicationSelection): JSONObject {
        val now = SystemClock.elapsedRealtime()
        val retired = deadlines.filterValues { it == 0L || it > now }.keys.toList()
        return JSONObject().put("physicalPrefixes", JSONArray(physicalPrefixes)).put("history", state.getJSONArray("ranges"))
            .put("guardDomains", state.getJSONArray("domains")).put("retiredPools", JSONArray(retired))
            .put("applicationMode", applications.mode).put("packages", JSONArray(applications.packages))
    }

    @Synchronized
    fun record(plan: TunPlan) {
        val previous = state
        val previousDeadlines = deadlines.toMap()
        val now = SystemClock.elapsedRealtime()
        val pools = linkedMapOf<String, Long>()
        for ((prefix, expires) in deadlines) if (expires == 0L || expires > now) pools[prefix] = if (expires == 0L) now + 120000 else expires
        val mappings = plan.raw.getJSONArray("mappings")
        for (index in 0 until mappings.length()) pools[mappings.getJSONObject(index).text("prefix")] = 0
        requireCore(pools.size <= 256, "guard_manifest_full")
        deadlines = pools
        state = JSONObject().put("schema", 2).put("ranges", plan.raw.getJSONArray("guardRanges"))
            .put("domains", plan.raw.getJSONArray("guardDomains")).put("protection", plan.protection().json())
        try { persist() } catch (failure: Throwable) {
            state = previous
            deadlines = LinkedHashMap(previousDeadlines)
            throw failure
        }
    }

    @Synchronized
    fun retire() {
        val now = SystemClock.elapsedRealtime()
        deadlines.replaceAll { _, expires -> if (expires == 0L) now + 120000 else expires }
        persist()
    }

    private fun persist() {
        val elapsed = SystemClock.elapsedRealtime()
        val wall = System.currentTimeMillis()
        val pools = JSONArray()
        for ((prefix, expires) in deadlines) if (expires == 0L || expires > elapsed) {
            pools.put(JSONObject().put("prefix", prefix).put("expiresAt", if (expires == 0L) 0 else wall + expires - elapsed))
        }
        state.put("pools", pools).put("clock", JSONObject().put("boot", boot).put("elapsed", elapsed).put("wall", wall))
        val data = state.toString().toByteArray(Charsets.UTF_8)
        requireCore(data.size <= MAX_OBJECT, "guard_manifest_full")
        val output = file.startWrite()
        try {
            output.write(data)
            file.finishWrite(output)
            requireCore(file.openRead().use { readBoundedBytes(it, data.size) }.contentEquals(data), "not_persisted")
        } catch (failure: Throwable) { file.failWrite(output); throw failure }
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
