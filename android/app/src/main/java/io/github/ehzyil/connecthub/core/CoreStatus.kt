package io.github.ehzyil.connecthub.core

import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.asStateFlow
import java.lang.ref.WeakReference

data class PointStatus(
    val id: String, val name: String, val protocol: String, val state: String,
    val generation: Long, val resourceVersion: String, val hasError: Boolean,
    val saveCredentials: Boolean = false, val saveSessions: Boolean = false,
    val storageFailure: String = "",
    val failureCode: String = "", val recoveryState: String = "", val recoveryAttempt: Int = 0, val firstFailure: String = "",
    val passwordAvailable: Boolean = false,
)
data class AuthenticationStatus(
    val id: String, val pointID: String, val attemptID: String, val generation: Long,
    val kind: String, val expiresAt: Long,
)
data class AuthenticationDetails(
    val pending: AuthenticationStatus, val tip: String, val url: String, val image: ByteArray?,
)
data class ResourceRow(val label: String, val applicationID: String = "", val disabled: Boolean = false,
    val type: String = "", val description: String = "", val url: String = "", val addresses: List<String> = emptyList(),
    val addressCount: Int = addresses.size, val metadataTruncated: Boolean = false)
data class ResourcePage(val pointID: String, val generation: Long, val version: String, val rows: List<ResourceRow>, val next: Int, val total: Int,
    val revision: Long = 0)
data class CommandResult(val id: String, val operation: String, val pointID: String, val state: String = "pending", val code: String = "", val generation: Long = 0)
data class GatewayMethod(val type: String, val domain: String, val name: String)
data class GatewayInspection(val operationID: String, val address: String, val kind: String, val methods: List<GatewayMethod> = emptyList(),
    val fingerprint: String = "", val subject: String = "", val issuer: String = "", val notBefore: Long = 0, val notAfter: Long = 0)
data class ServiceProbeTarget(val address: String, val connected: Boolean, val milliseconds: Long)
data class ServiceProbeStatus(val pointID: String, val generation: Long, val version: String, val applicationID: String, val targets: List<ServiceProbeTarget>,
    val operationID: String = "", val revision: Long = 0)
data class SafeDiagnostic(val time: Long, val operation: String, val code: String)

internal fun pointFailureDiagnostics(previous: List<PointStatus>, current: List<PointStatus>, time: Long): List<SafeDiagnostic> {
    val oldByID = previous.associateBy { it.id }
    return current.mapNotNull { point ->
        if (point.failureCode.isEmpty()) return@mapNotNull null
        val old = oldByID[point.id]
        if (old?.generation == point.generation && old.state == point.state && old.failureCode == point.failureCode) null
        else SafeDiagnostic(time, "point.connect", point.failureCode)
    }
}

data class CoreSnapshot(
    val access: AccessSnapshot = AccessSnapshot(),
    val library: LibrarySnapshot = LibrarySnapshot(),
    val active: Boolean = false,
    val ready: Boolean = false,
    val busy: Boolean = false,
    val detail: String = "尚未启动应用核心",
    val lastResult: String = "",
    val revision: Long = 0,
    val config: String = "",
    val points: List<PointStatus> = emptyList(),
    val authentication: List<AuthenticationStatus> = emptyList(),
    val details: AuthenticationDetails? = null,
    val authenticationLoadingID: String = "",
    val authenticationFailureID: String = "",
    val authenticationFailure: String = "",
    val tunState: String = "inactive",
    val tunFailure: String = "",
    val recoveryState: String = "stopped",
    val firstFailure: String = "",
    val recoveryFailure: String = "",
    val recoveryAttempt: Int = 0,
    val recoveryEnabled: Boolean = false,
    val resources: ResourcePage? = null,
    val preview: String = "",
    val diagnostics: List<SafeDiagnostic> = emptyList(),
    val applicationMode: String = "all", val packages: List<String> = emptyList(),
    val captureConfigured: Boolean = false,
    val appliedApplicationMode: String = "", val appliedPackages: List<String> = emptyList(),
    val operations: List<CommandResult> = emptyList(),
    val servicePages: Map<String, ResourcePage> = emptyMap(),
    val preparationFailure: String = "",
    val inspection: GatewayInspection? = null,
    val serviceProbe: ServiceProbeStatus? = null,
    val captureFailure: String = "",
    val nextRetryAt: Long = 0,
    val share: ShareSnapshot = ShareSnapshot(),
    val backup: BackupSnapshot = BackupSnapshot(),
    val shareSupported: Boolean = false,
    val shareCode: String = "",
    val sharePair: SharePairSnapshot? = null,
    val relaySupported: Boolean = false,
    val relayImportedPointID: String = "",
    val relay: RelayState = RelayState(),
    val relayPreview: RelayImportPreview? = null,
)

// Only the service attaches a command target. Activities observe immutable
// display data and ask the Service to initialize on entry. Recovery and login
// remain owned by the Service and Manager.
object CoreStatus {
    @Volatile internal var accessForeground: Boolean = false
    fun accessVisibility(visible: Boolean) { accessForeground = visible }
    private val mutable = MutableStateFlow(CoreSnapshot())
    val state = mutable.asStateFlow()
    private var target: WeakReference<CoreController>? = null
    private var recoveryOwner = ""

