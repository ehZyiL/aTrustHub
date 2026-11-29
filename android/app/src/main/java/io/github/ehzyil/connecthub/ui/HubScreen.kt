package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.foundation.lazy.items
import androidx.compose.foundation.lazy.rememberLazyListState
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Home
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Share
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.ExperimentalMaterial3Api
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.LinearProgressIndicator
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.NavigationBar
import androidx.compose.material3.NavigationBarItem
import androidx.compose.material3.NavigationBarItemDefaults
import androidx.compose.material3.Scaffold
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.material3.TopAppBar
import androidx.compose.material3.TopAppBarDefaults
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.rememberCoroutineScope
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.saveable.rememberSaveableStateHolder
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.CredentialUpdate
import io.github.ehzyil.connecthub.core.PointStatus
import io.github.ehzyil.connecthub.core.ProbeSnapshot
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import org.json.JSONObject
import java.io.File

private enum class Destination(val label: String, val icon: ImageVector) {
    Points("连接", Icons.Default.Home), Services("内网服务", Icons.Default.Share), Settings("设置", Icons.Default.Settings),
}

@OptIn(ExperimentalMaterial3Api::class)
@Composable
internal fun HubScreen(state: CoreSnapshot, probe: ProbeSnapshot, start: () -> Unit, stop: () -> Unit, retry: () -> Unit,
              startProbe: () -> Unit, notifications: (() -> Unit)?,
              savePoint: (String, String, CredentialUpdate) -> String = { point, address, credentials -> CoreStatus.savePoint(point, address, credentials) },
              connectPoint: (PointStatus, Boolean) -> Unit = { point, confirmed ->
                  CoreStatus.connect(point.id, "", "", point.saveCredentials, point.saveSessions, confirmCapture = confirmed)
              }, darkTheme: Boolean = true, changeTheme: ((Boolean) -> Boolean)? = null) {
    val context = LocalContext.current
    val library = remember { SiteStore(context) }
    val scope = rememberCoroutineScope()
    var sites by remember { mutableStateOf(emptyList<SavedSite>()) }
    var sitesLoaded by remember { mutableStateOf(false) }
    var siteReadFailure by remember { mutableStateOf(false) }
    var siteReadAttempt by remember { mutableIntStateOf(0) }
    var siteWrite by remember { mutableStateOf(false) }
    var localFailure by remember { mutableStateOf("") }
    var pinned by remember { mutableStateOf(library.pinnedPoint()) }
    var destinationName by rememberSaveable { mutableStateOf(Destination.Points.name) }
    val destination = Destination.valueOf(destinationName)
    val pointsScroll = rememberLazyListState()
    val servicesScroll = rememberLazyListState()
    val settingsScroll = rememberLazyListState()
    val pages = rememberSaveableStateHolder()
    var editingID by rememberSaveable { mutableStateOf<String?>(null) }
    var certificateRepairID by rememberSaveable { mutableStateOf<String?>(null) }
    var editing by rememberSaveable { mutableStateOf(false) }
    var connectAfterEditing by rememberSaveable { mutableStateOf(false) }
    var confirmConnection by rememberSaveable { mutableStateOf<String?>(null) }
    var pendingAction by rememberSaveable { mutableStateOf("") }
    var pendingCredentialsConfirmed by rememberSaveable { mutableStateOf(false) }
    var deleting by remember { mutableStateOf<PointStatus?>(null) }
    var deleteOperation by remember { mutableStateOf("") }
    val deleteResult = state.operations.firstOrNull { it.id == deleteOperation }
    var resourcePoint by rememberSaveable { mutableStateOf<String?>(null) }
    var captureOpen by rememberSaveable { mutableStateOf(false) }
    var shareOpen by rememberSaveable { mutableStateOf(false) }
    var relayImportOpen by rememberSaveable { mutableStateOf(false) }
    var relayDiscoveryOpen by rememberSaveable { mutableStateOf(false) }
    var relayNotice by remember { mutableStateOf("") }
    var sharePointID by rememberSaveable { mutableStateOf("") }
    var openingURL by remember { mutableStateOf<String?>(null) }
    var openingSite by rememberSaveable { mutableStateOf<String?>(null) }
    var entryStarted by rememberSaveable { mutableStateOf(false) }
    var explicitlyStopped by rememberSaveable { mutableStateOf(false) }
    var previews by remember { mutableStateOf(emptyList<PointStatus>()) }
    var previewFailure by remember { mutableStateOf(false) }
    val enabled = state.ready && !state.busy
    LaunchedEffect(Unit) {
        if (state.ready || state.config.isNotEmpty()) return@LaunchedEffect
        runCatching { withContext(Dispatchers.IO) { readPointPreviews(File(context.noBackupFilesDir, "app-core/config.json")) } }
            .onSuccess { previews = it }
            .onFailure { previewFailure = true }
    }
    LaunchedEffect(Unit) {
        if (!entryStarted) {
            entryStarted = true
            if (!state.active && !probe.running) start()
        }
    }
    val configuration = remember(state.config) {
        runCatching {
            val points = JSONObject(state.config).optJSONArray("points")
            (0 until (points?.length() ?: 0)).map { points!!.getJSONObject(it) }.associateBy { it.getString("id") }
        }.getOrDefault(emptyMap())
    }
    val displayed = when {
        state.points.isNotEmpty() -> state.points
        configuration.isNotEmpty() -> configuration.values.map {
            PointStatus(it.getString("id"), it.optString("name"), it.optString("protocol"), "offline", 0, "", false)
        }
        state.ready -> emptyList()
        else -> previews
    }
    val sorted = displayed.sortedBy { if (it.id == pinned) 0 else 1 }
    fun connect(point: PointStatus, credentialsConfirmed: Boolean = false) {
        if (!state.ready) { pendingAction = point.id; pendingCredentialsConfirmed = credentialsConfirmed; start(); return }
        val auth = configuration[point.id]?.optString("authMode", "psw").orEmpty()
        val credentialsRejected = point.hasError && isCredentialFailure(point.failureCode)
        if (point.protocol != "lan_relay" && !credentialsConfirmed && (!point.passwordAvailable || credentialsRejected) && auth !in listOf("sso", "wecom")) {
            editingID = point.id; connectAfterEditing = true; editing = true
        } else if (!state.captureConfigured) confirmConnection = point.id
        else connectPoint(point, false)
    }
    fun add() {
        if (!state.ready) { pendingAction = "add"; start() }
        else { editingID = null; connectAfterEditing = true; editing = true }
    }
    LaunchedEffect(siteReadAttempt) {
        sitesLoaded = false
        siteReadFailure = false
        runCatching { withContext(Dispatchers.IO) { library.read() } }
            .onSuccess { sites = it; sitesLoaded = true }
            .onFailure { siteReadFailure = true }
    }
    LaunchedEffect(state.ready, pendingAction) {
        if (!state.ready || pendingAction.isEmpty()) return@LaunchedEffect
        val next = pendingAction
        val confirmed = pendingCredentialsConfirmed
        pendingAction = ""
        pendingCredentialsConfirmed = false
        if (next == "add") { editingID = null; connectAfterEditing = true; editing = true }
        else state.points.firstOrNull { it.id == next }?.let { connect(it, confirmed) }
    }
    LaunchedEffect(deleteResult?.state) { if (deleteResult?.state == "accepted") deleting = null }
    fun saveSites(next: List<SavedSite>, complete: (Boolean) -> Unit = {}) {
        if (siteWrite || !sitesLoaded) {
            localFailure = if (!sitesLoaded) "网站记录尚未读取成功，原文件已保留，请先重试读取。" else "网站记录正在保存，请稍后重试。"
            complete(false)
            return
        }
        siteWrite = true
        scope.launch {
            val result = runCatching { withContext(Dispatchers.IO) { library.save(next) } }
            result.onSuccess { sites = next; localFailure = "" }.onFailure { localFailure = "网站收藏保存失败，请重试。" }
            siteWrite = false
            complete(result.isSuccess)
        }
    }
    fun open(url: String, siteID: String? = null) { openingURL = url; openingSite = siteID }
    HubBackdrop { Scaffold(
        containerColor = Color.Transparent,
        contentColor = MaterialTheme.colorScheme.onBackground,
        topBar = { TopAppBar(colors = TopAppBarDefaults.topAppBarColors(containerColor = Color.Transparent),
            title = { Text("Connect Hub", style = MaterialTheme.typography.titleMedium) }, actions = {
                if (destination == Destination.Points && state.ready && sorted.isNotEmpty()) {
                    IconButton(onClick = ::add) { Icon(Icons.Default.Add, "添加接入点") }
                }
            }) },
        bottomBar = {
            NavigationBar(containerColor = HubColors.Canvas, tonalElevation = 0.dp) { Destination.entries.forEach { item ->
                NavigationBarItem(destination == item, { destinationName = item.name }, { Icon(item.icon, null) }, label = { Text(item.label) },
                    colors = NavigationBarItemDefaults.colors(indicatorColor = HubColors.Elevated,
                        selectedIconColor = HubColors.Heading, selectedTextColor = HubColors.Heading,
                        unselectedIconColor = HubColors.Muted, unselectedTextColor = HubColors.Muted))
            } }
        },
    ) { padding ->
        // Keep each page's state outside lazy items: dynamic status rows can retain
        // both the old and new item compositions during a list update.
        pages.SaveableStateProvider(destination.name) {
            Box(Modifier.fillMaxSize().padding(padding), contentAlignment = Alignment.TopCenter) {
                LazyColumn(Modifier.widthIn(max = 760.dp).fillMaxWidth().testTag("hub-list"),
                    state = when (destination) {
                        Destination.Points -> pointsScroll
                        Destination.Services -> servicesScroll
                        Destination.Settings -> settingsScroll
                    }, verticalArrangement = Arrangement.spacedBy(16.dp),
                    contentPadding = androidx.compose.foundation.layout.PaddingValues(start = 20.dp, end = 20.dp, top = 4.dp, bottom = 28.dp)) {
                    if (state.busy || (!state.ready && !explicitlyStopped && state.preparationFailure.isEmpty() && !probe.running)) {
                        item { LinearProgressIndicator(Modifier.fillMaxWidth()) }
                    }
                    if (localFailure.isNotEmpty()) item { Text(localFailure, color = MaterialTheme.colorScheme.error) }
                    if (siteReadFailure) item {
                        Text("本机网站记录无法读取，原文件已保留。读取成功前暂停保存。", color = MaterialTheme.colorScheme.error)
                        TextButton(onClick = { siteReadAttempt++ }) { Text("重试读取网站记录") }
                    }
                    if (state.preparationFailure.isNotEmpty()) item {
                        Text(failureMessage(state.preparationFailure), color = MaterialTheme.colorScheme.error)
                        TextButton(onClick = start) { Text("重新允许连接") }
                    }
                    if (previewFailure && !state.ready && sorted.isEmpty()) item {
                        Text("暂时无法读取已保存的接入点，正在等待连接服务。原配置已保留。", color = MaterialTheme.colorScheme.error)
                    }
                    if (state.active && !state.ready && sorted.isNotEmpty()) item {
                        Text(recoveryLabel(state.recoveryState))
                        TextButton(onClick = retry) { Text("重试准备连接") }
                    }
                    when (destination) {
                        Destination.Points -> {
                            item(key = "connections-heading") {
                                PageHeading("CONNECTIONS", "你的连接", if (sorted.isEmpty()) "添加接入点，开始访问内网。" else "选择已保存的接入点，一键连接内网。")
                            }
                            if (sorted.isEmpty()) item {
                                if (state.ready) {
                                    SectionCard("连接你的私有网络", "还没有接入点，添加后即可登录并访问内网服务。") {
                                        HubButton(onClick = ::add, modifier = Modifier.fillMaxWidth()) { Text("添加接入点") }
                                    }
                                } else {
                                    SectionCard(when {
                                        explicitlyStopped -> "连接已停止"
                                        probe.running -> "平台探针正在运行"
                                        state.preparationFailure.isNotEmpty() -> "需要系统 VPN 授权"
                                        else -> "正在载入接入点"
                                    }, when {
                                        explicitlyStopped -> "已停止全部连接。已有接入点会在重新加载后显示。"
                                        probe.running -> "请先在设置中停止探针，再返回连接。"
                                        state.preparationFailure.isNotEmpty() -> "允许后将自动显示已有接入点。"
                                        state.active -> recoveryLabel(state.recoveryState)
                                        else -> "正在自动读取已有连接；首次使用时请确认 Android 的 VPN 授权。"
                                    }) {
                                        if (explicitlyStopped || (state.active && !state.ready)) TextButton(onClick = {
                                            explicitlyStopped = false
                                            retry()
                                        }) { Text(if (explicitlyStopped) "重新加载接入点" else "重试载入") }
                                    }
                                }
                            }
                            items(sorted, key = { it.id }) { point ->
                                ConnectionCard(state, point, enabled, connect = { connect(point) },
                                    edit = { editingID = point.id; certificateRepairID = null; connectAfterEditing = false; editing = true },
                                    repairCertificate = {
                                        editingID = point.id
                                        certificateRepairID = point.id
                                        connectAfterEditing = true
                                        editing = true
                                    }, delete = { deleteOperation = ""; deleting = point },
                                    capture = { captureOpen = true },
                                    share = { sharePointID = point.id; shareOpen = true },
                                    pin = {
                                        scope.launch {
                                            val id = if (pinned == point.id) "" else point.id
                                            runCatching { withContext(Dispatchers.IO) { library.pin(id) } }.onSuccess { pinned = id }
                                                .onFailure { localFailure = "常用接入点保存失败。" }
                                        }
                                    }, pinned = pinned == point.id)
                            }
                            if (state.relaySupported) item {
                                SectionCard("接收同事的分享", "粘贴同事的分享口令，把对方的网关加为接入点。") {
                                    if (relayNotice.isNotEmpty()) Text(relayNotice, color = HubColors.Muted,
                                        style = MaterialTheme.typography.bodySmall)
                                    HubButton(onClick = { relayNotice = ""; relayImportOpen = true }, enabled = state.ready,
                                        modifier = Modifier.fillMaxWidth().testTag("relay-import-open")) { Text("导入分享口令") }
                                    TextButton(onClick = { relayNotice = ""; relayDiscoveryOpen = true }, enabled = state.ready,
                                        modifier = Modifier.testTag("relay-discovery-open")) { Text("发现同事的分享") }
                                }
                            }
                            if (sites.isNotEmpty()) item {
                                SectionCard("常用网站") {
                                    sites.sortedWith(compareByDescending<SavedSite> { it.favorite }.thenByDescending { it.lastOpened }).take(8).forEach { site ->
                                        HubActionRow(site.name, site.url, onClick = { open(site.url, site.id) })
                                    }
                                    TextButton(onClick = { destinationName = Destination.Services.name }) { Text("查看全部内网服务") }
                                }
                            } else if (sorted.isNotEmpty()) item {
                                TextButton(onClick = { destinationName = Destination.Services.name }, modifier = Modifier.fillMaxWidth()) { Text("添加常用内网网站") }
                            }
                        }
                        Destination.Services -> item(key = Destination.Services.name) {
                            ServicesPage(state, sites, sitesLoaded && !siteWrite, ::saveSites, { url -> open(url) },
                                openSaved = { open(it.url, it.id) }, goConnect = { destinationName = Destination.Points.name },
                                rules = { resourcePoint = it; CoreStatus.resources(it) },
                                share = { point -> sharePointID = point; shareOpen = true })
                        }
                        Destination.Settings -> item(key = Destination.Settings.name) {
                            HubSettingsPage(state, probe, enabled, start, { explicitlyStopped = true; stop() }, retry, startProbe, notifications, darkTheme, changeTheme)
                        }
                    }
                }
            }
        }
    } }
    if (editing && state.ready && editingID?.let { configuration.containsKey(it) } != false) PointEditor(
        editingID?.let { configuration[it]?.toString() }, enabled, { editing = false; certificateRepairID = null }, save = savePoint, state = state, saved = { id, connect ->
        editing = false
        certificateRepairID = null
        if (connect) { pendingCredentialsConfirmed = true; pendingAction = id }
    }, connectOnSave = connectAfterEditing, readCertificateOnOpen = certificateRepairID == editingID)
    confirmConnection?.let { id -> state.points.firstOrNull { it.id == id }?.let { point ->
        AlertDialog(onDismissRequest = { confirmConnection = null }, title = { Text("启用内网访问") },
            text = { Text("连接后接管全部手机应用的内网访问。可以在接入点的更多菜单中调整应用范围。") },
            confirmButton = { TextButton(enabled = enabled, onClick = {
                confirmConnection = null
                connectPoint(point, true)
            }) { Text("连接") } },
            dismissButton = { TextButton(onClick = { confirmConnection = null; captureOpen = true }) { Text("设置应用范围") } })
    } }
    if (captureOpen) CapturePage(state, enabled) { captureOpen = false }
    if (shareOpen) SharePage(state, sharePointID.ifEmpty { null }, enabled && state.shareSupported) { shareOpen = false }
    if (relayImportOpen) RelayImportPage(state, state.ready) {
        relayImportOpen = false
        relayNotice = "已导入：返回列表点击“连接”。"
    }
    if (relayDiscoveryOpen) RelayDiscoveryPage(state, state.ready, { relayDiscoveryOpen = false }) {
        relayNotice = "已加入：返回列表点击“连接”。"
        CoreStatus.relayBrowseStop()
    }
    deleting?.let { point -> AlertDialog(onDismissRequest = { deleting = null }, title = { Text("删除接入点？") },
        text = { Column {
            Text("将删除「${point.name}」及保存的认证材料。")
            if (deleteResult?.state == "failed") Text(failureMessage(deleteResult.code), color = MaterialTheme.colorScheme.error)
        } },
        confirmButton = { TextButton(enabled = enabled, onClick = { deleteOperation = CoreStatus.deletePoint(point.id) }) {
            Text(if (deleteResult?.state == "pending") "正在删除…" else "删除")
        } },
        dismissButton = { TextButton(onClick = { deleting = null }) { Text("取消") } }) }
    resourcePoint?.let { id -> ResourceRulesPage(state, id, enabled) { resourcePoint = null } }
    openingURL?.let { url -> WebsiteLauncher(url, state, { openingURL = null }, opened = {
        saveSites(library.opened(sites, url, openingSite))
    }, goConnect = { destinationName = Destination.Points.name }) }
    Box(Modifier.fillMaxWidth().padding(top = 84.dp)) { AuthenticationPrompt(state) }
}
