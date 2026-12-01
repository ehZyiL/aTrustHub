package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Search
import androidx.compose.material.icons.outlined.Share
import androidx.compose.material.icons.outlined.Star
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.mutableIntStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.unit.dp
import androidx.core.net.toUri
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.ResourceRow
import io.github.ehzyil.connecthub.core.LibraryMutation
import java.util.UUID

@Composable
internal fun ServicesPage(state: CoreSnapshot, sites: List<SavedSite>, canSave: Boolean, save: (LibraryMutation, (Boolean) -> Unit) -> Unit,
                          open: (String) -> Unit, openSaved: (SavedSite) -> Unit, goConnect: () -> Unit, rules: (String) -> Unit,
                          share: (String) -> Unit = {}, openService: (String, String) -> Unit = { url, _ -> open(url) }) {
    var query by rememberSaveable { mutableStateOf("") }
    var filter by rememberSaveable { mutableStateOf("all") }
    var address by remember { mutableStateOf("") }
    var adding by rememberSaveable { mutableStateOf(false) }
    var openingAddress by rememberSaveable { mutableStateOf(false) }
    var siteMenu by remember { mutableStateOf<String?>(null) }
    var editingSiteID by rememberSaveable { mutableStateOf<String?>(null) }
    var detail by remember { mutableStateOf<Pair<String, String>?>(null) }
    var serviceLimit by remember(query, filter) { mutableIntStateOf(64) }
    var siteLimit by remember(query, filter) { mutableIntStateOf(32) }
    val online = state.points.filter { it.state == "online" }
    val signature = "${state.revision}/" + online.joinToString { "${it.id}:${it.generation}:${it.resourceVersion}" }
    var requested by remember(signature) { mutableStateOf(emptySet<String>()) }
    val pages = state.servicePages
    LaunchedEffect(signature, state.ready, state.busy, pages, requested) {
        if (state.busy || !state.ready) return@LaunchedEffect
        for (point in online) {
            val page = pages[point.id]
            val offset = if (page == null) 0 else page.next
            if (offset < 0) continue
            val key = "${point.id}:$offset"
            if (key in requested) continue
            requested = requested + key
            CoreStatus.services(point.id, offset)
            break
        }
    }
    val loaded = online.sumOf { pages[it.id]?.rows?.size ?: 0 }
    val complete = online.all { pages[it.id]?.next == -1 }
    val abbreviated = online.any { pages[it.id]?.rows.orEmpty().any { row -> row.metadataTruncated } }
    // "stale" is a revision race with a configuration write, not a broken page:
    // the core retries once, and a second stale answer only means the gateway
    // session changed under us. It must not paint a permanent red line.
    val failures = online.mapNotNull { point -> state.operations.lastOrNull { it.operation == "resources.page" && it.pointID == point.id }
        ?.takeIf { it.state == "failed" && it.code != "stale" }?.let { point.id to it.code } }
    val transient = online.any { point -> state.operations.lastOrNull { it.operation == "resources.page" && it.pointID == point.id }
        ?.let { it.state == "failed" && it.code == "stale" } == true }
    fun matches(vararg values: String) = io.github.ehzyil.connecthub.core.catalogMatches(query, *values)
    val filteredSites = sites.filter { matches(it.name, it.url, state.points.firstOrNull { point -> point.id == it.pointID }?.name.orEmpty()) &&
        (filter != "favorites" || it.favorite) && (filter != "recent" || it.hasRecent) }
        .sortedWith(if (filter == "recent") compareByDescending<SavedSite> { it.lastOpened }.thenBy { it.id }
            else compareByDescending<SavedSite> { it.favorite }.thenByDescending { it.lastOpened }.thenBy { it.name }.thenBy { it.id })
    Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
        PageHeading("WORKSPACE", "内网工作台", "常用网站与网关服务，集中在这里。")
        OutlinedTextField(query, { query = it.take(256) }, label = { Text("搜索网站、服务名称或地址") },
            leadingIcon = { Icon(Icons.Default.Search, null) },
            singleLine = true, modifier = Modifier.fillMaxWidth().testTag("service-search"))
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            listOf("all" to "全部", "favorites" to "收藏", "recent" to "最近", "enabled" to "已启用").forEach { (value, label) ->
                FilterChip(filter == value, { filter = value }, { Text(label) }, shape = CircleShape)
            }
        }
        SectionCard("收藏与最近使用") {
            if (filteredSites.isEmpty()) Text(if (sites.isEmpty()) "把常用内网网站放在这里，下次直接打开。" else "没有匹配的网站。",
                style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)
            filteredSites.take(siteLimit).forEachIndexed { index, site ->
                HubActionRow(site.name, site.url, onClick = { openSaved(site) }, icon = Icons.Outlined.Star, trailing = {
                    Box {
                        IconButton(onClick = { siteMenu = site.id }, modifier = Modifier.testTag("site-menu-${site.id}")) {
                            Icon(Icons.Default.MoreVert, "网站操作：${site.name}")
                        }
                        DropdownMenu(siteMenu == site.id, { siteMenu = null }) {
                            DropdownMenuItem({ Text(if (site.favorite) "取消收藏" else "收藏") }, {
                                siteMenu = null
                                save(LibraryMutation("site.upsert", site = site.copy(favorite = !site.favorite))) {}
                            }, enabled = canSave)
                            DropdownMenuItem({ Text("编辑网站") }, { siteMenu = null; editingSiteID = site.id; adding = true }, enabled = canSave)
                        }
                    }
                })
                if (index < filteredSites.lastIndex) HorizontalDivider(color = HubColors.Edge)
            }
            if (filteredSites.size > siteLimit) TextButton(onClick = { siteLimit += 32 }) { Text("更多网站") }
            if (sites.any { it.hasRecent }) TextButton(onClick = { save(LibraryMutation("recent.clear")) {} }, enabled = canSave) { Text("清空最近使用") }
            TextButton(onClick = { editingSiteID = null; adding = true }, enabled = canSave && sites.count { it.saved } < 1000) {
                Icon(Icons.Default.Add, null)
                Text("添加网站收藏")
            }
        }
        SectionCard("临时访问") {
            HubActionRow("打开其他网站", "输入内网地址，选择浏览器访问", onClick = { openingAddress = !openingAddress })
            if (openingAddress) {
                OutlinedTextField(address, { address = it.take(4096) }, label = { Text("内网地址") }, singleLine = true,
                    supportingText = { Text("保留 http / https 和端口；省略协议时使用 https") }, modifier = Modifier.fillMaxWidth().testTag("temporary-address"))
                HubButton(onClick = { websiteURL(address)?.let(open) }, enabled = websiteURL(address) != null,
                    modifier = Modifier.fillMaxWidth()) { Text("选择浏览器并打开") }
            }
        }
        if (state.shareSupported && online.any { it.protocol != "lan_relay" }) {
            SectionCard("局域网分享", "手机作为主机，把已登录的网关分享给同一局域网的设备。") {
                HubActionRow("分享此连接", "默认选中当前在线网关；同事用口令或配对加入", icon = Icons.Outlined.Share,
                    onClick = { share(online.firstOrNull { it.protocol != "lan_relay" }?.id.orEmpty()) })
            }
        }
        if (online.isEmpty()) SectionCard("尚未连接网关", "连接后自动载入网关发布的服务。") {
            HubButton(onClick = goConnect, modifier = Modifier.fillMaxWidth()) { Text("去连接") }
        } else {
            Text(if (complete) "网关发布 · $loaded 项服务" else "正在读取网关服务 · 已加载 $loaded 项",
                style = MaterialTheme.typography.titleSmall)
            if (!complete) Text("读取完成前，搜索结果可能不完整。", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            if (abbreviated) Text("部分长文本或服务目标仅显示摘要，搜索不包含省略的内容。", style = MaterialTheme.typography.bodySmall)
            failures.forEach { (_, code) -> Text(failureMessage(code), color = MaterialTheme.colorScheme.error) }
            if (failures.isNotEmpty() || transient || !complete) TextButton(enabled = !state.busy, onClick = { requested = emptySet() }) { Text("重试读取服务") }
            if (filter !in listOf("favorites", "recent")) {
                var remaining = serviceLimit
                var found = 0
                online.forEach { point ->
                    val rows = pages[point.id]?.rows.orEmpty().filter { row ->
                        matches(row.label, row.description, row.url, row.addresses.joinToString(" "), point.name) && (filter != "enabled" || !row.disabled)
                    }
                    found += rows.size
                    val shown = rows.take(remaining.coerceAtLeast(0))
                    remaining -= shown.size
                    SectionCard(point.name, "${rows.size} 项匹配服务") {
                        if (complete && pages[point.id]?.total == 0) Text("服务器没有发布服务。你仍可保存并打开有权访问的内网网站。")
                        shown.forEach { row ->
                            HubActionRow(row.label, "${row.type} · ${if (row.disabled) "已停用" else "已启用"}",
                                onClick = { detail = point.id to row.applicationID })
                            HorizontalDivider(color = HubColors.Edge)
                        }
                        TextButton(onClick = { rules(point.id) }, enabled = state.ready && !state.busy) { Text("网络规则与诊断") }
                    }
                }
                if (found > serviceLimit) HubButton(onClick = { serviceLimit += 64 }, modifier = Modifier.fillMaxWidth()) { Text("继续显示服务 · 剩余 ${found - serviceLimit} 项") }
                if (complete && found == 0 && query.isNotEmpty()) Text("没有匹配的服务，试试其他名称或地址。")
            }
        }
    }
    val editingSite = sites.firstOrNull { it.id == editingSiteID }
    if (adding && (editingSiteID == null || editingSite != null)) WebsiteEditor(editingSite, address, sites, state, canSave, save, { adding = false })
    detail?.let { (pointID, appID) ->
        val row = pages[pointID]?.rows?.firstOrNull { it.applicationID == appID }
        ServiceDetails(state, pointID, row, sites, canSave, save, { openService(it, pointID) }) { detail = null }
    }
}