    @Synchronized
    internal fun claimRecovery(owner: String) { recoveryOwner = owner }

    @Synchronized
    internal fun attach(controller: CoreController) {
        target = WeakReference(controller)
        mutable.value = mutable.value.copy(active = true, ready = false, busy = false, points = emptyList(),
            library = mutable.value.library.copy(ready = false, code = ""),
            access = mutable.value.access.copy(ready = false, supported = false, code = ""),
            authentication = emptyList(), details = null, authenticationLoadingID = "", authenticationFailureID = "",
            authenticationFailure = "", operations = emptyList(), servicePages = emptyMap(), resources = null,
            appliedApplicationMode = "", appliedPackages = emptyList(), preparationFailure = "", captureFailure = "",
            inspection = null, serviceProbe = null, tunState = "inactive", tunFailure = "", detail = "正在准备连接",
            share = ShareSnapshot(), shareSupported = false, shareCode = "", sharePair = null,
            relaySupported = false, relayImportedPointID = "", relay = RelayState(), relayPreview = null)
    }

    @Synchronized
    internal fun update(controller: CoreController, edit: (CoreSnapshot) -> CoreSnapshot) {
        if (target?.get() === controller) mutable.value = edit(mutable.value)
    }

    @Synchronized
    internal fun detach(controller: CoreController) {
        if (target?.get() !== controller) return
        target = null
        mutable.value = mutable.value.copy(ready = false, busy = false, points = emptyList(), authentication = emptyList(), details = null,
            library = mutable.value.library.copy(ready = false),
            access = mutable.value.access.copy(ready = false),
            authenticationLoadingID = "", authenticationFailureID = "", authenticationFailure = "", operations = emptyList(),
            servicePages = emptyMap(), resources = null, inspection = null, serviceProbe = null, preview = "",
            appliedApplicationMode = "", appliedPackages = emptyList(), captureFailure = "", tunState = "inactive", tunFailure = "",
            share = ShareSnapshot(), shareSupported = false, shareCode = "", sharePair = null,
            relaySupported = false, relayImportedPointID = "", relay = RelayState(), relayPreview = null)
    }

    @Synchronized
    internal fun recovery(state: String, detail: String, firstFailure: String, attempt: Int, enabled: Boolean, owner: String? = null, nextRetryAt: Long = 0,
                          failure: String = "") {
        if (owner != null && recoveryOwner != owner) return
        val currentFailure = if (state in setOf("running", "stopped")) "" else failure
        if (currentFailure.isNotEmpty() && mutable.value.recoveryFailure != currentFailure) {
            recordDiagnostic("core.recovery", currentFailure)
        }
        mutable.value = mutable.value.copy(active = state != "stopped", recoveryState = state, detail = detail,
            firstFailure = firstFailure, recoveryFailure = currentFailure, recoveryAttempt = attempt, recoveryEnabled = enabled, nextRetryAt = nextRetryAt,
            ready = mutable.value.ready && state == "running")
    }

    @Synchronized
    private fun controller() = target?.get()

    @Synchronized
    fun preparationFailure(code: String) {
        if (code.isNotEmpty()) recordDiagnostic("vpn.prepare", code)
        mutable.value = mutable.value.copy(preparationFailure = code)
    }

    @Synchronized
    internal fun recordDiagnostic(operation: String, code: String) {
        mutable.value = mutable.value.copy(diagnostics = (mutable.value.diagnostics + SafeDiagnostic(System.currentTimeMillis(), operation, code)).takeLast(200))
    }

    fun updateConfig(config: String) { controller()?.updateConfig(config) }
    fun mutateLibrary(mutation: LibraryMutation, expectedRevision: Long): String = controller()?.mutateLibrary(mutation, expectedRevision)
        ?: unavailable("library.mutate", "")
    fun retryLibrary(): String = controller()?.retryLibrary() ?: unavailable("library.retry", "")
    fun clearAccess(): String = controller()?.clearAccess() ?: unavailable("access.clear", "")
    private fun unavailable(operation: String, pointID: String): String {
        val result = CommandResult(newID(), operation, pointID, "failed", "core_unavailable")
        val event = SafeDiagnostic(System.currentTimeMillis(), operation, "core_unavailable")
        synchronized(this) { mutable.value = mutable.value.copy(
            operations = (mutable.value.operations + result).takeLast(32),
            diagnostics = (mutable.value.diagnostics + event).takeLast(200),
        ) }
        return result.id
    }

