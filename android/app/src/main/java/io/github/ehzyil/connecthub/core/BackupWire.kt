package io.github.ehzyil.connecthub.core

import org.json.JSONObject

/**
 * 备份同步的界面状态，与 Go 侧 androidcore.BackupSnapshot 一一对应。
 *
 * 口令不进这里：手机上每次操作都由用户现输，状态里只带结果。
 */
data class BackupSnapshotFile(val name: String = "", val size: Long = 0, val modTime: String = "")

data class BackupPlan(
    val source: String = "",
    val deviceName: String = "",
    val added: List<String> = emptyList(),
    val removed: List<String> = emptyList(),
    val changed: List<String> = emptyList(),
    val settingsChanged: Boolean = false,
    val secretsChanged: Int = 0,
)

data class BackupSnapshot(
    val configured: Boolean = false,
    val endpoint: String = "",
    val user: String = "",
    val remoteDir: String = "",
    val busy: Boolean = false,
    val message: String = "",
    val failure: String = "",
    val rev: Long = 0,
    val lastSyncAt: Long = 0,
    val points: Int = 0,
    val conflicts: Int = 0,
    val snapshots: List<BackupSnapshotFile> = emptyList(),
    val plan: BackupPlan? = null,
)

internal fun parseBackupSnapshot(source: JSONObject?): BackupSnapshot? {
    if (source == null) return null
    val files = source.optJSONArray("snapshots")?.let { array ->
        (0 until array.length()).mapNotNull { index ->
            array.optJSONObject(index)?.let { item ->
                BackupSnapshotFile(item.optString("name", ""), item.optLong("size", 0),
                    item.optString("modTime", ""))
            }
        }
    } ?: emptyList()
    val plan = source.optJSONObject("plan")?.let { value ->
        BackupPlan(source = value.optString("source", ""), deviceName = value.optString("deviceName", ""),
            added = names(value, "added"), removed = names(value, "removed"), changed = names(value, "changed"),
            settingsChanged = value.optBoolean("settingsChanged", false),
            secretsChanged = value.optInt("secretsChanged", 0))
    }
    return BackupSnapshot(configured = source.optBoolean("configured", false),
        endpoint = source.optString("endpoint", ""), user = source.optString("user", ""),
        remoteDir = source.optString("remoteDir", ""), busy = source.optBoolean("busy", false),
        message = source.optString("message", ""), failure = source.optString("failure", ""),
        rev = source.optLong("rev", 0), lastSyncAt = source.optLong("lastSyncAt", 0),
        points = source.optInt("points", 0), conflicts = source.optInt("conflicts", 0),
        snapshots = files, plan = plan)
}

/** 预览里的接入点只显示名字；名字为空时退回 ID，别让用户看到空行。 */
private fun names(value: JSONObject, key: String): List<String> {
    val array = value.optJSONArray(key) ?: return emptyList()
    return (0 until array.length()).mapNotNull { index ->
        val item = array.optJSONObject(index) ?: return@mapNotNull null
        item.optString("name", "").ifEmpty { item.optString("id", "") }.ifEmpty { null }
    }
}
