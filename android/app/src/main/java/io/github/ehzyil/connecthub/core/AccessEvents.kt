package io.github.ehzyil.connecthub.core

import org.json.JSONArray
import org.json.JSONObject

data class AccessTarget(val host: String = "", val port: Int = 0, val protocol: String = "")
data class AccessAttempt(val pointID: String, val generation: Long, val version: String,
    val outcome: String, val errorCode: String, val elapsedMS: Long)
data class AccessEvent(val runID: String, val sequence: Long, val eventID: String,
    val startedAt: Long, val finishedAt: Long, val elapsedMS: Long,
    val kind: String, val entry: String, val outcome: String, val stage: String, val errorCode: String,
    val target: AccessTarget, val managed: Boolean, val ruleID: String,
    val plannedPointIDs: List<String>, val actualPointID: String, val attempts: List<AccessAttempt>,
    val attemptCount: Int, val omitted: Boolean, val networkEpoch: Long, val tunEpoch: Long)
data class AccessSnapshot(val supported: Boolean = false, val ready: Boolean = false,
    val runID: String = "", val clearEpoch: Long = 0, val cursor: Long = 0,
    val events: List<AccessEvent> = emptyList(), val gap: Boolean = false, val code: String = "") {
    fun recentFailures() = events.asReversed().filter {
        ready &&
        it.runID == runID && it.managed && it.outcome == "failure" && it.entry != "service_probe"
    }.take(3)
}
internal data class AccessPage(val runID: String, val clearEpoch: Long, val nextCursor: Long,
    val lastSequence: Long, val evictedThrough: Long, val hasMore: Boolean, val gap: Boolean,
    val reset: Boolean, val events: List<AccessEvent>)

internal val accessCodes = setOf("", "canceled", "timeout", "refused", "unreachable", "connect_failed", "dns_failed",
    "dns_nxdomain", "dns_refused", "dns_query_unsupported", "dns_invalid_reply", "mapping_expired", "policy_blocked",
    "gateway_offline", "resource_changed", "flow_limit", "ownership_conflict", "unsupported", "invalid_target", "history_unverified")
private val accessStages = setOf("dns", "mapping", "policy", "session", "capacity", "connect", "tcp_established", "udp_ready", "dns_complete")
private fun JSONObject.number(key: String, maximum: Long = 9007199254740991L): Long = integer(key).also {
    requireCore(it in 0..maximum, "access_invalid")
}
private fun JSONObject.flag(key: String): Boolean { requireCore(opt(key) is Boolean, "access_invalid"); return getBoolean(key) }
private fun JSONObject.token(key: String, optional: Boolean = false, maximum: Int = 64): String = text(key, if (optional) "" else null).also {
    requireCore((optional && it.isEmpty()) || it.length in 1..maximum && it.all { c -> c.isLetterOrDigit() && c.code < 128 || c in "-_." }, "access_invalid")
}
private fun JSONObject.code(): String = text("errorCode", "").also { requireCore(it in accessCodes, "access_invalid") }

