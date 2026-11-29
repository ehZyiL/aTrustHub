package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedTextField
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.DisposableEffect
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.text.font.FontFamily
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.RelayCandidateRow
import io.github.ehzyil.connecthub.core.RelayPairState
import io.github.ehzyil.connecthub.core.formatShareTime

// RelayDiscoveryPage browses the LAN for colleague shares. Browsing only lives
// while the page is open; a v2 candidate can be joined with its invitation code,
// a v1-only share needs the pasted code instead.
@Composable
internal fun RelayDiscoveryPage(state: CoreSnapshot, enabled: Boolean, dismiss: () -> Unit, imported: () -> Unit) {
    val relay = state.relay
    var target by remember { mutableStateOf<RelayCandidateRow?>(null) }
    // Track the finish request this page started. A previous successful pairing
    // stays in the operation history; reacting to it would close a freshly
    // opened page immediately.
    var finishOperation by remember { mutableStateOf("") }
    LaunchedEffect(Unit) { CoreStatus.relayBrowseStart() }
    DisposableEffect(Unit) {
        onDispose {
            // Closing the page ends browsing and abandons an unanswered
            // invitation: no socket, timer or pending request outlives it.
            CoreStatus.relayBrowseStop()
            CoreStatus.relayPairCancel()
        }
    }
    val finish = state.operations.firstOrNull { it.id == finishOperation }
    LaunchedEffect(finish?.state) {
        if (finish?.state == "accepted") { imported(); dismiss() }
    }
    FormPage("发现同事的分享", dismiss, footer = {
        Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
            HubButton(enabled = enabled, onClick = { CoreStatus.relayBrowseStart() },
                modifier = Modifier.weight(1f).testTag("relay-discovery-refresh")) { Text("重新搜索") }
        }
    }) {
        Text("搜索同一局域网里正在分享的设备。加入需要对方的邀请码（可配对）或分享口令。",
            style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)
        if (relay.discovery.error.isNotEmpty()) Text(relay.discovery.error, color = MaterialTheme.colorScheme.error)
        when {
            relay.discovery.browsing && relay.discovery.candidates.isEmpty() ->
                Text("正在搜索…请确认手机与对方在同一局域网，且对方已开启“允许同事发现”。", color = HubColors.Muted)
            !relay.discovery.browsing && relay.discovery.candidates.isEmpty() ->
                Text("没有发现分享。可以让对方开启发现，或直接粘贴分享口令导入。", color = HubColors.Muted)
        }
        if (relay.discovery.candidates.isNotEmpty()) {
            SectionCard("发现的分享 · ${relay.discovery.candidates.size} 个", "候选未经验证；加入时才建立信任。") {
                relay.discovery.candidates.forEachIndexed { index, candidate ->
                    CandidateRow(candidate, enabled) { target = candidate }
                    if (index < relay.discovery.candidates.lastIndex) HorizontalDivider(color = HubColors.Edge)
                }
            }
        }
        // A refused "finish" means the node was not saved; never leave it silent.
        if (finish?.state == "failed") {
            Text(relayPairFailure(finish.code), color = MaterialTheme.colorScheme.error)
        }
        val pair = relay.pair
        if (pair.active || pair.state == "failed") PairPanel(pair, enabled, onCancel = { CoreStatus.relayPairCancel() },
            onFinish = { finishOperation = CoreStatus.relayPairFinish() }, onRetry = { target = null })
    }
    target?.let { candidate ->
        RelayPairDialog(candidate, state, enabled, { target = null }) { target = null }
    }
}

@Composable
private fun CandidateRow(candidate: RelayCandidateRow, enabled: Boolean, join: () -> Unit) {
    Row(Modifier.fillMaxWidth(), horizontalArrangement = Arrangement.spacedBy(12.dp)) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(candidate.name.ifEmpty { "未命名分享" }, style = MaterialTheme.typography.titleSmall)
            Text("${candidate.address}:${candidate.port} · ${candidate.interfaceName}",
                style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            Text(if (candidate.pairing) "支持邀请码配对" else "对方未开启配对；请让对方显示分享口令后导入",
                style = MaterialTheme.typography.bodySmall,
                color = if (candidate.pairing) HubColors.Text else MaterialTheme.colorScheme.onSurfaceVariant)
        }
        when {
            !candidate.pairing -> StatusBadge("仅口令")
            else -> HubButton(enabled = enabled, onClick = join, modifier = Modifier.testTag("relay-join-${candidate.shareID}")) {
                Text("配对")
            }
        }
    }
}

