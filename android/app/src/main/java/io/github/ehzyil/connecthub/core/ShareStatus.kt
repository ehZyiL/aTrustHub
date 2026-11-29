package io.github.ehzyil.connecthub.core

import org.json.JSONArray
import org.json.JSONObject

// The share snapshot mirrors the core's lowerCamel document. Every field is
// bounded before it reaches the UI: a share view never carries a token, a PIN or
// a certificate key.

data class ShareLANAddress(val interfaceName: String, val ipv4: String, val subnet: String = "")

data class ShareDiscoveryState(
    val state: String = "idle", val message: String = "", val failure: String = "", val reason: String = "",
    val suppressed: Boolean = false,
)

data class ShareView(
    val pairing: Boolean = false,
    val paused: Boolean = false,
    val enabled: Boolean = false,
    val state: String = "off",
    val operation: Long = 0,
    val pointID: String = "",
    val pointName: String = "",
    val interfaceName: String = "",
    val address: String = "",
    val port: Int = 0,
    val clients: Int = 0,
    val startedAt: Long = 0,
    val certExpiry: Long = 0,
    val failure: String = "",
    val failureCode: String = "",
    val cleanupPending: Boolean = false,
    val secretDeletionPending: Boolean = false,
    val discoveryEnabled: Boolean = false,
    val discoveryName: String = "",
) {
    val running: Boolean get() = state == "running"
    val busy: Boolean get() = state in setOf("starting", "stopping")
}

data class ShareSnapshot(
    val view: ShareView = ShareView(),
    val lanInvalidated: Boolean = false,
    val lanGeneration: Long = 0,
    val addresses: List<ShareLANAddress> = emptyList(),
    val discovery: ShareDiscoveryState = ShareDiscoveryState(),
    val startupPaused: Boolean = false,
    val multicastFailure: String = "",
)

data class ShareInvitation(
    val id: String, val expiresAt: Long, val capacity: Int, val approved: Int, val canceled: Boolean,
)

data class SharePairRequestStatus(
    val id: String, val deviceID: String, val name: String, val source: String, val verification: String,
    val state: String, val expiresAt: Long,
)

data class PairedDeviceStatus(val id: String, val name: String, val approvedAt: Long, val requestID: String)

data class SharePairSnapshot(
    val invitation: ShareInvitation? = null,
    val pin: String = "",
    val requests: List<SharePairRequestStatus> = emptyList(),
    val devices: List<PairedDeviceStatus> = emptyList(),
)

private fun JSONObject.boundedText(key: String, maximum: Int, default: String = ""): String {
    val value = text(key, default)
    requireCore(value.length <= maximum, "invalid_message")
    return value
}

private fun JSONObject.boundedInt(key: String, minimum: Long, maximum: Long, default: Long = 0): Long {
    val value = integer(key, default)
    requireCore(value in minimum..maximum, "invalid_message")
    return value
}

internal fun parseShare(json: JSONObject): ShareSnapshot {
    json.fields(setOf("view", "lanInvalidated", "lanGeneration", "lanAddresses", "discovery", "startupPaused"))
    val view = json.getJSONObject("view")
    view.fields(setOf("pairing", "paused", "enabled", "state", "operation", "pointId", "pointName", "interface", "address",
        "port", "clients", "startedAtMs", "certExpiryMs", "failure", "failureCode", "cleanupPending",
        "secretDeletionPending", "discoveryEnabled", "discoveryName"))
    val state = view.boundedText("state", 32)
    requireCore(state in setOf("off", "waiting", "starting", "running", "blocked", "stopping", "cleanup_pending"), "invalid_message")
    val addresses = json.getJSONArray("lanAddresses")
    requireCore(addresses.length() <= 8, "invalid_message")
    val parsedAddresses = (0 until addresses.length()).map { index ->
        val item = addresses.getJSONObject(index)
        item.fields(setOf("interface", "ipv4", "subnet"))
        ShareLANAddress(item.boundedText("interface", 32), item.boundedText("ipv4", 45), item.boundedText("subnet", 64))
    }
    val discovery = json.getJSONObject("discovery")
    discovery.fields(setOf("state", "message", "failure", "reason", "suppressed"))
    val status = discovery.boundedText("state", 32)
    requireCore(status in setOf("idle", "pending", "published", "failed"), "invalid_message")
    return ShareSnapshot(
        view = ShareView(
            pairing = view.getBoolean("pairing"), paused = view.getBoolean("paused"), enabled = view.getBoolean("enabled"),
            state = state, operation = view.boundedInt("operation", 0, Long.MAX_VALUE),
            pointID = view.boundedText("pointId", 128), pointName = view.boundedText("pointName", 256),
            interfaceName = view.boundedText("interface", 32), address = view.boundedText("address", 45),
            port = view.boundedInt("port", 0, 65535).toInt(), clients = view.boundedInt("clients", 0, 1 shl 20).toInt(),
            startedAt = view.boundedInt("startedAtMs", 0, Long.MAX_VALUE),
            certExpiry = view.boundedInt("certExpiryMs", 0, Long.MAX_VALUE),
            failure = view.boundedText("failure", 4096), failureCode = view.boundedText("failureCode", 128),
            cleanupPending = view.getBoolean("cleanupPending"), secretDeletionPending = view.getBoolean("secretDeletionPending"),
            discoveryEnabled = view.getBoolean("discoveryEnabled"), discoveryName = view.boundedText("discoveryName", 256),
        ),
        lanInvalidated = json.getBoolean("lanInvalidated"),
        lanGeneration = json.boundedInt("lanGeneration", 0, Long.MAX_VALUE),
        addresses = parsedAddresses,
        discovery = ShareDiscoveryState(
            state = status, message = discovery.boundedText("message", 4096),
            failure = discovery.boundedText("failure", 4096), reason = discovery.boundedText("reason", 512),
            suppressed = discovery.getBoolean("suppressed"),
        ),
        startupPaused = json.getBoolean("startupPaused"),
    )
}

