package io.github.ehzyil.connecthub.network

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.io.Closeable
import java.net.Inet4Address
import java.net.InetAddress

// One shareable LAN address. The handle is the Android Network identity: the
// same address on a new network is a new candidate, because the core must not
// treat it as the same trusted link.
internal data class LanCandidate(val handle: Long, val interfaceName: String, val ipv4: String, val prefix: Int)

// LanSnapshot is the complete LAN view plus its monotonic generation. An empty
// list means "no LAN right now", which the core treats as an invalidation.
internal data class LanSnapshot(val generation: Long, val candidates: List<LanCandidate>)

// LanMonitor observes Wi-Fi and Ethernet networks that are not the VPN. It is
// deliberately separate from UnderlayMonitor: the network that carries the VPN
// and the network colleagues are on may be different, and sharing must follow
// the latter.
internal class LanMonitor(context: Context) : Closeable {
    private val manager = context.applicationContext.getSystemService(ConnectivityManager::class.java)
    private val mutable = MutableStateFlow(LanSnapshot(0, emptyList()))
    val state: StateFlow<LanSnapshot> = mutable.asStateFlow()
    private val links = mutableMapOf<Long, LinkProperties>()
    private var generation = 0L
    private var last: List<LanCandidate> = emptyList()
    private var closed = false

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) {
            synchronized(this@LanMonitor) {
                if (closed) return
                // LinkProperties is an immutable framework snapshot.
                links[network.networkHandle] = linkProperties
                publish()
            }
        }

        override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) {
            synchronized(this@LanMonitor) {
                if (closed) return
                if (!shareable(networkCapabilities)) {
                    if (links.remove(network.networkHandle) != null) publish()
                }
            }
        }

        override fun onLost(network: Network) {
            synchronized(this@LanMonitor) {
                if (closed) return
                if (links.remove(network.networkHandle) != null) publish()
            }
        }
    }

    init {
        val request = NetworkRequest.Builder()
            .addTransportType(NetworkCapabilities.TRANSPORT_WIFI)
            .addTransportType(NetworkCapabilities.TRANSPORT_ETHERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
        manager.registerNetworkCallback(request, callback)
    }

    @Synchronized
    private fun publish() {
        val candidates = lanCandidates(links)
        if (candidates == last) return
        last = candidates
        mutable.value = LanSnapshot(++generation, candidates)
    }

    private fun shareable(capabilities: NetworkCapabilities): Boolean =
        capabilities.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN) &&
            !capabilities.hasTransport(NetworkCapabilities.TRANSPORT_VPN) &&
            (capabilities.hasTransport(NetworkCapabilities.TRANSPORT_WIFI) ||
                capabilities.hasTransport(NetworkCapabilities.TRANSPORT_ETHERNET))

    @Synchronized
    override fun close() {
        if (closed) return
        closed = true
        runCatching { manager.unregisterNetworkCallback(callback) }
        links.clear()
    }
}

// lanCandidates turns the observed links into one candidate per interface. A
// network may expose several IPv4 addresses; the lowest one is chosen so the
// snapshot is deterministic and the core's uniqueness check is satisfied.
internal fun lanCandidates(links: Map<Long, LinkProperties>): List<LanCandidate> {
    val byInterface = linkedMapOf<String, LanCandidate>()
    for ((handle, lp) in links) {
        val name = lp.interfaceName ?: continue
        if (name.isEmpty() || name.length > 32) continue
        val address = selectLanAddress(lp.linkAddresses.map { ObservedAddress(it.address, it.prefixLength) }) ?: continue
        byInterface.putIfAbsent(name, LanCandidate(handle, name, address.address.hostAddress.orEmpty(), address.prefixLength))
    }
    return byInterface.values.sortedWith(compareBy({ it.interfaceName }, { it.ipv4 }))
}

// ObservedAddress is one interface address as the platform reports it. It keeps
// the selection testable without constructing a hidden LinkAddress.
internal data class ObservedAddress(val address: InetAddress, val prefixLength: Int)

// selectLanAddress picks the one address an interface is published with.
internal fun selectLanAddress(addresses: List<ObservedAddress>): ObservedAddress? = addresses
    .filter { isShareableLanAddress(it.address) }
    .sortedBy { it.address.hostAddress }
    .firstOrNull()

// isShareableLanAddress is the host-side filter. The core validates again with
// the same RFC1918 rules; this one only keeps obviously unusable addresses out of
// the IPC snapshot.
internal fun isShareableLanAddress(address: InetAddress): Boolean {
    if (address !is Inet4Address || address.isLoopbackAddress || address.isMulticastAddress ||
        address.isAnyLocalAddress || address.isLinkLocalAddress) return false
    val bytes = address.address
    return bytes[0] == 10.toByte() ||
        bytes[0] == 172.toByte() && bytes[1].toInt() and 0xf0 == 16 ||
        bytes[0] == 192.toByte() && bytes[1] == 168.toByte()
}
