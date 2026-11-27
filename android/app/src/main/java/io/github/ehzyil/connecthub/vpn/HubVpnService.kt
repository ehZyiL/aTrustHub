package io.github.ehzyil.connecthub.vpn

import android.app.Notification
import android.app.NotificationChannel
import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import android.content.pm.ServiceInfo
import android.net.VpnService
import android.os.Build
import android.os.ParcelFileDescriptor
import io.github.ehzyil.connecthub.MainActivity
import io.github.ehzyil.connecthub.core.ProbeProcess
import io.github.ehzyil.connecthub.core.ProbeStatus
import io.github.ehzyil.connecthub.core.probeWorkerEOF
import io.github.ehzyil.connecthub.core.CoreController
import io.github.ehzyil.connecthub.core.requireCore
import io.github.ehzyil.connecthub.network.UnderlayMonitor
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.launch
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.withTimeout
import java.util.concurrent.atomic.AtomicLong

class HubVpnService : VpnService() {
    private val scope = CoroutineScope(SupervisorJob() + Dispatchers.IO)
    private var job: Job? = null
    private var tun: ParcelFileDescriptor? = null
    private var probe: ProbeProcess? = null
    private var core: CoreController? = null
    private var monitor: UnderlayMonitor? = null
    private var networkJob: Job? = null
    private var lastTUNepoch = 0L
    @Volatile private var resourceRoutes = 0
    private val resourceLock = Any()
    private val epoch = AtomicLong()
    @Volatile private var failure: String? = null

