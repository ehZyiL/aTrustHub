package io.github.ehzyil.connecthub.core

import android.net.InetAddresses
import org.json.JSONObject
import java.net.Inet4Address

internal data class TunPlan(
    val id: String, val hash: String, val revision: Long, val networkEpoch: Long, val tunEpoch: Long,
    val address: String, val addressPrefix: Int, val mtu: Int, val routes: List<Pair<String, Int>>, val expiresAt: Long,
) {
    companion object {
        fun from(json: JSONObject): TunPlan {
            json.fields(setOf("id", "hash", "configRevision", "networkEpoch", "tunEpoch", "address", "addressPrefix",
                "mtu", "routes", "physicalPrefixes", "gateways", "expiresAt"))
            val id = json.text("id")
            val hash = json.text("hash")
            requireCore(validID(id) && hash.matches(Regex("[a-f0-9]{64}")))
            val address = json.text("address")
            requireCore(InetAddresses.parseNumericAddress(address) is Inet4Address)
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
            val revision = json.integer("configRevision")
            val network = json.integer("networkEpoch")
            val tun = json.integer("tunEpoch")
            requireCore(revision > 0 && network > 0 && tun > 0)
            val expires = json.integer("expiresAt")
            requireCore(expires > System.currentTimeMillis() && expires <= System.currentTimeMillis() + 31000, "stale")
            return TunPlan(id, hash, revision, network, tun, address, 32, 1400, prefixes, expires)
        }
    }
}
