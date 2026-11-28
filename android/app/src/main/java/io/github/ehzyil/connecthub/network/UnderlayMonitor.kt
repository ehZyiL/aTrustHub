package io.github.ehzyil.connecthub.network

import android.content.Context
import android.net.ConnectivityManager
import android.net.LinkProperties
import android.net.Network
import android.net.NetworkCapabilities
import android.net.NetworkRequest
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.io.Closeable
import java.net.Inet4Address

internal data class PhysicalNetwork(
    val handle: Long, val epoch: Long, val dns: List<String>, val addresses: List<String>,
    val routes: List<String>, val interfaceName: String?,
)
internal data class UnderlayState(val policy: PhysicalNetwork? = null, val detail: String = "正在等待物理网络信息")

// Ask the system for its best physical Internet network. A default callback
// can report our own VPN on some devices even when this UID is excluded.
// This request observes the underlay; socket bypass still requires the VPN's
// explicit own-UID exclusion and is not granted by selecting a Network here.
internal class UnderlayMonitor(context: Context) : Closeable {
    private val manager = context.getSystemService(ConnectivityManager::class.java)
    private val mutable = MutableStateFlow(UnderlayState())
    val state = mutable.asStateFlow()
    private var current: Network? = null
    private var capabilities: NetworkCapabilities? = null
    private var properties: LinkProperties? = null
    private var epoch = 0L
    private var closed = false

    private val callback = object : ConnectivityManager.NetworkCallback() {
        override fun onAvailable(network: Network) = synchronized(this@UnderlayMonitor) {
            if (closed) return@synchronized
            current = network
            capabilities = null
            properties = null
            isBlocked = false
            publish()
        }

        override fun onCapabilitiesChanged(network: Network, networkCapabilities: NetworkCapabilities) = synchronized(this@UnderlayMonitor) {
            if (closed || current != network) return@synchronized
            capabilities = NetworkCapabilities(networkCapabilities)
            publish()
        }

        override fun onLinkPropertiesChanged(network: Network, linkProperties: LinkProperties) = synchronized(this@UnderlayMonitor) {
            if (closed || current != network) return@synchronized
            properties = linkProperties
            publish()
        }

        override fun onLost(network: Network) = synchronized(this@UnderlayMonitor) {
            if (closed || current != network) return@synchronized
            current = null
            capabilities = null
            properties = null
            publish()
        }

        override fun onBlockedStatusChanged(network: Network, blocked: Boolean) = synchronized(this@UnderlayMonitor) {
            if (closed || current != network) return@synchronized
            isBlocked = blocked
            publish()
        }
    }
    private var isBlocked = false

    init {
        val request = NetworkRequest.Builder()
            .addCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET)
            .addCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN)
            .build()
        manager.requestNetwork(request, callback)
    }

    private fun publish() {
        val network = current
        val caps = capabilities
        val links = properties
        val reason = when {
            network == null -> "没有可用物理网络"
            caps == null || links == null -> "正在等待物理网络信息"
            !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_NOT_VPN) || caps.hasTransport(NetworkCapabilities.TRANSPORT_VPN) -> "正在等待非 VPN 的物理网络"
            !caps.hasCapability(NetworkCapabilities.NET_CAPABILITY_INTERNET) || isBlocked -> "物理网络不可用"
            links.isPrivateDnsActive -> "当前调试阶段尚未支持 Private DNS；请调整后重新启动"
            links.linkAddresses.none { it.address is Inet4Address } -> "当前调试阶段需要物理 IPv4 网络"
            links.dnsServers.none { it is Inet4Address && !it.isAnyLocalAddress && !it.isLoopbackAddress && !it.isMulticastAddress } -> "物理网络未提供可用的 IPv4 DNS"
            else -> null
        }
        if (reason != null) {
            mutable.value = UnderlayState(detail = reason)
            return
        }
        val dns = links!!.dnsServers.filterIsInstance<Inet4Address>()
            .filter { !it.isAnyLocalAddress && !it.isLoopbackAddress && !it.isMulticastAddress }.mapNotNull { it.hostAddress }.distinct()
        val addresses = links.linkAddresses.filter { it.address is Inet4Address }.map { it.toString() }.sorted()
        val previous = mutable.value.policy
        val policy = PhysicalNetwork(network!!.networkHandle, previous?.epoch ?: 0, dns, addresses,
            links.routes.map { it.toString() }.sorted(), links.interfaceName)
        if (previous == null || policy != previous) mutable.value = UnderlayState(policy.copy(epoch = ++epoch), "物理 IPv4 网络已就绪")
    }

    @Synchronized
    override fun close() {
        if (closed) return
        closed = true
        manager.unregisterNetworkCallback(callback)
    }
}
