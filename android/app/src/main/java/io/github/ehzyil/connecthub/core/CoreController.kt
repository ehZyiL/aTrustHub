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
            current.copy(points = points, authentication = authentication,
                details = current.details?.takeIf { it.pending in authentication },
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

    private fun submit(action: () -> Unit) {
        if (!accepting.get() || !commands.tryLock()) return
        CoreStatus.update(this) { it.copy(busy = true, lastResult = "") }
        lifetime.launch {
            try {
                action()
                refreshSnapshot()
                CoreStatus.update(this@CoreController) { it.copy(lastResult = "操作已提交；以会话状态为准") }
            } catch (_: CancellationException) {
                // Service shutdown owns cancellation.
            } catch (failure: Throwable) {
                val code = (failure as? CoreFailure)?.code ?: "operation_failed"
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

    fun updateConfig(text: String) = submit {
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

    fun point(operation: String, id: String, password: String = "", totp: String = "", saveCredentials: Boolean = false, saveSessions: Boolean = false) = submit {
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
