package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.FilterChip
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.outlined.Settings
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.mutableLongStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.saveable.rememberSaveable
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.BuildConfig
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.ProbeSnapshot
import kotlinx.coroutines.delay

@Composable
internal fun HubSettingsPage(state: CoreSnapshot, probe: ProbeSnapshot, enabled: Boolean, start: () -> Unit, stop: () -> Unit,
                            retry: () -> Unit, startProbe: () -> Unit, notifications: (() -> Unit)?,
                            darkTheme: Boolean = true, changeTheme: ((Boolean) -> Boolean)? = null,
                            currentVersion: String = BuildConfig.VERSION_NAME,
                            updateUi: UpdateUiState = UpdateUiState(),
                            onCheckUpdate: (() -> Unit)? = null,
                            onDownloadUpdate: ((AvailableUpdate) -> Unit)? = null) {
    var tools by rememberSaveable { mutableStateOf(false) }
    var confirmingStop by rememberSaveable { mutableStateOf(false) }
    var remaining by remember(state.nextRetryAt) { mutableLongStateOf(0L) }
    var appearanceFailure by remember { mutableStateOf(false) }
    val preferenceResult = state.operations.lastOrNull { it.operation == "recovery.intent" }
    LaunchedEffect(state.nextRetryAt) {
        while (state.nextRetryAt > 0) {
            remaining = ((state.nextRetryAt - System.currentTimeMillis() + 999) / 1000).coerceAtLeast(0)
            if (remaining == 0L) break
            delay(1000)
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
        PageHeading("PREFERENCES", "偏好设置", "管理连接恢复，查看运行状态。")
        SectionCard("连接与恢复") {
            ToggleRow("允许恢复已选择的连接", "服务重启后自动恢复；需要验证时提醒。", state.recoveryEnabled, enabled, CoreStatus::saveRecoveryIntent)
            if (preferenceResult?.state == "failed") Text(failureMessage(preferenceResult.code), color = MaterialTheme.colorScheme.error)
            StatusBadge(recoveryLabel(state.recoveryState))
            if (state.recoveryAttempt > 0) Text("当前恢复尝试：${state.recoveryAttempt}")
            if (state.recoveryState == "backoff") Text(if (remaining > 0) "约 $remaining 秒后重试" else "正在准备下一次重试")
            if (state.recoveryFailure.isNotEmpty()) Text(failureMessage(state.recoveryFailure), color = MaterialTheme.colorScheme.error)
            if (!state.active && !probe.running) HubButton(onClick = start, modifier = Modifier.fillMaxWidth()) { Text("重新加载接入点") }
            if (state.active && !state.ready) HubButton(onClick = retry, modifier = Modifier.fillMaxWidth()) { Text("重试恢复") }
            notifications?.let { TextButton(onClick = it) { Text("允许连接通知") } }
            if (state.active || probe.running) TextButton(onClick = { confirmingStop = true }) { Text("停止全部连接") }
        }
        if (changeTheme != null) SectionCard("外观", "立即切换，重启后保留选择。") {
            Row(horizontalArrangement = Arrangement.spacedBy(12.dp)) {
                listOf(false to "浅色", true to "深色").forEach { (value, label) ->
                    FilterChip(selected = darkTheme == value, onClick = { appearanceFailure = !changeTheme(value) },
                        label = { Text(label) }, shape = CircleShape, modifier = Modifier.weight(1f))
                }
            }
            if (appearanceFailure) Text("主题保存失败，请重试。", color = MaterialTheme.colorScheme.error)
        }
        SectionCard("诊断", "遇到问题时，查看操作结果或导出诊断记录。") { DiagnosticPanel(state) }
        BackupPanel(state.backup, enabled)
        SectionCard("Connect Hub", "Android · EasyConnect / aTrust") {
            HubActionRow(if (tools) "收起开发工具" else "开发工具", "平台状态与路由预览", onClick = { tools = !tools }, icon = Icons.Outlined.Settings)
            // 更新检查：启动时静默查一次，这里给出「当前版本」和手动入口。
            Text("当前版本 v$currentVersion", style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            Text("源码许可证：GNU AGPL v3 · 独立第三方客户端，不代表 VPN 厂商的官方支持。",
                style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
            if (updateUi.message.isNotEmpty()) {
                Text(updateUi.message, style = MaterialTheme.typography.bodySmall)
            }
            onCheckUpdate?.let { check ->
                Row(horizontalArrangement = Arrangement.spacedBy(8.dp)) {
                    TextButton(onClick = check, enabled = !updateUi.checking) {
                        Text(if (updateUi.checking) "正在检查…" else "检查更新")
                    }
                    val available = updateUi.available
                    if (available != null && onDownloadUpdate != null) {
                        TextButton(onClick = { onDownloadUpdate(available) }) {
                            Text("去下载 v${available.version}")
                        }
                    }
                }
            }
        }
        if (tools) {
            SectionCard("平台与核心状态") {
                Text(state.detail)
                if (state.firstFailure.isNotEmpty()) Text("首次恢复错误（历史）：${state.firstFailure}")
                Text("配置版本 ${state.revision}")
                Text(probe.detail)
                HubButton(enabled = !state.active && !probe.running, onClick = startProbe) { Text("启动平台探针") }
                probe.results.forEach { Text(it) }
            }
            SectionCard("路由预览") { RoutePreview(state, enabled) }
        }
    }
    if (confirmingStop) AlertDialog(onDismissRequest = { confirmingStop = false }, title = { Text("停止全部连接？") },
        text = { Text("将断开所有网关、停止系统接管并取消自动恢复。登录凭据保留。") },
        confirmButton = { TextButton(onClick = { stop(); confirmingStop = false }) { Text("停止全部") } },
        dismissButton = { TextButton(onClick = { confirmingStop = false }) { Text("取消") } })
}