@Composable
private fun PairPanel(pair: RelayPairState, enabled: Boolean, onCancel: () -> Unit, onFinish: () -> Unit, onRetry: () -> Unit) {
    SectionCard("配对进度", "在对方设备上核对下面的验证码并批准。") {
        when (pair.state) {
            "pending" -> {
                Text("核对码", style = MaterialTheme.typography.titleSmall)
                Text(pair.verification, style = MaterialTheme.typography.headlineMedium.copy(fontFamily = FontFamily.Monospace),
                    modifier = Modifier.testTag("relay-pair-verification"))
                Text("等待 ${pair.target} 的设备批准…" + if (pair.expiresAt > 0) "（${formatShareTime(pair.expiresAt)}${remainingMinutes(pair.expiresAt)}）" else "")
                TextButton(enabled = enabled, onClick = onCancel, modifier = Modifier.testTag("relay-pair-cancel")) { Text("取消配对") }
            }
            "approved" -> {
                Text("对方已批准。完成后会把这个分享加为接入点（凭据保存在本机）。")
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    HubButton(enabled = enabled, onClick = onFinish, modifier = Modifier.testTag("relay-pair-finish")) { Text("完成并添加") }
                    TextButton(enabled = enabled, onClick = onCancel) { Text("放弃") }
                }
            }
            "failed" -> {
                Text(pair.error.ifEmpty { "配对未完成" }, color = MaterialTheme.colorScheme.error)
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    TextButton(enabled = enabled, onClick = onRetry) { Text("改用其他邀请码") }
                    TextButton(enabled = enabled, onClick = onCancel) { Text("关闭") }
                }
            }
        }
    }
}

@Composable
private fun RelayPairDialog(candidate: RelayCandidateRow, state: CoreSnapshot, enabled: Boolean,
                            dismiss: () -> Unit, done: () -> Unit) {
    var pin by remember { mutableStateOf("") }
    val start = state.operations.lastOrNull { it.operation == "relay.pair.start" }
    val pairing = state.relay.pair
    AlertDialog(onDismissRequest = { CoreStatus.relayPairCancel(); dismiss() }, title = { Text("配对 ${candidate.name}") },
        text = { Column(verticalArrangement = Arrangement.spacedBy(8.dp)) {
            Text("输入对方设备上显示的 8 位邀请码。邀请码只在对方创建时显示一次。")
            OutlinedTextField(pin, { pin = it.filter(Char::isDigit).take(8) }, label = { Text("邀请码") },
                singleLine = true, modifier = Modifier.fillMaxWidth().testTag("relay-pin"))
            if (start?.state == "failed") Text(relayPairFailure(start.code), color = MaterialTheme.colorScheme.error)
            if (pairing.state == "pending") Text("正在等待对方批准；核对码会显示在页面上。", style = MaterialTheme.typography.bodySmall)
        } },
        confirmButton = { TextButton(enabled = enabled && pin.length == 8, onClick = {
            // The share's alias names the resulting node; the phone model is what
            // the host lists as the requesting device.
            val device = android.os.Build.MODEL?.take(64).orEmpty().ifEmpty { "Android 设备" }
            CoreStatus.relayPairStart(candidate.address, candidate.port, candidate.shareID, candidate.name, pin, device)
            done()
        }, modifier = Modifier.testTag("relay-pin-submit")) { Text("开始配对") } },
        dismissButton = { TextButton(onClick = { CoreStatus.relayPairCancel(); dismiss() }) { Text("取消") } })
}

internal fun relayPairFailure(code: String): String = when (code) {
    "pair_rejected" -> "无法开始配对：邀请码可能已过期、被取消或名额已用完。请让对方重新创建邀请。"
    "pair_ack_failed" -> "配对已批准，但确认回执未送达；凭据已保存，可以尝试连接。"
    "invalid_request" -> "邀请码或分享信息格式不正确。"
    "unsupported" -> "当前应用核心不支持配对，请安装完整构建版本。"
    "browse_failed" -> "搜索分享失败：请检查 Wi-Fi/以太网与系统权限。"
    else -> failureMessage(code)
}
