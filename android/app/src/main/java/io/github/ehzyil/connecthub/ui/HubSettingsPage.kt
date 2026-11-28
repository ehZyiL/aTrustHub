package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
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
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.ProbeSnapshot
import kotlinx.coroutines.delay

@Composable
internal fun HubSettingsPage(state: CoreSnapshot, probe: ProbeSnapshot, enabled: Boolean, start: () -> Unit, stop: () -> Unit,
                            retry: () -> Unit, startProbe: () -> Unit, notifications: (() -> Unit)?) {
    var tools by rememberSaveable { mutableStateOf(false) }
    var confirmingStop by rememberSaveable { mutableStateOf(false) }
    var remaining by remember(state.nextRetryAt) { mutableLongStateOf(0L) }
    val preferenceResult = state.operations.lastOrNull { it.operation == "recovery.intent" }
    LaunchedEffect(state.nextRetryAt) {
        while (state.nextRetryAt > 0) {
            remaining = ((state.nextRetryAt - System.currentTimeMillis() + 999) / 1000).coerceAtLeast(0)
            if (remaining == 0L) break
            delay(1000)
        }
    }
    Column(verticalArrangement = Arrangement.spacedBy(16.dp)) {
        SectionCard("连接与恢复") {
            ToggleRow("允许恢复已选择的连接", "服务重启后，仅使用已保存的登录信息恢复；需要验证时会提示。", state.recoveryEnabled, enabled, CoreStatus::saveRecoveryIntent)
            if (preferenceResult?.state == "failed") Text(failureMessage(preferenceResult.code), color = MaterialTheme.colorScheme.error)
            Text(recoveryLabel(state.recoveryState))
            if (state.recoveryAttempt > 0) Text("当前恢复尝试：${state.recoveryAttempt}")
            if (state.recoveryState == "backoff") Text(if (remaining > 0) "约 $remaining 秒后重试" else "正在准备下一次重试")
            if (state.recoveryFailure.isNotEmpty()) Text(failureMessage(state.recoveryFailure), color = MaterialTheme.colorScheme.error)
            if (!state.active && !probe.running) OutlinedButton(onClick = start, modifier = Modifier.fillMaxWidth()) { Text("准备连接") }
            if (state.active && !state.ready) OutlinedButton(onClick = retry, modifier = Modifier.fillMaxWidth()) { Text("重试恢复") }
            if (state.active || probe.running) OutlinedButton(onClick = { confirmingStop = true }, modifier = Modifier.fillMaxWidth()) { Text("停止全部连接") }
            notifications?.let { OutlinedButton(onClick = it, modifier = Modifier.fillMaxWidth()) { Text("允许连接通知") } }
        }
        SectionCard("诊断") { DiagnosticPanel(state) }
        SectionCard("关于", "Connect Hub · Android 开发测试版") {
            Text("EasyConnect / aTrust 接入点、IPv4 接管和设备加密存储。认证方式与系统兼容性按实际验收逐项确认。")
            TextButton(onClick = { tools = !tools }) { Text(if (tools) "收起开发工具" else "开发工具") }
        }
        if (tools) {
            SectionCard("平台与核心状态") {
                Text(state.detail)
                if (state.firstFailure.isNotEmpty()) Text("首次恢复错误（历史）：${state.firstFailure}")
                Text("配置版本 ${state.revision}")
                Text(probe.detail)
                OutlinedButton(enabled = !state.active && !probe.running, onClick = startProbe) { Text("启动平台探针") }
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
