package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.FilterChip
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.PairedDeviceStatus
import io.github.ehzyil.connecthub.core.SharePairRequestStatus
import io.github.ehzyil.connecthub.core.SharePairSnapshot
import io.github.ehzyil.connecthub.core.ShareSnapshot
import io.github.ehzyil.connecthub.core.formatShareTime
import io.github.ehzyil.connecthub.core.shareDiscoveryLabel
import io.github.ehzyil.connecthub.core.shareStateLabel
import kotlinx.coroutines.delay

@Suppress("DEPRECATION")
// SharePage is the Android host panel. It never starts a listener by itself:
// opening it only reads the snapshot, and every action goes through share.*
// commands that the core validates again.
@Composable
internal fun SharePage(state: CoreSnapshot, initialPointID: String?, enabled: Boolean, dismiss: () -> Unit) {
    val share = state.share
    val view = share.view
    val clipboard = LocalClipboardManager.current
    var pointID by rememberSaveable { mutableStateOf(initialPointID ?: defaultSharePoint(state)) }
    var ipv4 by rememberSaveable { mutableStateOf(view.address) }
    var discovery by rememberSaveable { mutableStateOf(view.discoveryEnabled) }
    var name by rememberSaveable { mutableStateOf(view.discoveryName) }
    var advanced by rememberSaveable { mutableStateOf(false) }
    var portText by rememberSaveable { mutableStateOf(if (view.port > 0) view.port.toString() else "") }
    var operation by remember { mutableStateOf("") }
    var confirmClose by remember { mutableStateOf(false) }
    var confirmRevokeAll by remember { mutableStateOf(false) }
    var editingDiscovery by remember { mutableStateOf(false) }
    val result = state.operations.lastOrNull { it.id == operation }
    val pairing: SharePairSnapshot? = state.sharePair

    // Opening the panel reads the current pairing state; it never creates an
    // invitation, because a PIN is only minted by the explicit button.
    LaunchedEffect(view.enabled) {
        if (view.enabled && view.pairing) CoreStatus.sharePair("list")
    }
    // A colleague's request only becomes visible when the host asks again. The
    // quiet refresh keeps the panel live without filling the operation list.
    LaunchedEffect(view.enabled, view.pairing, state.ready) {
        if (!view.enabled || !view.pairing || !state.ready) return@LaunchedEffect
        while (true) {
            delay(2000)
            CoreStatus.sharePairList()
        }
    }
    // A single usable address is preselected, and a selection that the core no
    // longer reports is cleared instead of being sent back.
    LaunchedEffect(share.addresses) {
        val addresses = share.addresses.map { it.ipv4 }
        if (ipv4.isNotEmpty() && ipv4 !in addresses) ipv4 = ""
        if (ipv4.isEmpty() && addresses.size == 1) ipv4 = addresses.single()
    }
    // A PIN and the share code live in memory only. Closing the panel drops them.
    fun close() {
        CoreStatus.shareClearCode()
        CoreStatus.shareClearPair()
        dismiss()
    }
    fun submit(action: () -> String) { operation = action() }

    FormPage("分享此连接", ::close, footer = {
        when {
            !state.shareSupported -> Text("当前安装的应用核心不支持局域网分享。请安装完整的构建版本。")
            !view.enabled -> HubButton(onClick = {
                submit {
                    CoreStatus.shareEnable(pointID, interfaceName(state, ipv4), ipv4, portText.toIntOrNull() ?: 0,
                        discovery, name.trim())
                }
            }, enabled = enabled && ipv4.isNotEmpty() && pointID.isNotEmpty(), modifier = Modifier.fillMaxWidth().testTag("share-enable")) {
                Text(if (result?.state == "pending") "正在开启…" else "开启分享")
            }
            view.paused -> HubButton(onClick = { submit { CoreStatus.shareResume() } },
                enabled = enabled, modifier = Modifier.fillMaxWidth().testTag("share-resume")) {
                Text(if (result?.state == "pending") "正在恢复…" else "恢复分享")
            }
            else -> HubButton(onClick = { submit { CoreStatus.sharePause() } },
                enabled = enabled, modifier = Modifier.fillMaxWidth().testTag("share-pause")) {
                Text(if (result?.state == "pending") "正在暂停…" else "暂停分享")
            }
        }
    }) {
        if (!state.shareSupported) {
            Text("局域网分享需要当前版本的 app-core。旧核心仍可连接网关，但不会显示分享入口。")
            return@FormPage
        }
        Text(shareStateLabel(share), style = MaterialTheme.typography.titleLarge, modifier = Modifier.testTag("share-state"))
        if (view.enabled) {
            Text(if (view.paused) "已暂停：分享身份与已授权设备保留，监听已停止。" else "分享期间请保持屏幕解锁与网络稳定。",
                style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)
        } else {
            Text("分享默认关闭。开启后记住状态，但应用重启或换网后保持暂停，需要手动恢复。",
                style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)
        }
        if (share.startupPaused && view.paused) {
            Text("应用核心已重启，分享按策略保持暂停；确认局域网后手动恢复。", color = MaterialTheme.colorScheme.primary)
        }
        if (share.lanInvalidated) {
            Text("局域网已变化，旧实例已停止。确认地址或网络后恢复；地址变化需要关闭后重新开启。",
                color = MaterialTheme.colorScheme.primary)
        }
        if (view.failure.isNotEmpty()) Text(view.failure, color = MaterialTheme.colorScheme.error)
        if (result?.state == "failed") Text(shareFailureMessage(result.code), color = MaterialTheme.colorScheme.error)
        if (share.multicastFailure.isNotEmpty()) Text(shareFailureMessage(share.multicastFailure), color = MaterialTheme.colorScheme.error)
        if (state.lastResult.isNotEmpty() && result?.state == "failed") Text(state.lastResult, style = MaterialTheme.typography.bodySmall)
        when {
            view.enabled && view.paused -> PausedPanel(state, share, enabled, ::submit)
            view.enabled -> RunningPanel(state, share, enabled, ::submit, clipboard)
            else -> EnablePanel(state, share, pointID, { pointID = it }, ipv4, { ipv4 = it }, discovery, {
                discovery = it
            }, name, { name = it }, advanced, { advanced = !advanced }, portText, { portText = it }, enabled)
        }
        if (view.enabled) {
            DiscoverySection(state, share, enabled, editingDiscovery, { editingDiscovery = it }, ::submit)
            if (view.pairing) {
                PairingSection(state, pairing, enabled, ::submit, { confirmRevokeAll = true })
            }
        }
        if (view.secretDeletionPending) {
            Text("关闭已完成，但本地分享密钥未能删除。可重试；重试不会重新开启共享。",
                color = MaterialTheme.colorScheme.error)
        }
        if (view.enabled || view.failureCode.isNotEmpty()) {
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                if (view.failureCode.isNotEmpty()) TextButton(enabled = enabled, onClick = {
                    submit { CoreStatus.shareRetry() }
                }, modifier = Modifier.testTag("share-retry")) { Text("重试") }
                TextButton(enabled = enabled, onClick = { confirmClose = true },
                    modifier = Modifier.testTag("share-close")) { Text("关闭分享并删除身份") }
            }
        }
    }
    if (confirmClose) {
        AlertDialog(onDismissRequest = { confirmClose = false }, title = { Text("关闭并删除分享身份？") },
            text = { Column {
                Text("将删除分享 ID、证书与口令：所有 v1 分享口令和已配对设备立即失效，下次分享要重新分发口令。")
                if (result?.state == "failed") Text(shareFailureMessage(result.code), color = MaterialTheme.colorScheme.error)
            } },
            confirmButton = { TextButton(enabled = enabled, onClick = {
                confirmClose = false
                submit { CoreStatus.shareDisable() }
            }, modifier = Modifier.testTag("share-close-confirm")) {
                Text(if (result?.state == "pending") "正在关闭…" else "关闭并删除")
            } },
            dismissButton = { TextButton(onClick = { confirmClose = false }) { Text("取消") } })
    }
    if (confirmRevokeAll) {
        AlertDialog(onDismissRequest = { confirmRevokeAll = false }, title = { Text("撤销全部已配对设备？") },
            text = { Text("所有已配对设备都需要重新配对。v1 分享口令不随设备撤销失效；如需全部失效，请关闭分享并删除身份。") },
            confirmButton = { TextButton(enabled = enabled, onClick = {
                confirmRevokeAll = false
                submit { CoreStatus.sharePair("revoke-all") }
            }) { Text("全部撤销") } },
            dismissButton = { TextButton(onClick = { confirmRevokeAll = false }) { Text("取消") } })
    }
}

