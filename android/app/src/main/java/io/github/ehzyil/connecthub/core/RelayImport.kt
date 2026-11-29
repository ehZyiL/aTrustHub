package io.github.ehzyil.connecthub.core

import org.json.JSONArray
import org.json.JSONObject

// RelayImported is one parsed v1 share code, as the core returned it. The token
// is handed to the host once so it can be stored in the device vault; it is
// never logged, never put in a snapshot and never kept in the editor state.
// RelayImportPreview is what the import page shows before saving. It never
// carries the token: that stays in the transient parse result inside the core
// controller until the credential is written to the vault.
data class RelayImportPreview(
    val server: String, val port: Int, val shareID: String, val fingerprint: String,
    val name: String, val version: Int, val existing: Boolean, val existingVersion: Int,
)

internal data class RelayImported(
    val server: String, val port: Int, val shareID: String, val fingerprint: String,
    val name: String, val version: Int, val token: String,
    // Filled in by the controller after parsing: whether this share is already a
    // node and which credential version that node uses.
    val existing: Boolean = false, val existingVersion: Int = 0,
)

internal fun parseRelayImport(json: JSONObject): RelayImported {
    json.fields(setOf("server", "port", "shareId", "fingerprint", "name", "version", "token"))
    val server = json.text("server")
    val port = json.integer("port")
    val shareID = json.text("shareId")
    val fingerprint = json.text("fingerprint")
    val name = json.text("name", "")
    val version = json.integer("version")
    val token = json.text("token")
    // v1 codes come from the paste flow; v2 credentials come from an approved
    // pairing and carry the device key. Both are accepted here; the paste path
    // enforces v1 on its own.
    requireCore(privateIPv4Literal(server) && port in 1..65535 && version in 1L..2L, "invalid_message")
    // A share ID is 16 random bytes in base64url: always 22 characters.
    requireCore(shareID.matches(Regex("[A-Za-z0-9_-]{22}")) && fingerprint.matches(Regex("[a-f0-9]{64}")), "invalid_message")
    requireCore(name.toByteArray(Charsets.UTF_8).size <= 256, "invalid_message")
    requireCore(token.isNotEmpty() && token.length <= 128, "invalid_message")
    return RelayImported(server, port.toInt(), shareID, fingerprint, name, version.toInt(), token)
}

// privateIPv4Literal is the receiving boundary: a share host is always on the
// same LAN, and importing a public relay would turn the phone into an open proxy
// client.
internal fun privateIPv4Literal(value: String): Boolean {
    val parts = value.split('.')
    if (parts.size != 4 || parts.any { it.isEmpty() || it.length > 3 || !it.all(Char::isDigit) }) return false
    val octets = parts.map { it.toIntOrNull() ?: return false }
    if (octets.any { it !in 0..255 }) return false
    val (a, b) = octets
    return a == 10 || (a == 172 && b in 16..31) || (a == 192 && b == 168)
}

// relayPointID returns the id of an already imported node with the same share
// identity. Re-importing must update that node instead of adding a duplicate.
internal fun relayPointID(points: JSONArray, shareID: String): String? {
    for (index in 0 until points.length()) {
        val point = points.optJSONObject(index) ?: continue
        if (point.optString("protocol") != "lan_relay") continue
        val relay = point.optJSONObject("relay") ?: continue
        if (relay.optString("shareId") == shareID) return point.optString("id").ifEmpty { null }
    }
    return null
}

// relayImportDowngrades reports whether a v1 paste would replace a paired device
// credential. A device key can be revoked per device; a share token cannot, so a
// downgrade is refused instead of silently weakening the node.
internal fun relayImportDowngrades(importedVersion: Int, existing: JSONObject?): Boolean {
    if (importedVersion != 1 || existing == null) return false
    val version = existing.optJSONObject("relay")?.optInt("version", 1) ?: 1
    return version == 2
}

// relayPoint builds the configuration of one imported node. The name is bounded
// and never derived from a credential.
internal fun relayPoint(imported: RelayImported, id: String, existing: JSONObject?): JSONObject {
    val point = existing?.let { JSONObject(it.toString()) } ?: JSONObject()
    val fallback = "分享 ${imported.server}"
    point.put("id", id)
    point.put("name", (imported.name.ifEmpty { fallback }).take(256))
    point.put("protocol", "lan_relay")
    point.put("server", imported.server)
    point.put("port", imported.port)
    if (!point.has("username")) point.put("username", "")
    point.put("inPool", point.optBoolean("inPool", true))
    point.put("socksPort", 0)
    // Keep the flags of an existing node: historyInitialized and a cleared
    // pairingUnconfirmed must survive a re-import. Only a brand-new v2 node
    // starts unconfirmed, exactly like the desktop import.
    val relay = existing?.optJSONObject("relay")?.let { JSONObject(it.toString()) } ?: JSONObject()
    relay.put("version", imported.version).put("shareId", imported.shareID).put("certificateSHA256", imported.fingerprint)
    if (imported.version == 2 && existing == null) relay.put("pairingUnconfirmed", true)
    point.put("relay", relay)
    return point
}
