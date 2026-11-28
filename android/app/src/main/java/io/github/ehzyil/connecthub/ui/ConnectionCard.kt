package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.Button
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Text
import androidx.compose.material3.TextButton
import androidx.compose.runtime.Composable
import androidx.compose.runtime.LaunchedEffect
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.unit.dp
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import io.github.ehzyil.connecthub.core.PointStatus

@Composable
internal fun ConnectionCard(state: CoreSnapshot, point: PointStatus, enabled: Boolean, connect: () -> Unit,
                            edit: () -> Unit, delete: () -> Unit, login: () -> Unit, capture: () -> Unit,
                            resources: () -> Unit, pin: () -> Unit, pinned: Boolean) {
    var menu by remember { mutableStateOf(false) }
    var logout by remember { mutableStateOf(false) }
    var logoutOperation by remember { mutableStateOf("") }
    val logoutResult = state.operations.firstOrNull { it.id == logoutOperation }
    LaunchedEffect(logoutResult?.state) { if (logoutResult?.state == "accepted") logout = false }
    val online = point.state == "online"
    val working = point.state in setOf("connecting", "authenticating", "reconnecting")
    val connection = state.operations.lastOrNull { it.pointID == point.id && it.operation == "point.connect" && it.generation == point.generation }
    val submitting = connection?.state == "pending"
    SectionCard(point.name, (if (point.protocol == "easyconnect") "EasyConnect" else "aTrust") + if (pinned) " · 常用" else "") {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically) {
            Text(connectionPhase(state, point), style = MaterialTheme.typography.titleLarge, modifier = Modifier.weight(1f))
            Box {
                IconButton(onClick = { menu = true }) { Icon(Icons.Default.MoreVert, "接入点操作：${point.name}") }
                DropdownMenu(menu, { menu = false }) {
                    DropdownMenuItem({ Text("编辑接入点") }, { menu = false; edit() }, enabled = enabled)
                    DropdownMenuItem({ Text(if (pinned) "取消常用" else "设为常用") }, { menu = false; pin() })
                    DropdownMenuItem({ Text("登录信息") }, { menu = false; login() }, enabled = enabled && !online && !working)
                    DropdownMenuItem({ Text("退出登录并清除凭据") }, { menu = false; logoutOperation = ""; logout = true }, enabled = enabled)
                    DropdownMenuItem({ Text("删除接入点") }, { menu = false; delete() }, enabled = enabled)
                }
            }
        }
        if (connection?.state == "failed") Text(failureMessage(connection.code), color = MaterialTheme.colorScheme.error)
        else if (point.hasError) Text(failureMessage(point.failureCode), color = MaterialTheme.colorScheme.error)
        if (point.storageFailure.isNotEmpty()) Text(failureMessage(point.storageFailure), color = MaterialTheme.colorScheme.error)
        if (!online && !working && !submitting && (point.hasError || connection?.state == "failed" || point.storageFailure.isNotEmpty())) {
            TextButton(onClick = login, enabled = enabled, modifier = Modifier.fillMaxWidth()) { Text("重新输入登录信息") }
        }
        if (!state.ready && state.active) Text(recoveryLabel(state.recoveryState))
        if (online) {
            Text(if (state.tunState == "running") "网关已登录，系统接管已生效。网站可用性以实际访问为准。" else "网关已登录，内网接管尚未就绪。")
            if (state.tunFailure.isNotEmpty()) Text(failureMessage(state.tunFailure), color = MaterialTheme.colorScheme.error)
            if (state.captureFailure.isNotEmpty() && state.captureFailure != state.tunFailure) Text(failureMessage(state.captureFailure), color = MaterialTheme.colorScheme.error)
            Button(onClick = resources, enabled = enabled, modifier = Modifier.fillMaxWidth()) { Text("打开内网服务") }
            OutlinedButton(onClick = { CoreStatus.disconnect(point.id) }, enabled = enabled, modifier = Modifier.fillMaxWidth()) { Text("断开连接") }
            if (state.tunState != "running" && state.captureConfigured) TextButton(onClick = {
                CoreStatus.capture(state.applicationMode, state.packages)
            }, enabled = enabled) { Text("重新应用内网接管") }
        } else if (working || submitting) OutlinedButton(onClick = { CoreStatus.disconnect(point.id) }, enabled = enabled,
            modifier = Modifier.fillMaxWidth()) { Text("取消连接") }
        else Button(onClick = connect, enabled = !state.active || enabled,
            modifier = Modifier.fillMaxWidth().testTag("point-${point.id}")) { Text("连接内网") }
        HorizontalDivider()
        TextButton(onClick = capture, enabled = state.ready, modifier = Modifier.fillMaxWidth()) {
            Text("接管哪些手机应用 · ${if (state.tunState == "running") captureScopeLabel(state.appliedApplicationMode, state.appliedPackages.size) else if (state.captureConfigured) "待启用：${captureScopeLabel(state.applicationMode, state.packages.size)}" else "首次连接时确认"}")
        }
    }
    if (logout) AlertDialog(onDismissRequest = { logout = false }, title = { Text("退出登录？") },
        text = { Column {
            Text("将断开此接入点并清除保存的密码、动态口令和会话。暂时停止可使用“断开连接”。")
            if (logoutResult?.state == "failed") Text(failureMessage(logoutResult.code), color = MaterialTheme.colorScheme.error)
        } },
        confirmButton = { TextButton(enabled = enabled, onClick = { logoutOperation = CoreStatus.logout(point.id) }) {
            Text(if (logoutResult?.state == "pending") "正在退出…" else "退出并清除")
        } },
        dismissButton = { TextButton(onClick = { logout = false }) { Text("取消") } })
}

@Composable
internal fun ToggleRow(title: String, description: String, checked: Boolean, enabled: Boolean = true, change: (Boolean) -> Unit) {
    Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(14.dp)) {
        Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(4.dp)) {
            Text(title, style = MaterialTheme.typography.titleSmall)
            if (description.isNotEmpty()) Text(description, style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
        }
        androidx.compose.material3.Switch(checked, change, enabled = enabled)
    }
}
