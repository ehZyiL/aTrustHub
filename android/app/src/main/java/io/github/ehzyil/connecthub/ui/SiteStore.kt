package io.github.ehzyil.connecthub.ui

import android.content.Context
import android.util.AtomicFile
import androidx.core.net.toUri
import io.github.ehzyil.connecthub.core.parseJSON
import io.github.ehzyil.connecthub.core.readBoundedBytes
import org.json.JSONArray
import org.json.JSONObject
import java.io.File
import java.net.URI
import java.util.UUID

internal data class SavedSite(val id: String, val name: String, val url: String, val pointID: String,
                              val favorite: Boolean = true, val lastOpened: Long = 0)

internal fun websiteURL(raw: String): String? {
    val value = raw.trim()
    if (value.isEmpty() || value.length > 4096 || value.any { it.isWhitespace() || it.code < 32 || it == '\\' }) return null
    return runCatching {
        val uri = URI(if ("://" in value) value else "https://$value")
        if (uri.scheme !in listOf("http", "https") || uri.host.isNullOrBlank() || uri.rawUserInfo != null ||
            (uri.port != -1 && uri.port !in 1..65535) || uri.rawAuthority.orEmpty().endsWith(":")) null else uri.toString()
    }.getOrNull()
}

/** User-created local shortcuts. These never grant route authorization. */
internal class SiteStore(context: Context) {
    private val file = AtomicFile(File(context.noBackupFilesDir, "website-shortcuts.json"))
    private val preferences = context.getSharedPreferences("hub-presentation", Context.MODE_PRIVATE)
    private var readable = false

    fun pinnedPoint(): String = preferences.getString("pinned-point", "").orEmpty()
    @Suppress("UseKtx") // Keep the commit result so failed persistence is visible.
    fun pin(id: String) { check(preferences.edit().putString("pinned-point", id).commit()) { "无法保存常用接入点" } }

    fun read(): List<SavedSite> = synchronized(recordsLock) {
        readable = false
        if (!file.baseFile.exists() && !File(file.baseFile.path + ".bak").exists()) {
            readable = true
            return@synchronized emptyList()
        }
        val root = file.openRead().use { parseJSON(readBoundedBytes(it, 1024 * 1024), 1024 * 1024) as JSONObject }
        check(root.getInt("schema") == 1)
        val sites = root.getJSONArray("sites")
        check(sites.length() <= 100)
        val result = (0 until sites.length()).map { index -> sites.getJSONObject(index).let {
            val url = it.getString("url")
            check(websiteURL(url) == url)
            val id = it.getString("id")
            val name = it.getString("name")
            val pointID = it.optString("pointId")
            check(id.isNotBlank() && id.length <= 128 && name.length <= 256 && pointID.length <= 128 && it.optLong("lastOpened") >= 0)
            SavedSite(id, name, url, pointID, it.optBoolean("favorite", true), it.optLong("lastOpened"))
        } }
        check(result.map { it.id }.distinct().size == result.size)
        readable = true
        result
    }

    fun save(sites: List<SavedSite>) = synchronized(recordsLock) {
        check(readable) { "网站记录尚未成功读取，保留原文件" }
        check(sites.size <= 100 && sites.map { it.id }.distinct().size == sites.size)
        val array = JSONArray()
        sites.forEach { site ->
            check(site.id.isNotBlank() && site.id.length <= 128 && site.pointID.length <= 128 && site.lastOpened >= 0 &&
                site.name.length <= 256 && websiteURL(site.url) == site.url)
            array.put(JSONObject().put("id", site.id).put("name", site.name).put("url", site.url).put("pointId", site.pointID)
                .put("favorite", site.favorite).put("lastOpened", site.lastOpened))
        }
        val bytes = JSONObject().put("schema", 1).put("sites", array).toString().toByteArray()
        check(bytes.size <= 1024 * 1024)
        val stream = file.startWrite()
        try { stream.write(bytes); file.finishWrite(stream) } catch (failure: Throwable) { file.failWrite(stream); throw failure }
    }

    fun add(sites: List<SavedSite>, name: String, url: String, pointID: String): List<SavedSite> {
        val old = sites.firstOrNull { it.url == url && it.pointID == pointID }
        return (sites.filterNot { it.id == old?.id } + SavedSite(old?.id ?: UUID.randomUUID().toString(),
            name.trim().ifEmpty { url.toUri().host.orEmpty() }.take(256), url, pointID, true, old?.lastOpened ?: 0))
    }

    fun opened(sites: List<SavedSite>, url: String, id: String?): List<SavedSite> {
        check(websiteURL(url) == url)
        val old = sites.firstOrNull { it.id == id } ?: sites.firstOrNull { it.url == url }
        val recent = old?.copy(lastOpened = System.currentTimeMillis()) ?: SavedSite(UUID.randomUUID().toString(),
            url.toUri().host.orEmpty().take(256), url, "", false, System.currentTimeMillis())
        val next = sites.filterNot { it.id == recent.id }.toMutableList()
        if (next.size >= 100) {
            val expired = next.filterNot { it.favorite }.minByOrNull { it.lastOpened } ?: return sites
            next.remove(expired)
        }
        return next + recent
    }

    companion object {
        // Activity recreation may finish an earlier IO write while a new
        // presentation reads. AtomicFile instances must share this lock.
        private val recordsLock = Any()
    }
}
