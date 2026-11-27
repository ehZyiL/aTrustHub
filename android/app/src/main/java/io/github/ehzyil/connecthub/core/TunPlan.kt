package io.github.ehzyil.connecthub.core

import android.net.InetAddresses
import org.json.JSONObject
import java.net.Inet4Address

// Only interface protection parameters, without any authorization or epochs.
internal data class ProtectedInterface(
    val address: String, val dnsServer: String, val routes: List<Pair<String, Int>>, val applications: ApplicationSelection,
) {
    fun json(): JSONObject = JSONObject().put("address", address).put("dnsServer", dnsServer)
        .put("routes", org.json.JSONArray(routes.map { "${it.first}/${it.second}" }))
        .put("mode", applications.mode).put("packages", org.json.JSONArray(applications.packages))

    companion object {
        fun from(json: JSONObject, self: String): ProtectedInterface {
            json.fields(setOf("address", "dnsServer", "routes", "mode", "packages"))
            fun ip(value: String): Boolean {
                val parsed = InetAddresses.parseNumericAddress(value)
                return parsed is Inet4Address && !parsed.isAnyLocalAddress && !parsed.isLoopbackAddress && !parsed.isMulticastAddress && !parsed.isLinkLocalAddress
            }
            val address = json.text("address")
            val dns = json.text("dnsServer")
            requireCore(ip(address) && ip(dns) && address != dns, "guard_manifest_corrupt")
            val raw = json.getJSONArray("routes")
            requireCore(raw.length() in 1..2048, "guard_manifest_corrupt")
            val routes = (0 until raw.length()).map { index ->
                val parts = raw.getString(index).split('/')
                val bits = parts.getOrNull(1)?.toIntOrNull()
                requireCore(parts.size == 2 && bits != null && bits in 1..32 && ip(parts[0]), "guard_manifest_corrupt")
                val value = InetAddresses.parseNumericAddress(parts[0]).address.fold(0L) { acc, byte -> (acc shl 8) or (byte.toLong() and 255) }
                requireCore(value and ((1L shl (32 - bits!!)) - 1) == 0L, "guard_manifest_corrupt")
                parts[0] to bits
            }
            requireCore(routes.distinct().size == routes.size && ("198.19.0.0" to 16) in routes && (dns to 32) in routes, "guard_manifest_corrupt")
            val packages = json.getJSONArray("packages")
            requireCore(packages.length() <= 256, "guard_manifest_corrupt")
            val selection = ApplicationSelection(json.text("mode"), (0 until packages.length()).map { packages.getString(it) }).validate(self)
            return ProtectedInterface(address, dns, routes, selection)
        }
    }
}

internal data class TunPlan(
    val id: String, val hash: String, val revision: Long, val networkEpoch: Long, val tunEpoch: Long,
    val address: String, val addressPrefix: Int, val mtu: Int, val routes: List<Pair<String, Int>>, val expiresAt: Long,
    val dnsServer: String, val applications: ApplicationSelection, val raw: JSONObject,
) {
    fun protection() = ProtectedInterface(address, dnsServer, routes, applications)

    companion object {
        fun from(json: JSONObject): TunPlan {
            json.fields(setOf("id", "hash", "configRevision", "networkEpoch", "tunEpoch", "address", "addressPrefix",
                "mtu", "routes", "physicalPrefixes", "gateways", "expiresAt", "dnsServer", "mappings", "guardRanges", "guardDomains", "applicationMode", "packages"))
            val id = json.text("id")
            val hash = json.text("hash")
            requireCore(validID(id) && hash.matches(Regex("[a-f0-9]{64}")))
            val address = json.text("address")
            requireCore(InetAddresses.parseNumericAddress(address) is Inet4Address)
            val dnsServer = json.text("dnsServer")
            requireCore(InetAddresses.parseNumericAddress(dnsServer) is Inet4Address && dnsServer != address)
            requireCore(json.integer("addressPrefix") == 32L && json.integer("mtu") == 1400L)
            val routes = json.getJSONArray("routes")
            requireCore(routes.length() in 1..2048)
            val prefixes = (0 until routes.length()).map { index ->
                val parts = routes.getString(index).split('/')
                requireCore(parts.size == 2)
                val bits = parts[1].toIntOrNull() ?: throw CoreFailure("invalid_plan")
                requireCore(bits in 1..32)
                val ip = InetAddresses.parseNumericAddress(parts[0])
                requireCore(ip is Inet4Address && !ip.isAnyLocalAddress && !ip.isLoopbackAddress && !ip.isMulticastAddress && !ip.isLinkLocalAddress)
                val value = ip.address.fold(0L) { result, byte -> (result shl 8) or (byte.toLong() and 255) }
                requireCore(value and ((1L shl (32 - bits)) - 1) == 0L)
                parts[0] to bits
            }
            requireCore(prefixes.distinct().size == prefixes.size)
            requireCore(prefixes.contains("198.19.0.0" to 16) && prefixes.contains(dnsServer to 32))
            val revision = json.integer("configRevision")
            val network = json.integer("networkEpoch")
            val tun = json.integer("tunEpoch")
            requireCore(revision > 0 && network > 0 && tun > 0)
            val expires = json.integer("expiresAt")
            requireCore(expires > System.currentTimeMillis() && expires <= System.currentTimeMillis() + 31000, "stale")
            val packages = json.getJSONArray("packages")
            requireCore(packages.length() <= 256)
            val selection = ApplicationSelection(json.text("applicationMode"), (0 until packages.length()).map { packages.getString(it) })
            requireCore(json.getJSONArray("mappings").length() <= 64 && json.getJSONArray("guardRanges").length() <= 512 && json.getJSONArray("guardDomains").length() <= 4096)
            return TunPlan(id, hash, revision, network, tun, address, 32, 1400, prefixes, expires, dnsServer, selection, json)
        }
    }
}
