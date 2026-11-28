package io.github.ehzyil.connecthub.vpn

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.BroadcastReceiver
import android.content.Context
import android.content.IntentFilter
import android.content.pm.ServiceInfo
import android.net.VpnService
import android.os.Build
import android.os.ParcelFileDescriptor
import io.github.ehzyil.connecthub.MainActivity
import io.github.ehzyil.connecthub.R
import io.github.ehzyil.connecthub.core.ProbeProcess
import io.github.ehzyil.connecthub.core.ProbeStatus
import io.github.ehzyil.connecthub.core.probeWorkerEOF
import io.github.ehzyil.connecthub.core.CoreFailure
import io.github.ehzyil.connecthub.core.NativeReceipt
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.ProtectedInterface
import io.github.ehzyil.connecthub.core.requireCore
import io.github.ehzyil.connecthub.network.UnderlayMonitor
import io.github.ehzyil.connecthub.recovery.RecoveryCoordinator
import io.github.ehzyil.connecthub.recovery.RecoveryIntent
import androidx.core.content.ContextCompat
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.CancellationException
import java.util.concurrent.atomic.AtomicLong

class HubVpnService : VpnService() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private var job: Job? = null
    private var tun: ParcelFileDescriptor? = null
    private var probe: ProbeProcess? = null
    @Volatile private var recovery: RecoveryCoordinator? = null
    private var recoveryIntent: RecoveryIntent? = null
    private var monitor: UnderlayMonitor? = null
    private var lastTUNepoch = 0L
    private var lastController = 0L
    @Volatile private var resourceRoutes = 0
    private val resourceLock = Any()
    private val epoch = AtomicLong()
    @Volatile private var failure: String? = null
    @Volatile private var foregroundStarted = false
    private val notificationLock = Any()
    private var notificationKey = ""
    private val unlocked = object : BroadcastReceiver() {
        override fun onReceive(context: Context, intent: Intent) {
            if (intent.action == Intent.ACTION_USER_UNLOCKED || intent.action == Intent.ACTION_USER_PRESENT) recovery?.onUnlocked()
        }
    }

    override fun onCreate() {
        super.onCreate()
        ContextCompat.registerReceiver(this, unlocked, IntentFilter().apply {
            addAction(Intent.ACTION_USER_UNLOCKED)
            addAction(Intent.ACTION_USER_PRESENT)
        }, ContextCompat.RECEIVER_NOT_EXPORTED)
        scope.launch {
            CoreStatus.state.collect { if (foregroundStarted) startNotification() }
        }
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == STOP) {
            requestShutdown(clearIntent = true)
            stopSelf()
            return START_NOT_STICKY
        }
        if (intent?.action == DISCONNECT || intent?.action == RECONNECT) {
            val state = CoreStatus.state.value
            val point = state.points.firstOrNull { it.id == intent.getStringExtra(POINT_ID) }
            if (foregroundStarted && recovery != null && state.ready && point != null) {
                if (intent.action == DISCONNECT) CoreStatus.disconnect(point.id)
                else if (state.captureConfigured && point.passwordAvailable && point.state !in setOf("online", "connecting", "authenticating", "reconnecting")) {
                    CoreStatus.connect(point.id, "", "", point.saveCredentials, point.saveSessions)
                }
            }
            if (!foregroundStarted) stopSelf(startId)
            return if (foregroundStarted) START_STICKY else START_NOT_STICKY
        }
        if (intent?.action == RETRY) {
            recovery?.let { it.retry(); return START_STICKY }
        }
        val systemEntry = intent?.action == null || intent.action == SERVICE_INTERFACE
        if (intent?.action != START && intent?.action != START_CORE && intent?.action != RETRY && !systemEntry) {
            if (!foregroundStarted) stopSelf(startId)
            return if (foregroundStarted) START_STICKY else START_NOT_STICKY
        }
        startNotification(initial = true)
        if (job?.isActive == true || recovery != null || tun != null) return START_STICKY
        val current = epoch.incrementAndGet()
        failure = null
        if (systemEntry || intent?.action == START_CORE || intent?.action == RETRY) {
            job = scope.launch { startCore(current, systemEntry) }
            return START_STICKY
        }
        job = scope.launch {
            ProbeStatus.publish(true, "正在验证已安装的 Go 进程")
            runCatching {
                NativeReceipt.verify(this@HubVpnService)
                val process = ProbeProcess(applicationInfo.nativeLibraryDir)
                synchronized(resourceLock) {
                    if (epoch.get() != current) {
                        process.abort()
                        process.close()
                        throw CancellationException("平台探针已停止")
                    }
                    probe = process
                }
                ProbeStatus.record(process.describe())
                process.command("ping")
                ProbeStatus.record("Go 控制管道 ping 通过")
                probeWorkerEOF(applicationInfo.nativeLibraryDir)
                ProbeStatus.record("Worker 安装后 exec / EOF 退出通过（未登录）")
                // Only documentation test networks are captured by this probe.
                // It does not claim to provide usable gateway connectivity.
                val nextTun = synchronized(resourceLock) {
                    if (epoch.get() != current) {
                        throw CancellationException("平台探针已停止")
                    }
                    val created = Builder().setSession("Connect Hub 平台探针").setMtu(1400)
                        .setBlocking(false).addAddress("192.0.2.1", 32)
                        .addRoute("198.51.100.0", 24)
                        .addDisallowedApplication(packageName).establish()
                        ?: throw CoreFailure("permission_revoked")
                    tun = created
                    created
                }
                process.probeTUN(nextTun, current)
                synchronized(resourceLock) {
                    if (epoch.get() != current) throw CancellationException("平台探针已停止")
                    ProbeStatus.record("TUN fd 复制、非阻塞读取及 Close 唤醒通过；Service 保留原始 fd")
                    ProbeStatus.publish(true, "平台探针运行中；仅捕获测试网段")
                }
            }.onFailure {
                if (it is CancellationException || epoch.get() != current) return@onFailure
                val code = (it as? CoreFailure)?.code ?: "probe_failed"
                CoreStatus.recordDiagnostic("platform.probe", code)
                failure = "平台探针失败：$code；请在诊断中查看"
                requestShutdown()
                stopSelf()
            }
        }
        return START_NOT_STICKY
    }

    private fun establishProtection(plan: ProtectedInterface?, current: Long): ParcelFileDescriptor = synchronized(resourceLock) {
        requireCore(epoch.get() == current, "core_stopped")
        val builder = Builder().setSession("Connect Hub IPv4 保护").setMtu(1400).setBlocking(false)
        if (plan == null) {
            builder.addAddress("192.0.2.1", 32).addRoute("198.51.100.0", 24).addDisallowedApplication(packageName)
        } else {
            builder.addAddress(plan.address, 32).addDnsServer(plan.dnsServer)
            val selection = plan.applications.validate(packageName)
            if (selection.mode == "include") for (name in selection.packages) builder.addAllowedApplication(name)
            else {
                builder.addDisallowedApplication(packageName)
                if (selection.mode == "exclude") for (name in selection.packages) builder.addDisallowedApplication(name)
            }
            for ((address, prefix) in plan.routes) builder.addRoute(address, prefix)
        }
        val created = builder.establish() ?: throw CoreFailure("permission_revoked")
        val previous = tun
        tun = created
        resourceRoutes = plan?.routes?.size ?: 0
        runCatching { previous?.close() }
        created
    }

    private fun startCore(current: Long, restoreOnly: Boolean) {
        try {
            val saved = RecoveryIntent(this)
            if (restoreOnly && !saved.enabled) {
                ProbeStatus.publish(false, "系统入口未找到已启用的恢复意图；请手动启动")
                stopSelf()
                return
            }
            synchronized(resourceLock) {
                if (epoch.get() != current) throw CancellationException("应用核心已停止")
                recoveryIntent = saved
                val watcher = UnderlayMonitor(this)
                monitor = watcher
                val coordinator = RecoveryCoordinator(this, watcher, saved,
                    restoreProtection = { protection -> establishProtection(protection, current) }, establish = { plan, token ->
                    synchronized(resourceLock) {
                        requireCore(epoch.get() == current && tun != null && recovery?.accepts(token) == true, "core_stopped")
                        if (lastController != token) { lastController = token; lastTUNepoch = 0 }
                        requireCore(plan.tunEpoch > lastTUNepoch && plan.expiresAt > System.currentTimeMillis(), "stale")
                        val created = establishProtection(plan.protection(), current)
                        lastTUNepoch = plan.tunEpoch
                        ProbeStatus.publish(true, "已建立 ${plan.routes.size} 条 IPv4 资源保护路由；正在确认数据面")
                        created
                    }
                }, publish = { detail, pending ->
                    if (epoch.get() == current) {
                        ProbeStatus.publish(true, detail)
                        startNotification(if (pending > 0) "有 $pending 项认证待处理，请打开应用" else detail)
                    }
                })
                recovery = coordinator
                coordinator.start()
            }
        } catch (failure: Throwable) {
            if (epoch.get() != current) return
            val code = (failure as? CoreFailure)?.code ?: "host_start_failed"
            recovery?.abort()
            CoreStatus.recovery("failedProtected", "宿主启动失败：$code；请处理后重新启动", code, 0, recoveryIntent?.enabled == true)
            ProbeStatus.publish(tun != null, "宿主启动失败：$code；${if (tun != null) "原接口保留" else "尚无接口保护"}")
        }
    }

    private fun notificationText(state: CoreSnapshot, fallback: String): String = when {
        state.authentication.isNotEmpty() -> "等待身份验证，打开应用继续"
        state.recoveryState == "waitingForUnlock" -> "等待解锁手机以恢复连接"
        state.recoveryState == "waitingForNetwork" -> "等待可用的 Wi-Fi 或移动网络"
        state.recoveryState == "backoff" -> "连接中断，正在等待重试"
        state.recoveryState == "failedProtected" -> "连接恢复需要处理，打开应用重试"
        state.active && !state.ready -> "正在准备连接"
        state.points.any { it.state == "online" } && state.tunState == "running" -> "内网接管已启用 · ${state.points.count { it.state == "online" }} 个网关在线"
        state.points.any { it.state == "online" } -> "网关已连接，内网接管需要处理"
        state.points.any { it.state in setOf("connecting", "authenticating", "reconnecting") } -> "正在连接网关"
        state.ready -> "尚未连接网关，打开应用选择接入点"
        else -> fallback
    }

    private fun startNotification(detail: String = "正在准备连接", initial: Boolean = false) = synchronized(notificationLock) {
        if (!initial && !foregroundStarted) return@synchronized
        val state = CoreStatus.state.value
        val key = "${state.ready}/${state.recoveryState}/${state.tunState}/${state.authentication.size}/${state.captureConfigured}/" +
            state.points.joinToString { "${it.id}:${it.state}:${it.hasError}:${it.passwordAvailable}" } + notificationText(state, detail)
        if (foregroundStarted && notificationKey == key) return@synchronized
        val manager = getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(NotificationChannel(CHANNEL, "VPN 连接", NotificationManager.IMPORTANCE_LOW))
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java).addFlags(Intent.FLAG_ACTIVITY_SINGLE_TOP), PendingIntent.FLAG_IMMUTABLE)
        val stop = PendingIntent.getService(this, 1, Intent(this, HubVpnService::class.java).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)
        val builder = Notification.Builder(this, CHANNEL)
            .setSmallIcon(R.drawable.ic_vpn_status)
            .setContentTitle("Connect Hub VPN")
            .setContentText(notificationText(state, detail))
            .setContentIntent(open).setOngoing(true)
            .setOnlyAlertOnce(true)
        if (state.authentication.isNotEmpty()) builder.addAction(Notification.Action.Builder(null, "继续验证", open).build())
        else if (state.points.count { it.state == "online" } == 1) {
            val id = state.points.first { it.state == "online" }.id
            val disconnect = PendingIntent.getService(this, 2, Intent(this, HubVpnService::class.java).setAction(DISCONNECT).putExtra(POINT_ID, id),
                PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
            builder.addAction(Notification.Action.Builder(null, "断开连接", disconnect).build())
        } else if (state.ready && state.captureConfigured && state.points.none { it.state in setOf("online", "connecting", "authenticating", "reconnecting") }) {
            val point = state.points.firstOrNull { it.passwordAvailable }
            if (point != null) {
                val reconnect = PendingIntent.getService(this, 3, Intent(this, HubVpnService::class.java).setAction(RECONNECT).putExtra(POINT_ID, point.id),
                    PendingIntent.FLAG_IMMUTABLE or PendingIntent.FLAG_UPDATE_CURRENT)
                builder.addAction(Notification.Action.Builder(null, "重新连接", reconnect).build())
            }
        } else if (state.recoveryState == "failedProtected") {
            val retry = PendingIntent.getService(this, 4, Intent(this, HubVpnService::class.java).setAction(RETRY), PendingIntent.FLAG_IMMUTABLE)
            builder.addAction(Notification.Action.Builder(null, "重试恢复", retry).build())
        }
        val notification = builder.addAction(Notification.Action.Builder(null, "停止全部", stop).build()).build()
        if (foregroundStarted) manager.notify(1, notification)
        else {
            if (Build.VERSION.SDK_INT >= 34) startForeground(1, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
            else startForeground(1, notification)
            foregroundStarted = true
        }
        notificationKey = key
    }

    private fun requestShutdown(clearIntent: Boolean = false) {
        synchronized(notificationLock) {
            foregroundStarted = false
            notificationKey = ""
            stopForeground(STOP_FOREGROUND_REMOVE)
        }
        epoch.incrementAndGet()
        job?.cancel()
        val released = synchronized(resourceLock) {
            val previous = probe
            val previousCore = recovery
            probe = null
            recovery = null
            runCatching { monitor?.close() }
            monitor = null
            runCatching { tun?.close() }
            tun = null
            resourceRoutes = 0
            lastTUNepoch = 0
            lastController = 0
            previous to previousCore
        }
        released.first?.abort()
        released.second?.beginShutdown()
        val saved = recoveryIntent
        if (clearIntent) saved?.freeze()
        // Waiting for a child belongs on IO, including during onDestroy.
        CoroutineScope(Dispatchers.IO).launch {
            runCatching { released.first?.close() }
            runCatching { released.second?.close() }
            if (clearIntent) runCatching { (saved ?: RecoveryIntent(this@HubVpnService)).stop() }.onFailure {
                ProbeStatus.publish(false, "服务已停止，但恢复意图清理失败；请再次停止或清除应用数据")
            }
        }
        ProbeStatus.publish(false, failure ?: "调试服务已停止")
    }

    override fun onRevoke() {
        requestShutdown(clearIntent = true)
        stopSelf()
        super.onRevoke()
    }

    override fun onDestroy() {
        requestShutdown()
        scope.cancel()
        unregisterReceiver(unlocked)
        super.onDestroy()
    }

    companion object {
        const val START = "io.github.ehzyil.connecthub.PROBE_START"
        const val START_CORE = "io.github.ehzyil.connecthub.CORE_START"
        const val STOP = "io.github.ehzyil.connecthub.PROBE_STOP"
        const val RETRY = "io.github.ehzyil.connecthub.CORE_RETRY"
        private const val DISCONNECT = "io.github.ehzyil.connecthub.DISCONNECT"
        private const val RECONNECT = "io.github.ehzyil.connecthub.RECONNECT"
        private const val POINT_ID = "pointId"
        private const val CHANNEL = "vpn"
    }
}