    fun connect(pointID: String, password: String, totp: String, saveCredentials: Boolean, saveSessions: Boolean, confirmCapture: Boolean = false): String {
        return controller()?.point("connect", pointID, password, totp, saveCredentials, saveSessions, confirmCapture)
            ?: unavailable("point.connect", pointID)
    }
    fun disconnect(pointID: String): String = controller()?.point("disconnect", pointID) ?: unavailable("point.disconnect", pointID)
    fun logout(pointID: String): String = controller()?.point("logout", pointID) ?: unavailable("point.logout", pointID)
    fun details(authentication: AuthenticationStatus) { controller()?.details(authentication) }
    fun answer(authentication: AuthenticationStatus, value: String, canceled: Boolean) { controller()?.answer(authentication, value, canceled) }
    fun dismissDetails() { controller()?.dismissDetails() }
    fun capture(mode: String, packages: List<String>): String = controller()?.capture(mode, packages) ?: unavailable("vpn.capture", "")
    fun saveRecoveryIntent(enabled: Boolean) { controller()?.recovery(enabled) }
    fun savePoint(point: String): String = savePoint(point, "")
    fun savePoint(point: String, address: String): String = controller()?.savePoint(point, address) ?: unavailable("point.save", "")
    internal fun savePoint(point: String, address: String, credentials: CredentialUpdate): String =
        controller()?.savePoint(point, address, credentials) ?: unavailable("point.save", "")
    fun deletePoint(id: String): String = controller()?.deletePoint(id) ?: unavailable("point.delete", id)
    fun resources(id: String, offset: Int = 0) { controller()?.resources(id, offset) }
    fun services(id: String, offset: Int = 0) { controller()?.resources(id, offset, true) }
    fun inspectGateway(address: String, protocol: String, kind: String): String = controller()?.inspectGateway(address, protocol, kind)
        ?: unavailable("gateway.inspect", "")
    fun probeService(id: String, appID: String): String = controller()?.probeService(id, appID) ?: unavailable("service.probe", id)
    fun disableApplication(id: String, appID: String, disabled: Boolean): String = controller()?.disableApplication(id, appID, disabled) ?: unavailable("application.toggle", id)
    fun preview(network: String, address: String) { controller()?.preview(network, address) }

    // LAN sharing. Every call is refused with a stable code when the core was
    // built without the capability, so an old core simply hides the entry.
    private fun shareUnavailable(operation: String): String = unavailable(operation, "")
    fun shareEnable(pointID: String, interfaceName: String, ipv4: String, port: Int, discovery: Boolean, name: String): String =
        controller()?.shareEnable(pointID, interfaceName, ipv4, port, discovery, name) ?: shareUnavailable("share.enable")
    fun sharePause(): String = controller()?.sharePause() ?: shareUnavailable("share.pause")
    fun shareResume(): String = controller()?.shareResume() ?: shareUnavailable("share.resume")
    fun shareDisable(): String = controller()?.shareDisable() ?: shareUnavailable("share.disable")
    fun shareCode(): String = controller()?.shareCode() ?: shareUnavailable("share.code")
    fun shareRetry(): String = controller()?.shareRetry() ?: shareUnavailable("share.retry")
    fun shareDiscovery(enabled: Boolean, name: String): String =
        controller()?.shareDiscovery(enabled, name) ?: shareUnavailable("share.discovery.update")
    fun shareDiscoveryRetry(): String = controller()?.shareDiscoveryRetry() ?: shareUnavailable("share.discovery.retry")
    fun sharePair(operation: String, id: String = ""): String =
        controller()?.sharePair(operation, id) ?: shareUnavailable("share.pair")
    fun sharePairList() { controller()?.sharePairList() }
    fun relayImport(code: String): String = controller()?.importRelay(code) ?: unavailable("relay.import", "")
    fun relayCheck(code: String) { controller()?.relayCheck(code) }
    fun relayClearPreview() { controller()?.relayClearPreview() }
    fun relayBrowseStart() { controller()?.relayBrowseStart() }
    fun relayBrowseStop() { controller()?.relayBrowseStop() }
    fun relayPairStart(host: String, port: Int, shareID: String, name: String, pin: String, device: String): String =
        controller()?.relayPairStart(host, port, shareID, name, pin, device) ?: unavailable("relay.pair.start", "")
    fun relayPairCancel() { controller()?.relayPairCancel() }
    fun relayPairFinish(): String = controller()?.relayPairFinish() ?: unavailable("relay.pair.finish", "")
    // 备份同步。手机上没有记住口令的选项，每次操作都要现输。
    fun backupConfigure(endpoint: String, user: String, password: String, dir: String) {
        controller()?.backupConfigure(endpoint.trim(), user.trim(), password, dir.trim())
    }
    fun backupLocal(passphrase: String) { controller()?.backupLocal(passphrase) }
    fun backupSync(passphrase: String, password: String, force: Boolean = false) {
        controller()?.backupSync(passphrase, password, force)
    }
    fun backupPreview(passphrase: String, password: String, snapshot: String = "") {
        controller()?.backupPreview(passphrase, password, snapshot)
    }
    fun backupApply(passphrase: String) { controller()?.backupApply(passphrase) }
    fun backupCancel() { controller()?.backupCancel() }

    fun shareClearCode() { controller()?.shareClearCode() }
    fun shareClearPair() { controller()?.shareClearPair() }
}
