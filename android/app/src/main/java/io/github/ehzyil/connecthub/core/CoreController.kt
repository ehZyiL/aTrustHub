package io.github.ehzyil.connecthub.core

import android.content.Context
import android.os.ParcelFileDescriptor
import io.github.ehzyil.connecthub.network.PhysicalNetwork
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import kotlinx.coroutines.withContext
import org.json.JSONArray
import org.json.JSONObject
import java.io.Closeable
import java.io.File
import java.util.concurrent.atomic.AtomicBoolean
import io.github.ehzyil.connecthub.recovery.RecoveryIntent

internal class CoreController(
    context: Context,
    private val host: MemoryHost,
    private val guards: GuardManifest,
    private val recovery: RecoveryIntent,
    private val establish: (TunPlan) -> ParcelFileDescriptor,
    private val authenticationChanged: (Int) -> Unit,
    private val failed: (String) -> Unit,
) : Closeable {
    private val context = context.applicationContext
    private val lifetime = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val commands = Mutex()
    private val closed = AtomicBoolean()
    private val accepting = AtomicBoolean(true)
    private val resourceLock = Any()
    @Volatile private var process: CoreProcess? = null
    private var poll: Job? = null
    private var configuration = JSONObject()
    private var revision = 0L
    private var points = emptyList<PointStatus>()
    private var network: PhysicalNetwork? = null
    private var captureSignature = ""
    private var captureFailedAt = ""
    private var pendingCount = 0

    init { CoreStatus.attach(this) }

    suspend fun start(policy: PhysicalNetwork) = withContext(Dispatchers.IO) {
        requireCore(!closed.get() && accepting.get(), "core_stopped")
        network = policy
        val receipt = NativeReceipt.verify(context)
        val started = CoreProcess(receipt, File(context.noBackupFilesDir, "app-core"), policy.epoch, policy.dns, host) { fail(it) }
        val adopted = synchronized(resourceLock) {
            if (closed.get() || !accepting.get()) false else { process = started; true }
        }
        if (!adopted) {
            started.abort()
            started.close()
            throw CoreFailure("core_stopped")
        }
        commands.withLock {
            requireCore(accepting.get() && !closed.get(), "core_stopped")
            refreshConfig()
            refreshSnapshot(false)
            // A recovered core has no authorization. Reinstall history with
            // no sessions, then let Manager authenticate the explicit intents.
            recovery.applications?.let { captureInternal(it) }
            val scopes = configuredScopes()
            for (id in recovery.desired(scopes)) {
                val point = points.firstOrNull { it.id == id } ?: continue
                core().request("point.connect", scope = CoreScope(pointID = id, generation = point.generation, revision = revision))
            }
        }
        synchronized(resourceLock) {
            requireCore(accepting.get() && !closed.get(), "core_stopped")
            CoreStatus.update(this@CoreController) { it.copy(ready = true, detail = "应用核心已就绪；接管启用后将随资源变化自动更新") }
        }
        poll = lifetime.launch {
            while (accepting.get()) {
                delay(1500)
                try {
                    commands.withLock { refreshSnapshot() }
                } catch (_: CancellationException) {
                    return@launch
                } catch (failure: Throwable) {
                    fail((failure as? CoreFailure)?.code ?: "snapshot_failed")
                    return@launch
                }
            }
        }
    }

    private fun core() = process ?: throw CoreFailure("core_unavailable")
    private fun readResponse(operation: String): JSONObject {
        val response = core().request(operation).getJSONObject("payload")
        val bytes = core().readObject(ObjectDescriptor.from(response.getJSONObject("object")))
        return parseJSON(bytes, MAX_OBJECT) as JSONObject
    }

    private fun refreshConfig() {
        val response = readResponse("config.get")
        configuration = response.getJSONObject("config")
        if (configuration.isNull("points")) configuration.put("points", JSONArray())
        revision = response.integer("revision")
        requireCore(revision > 0)
        host.updateScopes(configuration)
        recovery.reconcile(configuredScopes())
        CoreStatus.update(this) { it.copy(config = configuration.toString(2), revision = revision) }
    }

    private fun configuredScopes(): List<SessionKey> {
        val list = configuration.getJSONArray("points")
        return (0 until list.length()).map { SessionKey.point(list.getJSONObject(it)) }
    }

    private fun signature() = "$revision/" + points.joinToString(";") { "${it.id}:${it.generation}:${it.resourceVersion}:${it.state}" }

    private fun refreshSnapshot(updateCapture: Boolean = true) {
        val snapshot = readResponse("snapshot.get")
        val configStatus = snapshot.getJSONObject("config")
        val desired = configStatus.integer("desiredRevision")
        if (desired != revision) refreshConfig()
        val list = snapshot.getJSONArray("points")
        requireCore(list.length() <= 64)
        points = (0 until list.length()).map { index ->
            val point = list.getJSONObject(index)
            PointStatus(point.text("id"), point.text("name"), point.text("protocol"), point.text("state"),
                point.integer("generation"), point.text("resourceVersion", ""), point.getBoolean("hasError"),
                host.policy(point.text("id")).first, host.policy(point.text("id")).second,
                host.storageFailure(point.text("id")), point.text("failureCode", ""), point.text("recoveryState", ""),
                point.integer("recoveryAttempt", 0).toInt(), point.text("firstFailure", ""))
        }
        val pending = snapshot.getJSONArray("pendingAuthentication")
        requireCore(pending.length() <= 8)
        val authentication = (0 until pending.length()).map { index ->
            val value = pending.getJSONObject(index)
            val scope = value.getJSONObject("scope")
            AuthenticationStatus(value.text("id"), scope.text("pointId"), scope.text("attemptId"), scope.integer("gatewayGeneration"),
                value.text("kind"), value.integer("expiresAt"))
        }
        if (pendingCount != authentication.size) {
            pendingCount = authentication.size
            authenticationChanged(pendingCount)
        }
        CoreStatus.update(this) { current ->
            val selection = recovery.applications ?: ApplicationSelection()
            current.copy(points = points, authentication = authentication,
                applicationMode = selection.mode, packages = selection.packages,
                details = current.details?.takeIf { it.pending in authentication },
                resources = current.resources?.takeIf { page -> points.any { it.id == page.pointID && it.generation == page.generation && it.resourceVersion == page.version } },
                tunState = snapshot.getJSONObject("tun").text("state"), tunFailure = snapshot.getJSONObject("tun").text("failure", ""))
        }
        val signature = signature()
        if (updateCapture && recovery.applications != null && signature != captureSignature && signature != captureFailedAt) {
            try { captureInternal(recovery.applications!!) } catch (failure: Throwable) {
                captureFailedAt = signature
                val code = (failure as? CoreFailure)?.code ?: "capture_failed"
                CoreStatus.update(this) { it.copy(lastResult = "自动更新接管失败：$code；当前接口保留，需重试") }
            }
        }
    }

    private fun diagnostic(operation: String, code: String) {
        CoreStatus.update(this) { it.copy(diagnostics = (it.diagnostics + SafeDiagnostic(System.currentTimeMillis(), operation, code)).takeLast(200)) }
    }

    private fun submit(operation: String = "command", action: () -> Unit) {
        if (!accepting.get() || !commands.tryLock()) return
        CoreStatus.update(this) { it.copy(busy = true, lastResult = "") }
        lifetime.launch {
            try {
                action()
                refreshSnapshot()
                diagnostic(operation, "accepted")
                CoreStatus.update(this@CoreController) { it.copy(lastResult = "操作已提交；以会话状态为准") }
            } catch (_: CancellationException) {
                // Service shutdown owns cancellation.
            } catch (failure: Throwable) {
                val code = (failure as? CoreFailure)?.code ?: "operation_failed"
                diagnostic(operation, code)
                CoreStatus.update(this@CoreController) { it.copy(lastResult = "操作失败：$code") }
                // A config write can persist before its apply result is known.
                // Re-read authority instead of restoring a cached UI copy.
                runCatching { refreshConfig(); refreshSnapshot() }
            } finally {
                CoreStatus.update(this@CoreController) { it.copy(busy = false) }
                commands.unlock()
            }
        }
    }

    fun updateConfig(text: String) = submit("config.update") { commitConfiguration(text) }

    private fun commitConfiguration(text: String) {
        val data = text.toByteArray(Charsets.UTF_8)
        requireCore(data.size <= MAX_OBJECT, "config_too_large")
        val config = parseJSON(data, MAX_OBJECT) as JSONObject
        // Core remains the config validator. Do not accept secret-bearing
        // fields here, or expose desktop-only imports as a mobile shortcut.
        requireCore(!config.has("password") && !config.has("totp"), "invalid_request")
        val objectID = core().upload(data)
        try {
            core().request("config.update", JSONObject().put("objectId", objectID.id).put("expectedRevision", revision), CoreScope(revision = revision))
        } finally {
            runCatching { core().request("object.release", JSONObject().put("id", objectID.id), timeoutMS = 1000) }
        }
        refreshConfig()
    }

    fun savePoint(text: String) = submit("point.save") {
        val point = parseJSON(text.toByteArray(Charsets.UTF_8), 65536) as JSONObject
        requireCore(validID(point.text("id")), "invalid_request")
        val next = JSONObject(configuration.toString())
        val list = next.getJSONArray("points")
        val index = (0 until list.length()).firstOrNull { list.getJSONObject(it).text("id") == point.text("id") }
        if (index == null) list.put(point) else list.put(index, point)
        commitConfiguration(next.toString())
    }

    fun deletePoint(id: String) = submit("point.delete") {
        val next = JSONObject(configuration.toString())
        val list = next.getJSONArray("points")
        val index = (0 until list.length()).firstOrNull { list.getJSONObject(it).text("id") == id } ?: throw CoreFailure("not_found")
        list.remove(index)
        commitConfiguration(next.toString())
    }

    fun resources(id: String, offset: Int) = submit("resources.page") {
        val point = points.firstOrNull { it.id == id } ?: throw CoreFailure("not_found")
        val scope = CoreScope(pointID = id, generation = point.generation, revision = revision, resourceVersion = point.resourceVersion)
        val response = core().request("resources.page", JSONObject().put("offset", offset).put("limit", 32), scope).getJSONObject("payload")
        val value = parseJSON(core().readObject(ObjectDescriptor.from(response.getJSONObject("object")), scope), MAX_OBJECT) as JSONObject
        requireCore(value.text("pointId") == id && value.integer("gatewayGeneration") == point.generation && value.text("resourceVersion") == point.resourceVersion, "stale")
        val entries = value.getJSONArray("entries")
        requireCore(entries.length() <= 32)
        val rows = (0 until entries.length()).map { index ->
            val entry = entries.getJSONObject(index)
            when (entry.text("kind")) {
                "ip" -> entry.getJSONObject("ip").let { ResourceRow("IP ${it.text("min")}–${it.text("max")} · ${it.text("protocol")} ${it.integer("portMin")}–${it.integer("portMax")}") }
                "domain" -> entry.getJSONObject("domain").let { ResourceRow("域名 ${it.text("domain")} · ${it.text("protocol")} ${it.integer("portMin")}–${it.integer("portMax")}") }
                "dns" -> entry.getJSONObject("dns").let { ResourceRow("DNS ${it.text("name")} → ${it.getJSONArray("addresses")}") }
                "suffix" -> ResourceRow("内部后缀 ${entry.text("suffix")}")
                "application" -> entry.getJSONObject("application").let { ResourceRow(it.text("name"), it.text("id"), it.getBoolean("disabled")) }
                else -> throw CoreFailure("invalid_message")
            }
        }
        CoreStatus.update(this) { it.copy(resources = ResourcePage(id, point.generation, point.resourceVersion, rows, value.integer("nextOffset").toInt(), value.integer("total").toInt())) }
    }

    fun disableApplication(id: String, appID: String, disabled: Boolean) = submit("application.toggle") {
        requireCore(appID.isNotEmpty() && appID.length <= 1024, "invalid_request")
        val next = JSONObject(configuration.toString())
        val list = next.getJSONArray("points")
        val point = (0 until list.length()).map { list.getJSONObject(it) }.firstOrNull { it.text("id") == id } ?: throw CoreFailure("not_found")
        val old = point.optJSONArray("disabledApps") ?: JSONArray()
        val values = (0 until old.length()).map { old.getString(it) }.toMutableSet()
        if (disabled) values.add(appID) else values.remove(appID)
        point.put("disabledApps", JSONArray(values.sorted()))
        commitConfiguration(next.toString())
    }

    fun preview(network: String, address: String) = submit("route.preview") {
        val value = core().request("route.preview", JSONObject().put("network", network).put("address", address), CoreScope(revision = revision)).getJSONObject("payload")
        val owners = value.getJSONArray("owners")
        CoreStatus.update(this) { it.copy(preview = "${value.text("action")} · ${value.text("target")}\n${value.text("reason")}\n归属：$owners\n这是策略预览；实际接管还取决于路由、历史保护与已确认映射。") }
    }

    fun point(operation: String, id: String, password: String = "", totp: String = "", saveCredentials: Boolean = false, saveSessions: Boolean = false) = submit("point.$operation") {
        val point = points.firstOrNull { it.id == id } ?: throw CoreFailure("not_found")
        requireCore(operation in setOf("connect", "disconnect", "logout"))
        if (operation == "connect") {
            host.policy(id, saveCredentials, saveSessions)
            // Empty inputs reuse memory or explicitly saved values.
            if (password.isNotEmpty()) host.setSecret(id, "password", password)
            if (totp.isNotEmpty()) host.setSecret(id, "totp", totp)
        }
        val scope = configuredScopes().firstOrNull { it.pointID == id } ?: throw CoreFailure("scope_mismatch")
        recovery.point(scope, operation == "connect")
        core().request("point.$operation", scope = CoreScope(pointID = id, generation = point.generation, revision = revision))
        if (operation == "logout") {
            host.forget(id)
        }
    }

    private fun AuthenticationStatus.scope() = CoreScope(pointID, attemptID, generation)

    fun details(pending: AuthenticationStatus) = submit {
        val response = core().request("auth.get", JSONObject().put("id", pending.id), pending.scope()).getJSONObject("payload")
        val details = response.getJSONObject("details")
        requireCore(details.text("id") == pending.id, "stale")
        val image = response.optJSONObject("image")?.let {
            val objectID = ObjectDescriptor.from(it)
            requireCore(objectID.bytes <= 512 * 1024)
            core().readObject(objectID, pending.scope())
        }
        CoreStatus.update(this) { it.copy(details = AuthenticationDetails(pending, details.text("tip", ""), details.text("url", ""), image)) }
    }

    fun answer(pending: AuthenticationStatus, value: String, canceled: Boolean) = submit {
        requireCore(value.toByteArray(Charsets.UTF_8).size <= 16384, "answer_too_large")
        core().request(if (canceled) "auth.cancel" else "auth.answer", JSONObject().put("id", pending.id).put("value", value), pending.scope())
        dismissDetails()
    }

    fun dismissDetails() { CoreStatus.update(this) { it.copy(details = null) } }

    fun recovery(enabled: Boolean) = submit {
        recovery.enable(enabled)
        CoreStatus.update(this) { it.copy(recoveryEnabled = enabled) }
    }

    fun capture(mode: String, packages: List<String>) = submit {
        val applications = ApplicationSelection(mode, packages).validate(context.packageName)
        recovery.capture(applications)
        captureFailedAt = ""
        captureInternal(applications)
    }

    private fun captureInternal(applications: ApplicationSelection) {
        val policy = network ?: throw CoreFailure("network_unavailable")
        val prepare = guards.prepare(policy.addresses, applications)
        val objectID = core().upload(prepare.toString().toByteArray(Charsets.UTF_8))
        val response = try {
            core().request("vpn.prepare", JSONObject().put("objectId", objectID.id),
                CoreScope(revision = revision, networkEpoch = policy.epoch)).getJSONObject("payload")
        } finally {
            runCatching { core().request("object.release", JSONObject().put("id", objectID.id), timeoutMS = 1000) }
        }
        val raw = parseJSON(core().readObject(ObjectDescriptor.from(response.getJSONObject("object"))), MAX_OBJECT) as JSONObject
        val plan = TunPlan.from(raw)
        var established = false
        try {
            requireCore(plan.revision == revision && plan.networkEpoch == policy.epoch, "stale")
            requireCore(plan.applications == applications, "stale")
            guards.record(plan)
            val file = establish(plan)
            established = true
            core().attach(plan, file)
            captureSignature = signature()
            captureFailedAt = ""
        } catch (failure: Throwable) {
            runCatching {
                core().request("vpn.abort", JSONObject().put("planId", plan.id).put("established", established), timeoutMS = 2000)
            }
            throw failure
        }
    }

    fun fail(code: String) {
        synchronized(resourceLock) {
            if (!accepting.compareAndSet(true, false)) return
            CoreStatus.update(this) { it.copy(ready = false, busy = false, detail = "应用核心已停止：$code；正在交由恢复协调器处理", details = null) }
        }
        process?.abort()
        failed(code)
    }

    fun abort() {
        accepting.set(false)
        process?.abort()
    }

    fun quiesce() { accepting.set(false); lifetime.cancel() }

    override fun close() {
        if (!closed.compareAndSet(false, true)) return
        accepting.set(false)
        lifetime.cancel()
        val released = synchronized(resourceLock) { process.also { process = null } }
        runCatching { released?.close() }
        CoreStatus.detach(this)
    }
}