@Composable
private fun WebsiteEditor(source: SavedSite?, suggestedURL: String, sites: List<SavedSite>, state: CoreSnapshot, enabled: Boolean,
                           save: (LibraryMutation, (Boolean) -> Unit) -> Unit, dismiss: () -> Unit) {
    var name by remember { mutableStateOf(source?.name.orEmpty()) }
    var address by remember { mutableStateOf(source?.url ?: suggestedURL) }
    var pointID by remember { mutableStateOf(source?.pointID.orEmpty()) }
    var pointRef by remember { mutableStateOf(source?.pointRef.orEmpty()) }
    var deleting by remember { mutableStateOf(false) }
    var failure by remember { mutableStateOf("") }
    var expectedRevision by remember { mutableStateOf(state.library.revision) }
    val url = websiteURL(address)
    FormPage(if (source == null) "添加内网网站" else "编辑网站", dismiss, footer = {
        HubButton(enabled = enabled && url != null && (source?.saved == true || sites.count { it.saved } < 1000), onClick = {
            val site = SavedSite(source?.id ?: UUID.randomUUID().toString(), name.trim().ifEmpty { url!!.toUri().host.orEmpty() },
                url!!, pointID, source?.favorite ?: true, source?.lastOpened ?: 0,
                pointRef = pointRef,
                siteID = if (source?.saved == true) source.siteID else "", saved = source?.saved == true)
            save(LibraryMutation("site.upsert", site = site, expectedRevision = expectedRevision)) { success ->
                if (success) dismiss() else failure = "网站保存失败，内容已保留，请重试。"
            }
        }, modifier = Modifier.fillMaxWidth()) { Text("保存网站") }
    }) {
        if (failure.isNotEmpty()) Text(failure, color = MaterialTheme.colorScheme.error)
        if (expectedRevision != state.library.revision) {
            Text("资料已经更新。载入最新内容后再编辑，避免覆盖其他操作。")
            TextButton(onClick = {
                name = source?.name.orEmpty(); address = source?.url ?: suggestedURL; pointID = source?.pointID.orEmpty(); pointRef = source?.pointRef.orEmpty()
                expectedRevision = state.library.revision; failure = ""
            }) { Text("载入最新网站资料") }
        }
        Field(name, { name = it.take(256) }, "网站名称", enabled)
        Field(address, { address = it.take(4096) }, "网站地址", enabled, "例如 http://oa.example:8080/，保留实际协议和端口", address.isNotEmpty() && url == null)
        Text("归属标签（选填）")
        if (pointID.isEmpty() && pointRef.isNotEmpty()) Text("原接入点尚未关联到本机，保存名称会保留原归属。")
        FilterChip(pointID.isEmpty() && pointRef.isEmpty(), { pointID = ""; pointRef = "" }, { Text("不指定") })
        state.points.forEach { point -> FilterChip(pointID == point.id, { pointID = point.id; pointRef = "" }, { Text(point.name) }) }
        Text("标签用于整理收藏。实际访问仍由网关授权和路由规则决定。")
        if (source?.saved == true) TextButton(onClick = { deleting = true }, enabled = enabled) { Text("删除此网站") }
        if (deleting) {
            Text("删除后将移除此网站收藏和本机最近使用记录。")
            TextButton(onClick = { save(LibraryMutation("site.delete", id = source?.siteID.orEmpty(), expectedRevision = expectedRevision)) { success ->
                if (success) dismiss() else failure = "删除失败，请重试。"
            } }, enabled = enabled) { Text("确认删除") }
        }
    }
}

