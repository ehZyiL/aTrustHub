package io.github.ehzyil.connecthub.core

import android.content.Context
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.URI
import java.net.URLDecoder
import java.util.Locale

data class LibrarySite(val id: String, val name: String, val url: String, val pointID: String,
    val favorite: Boolean = true, val lastOpened: Long = 0, val pointRef: String = "", val siteID: String = id,
    val saved: Boolean = true, val hasRecent: Boolean = lastOpened > 0)
data class LibraryPin(val pointRef: String, val localPointID: String, val pinnedAt: Long)
data class LibrarySnapshot(val revision: Long = 0, val sites: List<LibrarySite> = emptyList(), val pins: List<LibraryPin> = emptyList(),
    val ready: Boolean = false, val code: String = "", val migrated: Boolean = false) {
    fun isPinned(pointID: String) = pins.any { it.localPointID == pointID }
    fun ordered(points: List<PointStatus>): List<PointStatus> {
        val rank = pins.mapIndexed { index, pin -> pin.localPointID to index }.toMap()
        return points.sortedBy { rank[it.id] ?: Int.MAX_VALUE }
    }
}

data class LibraryMutation(val operation: String, val site: LibrarySite? = null, val id: String = "",
    val localPointID: String = "", val pinned: Boolean = false, val actionID: String = "", val openedAt: Long = 0,
    val expectedRevision: Long = 0) {
    internal fun payload(): JSONObject {
        val out = JSONObject().put("operation", operation)
        if (id.isNotEmpty()) out.put("id", id)
        if (operation == "point.pin") out.put("localPointId", localPointID).put("pinned", pinned)
        site?.let {
            out.put("name", it.name).put("url", it.url).put("pointRef", it.pointRef)
            if (it.pointID.isNotEmpty()) out.put("localPointId", it.pointID)
            if (operation == "site.upsert") out.put("id", if (it.saved) it.siteID else "").put("favorite", it.favorite)
            if (operation == "recent.opened") out.put("siteId", it.siteID).put("actionId", actionID).put("openedAt", openedAt)
        }
        return out
    }
}

/** Same normalization fixtures as Go. The core is the final write validator. */
internal fun normalizeWebsiteURL(raw: String): String? = runCatching {
    val value = raw.trim()
    require(value.isNotEmpty() && value.toByteArray().size <= 4096)
    require(value.none { it.isWhitespace() || it.isISOControl() || it in "\\\"<>`^{}|" })
    val uri = URI(if ("://" in value) value else "https://$value")
    val scheme = uri.scheme.orEmpty().lowercase(Locale.ROOT)
    require(scheme in listOf("http", "https") && !uri.isOpaque)
    val authority = uri.rawAuthority ?: error("authority")
    require('@' !in authority && !authority.endsWith(':'))
    val host: String
    val rawPort: String
    if (authority.startsWith('[')) {
        val end = authority.indexOf(']')
        require(end > 0 && uri.host != null && '%' !in authority)
        host = authority.substring(0, end + 1).lowercase(Locale.ROOT)
        val tail = authority.substring(end + 1)
        require(tail.isEmpty() || tail.startsWith(':'))
        rawPort = tail.removePrefix(":")
    } else {
        val encodedHost = authority.substringBefore(':')
        Regex("%([0-9A-Fa-f]{2})").findAll(encodedHost).forEach { require(it.groupValues[1].toInt(16) >= 128) }
        host = URLDecoder.decode(encodedHost, Charsets.UTF_8.name()).lowercase(Locale.ROOT)
        require(host.isNotEmpty() && host.all { it.isLetterOrDigit() || it in ".-_" })
        rawPort = authority.substringAfter(':', "")
    }
    val port = if (rawPort.isEmpty()) "" else {
        require(rawPort.all { it in '0'..'9' })
        val number = rawPort.toInt()
        require(number in 1..65535)
        if ((scheme == "https" && number == 443) || (scheme == "http" && number == 80)) "" else ":$number"
    }
    val path = uri.rawPath.orEmpty().ifEmpty { "/" }
    val fragment = uri.rawFragment?.takeIf { it.isNotEmpty() }?.let {
        "#" + URI("https://fragment.test/#$it").toASCIIString().substringAfter('#')
    }.orEmpty()
    // Go preserves RawQuery verbatim, while encoding Unicode path/fragment.
    val normalized = URI("$scheme://$host$port$path").toASCIIString() + (uri.rawQuery?.let { "?$it" } ?: "") + fragment
    require(normalized.toByteArray().size <= 4096)
    normalized
}.getOrNull()