@Composable
private fun EnablePanel(state: CoreSnapshot, share: ShareSnapshot, pointID: String, selectPoint: (String) -> Unit,
                        ipv4: String, selectAddress: (String) -> Unit, discovery: Boolean, changeDiscovery: (Boolean) -> Unit,
                        name: String, changeName: (String) -> Unit, advanced: Boolean, toggleAdvanced: () -> Unit,
                        portText: String, changePort: (String) -> Unit, enabled: Boolean) {
    val points = state.points.filter { it.protocol != "lan_relay" }
    SectionCard("共享哪个接入点", "整点分享；访问权限沿用该接入点，未受管公网使用同事自己的网络。") {
        if (points.isEmpty()) Text("还没有接入点。请先添加并登录一个接入点。")
        points.forEach { point ->
            FilterChip(pointID == point.id, { selectPoint(point.id) }, {
                Text(if (point.state == "online") point.name else "${point.name}（未登录）")
            }, modifier = Modifier.fillMaxWidth().testTag("share-point-${point.id}"), shape = CircleShape)
        }
        Text("不能分享局域网中继接入点。未登录的接入点可以先开启，连接后自动开始分享。",
            style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
    }
    SectionCard("使用哪个局域网地址", "同事必须能从同一局域网访问这个地址。") {
        if (share.addresses.isEmpty()) Text("当前没有可用的局域网地址。请连接 Wi-Fi 或以太网。", color = MaterialTheme.colorScheme.error)
        share.addresses.forEach { address ->
            FilterChip(ipv4 == address.ipv4, { selectAddress(address.ipv4) }, {
                Text("${address.interfaceName} · ${address.ipv4}${if (address.subnet.isNotEmpty()) " · ${address.subnet}" else ""}")
            }, modifier = Modifier.fillMaxWidth().testTag("share-address-${address.ipv4}"), shape = CircleShape)
        }
    }
    ToggleRow("允许同一网络的同事发现", "只广播公开名称和连接地址；加入仍需邀请码配对或完整分享口令。",
        discovery, enabled) { changeDiscovery(it) }
    Field(name, { changeName(it.take(40)) }, "公开名称", enabled, "留空使用默认名称；不会使用 VPN 名称、账号或计算机名。", tag = "share-discovery-name")
    TextButton(onClick = toggleAdvanced, enabled = enabled) { Text(if (advanced) "收起高级选项" else "高级选项（固定端口）") }
    if (advanced) Field(portText, { changePort(it.filter(Char::isDigit).take(5)) }, "固定端口", enabled, "留空由系统分配。", tag = "share-port")
}

@Composable
private fun PausedPanel(state: CoreSnapshot, share: ShareSnapshot, enabled: Boolean, submit: (() -> String) -> Unit) {
    SectionCard("暂停中的分享", "暂停保留分享身份、端口与已授权设备；关闭才会删除身份。") {
        if (share.view.pointName.isNotEmpty()) Text("接入点：${share.view.pointName}")
        if (share.view.discoveryName.isNotEmpty()) Text("公开名称：${share.view.discoveryName}")
        if (share.addresses.isNotEmpty()) {
            Text("当前可用地址：")
            share.addresses.forEach { Text("${it.interfaceName} · ${it.ipv4}${if (it.subnet.isNotEmpty()) " · ${it.subnet}" else ""}") }
        }
        Text("恢复会回到原来的地址和端口；地址已变化时需要关闭后重新开启并重新分发口令。",
            style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        if (share.view.failureCode == "secrets") TextButton(enabled = enabled, onClick = {
            submit { CoreStatus.shareRetry() }
        }) { Text("重试删除本地密钥") }
    }
}

@Composable
private fun RunningPanel(state: CoreSnapshot, share: ShareSnapshot, enabled: Boolean, submit: (() -> String) -> Unit,
                          clipboard: androidx.compose.ui.platform.ClipboardManager) {
    SectionCard("运行信息", "同事通过这个地址和端口访问你的网关。") {
        if (share.view.running) {
            Text("${share.view.address}:${share.view.port}", style = MaterialTheme.typography.titleMedium)
            if (share.view.interfaceName.isNotEmpty()) Text("网卡：${share.view.interfaceName}")
            Text("活跃客户端：${share.view.clients}")
            val expiry = formatShareTime(share.view.certExpiry)
            if (expiry.isNotEmpty()) Text("证书有效期至：$expiry")
            Text("证书绑定当前局域网地址；地址变化后必须关闭并重新开启。", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                HubButton(onClick = { submit { CoreStatus.shareCode() } }, enabled = enabled,
                    modifier = Modifier.testTag("share-code")) {
                    Text(if (state.shareCode.isEmpty()) "显示分享口令" else "刷新分享口令")
                }
                if (state.shareCode.isNotEmpty()) TextButton(onClick = {
                    clipboard.setText(AnnotatedString(state.shareCode))
                }, modifier = Modifier.testTag("share-copy-code")) { Text("复制口令") }
            }
            if (state.shareCode.isNotEmpty()) {
                Text(state.shareCode, style = MaterialTheme.typography.bodyMedium.copy(fontFamily = FontFamily.Monospace),
                    modifier = Modifier.fillMaxWidth().testTag("share-code-text"))
                Text("分享口令等同授权：任何拿到它的人都能访问该接入点，且不能按设备撤销。请通过可信渠道发送；不要发到群聊或截图分享。",
                    style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.error)
            }
        } else {
            Text(if (share.view.failure.isNotEmpty()) share.view.failure else "分享已启用，等待接入点连接或网络就绪。")
            Text("分享口令只在真实运行后生成。", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        }
    }
}

@Composable
private fun DiscoverySection(state: CoreSnapshot, share: ShareSnapshot, enabled: Boolean, editing: Boolean,
                             toggleEditing: (Boolean) -> Unit, submit: (() -> String) -> Unit) {
    var name by remember(editing) { mutableStateOf(share.view.discoveryName) }
    SectionCard("局域网发现", shareDiscoveryLabel(share.discovery)) {
        ToggleRow("允许同一网络的同事发现", "关闭会先撤销广播再保存偏好。", share.view.discoveryEnabled, enabled) {
            submit { CoreStatus.shareDiscovery(it, share.view.discoveryName) }
        }
        if (share.discovery.suppressed) {
            Text("当前已停止发布，但偏好保存失败。", color = MaterialTheme.colorScheme.error)
            TextButton(enabled = enabled, onClick = { submit { CoreStatus.shareDiscoveryRetry() } }) { Text("重试保存偏好") }
        }
        if (share.discovery.failure.isNotEmpty()) {
            Text(share.discovery.failure, color = MaterialTheme.colorScheme.error)
            Text("分享本身不受影响；发现失败时可让同事改用分享口令导入。", style = MaterialTheme.typography.bodySmall)
        }
        if (share.discovery.reason.isNotEmpty() && share.discovery.state != "published") {
            Text("未广播原因：${share.discovery.reason}", style = MaterialTheme.typography.bodySmall,
                color = HubColors.Muted, modifier = Modifier.testTag("share-discovery-reason"))
        }
        if (!editing) {
            TextButton(enabled = enabled, onClick = { toggleEditing(true) }) { Text("修改公开名称") }
        } else {
            Field(name, { name = it.take(40) }, "公开名称", enabled, "名称修改失败时保留原来的实际名称。", tag = "share-discovery-rename")
            Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                HubButton(enabled = enabled, onClick = {
                    // A rename must not switch discovery on: keep the current
                    // preference and only change the alias.
                    submit { CoreStatus.shareDiscovery(share.view.discoveryEnabled, name.trim()) }
                    toggleEditing(false)
                }) { Text("保存名称") }
                TextButton(onClick = { toggleEditing(false) }) { Text("取消") }
            }
        }
    }
}

@Composable
private fun PairingSection(state: CoreSnapshot, pair: SharePairSnapshot?, enabled: Boolean, submit: (() -> String) -> Unit,
                           revokeAll: () -> Unit) {
    SectionCard("配对设备", "邀请码只显示一次；已配对设备用公钥授权，不发行长期通用口令。") {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            HubButton(enabled = enabled, onClick = { submit { CoreStatus.sharePair("create") } },
                modifier = Modifier.testTag("share-invite")) { Text("邀请设备") }
            TextButton(enabled = enabled, onClick = { submit { CoreStatus.sharePair("list") } }) { Text("刷新") }
        }
        val result = state.operations.lastOrNull { it.operation == "share.pair" }
        if (result?.state == "failed") Text(shareFailureMessage(result.code), color = MaterialTheme.colorScheme.error)
        val invitation = pair?.invitation
        if (invitation != null && !invitation.canceled) {
            // The PIN exists only in the create response and this page's memory.
            // After a reopen the invitation stays visible, the code does not.
            val pin = pair.pin
            Text(if (pin.isEmpty()) "邀请有效（邀请码只在创建时显示一次）" else "邀请码（只显示这一次）",
                style = MaterialTheme.typography.titleSmall)
            if (pin.isNotEmpty()) {
                Text(pin, style = MaterialTheme.typography.headlineMedium.copy(fontFamily = FontFamily.Monospace),
                    modifier = Modifier.testTag("share-pin"))
            } else {
                Text("刷新或重新打开页面后不会再次显示 8 位邀请码。需要新码时，取消邀请后重新邀请即可。",
                    style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            }
            Text("${invitation.approved} / ${invitation.capacity} 台已批准 · 到期 ${formatShareTime(invitation.expiresAt)}${remainingMinutes(invitation.expiresAt)}")
            TextButton(enabled = enabled, onClick = { submit { CoreStatus.sharePair("cancel", invitation.id) } }) { Text("取消邀请") }
        }
        val requests = pair?.requests.orEmpty().filter { it.state == "pending" }
        if (requests.isNotEmpty()) {
            HorizontalDivider(color = HubColors.Edge)
            Text("待处理的配对请求", style = MaterialTheme.typography.titleSmall)
            requests.forEach { request -> PairRequestRow(request, enabled, submit) }
        }
        val devices = pair?.devices.orEmpty()
        if (devices.isNotEmpty()) {
            HorizontalDivider(color = HubColors.Edge)
            Text("已配对设备 · ${devices.size} 台", style = MaterialTheme.typography.titleSmall)
            devices.forEach { device -> DeviceRow(device, enabled, submit) }
            TextButton(enabled = enabled, onClick = revokeAll) { Text("撤销全部设备") }
        } else {
            Text("还没有已配对设备。", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        }
        Text("撤销设备只影响配对授权；v1 分享口令仍然有效，必须关闭分享并删除身份才会一并失效。",
            style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
    }
}

@Composable
private fun PairRequestRow(request: SharePairRequestStatus, enabled: Boolean, submit: (() -> String) -> Unit) {
    Column(verticalArrangement = Arrangement.spacedBy(4.dp)) {
        Text(request.name.ifEmpty { "未知设备" })
        Text("来源：${request.source.ifEmpty { "未知" }} · 核对码：${request.verification}",
            style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            TextButton(enabled = enabled, onClick = { submit { CoreStatus.sharePair("approve", request.id) } }) { Text("批准") }
            TextButton(enabled = enabled, onClick = { submit { CoreStatus.sharePair("reject", request.id) } }) { Text("拒绝") }
        }
    }
}

@Composable
private fun DeviceRow(device: PairedDeviceStatus, enabled: Boolean, submit: (() -> String) -> Unit) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.SpaceBetween) {
        Column {
            Text(device.name.ifEmpty { "未命名设备" }, style = MaterialTheme.typography.bodyMedium)
            val approved = formatShareTime(device.approvedAt)
            if (approved.isNotEmpty()) Text("批准于 $approved", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
        }
        TextButton(enabled = enabled, onClick = { submit { CoreStatus.sharePair("revoke", device.id) } }) { Text("撤销") }
    }
}

internal fun shareFailureMessage(code: String): String = when (code) {
    "" -> ""
    "lan_unavailable" -> "没有可用的局域网地址。请连接 Wi-Fi 或以太网后重试。"
    "lan_changed" -> "局域网地址已变化：请关闭分享后重新开启，并重新分发口令。"
    "resume_required" -> "分享已暂停。局域网变化或应用重启后必须手动恢复，重试不会绕过它。"
    "not_retryable" -> "当前失败不能通过重试处理，请按提示重新开启或关闭分享。"
    "not_running" -> "分享尚未运行，还不能生成口令。"
    "discovery_persist" -> "发现已停止发布，但偏好保存失败。可重试保存；本次运行不会自动恢复广播。"
    "multicast_permission", "multicast_unavailable" -> "缺少 Wi-Fi 组播权限，发现可能无法广播；分享口令导入仍可使用。"
    "share_unavailable" -> "当前应用核心不支持局域网分享。"
    "unsupported" -> "当前应用核心不支持该分享操作。"
    "secrets" -> "本地分享密钥未能删除，可重试。"
    else -> failureMessage(code)
}

// remainingMinutes is rendered from the current clock; the snapshot poll
// recomposes the panel about every 1.5 s while the core is alive.
internal fun remainingMinutes(expiresAt: Long): String {
    if (expiresAt <= 0) return ""
    val minutes = (expiresAt - System.currentTimeMillis()) / 60000
    return when {
        minutes <= 0 -> "（已到期）"
        minutes == 1L -> "（剩余约 1 分钟）"
        else -> "（剩余约 $minutes 分钟）"
    }
}

internal fun defaultSharePoint(state: CoreSnapshot): String {
    val points = state.points.filter { it.protocol != "lan_relay" }
    return points.firstOrNull { it.state == "online" }?.id ?: points.firstOrNull()?.id ?: ""
}

private fun interfaceName(state: CoreSnapshot, ipv4: String): String =
    state.share.addresses.firstOrNull { it.ipv4 == ipv4 }?.interfaceName.orEmpty()