@Suppress("DEPRECATION")
@Composable
private fun ServiceDetails(state: CoreSnapshot, pointID: String, row: ResourceRow?, sites: List<SavedSite>, canSave: Boolean,
                           save: (LibraryMutation, (Boolean) -> Unit) -> Unit, open: (String) -> Unit, dismiss: () -> Unit) {
    val clipboard = LocalClipboardManager.current
    var probeOperation by remember { mutableStateOf("") }
    var toggleOperation by remember { mutableStateOf("") }
    var feedback by remember { mutableStateOf("") }
    val probeResult = state.operations.firstOrNull { it.id == probeOperation }
    val toggleResult = state.operations.firstOrNull { it.id == toggleOperation }
    val probe = state.serviceProbe?.takeIf { it.pointID == pointID && it.applicationID == row?.applicationID && it.operationID == probeOperation }
    FormPage("服务详情", dismiss, footer = {
        if (row != null && row.url.isNotEmpty()) HubButton(enabled = !row.disabled && !state.busy, onClick = { open(row.url) }, modifier = Modifier.fillMaxWidth()) { Text("打开网站") }
        else TextButton(onClick = dismiss, modifier = Modifier.fillMaxWidth()) { Text("返回") }
    }) {
        if (row == null) Text("服务信息已更新，返回列表重新选择。")
        else {
            Text(row.label, style = MaterialTheme.typography.headlineSmall)
            if (feedback.isNotEmpty()) Text(feedback)
            if (toggleResult?.state == "failed") Text(failureMessage(toggleResult.code), color = MaterialTheme.colorScheme.error)
            Text(state.points.firstOrNull { it.id == pointID }?.name.orEmpty())
            Text(row.type)
            if (row.description.isNotEmpty()) Text(row.description)
            if (row.url.isNotEmpty()) {
                Text(row.url)
                TextButton(onClick = { clipboard.setText(AnnotatedString(row.url)) }) { Text("复制网站地址") }
                val saved = sites.firstOrNull { it.url == websiteURL(row.url) && it.pointID == pointID }
                TextButton(enabled = canSave && (saved?.saved == true || sites.count { it.saved } < 1000), onClick = {
                    val site = saved?.copy(name = row.label.take(256), favorite = true)
                        ?: SavedSite("", row.label.take(256), websiteURL(row.url) ?: row.url, pointID, siteID = "", saved = false)
                    save(LibraryMutation("site.upsert", site = site)) {
                        feedback = if (it) "已保存到本机收藏" else "收藏保存失败，请重试。"
                    }
                }) { Text(if (saved?.favorite == true) "已收藏 · 更新名称" else "收藏此网站") }
            }
            row.addresses.forEach { Text(it) }
            if (row.metadataTruncated) Text("此处显示有界摘要：${row.addresses.size} / ${row.addressCount} 条目标；部分文本可能省略。")
            if (row.addresses.isNotEmpty()) TextButton(onClick = { clipboard.setText(AnnotatedString(row.addresses.joinToString("\n"))); feedback = "已复制当前显示的目标" }) {
                Text(if (row.metadataTruncated) "复制已显示的目标" else "复制服务目标")
            }
            ToggleRow("允许通过隧道访问", "更改通过核心配置保存，对新连接生效。", !row.disabled, state.ready && !state.busy) {
                toggleOperation = CoreStatus.disableApplication(pointID, row.applicationID, !it)
            }
            HubButton(enabled = state.ready && !state.busy && !row.disabled, onClick = {
                probeOperation = CoreStatus.probeService(pointID, row.applicationID)
            }, modifier = Modifier.fillMaxWidth()) { Text(if (probeResult?.state == "pending") "正在检查…" else "检查服务 TCP 连接") }
            if (probeResult?.state == "failed") Text(failureMessage(probeResult.code), color = MaterialTheme.colorScheme.error)
            if (probeResult?.state == "accepted" && probe != null) {
                if (probe.targets.isEmpty()) Text("没有可直接检查的单一 TCP 目标；网段、端口范围和 UDP 服务请使用对应客户端验证。")
                probe.targets.forEach { target -> Text("${target.address} · ${if (target.connected) "TCP 已连接 · ${target.milliseconds} ms" else "未建立 TCP 连接"}") }
                Text("仅检查最多 4 个明确目标的 TCP 建连；不验证 Android 应用接管、HTTP 响应或站点登录权限。")
            }
            if (row.url.isEmpty()) Text("此服务没有发布完整网站地址，可复制目标供对应客户端使用。")
        }
    }
}