    override fun onStartCommand(intent: Intent?, flags: Int, startId: Int): Int {
        if (intent?.action == STOP) {
            requestShutdown()
            stopSelf()
            return START_NOT_STICKY
        }
        startNotification()
        if (intent?.action != START && intent?.action != START_CORE) {
            ProbeStatus.publish(false, "系统 VPN 入口已到达；自动恢复将在 A3 接入")
            stopSelf()
            return START_NOT_STICKY
        }
        if (job?.isActive == true || tun != null) return START_NOT_STICKY
        val current = epoch.incrementAndGet()
        failure = null
        if (intent.action == START_CORE) {
            job = scope.launch { startCore(current) }
            return START_NOT_STICKY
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

    private suspend fun startCore(current: Long) {
        var controller: CoreController? = null
        try {
            val resources = synchronized(resourceLock) {
                if (epoch.get() != current) throw CancellationException("应用核心已停止")
                // This remains a documentation-network interface until W08.
                // Establish the UID exclusion before asserting it to Go.
                tun = Builder().setSession("Connect Hub 核心调试").setMtu(1400)
                    .setBlocking(false).addAddress("192.0.2.1", 32)
                    .addRoute("198.51.100.0", 24).addDisallowedApplication(packageName).establish()
                    ?: error("VPN permission revoked")
                val owned = CoreController(this, establish = { plan ->
                    synchronized(resourceLock) {
                        requireCore(epoch.get() == current && tun != null, "core_stopped")
                        requireCore(plan.tunEpoch > lastTUNepoch && plan.expiresAt > System.currentTimeMillis(), "stale")
                        val builder = Builder().setSession("Connect Hub IPv4 资源接管").setMtu(plan.mtu)
                            .setBlocking(false).addAddress(plan.address, plan.addressPrefix).addDnsServer(plan.dnsServer)
                        val applications = plan.applications.validate(packageName)
                        if (applications.mode == "include") {
                            for (name in applications.packages) builder.addAllowedApplication(name)
                        } else {
                            builder.addDisallowedApplication(packageName)
                            if (applications.mode == "exclude") for (name in applications.packages) builder.addDisallowedApplication(name)
                        }
                        for ((address, prefix) in plan.routes) builder.addRoute(address, prefix)
                        val created = builder.establish() ?: throw IllegalStateException("VPN permission revoked")
                        // Establish already deactivates the previous interface.
                        // From here onward retain the NEW original, including
                        // fd delivery or core commit failure.
                        val previous = tun
                        tun = created
                        lastTUNepoch = plan.tunEpoch
                        resourceRoutes = plan.routes.size
                        runCatching { previous?.close() }
                        ProbeStatus.publish(true, "已建立 ${plan.routes.size} 条 IPv4 资源保护路由；正在确认数据面")
                        created
                    }
                }) { code ->
                    if (epoch.get() == current) ProbeStatus.publish(true,
                        "核心已停止：$code；${if (resourceRoutes > 0) "资源保护" else "测试网段"}接口仍保留，请停止后重新启动")
                }
                controller = owned
                core = owned
                val watcher = UnderlayMonitor(this)
                monitor = watcher
                owned to watcher
            }
            val (owned, watcher) = resources
            val policy = withTimeout(15000) { watcher.state.first { it.policy != null }.policy!! }
            if (epoch.get() != current) throw CancellationException("应用核心已停止")
            networkJob = scope.launch {
                watcher.state.collect { state ->
                    if (state.policy != policy) {
                        owned.fail("network_changed")
                        owned.abort()
                    }
                }
            }
            owned.start(policy)
            if (epoch.get() == current) ProbeStatus.publish(true, "应用核心已启动；可手动接管已知 IPv4 资源")
        } catch (failure: Throwable) {
            if (failure is CancellationException && epoch.get() != current) return
            if (epoch.get() != current) return
            controller?.fail("core_start_failed")
            controller?.abort()
            // A core failure retains the service-owned interface. It protects
            // only the test range at this stage, never business resources.
            ProbeStatus.publish(true, "核心启动失败；${monitor?.state?.value?.detail ?: "系统 VPN 或进程不可用"}，请停止后重新启动")
        }
    }

    private fun startNotification() {
        val manager = getSystemService(NotificationManager::class.java)
        manager.createNotificationChannel(NotificationChannel(CHANNEL, "VPN 连接", NotificationManager.IMPORTANCE_LOW))
        val open = PendingIntent.getActivity(this, 0, Intent(this, MainActivity::class.java), PendingIntent.FLAG_IMMUTABLE)
        val stop = PendingIntent.getService(this, 1, Intent(this, HubVpnService::class.java).setAction(STOP), PendingIntent.FLAG_IMMUTABLE)
        val notification = Notification.Builder(this, CHANNEL)
            .setSmallIcon(android.R.drawable.stat_sys_warning)
            .setContentTitle("Connect Hub 调试服务")
            .setContentText("核心或平台探针运行中；从界面查看接管状态")
            .setContentIntent(open).setOngoing(true)
            .addAction(Notification.Action.Builder(null, "停止", stop).build()).build()
        if (Build.VERSION.SDK_INT >= 34) startForeground(1, notification, ServiceInfo.FOREGROUND_SERVICE_TYPE_SPECIAL_USE)
        else startForeground(1, notification)
    }

    private fun requestShutdown() {
        epoch.incrementAndGet()
        job?.cancel()
        networkJob?.cancel()
        val released = synchronized(resourceLock) {
            val previous = probe
            val previousCore = core
            probe = null
            core = null
            runCatching { monitor?.close() }
            monitor = null
            runCatching { tun?.close() }
            tun = null
            resourceRoutes = 0
            lastTUNepoch = 0
            previous to previousCore
        }
        released.first?.abort()
        // Waiting for a child belongs on IO, including during onDestroy.
        CoroutineScope(Dispatchers.IO).launch {
            runCatching { released.first?.close() }
            runCatching { released.second?.close() }
        }
        ProbeStatus.publish(false, failure ?: "调试服务已停止")
    }

    override fun onRevoke() {
        requestShutdown()
        stopSelf()
        super.onRevoke()
    }

    override fun onDestroy() {
        requestShutdown()
        scope.cancel()
        super.onDestroy()
    }

    companion object {
        const val START = "io.github.ehzyil.connecthub.PROBE_START"
        const val START_CORE = "io.github.ehzyil.connecthub.CORE_START"
        const val STOP = "io.github.ehzyil.connecthub.PROBE_STOP"
        private const val CHANNEL = "vpn"
    }
}