internal fun parseAccessPage(root: JSONObject): AccessPage {
    requireCore(root.toString().toByteArray().size <= 48 * 1024, "access_invalid")
    root.fields(setOf("schemaVersion", "runId", "clearEpoch", "nextCursor", "lastSequence", "evictedThrough", "hasMore", "gap", "reset", "events"))
    requireCore(root.integer("schemaVersion") == 1L, "access_version")
    val run = root.token("runId", maximum = 96)
    val epoch = root.number("clearEpoch"); requireCore(epoch > 0, "access_invalid")
    val cursor = root.number("nextCursor")
    val last = root.number("lastSequence")
    val evicted = root.number("evictedThrough")
    requireCore(cursor <= last && evicted <= last, "access_invalid")
    val array = root.getJSONArray("events")
    requireCore(array.length() <= 64, "access_invalid")
    var previous = 0L
    val events = (0 until array.length()).map { index ->
        val e = array.getJSONObject(index)
        requireCore(e.toString().toByteArray().size <= 4096, "access_invalid")
        e.fields(setOf("schemaVersion", "runId", "sequence", "eventId", "startedAt", "finishedAt", "elapsedMs", "kind", "entry", "outcome",
            "stage", "errorCode", "target", "managed", "ruleId", "plannedPointIds", "actualPointId", "attempts", "attemptCount", "omitted", "networkEpoch", "tunEpoch"))
        val sequence = e.number("sequence")
        requireCore(e.integer("schemaVersion") == 1L && e.text("runId") == run && sequence > previous && sequence <= cursor && e.text("eventId") == "$run:$sequence", "access_invalid")
        previous = sequence
        val kind = e.text("kind"); val entry = e.text("entry"); val outcome = e.text("outcome"); val stage = e.text("stage"); val code = e.code()
        requireCore(kind in setOf("connect", "dns", "udp_ready") && entry in setOf("tun", "proxy", "browser", "service_probe", "unknown") &&
            outcome in setOf("failure", "recovered") && stage in accessStages &&
            (outcome == "failure" && code.isNotEmpty() && code != "canceled" || outcome == "recovered" && code.isEmpty()), "access_invalid")
        val t = e.getJSONObject("target"); t.fields(setOf("host", "port", "protocol"))
        val host = t.text("host"); val port = t.number("port", 65535).toInt(); val protocol = t.text("protocol")
        requireCore(host.isEmpty() && port == 0 && protocol.isEmpty() ||
            host.length in 1..253 && host.all { it.code < 128 && (it.isLetterOrDigit() || it in ".-_") } && port > 0 && protocol in setOf("tcp", "udp", "dns"), "access_invalid")
        val planned = e.getJSONArray("plannedPointIds")
        requireCore(planned.length() <= 16, "access_invalid")
        val points = (0 until planned.length()).map { JSONObject().put("id", planned.get(it)).token("id") }
        val attempts = e.getJSONArray("attempts")
        requireCore(attempts.length() <= 8, "access_invalid")
        val rows = (0 until attempts.length()).map { i ->
            val a = attempts.getJSONObject(i)
            a.fields(setOf("pointId", "generation", "resourceVersion", "outcome", "errorCode", "elapsedMs"))
            val result = a.text("outcome"); requireCore(result in setOf("success", "failure"), "access_invalid")
            AccessAttempt(a.token("pointId", true), a.number("generation"), a.token("resourceVersion", true), result, a.code(), a.number("elapsedMs"))
        }
        val count = e.number("attemptCount", Int.MAX_VALUE.toLong()).toInt()
        requireCore(count >= rows.size && (count == rows.size || e.flag("omitted")), "access_invalid")
        AccessEvent(run, sequence, "$run:$sequence", e.number("startedAt"), e.number("finishedAt"), e.number("elapsedMs"),
            kind, entry, outcome, stage, code, AccessTarget(host, port, protocol), e.flag("managed"), e.token("ruleId", true),
            points, e.token("actualPointId", true), rows, count, e.flag("omitted"), e.number("networkEpoch"), e.number("tunEpoch"))
    }
    val more = root.flag("hasMore")
    requireCore(!more || cursor < last, "access_invalid")
    return AccessPage(run, epoch, cursor, last, evicted, more, root.flag("gap"), root.flag("reset"), events)
}

internal fun mergeAccessPage(old: AccessSnapshot, page: AccessPage): AccessSnapshot {
    val sameRun = old.runID == page.runID
    val cleared = sameRun && old.clearEpoch != page.clearEpoch
    requireCore(!sameRun || cleared || page.nextCursor >= old.cursor, "access_invalid")
    val retained = if (cleared || page.reset && sameRun) old.events.filter { it.runID != page.runID } else old.events
    val merged = (retained + page.events).distinctBy { it.eventID }
    // Both current and previous runs share one memory cap. Success/cancel never enter it.
    // Match the core's retention priority, including already-read previous runs.
    fun retain(outcome: String, limit: Int): List<AccessEvent> {
        val bucket = merged.filter { it.outcome == outcome }
        val managed = bucket.filter { it.managed }.takeLast(limit)
        return managed + bucket.filter { !it.managed }.takeLast(limit - managed.size)
    }
    val bounded = (retain("failure", 200) + retain("recovered", 50))
        .toSet().let { allowed -> merged.filter { it in allowed } }
    return AccessSnapshot(true, true, page.runID, page.clearEpoch, page.nextCursor, bounded,
        page.gap || old.gap && sameRun && !cleared, "")
}

/** Explicit projection, separate from operation diagnostics. Never serialize a raw payload. */
internal fun accessExport(events: List<AccessEvent>, includeTargets: Boolean): String {
    val aliases = linkedMapOf<String, String>()
    fun point(id: String) = if (id.isEmpty()) "" else aliases.getOrPut(id) { "point-${aliases.size + 1}" }
    val records = JSONArray()
    for (e in events) {
        val record = JSONObject().put("eventId", e.eventID).put("startedAt", e.startedAt).put("finishedAt", e.finishedAt)
            .put("elapsedMs", e.elapsedMS).put("kind", e.kind).put("entry", e.entry).put("outcome", e.outcome)
            .put("stage", e.stage).put("errorCode", e.errorCode).put("managed", e.managed)
            .put("plannedPointIds", JSONArray(e.plannedPointIDs.map(::point))).put("actualPointId", point(e.actualPointID))
            .put("attemptCount", e.attemptCount).put("omitted", e.omitted).put("networkEpoch", e.networkEpoch).put("tunEpoch", e.tunEpoch)
        if (includeTargets) record.put("target", JSONObject().put("host", e.target.host).put("port", e.target.port).put("protocol", e.target.protocol))
        record.put("attempts", JSONArray(e.attempts.map { a -> JSONObject().put("pointId", point(a.pointID)).put("generation", a.generation)
            .put("outcome", a.outcome).put("errorCode", a.errorCode).put("elapsedMs", a.elapsedMS) }))
        records.put(record)
    }
    return JSONObject().put("schemaVersion", 1).put("targetsIncluded", includeTargets).put("records", records).toString(2)
}
