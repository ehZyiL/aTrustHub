package io.github.ehzyil.connecthub.recovery

import android.app.KeyguardManager
import android.content.Context
import android.os.ParcelFileDescriptor
import android.os.SystemClock
import android.os.UserManager
import io.github.ehzyil.connecthub.core.CoreController
import io.github.ehzyil.connecthub.core.CoreFailure
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.GuardManifest
import io.github.ehzyil.connecthub.core.MemoryHost
import io.github.ehzyil.connecthub.core.ProtectedInterface
import io.github.ehzyil.connecthub.core.TunPlan
import io.github.ehzyil.connecthub.core.requireCore
import io.github.ehzyil.connecthub.core.newID
import io.github.ehzyil.connecthub.network.PhysicalNetwork
import io.github.ehzyil.connecthub.network.UnderlayMonitor
import io.github.ehzyil.connecthub.security.SecretVault
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.awaitCancellation
import kotlinx.coroutines.cancel
import kotlinx.coroutines.delay
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.launch
import kotlinx.coroutines.sync.Mutex
import kotlinx.coroutines.sync.withLock
import java.io.Closeable
import java.util.concurrent.atomic.AtomicBoolean
import java.util.concurrent.atomic.AtomicLong
import kotlin.coroutines.coroutineContext
import kotlin.random.Random

