package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Row
import androidx.compose.foundation.layout.fillMaxWidth
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.outlined.Lock
import androidx.compose.material3.HorizontalDivider
import androidx.compose.material3.DropdownMenu
import androidx.compose.material3.DropdownMenuItem
import androidx.compose.material3.Icon
import androidx.compose.material3.IconButton
import androidx.compose.material3.MaterialTheme
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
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
                            edit: () -> Unit, repairCertificate: () -> Unit, delete: () -> Unit, capture: () -> Unit,
                            pin: () -> Unit, pinned: Boolean, share: () -> Unit = {}) {
    var menu by remember { mutableStateOf(false) }
    val online = point.state == "online"
    val working = point.state in setOf("connecting", "authenticating", "reconnecting")
    val connection = state.operations.lastOrNull { it.pointID == point.id && it.operation == "point.connect" && it.generation == point.generation }
    val submitting = connection?.state == "pending"
    GlassPanel {
        Row(Modifier.fillMaxWidth(), verticalAlignment = Alignment.CenterVertically, horizontalArrangement = Arrangement.spacedBy(12.dp)) {
            HubIcon(Icons.Outlined.Lock)
            Column(Modifier.weight(1f), verticalArrangement = Arrangement.spacedBy(6.dp)) {
                Text(point.name, style = MaterialTheme.typography.titleMedium)
                Row(horizontalArrangement = Arrangement.spacedBy(6.dp)) {
                    StatusBadge(when (point.protocol) {
                        "easyconnect" -> "EasyConnect"
                        "lan_relay" -> "局域网分享"
                        else -> "aTrust"
                    })
                    if (pinned) StatusBadge("常用")
                }
            }
            Box {
                IconButton(onClick = { menu = true }, modifier = Modifier.testTag("point-menu-${point.id}")) { Icon(Icons.Default.MoreVert, "接入点操作：${point.name}") }
                DropdownMenu(menu, { menu = false }) {
                    if (point.protocol != "lan_relay") {
                        DropdownMenuItem({ Text("编辑接入点") }, { menu = false; edit() }, enabled = enabled)
                    }
                    DropdownMenuItem({ Column {
                        Text("接管哪些手机应用")
                        Text(if (state.tunState == "running") captureScopeLabel(state.appliedApplicationMode, state.appliedPackages.size)
                            else if (state.captureConfigured) "待启用：${captureScopeLabel(state.applicationMode, state.packages.size)}" else "尚未设置",
                            style = MaterialTheme.typography.bodySmall, color = MaterialTheme.colorScheme.onSurfaceVariant)
                    } }, { menu = false; capture() }, enabled = state.ready)
                    if (state.shareSupported && point.protocol != "lan_relay") {
                        DropdownMenuItem({ Column {
                            Text("分享此连接")
                            Text("让同一局域网的设备使用这个网关", style = MaterialTheme.typography.bodySmall,
                                color = MaterialTheme.colorScheme.onSurfaceVariant)
                        } }, { menu = false; share() }, enabled = state.ready)
                    }
                    DropdownMenuItem({ Text(if (pinned) "取消常用" else "设为常用") }, { menu = false; pin() })
                    DropdownMenuItem({ Text("删除接入点") }, { menu = false; delete() }, enabled = enabled)
                }
            }
        }
        HorizontalDivider(color = HubColors.Edge)
        Text(connectionPhase(state, point), style = MaterialTheme.typography.titleMedium)
        if (connection?.state == "failed") Text(failureMessage(connection.code), color = MaterialTheme.colorScheme.error)
        else if (point.hasError) Text(failureMessage(point.failureCode), color = MaterialTheme.colorScheme.error)
        if (point.protocol == "easyconnect" && point.hasError && point.failureCode in setOf("gateway_certificate", "action_required")) {
            Text(if (point.failureCode == "gateway_certificate") "请读取网关证书，核对来源与指纹后再连接。"
                else "若连接失败与证书有关，可读取证书并核对指纹。", style = MaterialTheme.typography.bodySmall,
                color = MaterialTheme.colorScheme.onSurfaceVariant)
            HubButton(onClick = repairCertificate, enabled = enabled, modifier = Modifier.fillMaxWidth()) {
                Text("读取网关证书")
            }
        }
        if (point.protocol == "lan_relay" && point.hasError && !isCredentialFailure(point.failureCode)) {
            Text("分享节点连接失败：请确认对方仍在分享、网络可达；必要时删除后重新导入或配对。",
                color = MaterialTheme.colorScheme.error)
        }
        if (point.protocol == "lan_relay" && !point.passwordAvailable) {
            Text("此分享节点的凭据已丢失。请删除后重新导入分享口令（或重新配对）。", color = MaterialTheme.colorScheme.error)
        }
        if (point.storageFailure.isNotEmpty()) Text(failureMessage(point.storageFailure), color = MaterialTheme.colorScheme.error)
        if (!state.ready && state.active) Text(recoveryLabel(state.recoveryState))
        if (online) {
            Text(if (state.tunState == "running") captureScopeLabel(state.appliedApplicationMode, state.appliedPackages.size)
                else "网关已登录，内网接管尚未就绪。", style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)
            if (state.tunFailure.isNotEmpty()) Text(failureMessage(state.tunFailure), color = MaterialTheme.colorScheme.error)
            if (state.captureFailure.isNotEmpty() && state.captureFailure != state.tunFailure) Text(failureMessage(state.captureFailure), color = MaterialTheme.colorScheme.error)
            HubButton(onClick = { CoreStatus.disconnect(point.id) }, enabled = enabled, modifier = Modifier.fillMaxWidth()) { Text("断开连接") }
        } else if (working || submitting) HubButton(onClick = { CoreStatus.disconnect(point.id) }, enabled = enabled,
            modifier = Modifier.fillMaxWidth()) { Text("取消连接") }
        else HubButton(onClick = connect, enabled = !state.active || enabled,
            modifier = Modifier.fillMaxWidth().testTag("point-${point.id}")) { Text("连接") }
    }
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