internal const val LIBRARY_BYTES = 4 * 1024 * 1024
private const val MAX_COUNTER = 9007199254740991L
private fun libraryID(value: String, optional: Boolean = false) = (optional && value.isEmpty()) || value.matches(Regex("[A-Za-z0-9_-]{1,128}"))
private fun JSONObject.libraryTime(key: String): Long = integer(key).also { requireCore(it in 0..MAX_COUNTER, "library_invalid") }
private fun JSONObject.libraryRef(key: String, optional: Boolean = false): String = text(key, if (optional) "" else null).also {
    requireCore(libraryID(it, optional), "library_invalid")
}
private fun JSONObject.libraryBoolean(key: String): Boolean {
    requireCore(opt(key) is Boolean, "library_invalid")
    return getBoolean(key)
}
private fun JSONObject.stamp(): Long {
    fields(setOf("counter", "actorId"))
    libraryRef("actorId")
    return integer("counter").also { requireCore(it in 1 until MAX_COUNTER, "library_invalid") }
}
private fun JSONObject.items(key: String): List<JSONObject> = if (isNull(key)) emptyList() else getJSONArray(key).let { array ->
    (0 until array.length()).map { array.getJSONObject(it) }
}

// Projection only: Android never writes the document or synthesizes counters.
internal fun libraryProjection(revision: Long, sites: List<JSONObject>, recents: List<JSONObject>, bindings: List<JSONObject>,
                               preferences: List<JSONObject>, migrated: Boolean): LibrarySnapshot {
    requireCore(revision in 1..MAX_COUNTER && sites.size <= 1000 && recents.size <= 100, "library_invalid")
    val local = linkedMapOf<String, String>()
    bindings.forEach { b ->
        b.fields(setOf("pointRef", "localPointId", "profileHash", "profileStamp"))
        val ref = b.libraryRef("pointRef")
        val id = b.libraryRef("localPointId", true)
        requireCore(!local.containsKey(ref) && (id.isEmpty() || id !in local.values), "library_invalid")
        local[ref] = id
        if (b.has("profileStamp")) {
            b.getJSONObject("profileStamp").stamp()
            requireCore(b.text("profileHash").matches(Regex("[a-fA-F0-9]{64}")), "library_invalid")
        } else requireCore(!b.has("profileHash"), "library_invalid")
    }
    fun site(o: JSONObject, recent: Boolean): LibrarySite {
        o.fields(if (recent) setOf("id", "siteId", "name", "url", "pointRef", "lastOpenedAt", "actionId")
            else setOf("id", "name", "url", "pointRef", "favorite", "createdAt", "updatedAt", "stamp"))
        val id = o.libraryRef("id")
        val ref = o.libraryRef("pointRef", true)
        val name = o.text("name")
        val url = o.text("url")
        requireCore(name.codePointCount(0, name.length) <= 256 && name.none { it.isISOControl() } && normalizeWebsiteURL(url) == url, "library_invalid")
        if (!recent) { o.getJSONObject("stamp").stamp(); o.libraryTime("createdAt"); o.libraryTime("updatedAt") }
        if (recent) o.libraryRef("actionId")
        return LibrarySite(id, name, url, local[ref].orEmpty(), if (recent) false else o.libraryBoolean("favorite"),
            if (recent) o.libraryTime("lastOpenedAt") else 0, ref, if (recent) o.libraryRef("siteId", true) else id, !recent, recent)
    }
    val saved = sites.map { site(it, false) }
    requireCore(saved.map { it.id }.distinct().size == saved.size, "library_invalid")
    val history = recents.map { site(it, true) }
    requireCore(history.map { it.id }.distinct().size == history.size && history.map { it.url to it.pointRef }.distinct().size == history.size, "library_invalid")
    history.forEach { r -> if (r.siteID.isNotEmpty()) requireCore(saved.any { it.id == r.siteID && it.url == r.url && it.pointRef == r.pointRef }, "library_invalid") }
    val pins = preferences.map { p ->
        p.fields(setOf("pointRef", "pinned", "pinnedAt", "stamp")); p.getJSONObject("stamp").stamp()
        Triple(p.libraryRef("pointRef"), p.libraryBoolean("pinned"), p.libraryTime("pinnedAt"))
    }
    requireCore(pins.map { it.first }.distinct().size == pins.size, "library_invalid")
    return LibrarySnapshot(revision, saved.map { s ->
        val recent = history.firstOrNull { it.siteID == s.id }
        s.copy(lastOpened = recent?.lastOpened ?: 0, hasRecent = recent != null)
    } + history.filter { it.siteID.isEmpty() },
        pins.filter { it.second && !local[it.first].isNullOrEmpty() }.map { LibraryPin(it.first, local.getValue(it.first), it.third) }
            .sortedWith(compareByDescending<LibraryPin> { it.pinnedAt }.thenBy { it.pointRef }), migrated = migrated)
}

