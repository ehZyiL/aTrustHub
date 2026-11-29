package io.github.ehzyil.connecthub.ui

import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxWidth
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
import io.github.ehzyil.connecthub.core.CoreSnapshot
import io.github.ehzyil.connecthub.core.CoreStatus
import kotlinx.coroutines.delay

// RelayImportPage adds a colleague's share as an access point. Pasting a code
// parses it first (no configuration or credential is touched), so an already
// added share, or a paired node that must not be downgraded, is visible before
// the user commits.
@Composable
internal fun RelayImportPage(state: CoreSnapshot, enabled: Boolean, dismiss: () -> Unit) {
    var code by remember { mutableStateOf("") }
    var operation by remember { mutableStateOf("") }
    val preview = state.relayPreview
    val result = state.operations.lastOrNull { it.id == operation }
    val busy = result?.state == "pending"
    val paired = preview?.version == 1 && preview.existingVersion == 2
    val submitEnabled = enabled && !busy && code.isNotBlank() && preview != null && !paired
    LaunchedEffect(code) {
        if (code.isBlank()) {
            CoreStatus.relayClearPreview()
            return@LaunchedEffect
        }
        // Debounced: parsing is cheap but the field changes on every keystroke.
        delay(400)
        CoreStatus.relayCheck(code)
    }
    DisposableEffect(Unit) { onDispose { CoreStatus.relayClearPreview() } }
    LaunchedEffect(result?.state) {
        if (result?.state == "accepted" && operation.isNotEmpty()) dismiss()
    }
    FormPage("导入分享口令", dismiss, footer = {
        HubButton(enabled = submitEnabled, onClick = {
            operation = CoreStatus.relayImport(code)
        }, modifier = Modifier.fillMaxWidth().testTag("relay-import-submit")) {
            Text(when {
                busy -> "正在导入…"
                preview?.existing == true && preview.existingVersion == 1 -> "仍然更新导入"
                else -> "导入并保存"
            })
        }
    }) {
        Text("把同事分享的口令（connect-hub://…）粘贴到这里。口令等同授权：拿到它的人可以访问对方分享的整个接入点，请只通过可信渠道获取。",
            style = MaterialTheme.typography.bodyMedium, color = HubColors.Muted)
        OutlinedTextField(code, { code = it.take(8192) }, label = { Text("分享口令") }, singleLine = false, maxLines = 6,
            modifier = Modifier.fillMaxWidth().testTag("relay-import-code"))
        if (preview != null) {
            SectionCard("口令内容", "只用于核对；粘贴后还没有保存任何东西。") {
                Text(if (preview.name.isNotEmpty()) preview.name else "未命名分享", style = MaterialTheme.typography.titleSmall)
                Text("${preview.server}:${preview.port}")
                Text(if (preview.version == 2) "配对凭据（按设备授权）" else "分享口令（v1，分享级授权）",
                    style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
                Text("证书指纹：${preview.fingerprint.take(16)}…",
                    style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
                when {
                    paired -> Text("这个分享已经通过邀请码配对添加（按设备授权，更安全），不能用口令覆盖。需要改用口令导入时，请先删除该接入点。",
                        color = MaterialTheme.colorScheme.error, modifier = Modifier.testTag("relay-import-paired"))
                    preview.existing -> Text("这个分享已经添加过了。“仍然更新导入”会用口令更新原节点的名称、地址与凭据。",
                        color = MaterialTheme.colorScheme.primary, modifier = Modifier.testTag("relay-import-existing"))
                }
            }
        }
        if (result?.state == "failed") Text(relayImportFailure(result.code), color = MaterialTheme.colorScheme.error)
        Text("接收端只使用对方明确授权的目标；不经过公共中继，也不会把你的连接再分享出去。",
            style = MaterialTheme.typography.bodySmall, color = HubColors.Muted)
    }
}

internal fun relayImportFailure(code: String): String = when (code) {
    "invalid_code" -> "不是有效的分享口令：请确认复制完整，且对方仍在使用该分享。"
    "already_paired" -> "这个分享已经通过邀请码配对添加（按设备授权，更安全），不能用口令覆盖。需要改用口令导入时，请先删除该接入点。"
    "unsupported" -> "当前应用核心不支持导入分享，请安装完整构建版本。"
    "invalid_request" -> "分享口令过长或为空。"
    "not_persisted", "storage_unavailable", "storage_locked" -> "分享凭据未能保存到设备，请解锁后重试。"
    else -> failureMessage(code)
}
