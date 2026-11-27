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
import io.github.ehzyil.connecthub.core.ProbeProcess
import io.github.ehzyil.connecthub.core.ProbeStatus
import io.github.ehzyil.connecthub.core.probeWorkerEOF
import io.github.ehzyil.connecthub.core.CoreFailure
import io.github.ehzyil.connecthub.core.CoreStatus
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
    private var recovery: RecoveryCoordinator? = null
    private var recoveryIntent: RecoveryIntent? = null
    private var monitor: UnderlayMonitor? = null
    private var lastTUNepoch = 0L
    private var lastController = 0L
    @Volatile private var resourceRoutes = 0
    private val resourceLock = Any()
    private val epoch = AtomicLong()
    @Volatile private var failure: String? = null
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
    }

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == STOP) {
            requestShutdown(clearIntent = true)
            stopSelf()
            return START_NOT_STICKY
        }
        startNotification()
        if (intent?.action == RETRY) {
            recovery?.retry()
            return START_STICKY
        }
        val systemEntry = intent?.action == null || intent.action == SERVICE_INTERFACE
        if (intent?.action != START && intent?.action != START_CORE && !systemEntry) {
            stopSelf()
            return START_NOT_STICKY
        }
        if (job?.isActive == true || recovery != null || tun != null) return START_STICKY
        val current = epoch.incrementAndGet()
        failure = null
        if (systemEntry || intent?.action == START_CORE) {
            job = scope.launch { startCore(current, systemEntry) }
            return START_STICKY
        }
        job = scope.launch {
            ProbeStatus.publish(true, "正在验证已安装的 Go 进程")
            runCatching {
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
                        ?: error("VPN 授权已撤销")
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
                failure = "平台探针失败：${it.javaClass.simpleName}：${it.message}"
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

    private fun startNotification(detail: String = "核心或平台探针运行中；从界面查看接管状态") {
        val manager = getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(NotificationChannel(CHANNEL, "VPN 连接", NotificationManager.IMPORTANCE_LOW))
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val stop = PendingIntent.getService(this, 1, Intent(this, HubVpnService::class.java).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)
        val notification = Notification.Builder(this, CHANNEL)
            .setSmallIcon(android.R.drawable.stat_sys_warning)
            .setContentTitle("Connect Hub VPN")
            .setContentText(detail)
            .setContentIntent(open).setOngoing(true)
            .addAction(Notification.Action.Builder(null, "停止", stop).build()).build()
        if (Build.VERSION.SDK_INT >= 34) startForeground(1, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        else startForeground(1, notification)
    }

    private fun requestShutdown(clearIntent: Boolean = false) {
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
        private const val CHANNEL = "vpn"
    }
}