internal fun readLibraryPreview(file: File): LibrarySnapshot? {
    if (!file.exists()) return null
    val root = file.inputStream().use { parseJSON(readBoundedBytes(it, LIBRARY_BYTES), LIBRARY_BYTES) as JSONObject }
    requireCore(root.integer("schemaVersion") == 1L, "library_version")
    root.fields(setOf("schemaVersion", "revision", "shared", "local"))
    val shared = root.getJSONObject("shared"); shared.fields(setOf("sites", "pointPreferences", "tombstones"))
    val local = root.getJSONObject("local"); local.fields(setOf("actorId", "nextCounter", "pointBindings", "launchBindings", "recents", "migrations"))
    local.libraryRef("actorId")
    requireCore(local.integer("nextCounter") in 1..MAX_COUNTER, "library_invalid")
    val migrations = local.optJSONObject("migrations") ?: JSONObject()
    migrations.keys().forEach { key ->
        requireCore(libraryID(key), "library_invalid")
        val m = migrations.getJSONObject(key); m.fields(setOf("sourceHash", "sourceIds", "issues"))
        requireCore(m.text("sourceHash").matches(Regex("[a-fA-F0-9]{64}")), "library_invalid")
        m.optJSONArray("sourceIds")?.let { ids -> (0 until ids.length()).forEach { requireCore(libraryID(ids.getString(it)), "library_invalid") } }
        m.items("issues").forEach { it.fields(setOf("sourceId", "code")); it.libraryRef("sourceId", true); it.libraryRef("code") }
    }
    val sites = shared.items("sites")
    val ids = sites.map { it.libraryRef("id") }.toSet()
    val tombstones = shared.items("tombstones")
    tombstones.forEach { it.fields(setOf("kind", "id", "deletedAt", "stamp")); requireCore(it.text("kind") == "site", "library_invalid"); it.libraryRef("id"); it.libraryTime("deletedAt"); it.getJSONObject("stamp").stamp() }
    val deleted = tombstones.map { it.text("id") }
    requireCore(deleted.distinct().size == deleted.size && deleted.none { it in ids }, "library_invalid")
    val launches = local.items("launchBindings")
    launches.forEach { it.fields(setOf("siteId", "localAppId")); requireCore(it.libraryRef("siteId") in ids, "library_invalid"); it.libraryRef("localAppId") }
    requireCore(launches.map { it.text("localAppId") }.distinct().size == launches.size, "library_invalid")
    val counters = (sites + shared.items("pointPreferences") + tombstones).map { it.getJSONObject("stamp").stamp() } +
        local.items("pointBindings").mapNotNull { it.optJSONObject("profileStamp")?.stamp() }
    requireCore(local.integer("nextCounter") > (counters.maxOrNull() ?: 0), "library_invalid")
    return libraryProjection(root.integer("revision"), shared.items("sites"), local.items("recents"), local.items("pointBindings"), shared.items("pointPreferences"), migrations.has("android-sites-v1"))
}

/** Preserve the legacy source byte for byte, including AtomicFile backups. */
internal fun legacyLibrary(context: Context): ByteArray {
    val base = File(context.noBackupFilesDir, "website-shortcuts.json")
    val backup = File(base.path + ".bak")
    val file = if (backup.exists()) backup else base
    val root = if (file.exists()) file.inputStream().use { parseJSON(readBoundedBytes(it, 1024 * 1024), 1024 * 1024) as JSONObject }
        else JSONObject().put("schema", 1).put("sites", JSONArray())
    root.fields(setOf("schema", "sites"))
    requireCore(root.integer("schema") == 1L && root.getJSONArray("sites").length() <= 100, "library_invalid")
    val pin = context.getSharedPreferences("hub-presentation", Context.MODE_PRIVATE).getString("pinned-point", "").orEmpty()
    root.put("pinnedPoint", pin)
    return root.toString().toByteArray()
}

internal fun readLibraryPages(request: (JSONObject) -> JSONObject, migrated: Boolean): LibrarySnapshot {
    var revision = 0L
    var retainedBytes = 0L
    val collections = linkedMapOf<String, List<JSONObject>>()
    for (name in listOf("pointBindings", "sites", "recents", "pointPreferences")) {
        var cursor = 0
        val entries = mutableListOf<JSONObject>()
        do {
            val page = request(JSONObject().put("collection", name).put("revision", revision).put("cursor", cursor).put("limit", 32))
            requireCore(page.integer("schemaVersion") == 1L && page.text("collection") == name, "library_invalid")
            if (revision == 0L) revision = page.integer("revision") else requireCore(revision == page.integer("revision"), "library_conflict")
            val chunk = page.items("entries")
            val total = page.integer("total")
            val next = page.integer("nextCursor")
            requireCore(chunk.size <= 32 && next == cursor.toLong() + chunk.size && total in 0..LIBRARY_BYTES.toLong() && next <= total, "library_invalid")
            // Historical point bindings have no separate row limit in the Go
            // document. Bound retained data by the shared file byte budget.
            retainedBytes += chunk.sumOf { it.toString().toByteArray(Charsets.UTF_8).size.toLong() + 1 }
            requireCore(retainedBytes <= LIBRARY_BYTES, "library_limit")
            entries += chunk
            cursor = next.toInt()
            val more = page.getBoolean("hasMore")
            requireCore(more == (next < total) && (!more || chunk.isNotEmpty()), "library_invalid")
        } while (more)
        collections[name] = entries
    }
    return libraryProjection(revision, collections.getValue("sites"), collections.getValue("recents"), collections.getValue("pointBindings"), collections.getValue("pointPreferences"), migrated)
}
