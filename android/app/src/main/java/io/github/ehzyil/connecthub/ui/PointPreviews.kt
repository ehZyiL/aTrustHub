package io.github.ehzyil.connecthub.ui

import io.github.ehzyil.connecthub.core.MAX_OBJECT
import io.github.ehzyil.connecthub.core.PointStatus
import io.github.ehzyil.connecthub.core.parseJSON
import io.github.ehzyil.connecthub.core.readBoundedBytes
import org.json.JSONObject
import java.io.File

/** Display-only names before core is ready. This never loads credentials or writes configuration. */
internal fun readPointPreviews(file: File): List<PointStatus> {
    if (!file.exists()) return emptyList()
    val root = file.inputStream().use { parseJSON(readBoundedBytes(it, MAX_OBJECT), MAX_OBJECT) as JSONObject }
    val points = root.optJSONArray("points") ?: return emptyList()
    check(points.length() <= 64)
    val previews = (0 until points.length()).map { index ->
        val point = points.getJSONObject(index)
        val id = point.getString("id")
        val name = point.optString("name")
        val protocol = point.getString("protocol")
        check(id.isNotEmpty() && id.length <= 128 && name.length <= 256 && protocol in listOf("easyconnect", "atrust"))
        PointStatus(id, name, protocol, "offline", 0, "", false)
    }
    check(previews.map { it.id }.distinct().size == previews.size)
    return previews
}
