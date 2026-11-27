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
)
data class AuthenticationStatus(
    val id: String, val pointID: String, val attemptID: String, val generation: Long,
    val kind: String, val expiresAt: Long,
)
data class AuthenticationDetails(
    val pending: AuthenticationStatus, val tip: String, val url: String, val image: ByteArray?,
)
data class ResourceRow(val label: String, val applicationID: String = "", val disabled: Boolean = false)
data class ResourcePage(val pointID: String, val generation: Long, val version: String, val rows: List<ResourceRow>, val next: Int, val total: Int)
data class SafeDiagnostic(val time: Long, val operation: String, val code: String)
data class CoreSnapshot(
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
    val tunState: String = "inactive",
    val tunFailure: String = "",
    val recoveryState: String = "stopped",
    val firstFailure: String = "",
    val recoveryAttempt: Int = 0,
    val recoveryEnabled: Boolean = false,
    val resources: ResourcePage? = null,
    val preview: String = "",
    val diagnostics: List<SafeDiagnostic> = emptyList(),
    val applicationMode: String = "all", val packages: List<String> = emptyList(),
)

// Only the service attaches a command target. Activities observe immutable
// display data and never create, restore or automatically connect a core.
object CoreStatus {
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
            authentication = emptyList(), details = null, detail = "正在校验并启动应用核心")
    }

    @Synchronized
    internal fun update(controller: CoreController, edit: (CoreSnapshot) -> CoreSnapshot) {
        if (target?.get() === controller) mutable.value = edit(mutable.value)
    }

    @Synchronized
    internal fun detach(controller: CoreController) {
        if (target?.get() !== controller) return
        target = null
        mutable.value = mutable.value.copy(ready = false, busy = false, points = emptyList(), authentication = emptyList(), details = null)
    }

    @Synchronized
    internal fun recovery(state: String, detail: String, firstFailure: String, attempt: Int, enabled: Boolean, owner: String? = null) {
        if (owner != null && recoveryOwner != owner) return
        mutable.value = mutable.value.copy(active = state != "stopped", recoveryState = state, detail = detail,
            firstFailure = firstFailure, recoveryAttempt = attempt, recoveryEnabled = enabled,
            ready = mutable.value.ready && state == "running")
    }

    @Synchronized
    private fun controller() = target?.get()

    fun updateConfig(config: String) { controller()?.updateConfig(config) }
    fun connect(pointID: String, password: String, totp: String, saveCredentials: Boolean, saveSessions: Boolean) {
        controller()?.point("connect", pointID, password, totp, saveCredentials, saveSessions)
    }
    fun disconnect(pointID: String) { controller()?.point("disconnect", pointID) }
    fun logout(pointID: String) { controller()?.point("logout", pointID) }
    fun details(authentication: AuthenticationStatus) { controller()?.details(authentication) }
    fun answer(authentication: AuthenticationStatus, value: String, canceled: Boolean) { controller()?.answer(authentication, value, canceled) }
    fun dismissDetails() { controller()?.dismissDetails() }
    fun capture(mode: String, packages: List<String>) { controller()?.capture(mode, packages) }
    fun saveRecoveryIntent(enabled: Boolean) { controller()?.recovery(enabled) }
    fun savePoint(point: String) { controller()?.savePoint(point) }
    fun deletePoint(id: String) { controller()?.deletePoint(id) }
    fun resources(id: String, offset: Int = 0) { controller()?.resources(id, offset) }
    fun disableApplication(id: String, appID: String, disabled: Boolean) { controller()?.disableApplication(id, appID, disabled) }
    fun preview(network: String, address: String) { controller()?.preview(network, address) }
}
