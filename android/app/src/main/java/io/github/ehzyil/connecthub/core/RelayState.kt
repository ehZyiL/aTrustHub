package io.github.ehzyil.connecthub.core

import org.json.JSONObject

// Relay discovery and v2 pairing state of the receiver. Everything here is
// unverified: a candidate is an address and a name, never an authorization.
data class RelayCandidateRow(
    val name: String, val instance: String, val address: String, val port: Int,
    val interfaceName: String, val pairing: Boolean, val shareID: String, val protocolVersion: Int,
)

data class RelayDiscoveryState(
    val browsing: Boolean = false, val candidates: List<RelayCandidateRow> = emptyList(), val error: String = "",
)

data class RelayPairState(
    val state: String = "idle", val verification: String = "", val deviceID: String = "",
    val expiresAt: Long = 0, val target: String = "", val error: String = "",
) {
    val active: Boolean get() = state in setOf("pending", "approved")
}

data class RelayState(
    val supported: Boolean = false,
    val discovery: RelayDiscoveryState = RelayDiscoveryState(),
    val pair: RelayPairState = RelayPairState(),
)

private fun JSONObject.boundedText(key: String, maximum: Int, default: String = ""): String {
    val value = text(key, default)
    requireCore(value.length <= maximum, "invalid_message")
    return value
}

internal fun parseRelayState(json: JSONObject): RelayState {
    json.fields(setOf("supported", "discovery", "pair"))
    val discovery = json.getJSONObject("discovery")
    discovery.fields(setOf("browsing", "candidates", "error"))
    val list = discovery.getJSONArray("candidates")
    requireCore(list.length() <= 16, "invalid_message")
    val candidates = (0 until list.length()).map { index ->
        val value = list.getJSONObject(index)
        value.fields(setOf("name", "instance", "address", "port", "interface", "pairing", "shareId", "protocolVersion"))
        val port = value.integer("port")
        val address = value.boundedText("address", 45)
        requireCore(port in 1..65535 && privateIPv4Literal(address) && value.text("shareId").length == 22, "invalid_message")
        RelayCandidateRow(
            name = value.boundedText("name", 256), instance = value.boundedText("instance", 256),
            address = address, port = port.toInt(), interfaceName = value.boundedText("interface", 32),
            pairing = value.getBoolean("pairing"), shareID = value.text("shareId"),
            protocolVersion = value.integer("protocolVersion").toInt(),
        )
    }
    val pair = json.getJSONObject("pair")
    pair.fields(setOf("state", "verification", "deviceId", "expiresAtMs", "target", "error"))
    val state = pair.boundedText("state", 16)
    requireCore(state in setOf("idle", "pending", "approved", "failed", "canceled"), "invalid_message")
    return RelayState(
        supported = json.getBoolean("supported"),
        discovery = RelayDiscoveryState(
            browsing = discovery.getBoolean("browsing"), candidates = candidates,
            error = discovery.boundedText("error", 512),
        ),
        pair = RelayPairState(
            state = state, verification = pair.boundedText("verification", 64),
            deviceID = pair.boundedText("deviceId", 128), expiresAt = pair.boundedInt("expiresAtMs"),
            target = pair.boundedText("target", 45), error = pair.boundedText("error", 512),
        ),
    )
}

private fun JSONObject.boundedInt(key: String, default: Long = 0): Long {
    val value = integer(key, default)
    requireCore(value in 0..Long.MAX_VALUE, "invalid_message")
    return value
}