// Sole Android recovery owner. Each replacement closes the old core before
// creating another; MemoryHost and the original system TUN survive replacements.
internal class RecoveryCoordinator(
    context: Context,
    private val watcher: UnderlayMonitor,
    private val intent: RecoveryIntent,
    private val restoreProtection: (ProtectedInterface?) -> Unit,
    private val establish: (TunPlan, Long) -> ParcelFileDescriptor,
    private val publish: (String, Int) -> Unit,
) : Closeable {
    private val context = context.applicationContext
    private val lifetime = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private val owner = newID()
    private val ownership = Mutex()
    private val closed = AtomicBoolean()
    private val generation = AtomicLong()
    private val runs = AtomicLong()
    @Volatile private var activeRun = 0L
    private val guards = GuardManifest(context)
    private val host = MemoryHost(SecretVault(context))
    @Volatile private var controller: CoreController? = null
    private var work: Job? = null
    private var observation: Job? = null
    private var firstFailure = ""
    private var currentFailure = ""
    private val crashes = ArrayDeque<Long>()
    private var pendingAuthentication = 0
    @Volatile private var waitingForUnlock = false

    fun start() {
        CoreStatus.claimRecovery(owner)
        restoreProtection(guards.protection())
        observation = lifetime.launch {
            watcher.state.collect { state -> replace(state.policy, state.detail) }
        }
    }

    @Synchronized
    fun retry() {
        if (closed.get()) return
        crashes.clear()
        replace(watcher.state.value.policy, watcher.state.value.detail)
    }

    fun onUnlocked() { if (waitingForUnlock) retry() }

    @Synchronized
    private fun replace(policy: PhysicalNetwork?, detail: String) {
        if (closed.get()) return
        val token = generation.incrementAndGet()
        work?.cancel()
        // Invalidate IPC and network work immediately, before the debounce or
        // waiting for the previous blocking startup/command to return.
        controller?.abort()
        work = lifetime.launch {
            ownership.withLock {
                runCatching { controller?.close() }
                controller = null
                if (!current(token)) return@withLock
                if (policy == null) {
                    status("waitingForNetwork", detail)
                    return@withLock
                }
                status("debouncing", "物理网络正在稳定；当前保护接口保留")
                delay(1500)
                runPolicy(policy, token)
            }
        }
    }

    private fun current(token: Long) = !closed.get() && generation.get() == token
    fun accepts(token: Long) = !closed.get() && activeRun == token

    @Synchronized
    private fun remember(code: String) {
        if (firstFailure.isEmpty()) firstFailure = code
        currentFailure = code
    }

    @Synchronized
    private fun status(state: String, detail: String, attempt: Int = 0, nextRetryAt: Long = 0) {
        if (closed.get() && state != "stopped") return
        if (state in setOf("starting", "running", "stopped")) currentFailure = ""
        CoreStatus.recovery(state, detail, firstFailure, attempt, intent.enabled, owner, nextRetryAt, failure = currentFailure)
        waitingForUnlock = state == "waitingForUnlock"
        publish(detail, pendingAuthentication)
    }

    private suspend fun runPolicy(policy: PhysicalNetwork, token: Long) {
        val backoff = longArrayOf(1000, 2000, 4000, 8000, 15000, 30000)
        var retry = 0
        while (current(token)) {
            coroutineContext.ensureActive()
            if (!context.getSystemService(UserManager::class.java).isUserUnlocked ||
                context.getSystemService(KeyguardManager::class.java).isDeviceLocked) {
                status("waitingForUnlock", "等待设备解锁后恢复；当前接口保留")
                awaitCancellation()
            }
            if (retry > 0) {
                val waitMS = backoff[retry - 1] + Random.nextLong(0, 251)
                status("backoff", "正在等待第 $retry 次核心恢复；当前接口保留", retry, System.currentTimeMillis() + waitMS)
                delay(waitMS)
            }
            val failed = CompletableDeferred<String>()
            var started = false
            var owned: CoreController? = null
            val code = try {
                val run = runs.incrementAndGet()
                activeRun = run
                guards.retire()
                status("starting", "正在恢复核心和历史保护", retry)
                owned = CoreController(context, host, guards, intent, establish = { plan ->
                    requireCore(current(token) && plan.networkEpoch == policy.epoch, "stale")
                    establish(plan, run)
                }, authenticationChanged = { count ->
                    pendingAuthentication = count
                    publish(if (count > 0) "有 $count 项认证待处理；请打开应用" else "核心运行中", count)
                }, failed = { failed.complete(it) })
                controller = owned
                owned.start(policy)
                coroutineContext.ensureActive()
                requireCore(current(token), "stale")
                started = true
                retry = 0
                status("running", "核心运行中；接管启用后自动同步资源，认证待办请在界面处理")
                failed.await()
            } catch (failure: CancellationException) {
                throw failure
            } catch (failure: Throwable) {
                (failure as? CoreFailure)?.code ?: "core_start_failed"
            } finally {
                if (!closed.get()) owned?.abort()
                runCatching { owned?.close() }
                if (controller === owned) controller = null
            }
            if (!current(token)) return
            remember(code)
            if (code == "storage_locked") {
                status("waitingForUnlock", "存储已锁定，等待设备解锁；旧密文与当前接口保留")
                awaitCancellation()
            }
            if (started) {
                val allowed = synchronized(this) {
                    val now = SystemClock.elapsedRealtime()
                    while (crashes.isNotEmpty() && now - crashes.first() > 300000) crashes.removeFirst()
                    crashes.addLast(now)
                    crashes.size <= 3
                }
                if (!allowed) {
                    status("failedProtected", "五分钟内核心恢复已达三次；接口保留，请显式重试")
                    return
                }
            }
            val retryable = started || code in setOf("timeout", "startup_timeout", "core_eof", "core_closed",
                "core_read_failed", "core_write_failed", "previous_core_stopping", "core_not_reaped")
            if (!retryable || retry >= backoff.size) {
                status("failedProtected", "恢复等待：$code；当前接口保留，请处理后重试", retry)
                return
            }
            retry++
        }
    }

    fun abort() {
        beginShutdown()
        controller?.abort()
    }

    fun beginShutdown() {
        closed.set(true)
        generation.incrementAndGet()
        activeRun = 0
        observation?.cancel()
        work?.cancel()
        controller?.quiesce()
    }

    override fun close() {
        beginShutdown()
        // The Service invokes close on IO. No shared secret store can be
        // cleared while an old core still holds it under the ownership mutex.
        kotlinx.coroutines.runBlocking {
            ownership.withLock {
                runCatching { controller?.close() }
                controller = null
                host.close()
                runCatching { guards.retire() }
            }
        }
        lifetime.cancel()
        status("stopped", "VPN 服务已停止")
    }
}