internal fun parseSharePair(json: JSONObject): SharePairSnapshot {
    json.fields(setOf("invitation", "pin", "requests", "devices"))
    val pin = json.boundedText("pin", 64)
    requireCore(pin.isEmpty() || pin.all { it.isDigit() } && pin.length == 8, "invalid_message")
    val invitation = json.optJSONObject("invitation")?.let { value ->
        value.fields(setOf("id", "expiresMs", "capacity", "approved", "cancelled"))
        ShareInvitation(value.boundedText("id", 128), value.boundedInt("expiresMs", 0, Long.MAX_VALUE),
            value.boundedInt("capacity", 0, 32).toInt(), value.boundedInt("approved", 0, 32).toInt(),
            value.getBoolean("cancelled"))
    }
    val requests = json.getJSONArray("requests")
    requireCore(requests.length() <= 16, "invalid_message")
    val parsedRequests = (0 until requests.length()).map { index ->
        val value = requests.getJSONObject(index)
        value.fields(setOf("id", "deviceId", "name", "source", "verification", "state", "expiresMs"))
        SharePairRequestStatus(
            value.boundedText("id", 128), value.boundedText("deviceId", 128), value.boundedText("name", 256),
            value.boundedText("source", 128), value.boundedText("verification", 128),
            value.boundedText("state", 32), value.boundedInt("expiresMs", 0, Long.MAX_VALUE),
        )
    }
    val devices = json.getJSONArray("devices")
    requireCore(devices.length() <= 128, "invalid_message")
    val parsedDevices = (0 until devices.length()).map { index ->
        val value = devices.getJSONObject(index)
        value.fields(setOf("id", "name", "approvedMs", "requestId"))
        PairedDeviceStatus(value.boundedText("id", 128), value.boundedText("name", 256),
            value.boundedInt("approvedMs", 0, Long.MAX_VALUE), value.boundedText("requestId", 128))
    }
    return SharePairSnapshot(invitation, pin, parsedRequests, parsedDevices)
}

// newerShare keeps the newer core state. A snapshot requested before a share
// operation must not overwrite the operation's result with a stale view; equal
// operations keep the newest read.
internal fun newerShare(current: ShareSnapshot, incoming: ShareSnapshot): ShareSnapshot =
    if (incoming.view.operation >= current.view.operation) incoming else current

// mergePairPin keeps the 8-digit code of the invitation currently on screen.
// A background list refresh must not erase the code the user is typing into
// another device; a different or cancelled invitation drops it.
internal fun mergePairPin(previous: SharePairSnapshot?, incoming: SharePairSnapshot): SharePairSnapshot {
    val keep = previous?.pin.orEmpty().isNotEmpty() &&
        previous?.invitation != null && incoming.invitation != null &&
        previous.invitation.id == incoming.invitation.id && !incoming.invitation.canceled
    return if (keep) incoming.copy(pin = previous!!.pin) else incoming
}

// multicastWanted is the single rule for holding the Wi-Fi multicast lock: while
// this device announces a running share, or while it browses for a colleague's
// share. A stopped, paused or discovery-off share releases it.
internal fun multicastWanted(share: ShareSnapshot, browsing: Boolean): Boolean =
    browsing || (share.view.running && share.view.discoveryEnabled && !share.view.paused)

// shareStateLabel is what the panel shows instead of a raw state machine name.
internal fun shareStateLabel(share: ShareSnapshot): String = when {
    !share.view.enabled -> "未开启局域网分享"
    share.view.paused -> "分享已暂停"
    share.view.state == "running" -> "正在分享"
    share.view.state == "starting" -> "正在开启分享"
    share.view.state == "waiting" -> if (share.view.failure.isNotEmpty()) "等待恢复共享" else "等待接入点连接"
    share.view.state == "blocked" -> "分享需要处理"
    share.view.state == "stopping" -> "正在停止分享"
    share.view.state == "cleanup_pending" -> "分享已停止，清理未完成"
    else -> "分享未运行"
}

internal fun shareDiscoveryLabel(discovery: ShareDiscoveryState): String = when (discovery.state) {
    "published" -> "正在广播，同网段设备可以发现"
    "pending" -> "正在发布发现信息"
    "failed" -> "发现发布失败；分享本身不受影响"
    else -> "未广播"
}

internal fun formatShareTime(millis: Long): String {
    if (millis <= 0) return ""
    val formatter = java.time.format.DateTimeFormatter.ofPattern("yyyy-MM-dd HH:mm")
        .withZone(java.time.ZoneId.systemDefault())
    return formatter.format(java.time.Instant.ofEpochMilli(millis))
}
